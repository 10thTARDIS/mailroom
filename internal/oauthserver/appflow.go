// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/dpop"
	"mailroom/internal/servertext"
	"mailroom/internal/store"
)

// First-party app sign-in: the authorize and consent branch, the device's two
// grants and its revocation (ADR-061 sections 1, 3 and 4).
//
// The client's class decides the branch BEFORE anything else is stored. A
// request stored here has client_class 'app', the resource <issuer>/jmap and no
// scopes (there is no scope choice), and it reaches a device only through the
// two transactions below: the code grant (one transaction: verify, stamp, create
// the device and its first pair) and the refresh grant (one transaction: lock,
// provider re-check, issue, stamp).

// What a sealed value is, bound into its associated data with the user and an
// owner id (a request, a session, a token). The names match the session store's
// own, so the provider's refresh token keeps the same purpose across the move
// from a request to a device.
const (
	PurposeRefresh = "refresh"
	PurposeIDToken = "id_token"
	PurposeRetry   = "device_retry"
)

const maxDeviceNameRunes = 100

// platformCodes are the closed set of platforms an app may name (anything else is
// "other"). The consent page shows each as the catalog's "server.app.platform.<code>".
var platformCodes = map[string]bool{
	"ios": true, "android": true, "macos": true, "windows": true, "linux": true, "other": true,
}

// cleanDeviceName is a client-supplied device name made safe to show: control,
// directional and invisible format characters removed (cleanName), bounded to 100
// characters. Empty when the app gave none: each page and app says so in the
// reader's language. It is rendered as text everywhere.
func cleanDeviceName(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	s = cleanName(s)
	if r := []rune(s); len(r) > maxDeviceNameRunes {
		s = strings.TrimSpace(string(r[:maxDeviceNameRunes]))
	}
	return s
}

// platformKey is the catalog key of a platform's label. A platform the closed set
// does not name is "another system".
func platformKey(platform string) string {
	if c := cleanPlatform(platform); c != "other" {
		return "server.app.platform." + c
	}
	return "server.app.platform.unlisted"
}

func cleanPlatform(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if platformCodes[s] {
		return s
	}
	return "other"
}

// ---- the authorize branch ---------------------------------------------------

// authorizeApp is the app branch of GET /oauth/authorize. The caller has resolved
// client as a first-party one (class app) for the signed-in user.
func (s *Server) authorizeApp(w http.ResponseWriter, r *http.Request, loc servertext.Locale, userID ulid.ULID, limitKey string, client Client, refuse func(int, string)) {
	q := r.URL.Query()
	redirectURI := q.Get("redirect_uri")
	if redirectURI == "" || !MatchAppRedirectURI(client.RedirectURIs, redirectURI, hostOf(client.ID), s.apps.customScheme[client.ID]) {
		refuse(http.StatusBadRequest, loc.T("server.error.returnNotRegistered"))
		return
	}
	state := q.Get("state")
	fail := func(code, desc string) {
		s.authLimiter.Fail(limitKey)
		s.redirectError(w, r, redirectURI, state, code, desc)
	}
	switch {
	case len(state) > 2048:
		fail("invalid_request", "state is too long")
		return
	case q.Get("response_type") != "code":
		fail("unsupported_response_type", "only response_type=code is supported")
		return
	}
	challenge := q.Get("code_challenge")
	if challenge == "" || !validChallenge(challenge) {
		fail("invalid_request", "a PKCE code_challenge is required")
		return
	}
	if q.Get("code_challenge_method") != "S256" {
		fail("invalid_request", "code_challenge_method must be S256")
		return
	}
	// RFC 9449 section 10: the thumbprint of the key the code is to be bound to.
	// A malformed one is refused here, not at the token endpoint, where the app
	// would learn it only after the person approved.
	dpopJKT := q.Get("dpop_jkt")
	if dpopJKT != "" && !dpop.ValidThumbprint(dpopJKT) {
		fail("invalid_request", "dpop_jkt is not a valid JWK thumbprint")
		return
	}
	// A first-party client asks for <issuer>/jmap; /mcp is an agent's resource.
	if !s.jmapResourceMatches(q.Get("resource")) {
		fail("invalid_target", "the resource must be "+s.jmapResource)
		return
	}
	raw, hash, err := randomSecret("mrq_")
	if err != nil {
		errorPage(w, loc, http.StatusInternalServerError, loc.T("server.error.faultShort"))
		return
	}
	req := store.NewOAuthRequest{ID: store.NewULID(), Hash: hash, ClientID: client.ID, ClientName: client.Name,
		ClientKind: client.Kind, RedirectURI: redirectURI, RedirectHost: appReturnDisplay(redirectURI, client.ID),
		CodeChallenge: challenge, Resource: s.jmapResource, State: state, ClientClass: store.OAuthClassApp,
		DeviceName: cleanDeviceName(q.Get("device_name")), Platform: cleanPlatform(q.Get("platform")), DPoPJKT: dpopJKT}
	if err := s.st.UserTx(r.Context(), userID, func(tx *store.UserTx) error {
		return tx.CreateOAuthRequest(r.Context(), req)
	}); err != nil {
		s.log.ErrorContext(r.Context(), "oauth: authorize (app)", "err", err)
		errorPage(w, loc, http.StatusServiceUnavailable, loc.T("server.error.fault"))
		return
	}
	if s.dev.RoundTrip == nil {
		// Dev-auth (ADR-061 section 9): there is no provider to check. The device
		// is created with no provider token and never renewed.
		renderAppConsent(w, http.StatusOK, loc, appViewFor(req, raw, ""))
		return
	}
	// ADR-061 section 1 step 4: a device-specific provider round trip, with its own
	// flow state. The callback comes back through CompleteDeviceRoundTrip.
	if err := s.dev.RoundTrip(w, r, userID, req.ID, raw); err != nil {
		s.log.ErrorContext(r.Context(), "oauth: start the device provider round trip", "err", err)
		errorPage(w, loc, http.StatusServiceUnavailable, loc.T("server.error.fault"))
	}
}

// appReturnDisplay is what the consent page says the browser returns to: the host
// of a claimed https URL, or the scheme of a private-use one.
func appReturnDisplay(redirectURI, clientID string) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return hostOf(clientID)
	}
	if u.Scheme == "https" {
		return strings.ToLower(u.Hostname())
	}
	return u.Scheme + ":"
}

// CompleteDeviceRoundTrip is auth.DeviceHooks.Complete: the device's provider
// round trip verified, for the user who owns the request. It seals the device's
// provider tokens onto the request, records provider_checked_at, and renders the
// consent page in this response (the single-use request id is written into the
// page, never into a URL). The browser's session is not touched.
func (s *Server) CompleteDeviceRoundTrip(w http.ResponseWriter, r *http.Request, rt auth.DeviceRoundTrip) {
	ctx := r.Context()
	loc := s.localeFor(r, rt.UserID)
	var view appConsentView
	gone := false
	err := s.st.UserTx(ctx, rt.UserID, func(tx *store.UserTx) error {
		req, found, err := tx.GetOAuthRequest(ctx, hashOf(rt.RawRequest))
		if err != nil {
			return err
		}
		if !found || req.ID != rt.RequestID || req.ClientClass != store.OAuthClassApp || req.DecidedAt != nil {
			gone = true
			return errRefused
		}
		if s.dev.Seal == nil {
			return errors.New("oauthserver: no sealer for the device's provider tokens")
		}
		var refreshCT, idCT []byte
		if !rt.RefreshToken.Empty() {
			if refreshCT, err = s.dev.Seal(ctx, rt.UserID, req.ID, PurposeRefresh, rt.RefreshToken.Reveal()); err != nil {
				return err
			}
		}
		if !rt.IDToken.Empty() {
			if idCT, err = s.dev.Seal(ctx, rt.UserID, req.ID, PurposeIDToken, rt.IDToken.Reveal()); err != nil {
				return err
			}
		}
		ok, err := tx.SetDeviceRequestProvider(ctx, req.ID, refreshCT, idCT)
		if err != nil {
			return err
		}
		if !ok {
			// Already completed once (a replayed callback), or decided, or expired.
			gone = true
			return errRefused
		}
		view = appViewFor(storeRequestForView(req), rt.RawRequest, "")
		return nil
	})
	switch {
	case err == nil:
		renderAppConsent(w, http.StatusOK, loc, view)
	case gone:
		errorPage(w, loc, http.StatusBadRequest, loc.T("server.error.approvalExpired"))
	default:
		s.log.ErrorContext(ctx, "oauth: complete the device provider round trip", "err", err)
		errorPage(w, loc, http.StatusServiceUnavailable, loc.T("server.error.fault"))
	}
}

func storeRequestForView(r store.OAuthRequest) store.NewOAuthRequest {
	return store.NewOAuthRequest{ClientID: r.ClientID, ClientName: r.ClientName, RedirectHost: r.RedirectHost,
		DeviceName: r.DeviceName, Platform: r.Platform}
}

// ---- the consent page -------------------------------------------------------

type appConsentView struct {
	CSS        template.CSS
	RequestID  string
	ClientName string
	ClientHost string
	DeviceName string
	Platform   string // a platformCodes key; the page shows its label
	ReturnTo   string
	Error      string
}

func appViewFor(req store.NewOAuthRequest, rawID, errMsg string) appConsentView {
	return appConsentView{RequestID: rawID, ClientName: req.ClientName, ClientHost: hostOf(req.ClientID),
		DeviceName: req.DeviceName, Platform: cleanPlatform(req.Platform), ReturnTo: req.RedirectHost, Error: errMsg}
}

// The app consent page (ADR-061 section 1 step 5; the full page of increment 2).
// The facts the person decides on, each labeled: the app's verified name and
// the host that publishes its document, the device name marked as the app's own
// words, where they return to; what signing in allows and what it never allows;
// and the one check only the person can make, that they started this on their
// own device just now. A same-origin POST behind the CSRF guard, framing
// refused, every client-supplied string rendered as text by html/template.
// There is no scope choice. The page's real output is a golden file
// (testdata/app-consent.html) that the web lane runs axe over.
var appConsentTmpl = template.Must(template.New("appconsent").Parse(`<!doctype html>
<html lang="{{.L.HTMLLang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="light dark">
<meta name="referrer" content="no-referrer"><title>{{.L.H "server.app.title"}}</title><style>{{.CSS}}</style></head>
<body><main>
<h1>{{.L.H "server.app.heading" "client" .ClientName}}</h1>
{{if .Error}}<p class="err" role="alert">{{.Error}}</p>{{end}}
<p>{{.Lead}}</p>
<dl class="facts">
<dt>{{.L.H "server.app.factApp"}}</dt><dd>{{.ClientName}}</dd>
<dt>{{.L.H "server.app.factPublisher"}}</dt><dd>{{.ClientHost}} <span class="hint">{{.L.H "server.app.publisherChecked"}}</span></dd>
<dt>{{.L.H "server.app.factDevice"}}</dt><dd>{{if .DeviceName}}{{.DeviceName}} <span class="hint">{{.L.H "server.app.deviceNote"}}</span>{{else}}{{.L.H "server.app.deviceUnnamed"}}{{end}}</dd>
<dt>{{.L.H "server.app.factKind"}}</dt><dd>{{.PlatformLabel}}</dd>
<dt>{{.L.H "server.app.factAfter"}}</dt><dd>{{.L.H "server.app.after" "where" .ReturnTo}}</dd>
</dl>
<h2>{{.L.H "server.app.allowsHeading"}}</h2>
<p>{{.L.H "server.app.allowsLead"}}</p>
<ul>
<li>{{.L.H "server.app.allowsDo"}}</li>
<li>{{.L.H "server.app.allowsNot"}}</li>
<li>{{.L.H "server.app.allowsSignOut"}}</li>
</ul>
<p class="warn" role="note">{{.L.H "server.app.warn"}}</p>
<form method="post" action="/oauth/consent">
<input type="hidden" name="request" value="{{.RequestID}}">
<div class="actions"><button type="submit" class="primary" name="action" value="approve">{{.L.H "server.app.approve"}}</button>
<button type="submit" class="secondary" name="action" value="deny">{{.L.H "server.app.deny"}}</button></div>
</form></main></body></html>`))

// appConsentPage is what the template renders: the view, the language, and the
// strings built from them.
type appConsentPage struct {
	appConsentView
	L             servertext.Locale
	Lead          template.HTML
	PlatformLabel string
}

func renderAppConsent(w http.ResponseWriter, status int, loc servertext.Locale, v appConsentView) {
	v.CSS = template.CSS(pageCSS)
	page := appConsentPage{appConsentView: v, L: loc,
		Lead:          loc.HTML("server.app.lead", servertext.Strong("client", v.ClientName)),
		PlatformLabel: loc.T(platformKey(v.Platform))}
	var buf bytes.Buffer
	if err := appConsentTmpl.Execute(&buf, page); err != nil {
		errorPage(w, loc, http.StatusInternalServerError, loc.T("server.error.pageFailed"))
		return
	}
	setPageHeaders(w)
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// appDecision is the app branch of POST /oauth/consent, inside the user's own
// transaction. It reports the redirect: "deny", or the code. A returned errRefused
// with gone == false leaves the request undecided and re-renders it with refusal.
func (s *Server) appDecision(ctx context.Context, tx *store.UserTx, loc servertext.Locale, userID ulid.ULID, req store.OAuthRequest, action string,
	refusal *string, gone *bool, deniedCT *[]byte) (string, error) {
	if action == "deny" {
		decided, err := tx.DecideOAuthRequest(ctx, req.ID)
		if err != nil || !decided {
			*gone = !decided
			if err == nil {
				err = errRefused
			}
			return "", err
		}
		// The provider tokens of a request nobody will redeem are revoked at the
		// provider after commit and erased now (ADR-061 section 1 step 8).
		ct, err := tx.ClearDeviceRequestProvider(ctx, req.ID)
		if err != nil {
			return "", err
		}
		*deniedCT = ct
		return "deny", nil
	}
	// Approve refuses a request whose provider round trip did not complete
	// (ADR-061 section 1 step 6). Under dev-auth there is none to complete.
	if s.dev.RoundTrip != nil && req.ProviderCheckedAt == nil {
		*refusal = loc.T("server.error.providerIncomplete")
		*gone = true
		return "", errRefused
	}
	decided, err := tx.DecideOAuthRequest(ctx, req.ID)
	if err != nil || !decided {
		*gone = !decided
		if err == nil {
			err = errRefused
		}
		return "", err
	}
	code, codeHash, err := randomSecret("mrcode_")
	if err != nil {
		return "", err
	}
	if err := tx.InsertOAuthCode(ctx, store.NewOAuthCode{ID: store.NewULID(), Hash: codeHash, ClientID: req.ClientID,
		RedirectURI: req.RedirectURI, CodeChallenge: req.CodeChallenge, Resource: req.Resource, TTL: CodeTTL,
		ClientClass: store.OAuthClassApp, RequestID: req.ID}); err != nil {
		return "", err
	}
	if err := tx.AuditDevice(ctx, "device.approve", req.ID, map[string]any{"clientId": req.ClientID,
		"deviceName": req.DeviceName, "platform": req.Platform}); err != nil {
		return "", err
	}
	return code, nil
}

// ---- the grants -------------------------------------------------------------

// issueDevicePair mints an access and a refresh token for a device and inserts
// them in tx. It returns the response and the tokens' hashes' ids.
func (s *Server) issueDevicePair(ctx context.Context, tx *store.UserTx, sessionID ulid.ULID, bound bool) (map[string]any, ulid.ULID, string, string, error) {
	access, accessHash, err := auth.NewDeviceToken(auth.DeviceAccessPrefix)
	if err != nil {
		return nil, ulid.ULID{}, "", "", err
	}
	refresh, refreshHash, err := auth.NewDeviceToken(auth.DeviceRefreshPrefix)
	if err != nil {
		return nil, ulid.ULID{}, "", "", err
	}
	now := time.Now()
	refreshID := store.NewULID()
	if err := tx.InsertDeviceTokens(ctx, sessionID,
		store.NewDeviceToken{Kind: store.DeviceTokenAccess, Hash: accessHash, ExpiresAt: now.Add(store.DeviceAccessTTL)},
		store.NewDeviceToken{ID: refreshID, Kind: store.DeviceTokenRefresh, Hash: refreshHash, ExpiresAt: now.Add(store.DeviceRefreshTTL)}); err != nil {
		return nil, ulid.ULID{}, "", "", err
	}
	return pairResponse(access, refresh, bound), refreshID, access, refresh, nil
}

// appCodeGrant is the authorization_code grant of a first-party client. The caller
// has found the client_id on the operator's list.
func (s *Server) appCodeGrant(r *http.Request) (map[string]any, *oauthError) {
	ctx := r.Context()
	f := r.PostForm
	code, redirectURI, clientID, verifier := f.Get("code"), f.Get("redirect_uri"), f.Get("client_id"), f.Get("code_verifier")
	switch {
	case code == "":
		return nil, badRequest("code is required")
	case verifier == "":
		return nil, badRequest("code_verifier is required (PKCE)")
	case clientID == "" || redirectURI == "":
		return nil, badRequest("client_id and redirect_uri are required")
	}
	if res := f.Get("resource"); res != "" && !s.jmapResourceMatches(res) {
		return nil, &oauthError{http.StatusBadRequest, "invalid_target", "the resource must be " + s.jmapResource}
	}
	if !validVerifier(verifier) {
		return nil, badGrant("the code_verifier is not valid")
	}
	if s.appOff {
		return nil, badGrant("the code is not valid")
	}
	// The proof, when there is one, is checked BEFORE the code is touched: a
	// missing or stale nonce answers use_dpop_nonce without burning the code.
	entry, _ := s.apps.listed(clientID)
	proof, _, perr, _ := s.tokenProof(r, "")
	if perr != nil {
		return nil, perr
	}
	var out map[string]any
	var gerr *oauthError
	red, err := s.st.RedeemDeviceCode(ctx, hashOf(code), clientID, redirectURI, s256(verifier),
		func(tx *store.UserTx, c store.DeviceCodeRedemption) error {
			// The class is re-checked at redemption: a client removed from the list
			// since the code was issued cannot redeem it. Refusing undoes the stamp.
			if _, listed := s.apps.listed(clientID); !listed {
				gerr = badGrant("the code is not valid")
				return store.ErrOAuthRedeemRefused
			}
			req, found, err := tx.GetOAuthRequestByID(ctx, c.RequestID)
			if err != nil {
				return err
			}
			if !found || req.ClientClass != store.OAuthClassApp || req.ClientID != clientID {
				gerr = badGrant("the code is not valid")
				return store.ErrOAuthRedeemRefused
			}
			// ADR-062 sections 2 and 6. The device is bound to the proof's key when
			// the request named one (which the proof must then match), when the
			// client is required to bind, or when the app sent a proof anyway.
			jkt := ""
			switch {
			case proof == nil && (entry.DPoPRequired || req.DPoPJKT != ""):
				gerr = badProof("a DPoP proof is required to redeem this code")
				return store.ErrOAuthRedeemRefused
			case proof != nil && req.DPoPJKT != "" && proof.JKT != req.DPoPJKT:
				gerr = badProof("the proof's key is not the key the authorization request named")
				return store.ErrOAuthRedeemRefused
			case proof != nil:
				jkt = proof.JKT
				fresh, err := tx.RecordDPoPProof(ctx, proof.JKT, proof.JTI, proof.ReplayUntil)
				if err != nil {
					return err
				}
				if !fresh {
					gerr = badProof("this proof was already used")
					return store.ErrOAuthRedeemRefused
				}
			}
			out, err = s.createDevice(ctx, tx, c, req, clientID, jkt, r)
			if errors.Is(err, store.ErrOAuthRedeemRefused) && gerr == nil {
				gerr = badGrant("the code is not valid")
			}
			return err
		})
	if err != nil {
		s.log.ErrorContext(ctx, "oauth: redeem device code", "err", err)
		return nil, serverFault()
	}
	if !red.Found {
		return nil, badGrant("the code is not valid")
	}
	switch red.Status {
	case store.OAuthCodeRedeemed:
		return out, nil
	case store.OAuthRedeemRefused:
		return nil, gerr
	case store.OAuthCodeReplay:
		// A second presentation AFTER a successful redemption revokes the device
		// that redemption created (ADR-061 section 4).
		s.revokeDevice(ctx, red.UserID, red.SessionID, store.SessionRevokedCodeReplay, store.DeviceAuditReplay, clientIP(r), "")
		return nil, badGrant("the code was already used")
	case store.OAuthCodeExpired:
		return nil, badGrant("the code has expired")
	case store.OAuthCodeClient:
		return nil, badGrant("the code was issued to a different client")
	case store.OAuthCodeRedirect:
		return nil, badGrant("the redirect_uri does not match the authorization request")
	case store.OAuthCodeVerifier:
		return nil, badGrant("the code_verifier does not match")
	}
	return nil, badGrant("the code is not valid")
}

// createDevice is the body of the code grant's transaction: the session row, the
// device's own provider tokens moved from the request, the first pair, and the
// link from the code to the device.
func (s *Server) createDevice(ctx context.Context, tx *store.UserTx, c store.DeviceCodeRedemption, req store.OAuthRequest,
	clientID, dpopJKT string, r *http.Request) (map[string]any, error) {
	userID := c.UserID
	sessionID := store.NewULID()
	var refreshCT, idCT []byte
	checkedAt := time.Time{}
	oldRefresh, oldID, checked, err := tx.DeviceRequestProviderTokens(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	if s.dev.RoundTrip != nil && checked == nil {
		// A provider exists and the round trip never completed: no device.
		return nil, store.ErrOAuthRedeemRefused
	}
	if checked != nil {
		checkedAt = *checked
	}
	// Move the provider tokens from the request (bound to the request id) to the
	// device (bound to its own session id), in this transaction.
	move := func(ct []byte, purpose string) ([]byte, error) {
		if len(ct) == 0 {
			return nil, nil
		}
		plain, err := s.dev.Open(ctx, userID, req.ID, purpose, ct)
		if err != nil {
			return nil, err
		}
		return s.dev.Seal(ctx, userID, sessionID, purpose, plain)
	}
	if refreshCT, err = move(oldRefresh, PurposeRefresh); err != nil {
		return nil, err
	}
	if idCT, err = move(oldID, PurposeIDToken); err != nil {
		return nil, err
	}
	if err := tx.CreateDeviceSession(ctx, store.NewDevice{ID: sessionID, ClientID: clientID, ClientName: req.ClientName,
		ClientHost: hostOf(clientID), DeviceName: req.DeviceName, Platform: req.Platform,
		RefreshCT: refreshCT, IDTokenCT: idCT, CheckedAt: checkedAt, UserAgent: "", Addr: clientIP(r),
		DPoPJKT: dpopJKT}); err != nil {
		return nil, err
	}
	resp, _, _, _, err := s.issueDevicePair(ctx, tx, sessionID, dpopJKT != "")
	if err != nil {
		return nil, err
	}
	if err := tx.AttachDeviceToCode(ctx, c.CodeID, sessionID); err != nil {
		return nil, err
	}
	if _, err := tx.ClearDeviceRequestProvider(ctx, req.ID); err != nil {
		return nil, err
	}
	if err := tx.AuditDevice(ctx, store.DeviceAuditSignIn, sessionID, map[string]any{"clientId": clientID,
		"clientName": req.ClientName, "deviceName": req.DeviceName, "platform": req.Platform}); err != nil {
		return nil, err
	}
	s.event(ctx, DeviceEvent{Kind: store.DeviceAuditSignIn, UserID: userID, SessionID: sessionID, Client: req.ClientName, Device: req.DeviceName})
	return resp, nil
}

func (s *Server) event(ctx context.Context, e DeviceEvent) {
	if s.dev.Event != nil {
		s.dev.Event(context.WithoutCancel(ctx), e)
	}
}

var errAttemptID = badRequest("attempt_id is required: a random value of 16 to 128 characters, reused when a refresh request is retried")

// validAttemptID: 16 to 128 characters of the URL-safe alphabet.
func validAttemptID(a string) bool {
	if len(a) < 16 || len(a) > 128 {
		return false
	}
	for _, c := range a {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' && c != '.' && c != '~' {
			return false
		}
	}
	return true
}

// retryPair is the sealed content of a refresh token's retry_ct: the pair its use
// produced, handed back unchanged to the same attempt_id within 60 seconds.
type retryPair struct {
	Access  string `json:"a"`
	Refresh string `json:"r"`
}

// pairResponse is the token response. A device bound to a key (ADR-062) is told
// its access token is a DPoP one: it is used as "Authorization: DPoP <token>".
func pairResponse(access, refresh string, bound bool) map[string]any {
	tokenType := "Bearer"
	if bound {
		tokenType = "DPoP"
	}
	return map[string]any{"access_token": access, "token_type": tokenType, "expires_in": int(store.DeviceAccessTTL.Seconds()),
		"refresh_token": refresh}
}

// appRefreshGrant is the refresh_token grant of a first-party client, one
// transaction (ADR-061 section 4). The caller has matched the token's prefix
// (mrdr_) with a first-party client_id.
func (s *Server) appRefreshGrant(r *http.Request) (map[string]any, *oauthError) {
	ctx := r.Context()
	f := r.PostForm
	token, clientID, attempt := f.Get("refresh_token"), f.Get("client_id"), f.Get("attempt_id")
	if res := f.Get("resource"); res != "" && !s.jmapResourceMatches(res) {
		return nil, &oauthError{http.StatusBadRequest, "invalid_target", "the resource must be " + s.jmapResource}
	}
	if !auth.WellFormedDeviceToken(token, auth.DeviceRefreshPrefix) {
		return nil, badGrant("the refresh token is not valid")
	}
	if !validAttemptID(attempt) {
		return nil, errAttemptID
	}
	addr := clientIP(r)
	var (
		out        map[string]any
		gerr       *oauthError
		reuse      bool
		reuseCause string
		reuseCT    []byte
		reuseSess  ulid.ULID
		// mismatch is a refresh presented with another key than the device's: the
		// device was revoked in the transaction (ADR-062 section 5), and that
		// commits.
		mismatch bool
	)
	st, found, err := s.st.RedeemDeviceRefresh(ctx, hashOf(token), attempt, func(tx *store.UserTx, st store.DeviceRefreshState) error {
		out, gerr, reuse, mismatch = nil, nil, false, false
		bound := false
		// It must be the client that was signed in, and one still on the list, BEFORE
		// anything is returned or issued: a retry hands back a sealed pair, so it
		// meets the same checks a live refresh does.
		if st.Status == store.DeviceRefreshRetry || st.Status == store.DeviceRefreshLive {
			if cid, err := tx.DeviceClientID(ctx, st.SessionID); err != nil {
				return err
			} else if cid != clientID {
				gerr = badGrant("the refresh token is not valid")
				return store.ErrOAuthRedeemRefused
			}
			entry, listed := s.apps.listed(clientID)
			if !listed {
				gerr = badGrant("the refresh token is not valid")
				return store.ErrOAuthRedeemRefused
			}
			// ADR-062: a bound device needs a proof from its key on every refresh,
			// a retry included (the sealed pair is a credential too); a device of a
			// client that now requires binding, and has none, signs in again.
			jkt, err := tx.DeviceDPoPJKT(ctx, st.SessionID)
			if errors.Is(err, store.ErrDeviceNotFound) {
				gerr = badGrant("the refresh token is not valid")
				return store.ErrOAuthRedeemRefused
			} else if err != nil {
				return err
			}
			bound = jkt != ""
			switch {
			case !bound && entry.DPoPRequired:
				gerr = badGrant("this device is not bound to a key, which this app now requires: sign in again")
				return store.ErrOAuthRedeemRefused
			case bound:
				pr, present, oerr, other := s.tokenProof(r, jkt)
				switch {
				case other:
					// Another key presenting this refresh token: it was stolen, because
					// the rightful app holds the key. The device ends here, committed.
					rd, err := tx.RevokeDevice(ctx, st.SessionID, store.SessionRevokedDPoPMismatch)
					if err != nil {
						return err
					}
					if err := tx.AuditDevice(ctx, store.DeviceAuditDPoPMismatch, st.SessionID, map[string]any{"check": string(dpop.CheckKeyMismatch)}); err != nil {
						return err
					}
					mismatch, reuseCT, reuseSess = true, rd.RefreshCT, st.SessionID
					return nil
				case oerr != nil:
					gerr = oerr
					return store.ErrOAuthRedeemRefused
				case !present:
					gerr = badProof("a DPoP proof from the device's key is required")
					return store.ErrOAuthRedeemRefused
				}
				fresh, err := tx.RecordDPoPProof(ctx, pr.JKT, pr.JTI, pr.ReplayUntil)
				if err != nil {
					return err
				}
				if !fresh {
					gerr = badProof("this proof was already used")
					return store.ErrOAuthRedeemRefused
				}
			}
		}
		switch st.Status {
		case store.DeviceRefreshRetry:
			// The same attempt_id within 60 s, the pair it produced still unused: the
			// same pair again, and nothing else changes.
			plain, err := s.dev.Open(ctx, st.UserID, st.TokenID, PurposeRetry, st.RetryCT)
			if err != nil {
				return err
			}
			var p retryPair
			if err := json.Unmarshal([]byte(plain), &p); err != nil {
				return err
			}
			out = pairResponse(p.Access, p.Refresh, bound)
			return nil
		case store.DeviceRefreshReuse:
			// Reuse revokes the whole device, in this transaction, and that is
			// COMMITTED (returning nil): the family is the device.
			rd, err := tx.RevokeDevice(ctx, st.SessionID, store.SessionRevokedRefreshReuse)
			if err != nil {
				return err
			}
			cause := "other"
			if st.UsedAt != nil && st.UsedAddr != "" && st.UsedAddr == addr && time.Since(*st.UsedAt) < store.DeviceRetryWindow {
				cause = "same_address_recent"
			}
			if err := tx.AuditDevice(ctx, store.DeviceAuditReuse, st.SessionID, map[string]any{"cause": cause}); err != nil {
				return err
			}
			reuse, reuseCause, reuseCT, reuseSess = true, cause, rd.RefreshCT, st.SessionID
			return nil
		case store.DeviceRefreshLive:
		default:
			gerr = badGrant("the refresh token is not valid")
			return nil
		}
		// Live (the client was checked above).
		// Provider re-check when the device's last confirmation is stale (ADR-048
		// sections 4 and 4a), BEFORE anything is stamped. A refusal revoked the
		// device already; a provider that cannot be reached past the allowance
		// commits nothing, so the token stays redeemable.
		if s.dev.Recheck != nil && time.Since(st.LastCheckedAt) > s.dev.RecheckInterval {
			switch s.dev.Recheck(ctx, auth.SessionRef{ID: st.SessionID, UserID: st.UserID, Kind: auth.SessionKindApp,
				LastCheckedAt: st.LastCheckedAt}) {
			case RecheckRefused:
				gerr = badGrant("the device is no longer signed in")
				return store.ErrOAuthRedeemRefused
			case RecheckUnavailable:
				gerr = &oauthError{http.StatusServiceUnavailable, "temporarily_unavailable",
					"the sign-in provider could not be reached; try again shortly"}
				return store.ErrOAuthRedeemRefused
			}
		}
		resp, nextID, access, refresh, err := s.issueDevicePair(ctx, tx, st.SessionID, bound)
		if err != nil {
			return err
		}
		pair, err := json.Marshal(retryPair{Access: access, Refresh: refresh})
		if err != nil {
			return err
		}
		sealed, err := s.dev.Seal(ctx, st.UserID, st.TokenID, PurposeRetry, string(pair))
		if err != nil {
			return err
		}
		ok, err := tx.StampDeviceRefresh(ctx, st.TokenID, attempt, addr, sealed, nextID)
		if err != nil {
			return err
		}
		if !ok {
			gerr = badGrant("the refresh token is not valid")
			return store.ErrOAuthRedeemRefused
		}
		out = resp
		return nil
	})
	if err != nil {
		if errors.Is(err, store.ErrOAuthRedeemRefused) && gerr != nil {
			return nil, gerr
		}
		s.log.ErrorContext(ctx, "oauth: refresh a device", "err", err)
		return nil, serverFault()
	}
	if !found {
		return nil, badGrant("the refresh token is not valid")
	}
	if reuse {
		s.afterReuse(ctx, st.UserID, reuseSess, reuseCT, reuseCause)
		return nil, badGrant("the refresh token was already used")
	}
	if mismatch {
		s.afterMismatch(ctx, st.UserID, reuseSess, reuseCT)
		return nil, badGrant("the refresh token is not valid")
	}
	if gerr != nil {
		return nil, gerr
	}
	return out, nil
}

// afterReuse is what follows a committed refresh reuse: the provider's token is
// revoked, the alert goes out, and the metric is split by cause.
func (s *Server) afterReuse(ctx context.Context, userID, sessionID ulid.ULID, sealedRefresh []byte, cause string) {
	s.log.WarnContext(ctx, "oauth: a device refresh token was reused; the device is signed out",
		"session", sessionID.String(), "cause", cause)
	if s.dev.RevokeProvider != nil && len(sealedRefresh) > 0 {
		s.dev.RevokeProvider(userID, sessionID, sealedRefresh)
	}
	s.event(ctx, DeviceEvent{Kind: store.DeviceAuditReuse, UserID: userID, SessionID: sessionID, Cause: cause})
}

// afterMismatch is what follows a committed key mismatch: the provider's token is
// revoked and the event goes out. The alert itself was queued with the audit row.
func (s *Server) afterMismatch(ctx context.Context, userID, sessionID ulid.ULID, sealedRefresh []byte) {
	s.log.WarnContext(ctx, "oauth: a device refresh token was presented with another key's DPoP proof; the device is signed out",
		"session", sessionID.String())
	if s.dev.RevokeProvider != nil && len(sealedRefresh) > 0 {
		s.dev.RevokeProvider(userID, sessionID, sealedRefresh)
	}
	s.event(ctx, DeviceEvent{Kind: store.DeviceAuditDPoPMismatch, UserID: userID, SessionID: sessionID})
}

// revokeDevice ends a device (a code replay), audits it, and revokes its provider
// token after commit.
func (s *Server) revokeDevice(ctx context.Context, userID, sessionID ulid.ULID, reason, audit, addr, cause string) {
	if sessionID == (ulid.ULID{}) {
		return
	}
	ctx = context.WithoutCancel(ctx)
	var rd store.RevokedDevice
	err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var err error
		if rd, err = tx.RevokeDevice(ctx, sessionID, reason); err != nil {
			return err
		}
		if !rd.Revoked {
			return nil
		}
		return tx.AuditDevice(ctx, audit, sessionID, map[string]any{"addr": addr, "cause": cause})
	})
	if err != nil {
		s.log.ErrorContext(ctx, "oauth: could not revoke a device", "reason", reason, "err", err)
		return
	}
	if !rd.Revoked {
		return
	}
	s.log.WarnContext(ctx, "oauth: a device was signed out", "session", sessionID.String(), "reason", reason)
	if s.dev.RevokeProvider != nil && len(rd.RefreshCT) > 0 {
		s.dev.RevokeProvider(userID, sessionID, rd.RefreshCT)
	}
	s.event(ctx, DeviceEvent{Kind: audit, UserID: userID, SessionID: sessionID, Cause: cause})
}

// revokeAppToken is POST /oauth/revoke for an mrd_ or mrdr_ token: it signs the
// device out (RFC 7009; revoking a device's refresh token is the app's own
// "Sign out"). It reports whether the token named a device at all.
func (s *Server) revokeAppToken(ctx context.Context, token string) (found bool, err error) {
	rd, err := s.st.RevokeDeviceByToken(ctx, hashOf(token), store.SessionRevokedSignedOut)
	if err != nil || !rd.Found {
		return false, err
	}
	if !rd.Revoked {
		return true, nil
	}
	ctx = context.WithoutCancel(ctx)
	if aerr := s.st.UserTx(ctx, rd.UserID, func(tx *store.UserTx) error {
		return tx.AuditDevice(ctx, store.DeviceAuditSignOut, rd.SessionID, map[string]any{"via": "revocation endpoint"})
	}); aerr != nil {
		s.log.ErrorContext(ctx, "oauth: could not audit a device revocation", "err", aerr)
	}
	if s.dev.RevokeProvider != nil && len(rd.RefreshCT) > 0 {
		s.dev.RevokeProvider(rd.UserID, rd.SessionID, rd.RefreshCT)
	}
	s.event(ctx, DeviceEvent{Kind: store.DeviceAuditSignOut, UserID: rd.UserID, SessionID: rd.SessionID})
	return true, nil
}
