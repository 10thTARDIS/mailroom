// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// oauthError is an RFC 6749 section 5.2 error.
type oauthError struct {
	status int
	code   string
	desc   string
}

func (e *oauthError) Error() string { return e.code + ": " + e.desc }

func badGrant(desc string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_grant", desc}
}
func badRequest(desc string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_request", desc}
}
func serverFault() *oauthError {
	return &oauthError{http.StatusServiceUnavailable, "server_error", "the server could not complete the request"}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	h := w.Header()
	h.Set("Content-Type", "application/json")
	// RFC 6749 section 5.1: a token response must never be cached.
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func writeOAuthError(w http.ResponseWriter, e *oauthError) {
	writeJSON(w, e.status, map[string]string{"error": e.code, "error_description": e.desc})
}

// formBody reads a small form-encoded POST body.
func formBody(w http.ResponseWriter, r *http.Request) *oauthError {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/x-www-form-urlencoded" {
		return badRequest("the body must be application/x-www-form-urlencoded")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		return badRequest("the form could not be read")
	}
	// Parameters travel in the body only; a token in a URL would be logged.
	r.URL.RawQuery = ""
	return nil
}

// failed charges a failed attempt to the per-address limiter, which is
// consulted ONLY here, on the failure path (ADR-042 section 2): a client that
// succeeds is never refused because strangers failed from the same address.
func (s *Server) failed(w http.ResponseWriter, r *http.Request, e *oauthError) {
	if e.code == errUseNonce {
		// The first step of RFC 9449 section 8's dance, not a mistake: nothing is
		// charged, and the DPoP-Nonce header (set by Token) carries the answer.
		writeOAuthError(w, e)
		return
	}
	if e.code == "temporarily_unavailable" {
		// The provider is down, not the client wrong: nothing is charged, and the
		// app is told to retry (it must not treat this as being signed out).
		w.Header().Set("Retry-After", "30")
		writeOAuthError(w, e)
		return
	}
	addr := clientIP(r)
	if blocked, retry := s.limiter.Blocked(addr); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())+1))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow_down",
			"error_description": "too many failed attempts"})
		return
	}
	s.limiter.Fail(addr)
	writeOAuthError(w, e)
}

// Token is POST /oauth/token for public clients (no client authentication; PKCE
// carries the proof).
func (s *Server) Token() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e := formBody(w, r); e != nil {
			s.failed(w, r, e)
			return
		}
		// RFC 9449 section 8.2: a request that carries a proof is told the current
		// nonce whatever the outcome, so the app's next proof can include it.
		if s.nonces != nil && len(r.Header.Values("DPoP")) > 0 {
			w.Header().Set("DPoP-Nonce", s.nonces.Current(s.now()))
		}
		var (
			resp map[string]any
			e    *oauthError
		)
		switch r.PostForm.Get("grant_type") {
		case "authorization_code":
			if _, listed := s.apps.listed(r.PostForm.Get("client_id")); listed {
				resp, e = s.appCodeGrant(r)
			} else {
				resp, e = s.codeGrant(r)
			}
		case "refresh_token":
			resp, e = s.refreshGrant(r)
		case "":
			e = badRequest("grant_type is required")
		default:
			e = &oauthError{http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token"}
		}
		if e != nil {
			s.failed(w, r, e)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// validVerifier: RFC 7636 section 4.1, 43 to 128 unreserved characters.
func validVerifier(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for _, c := range v {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("-._~", c) {
			return false
		}
	}
	return true
}

func (s *Server) codeGrant(r *http.Request) (map[string]any, *oauthError) {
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
	if res := f.Get("resource"); res != "" && !s.resourceMatches(res) {
		return nil, &oauthError{http.StatusBadRequest, "invalid_target", "the resource must be " + s.resource}
	}
	if !validVerifier(verifier) {
		return nil, badGrant("the code_verifier is not valid")
	}
	// Verify, stamp and issue in ONE transaction (ADR-050 section 11): a code is
	// used up only when the client, redirect URI and PKCE verifier all match, and
	// a fault while issuing rolls the stamp back so the client can retry.
	var out map[string]any
	var gerr *oauthError
	red, err := s.st.RedeemOAuthCode(ctx, hashOf(code), clientID, redirectURI, s256(verifier),
		func(tx *store.UserTx, c store.OAuthCode) error {
			k, ok, err := tx.GetAPIKey(ctx, c.APIKeyID)
			if err != nil {
				return err
			}
			if !ok || !k.Active() || k.Kind != store.KeyKindOAuth || k.OAuthClientID != clientID {
				gerr = badGrant("the grant is no longer active")
				return store.ErrOAuthRedeemRefused
			}
			out, err = s.issue(ctx, tx, k, c.ID, c.Resource, k.Scopes)
			return err
		})
	if err != nil {
		s.log.ErrorContext(ctx, "oauth: redeem code", "err", err)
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
		// OAuth 2.1 4.1.3: a code presented again AFTER a successful redemption
		// revokes what it produced.
		c := red.Code
		s.revokeFamilyAnomaly(ctx, c.UserID, c.APIKeyID, c.ID, store.AnomalyCodeReplay, "oauth.code_replay", clientIP(r))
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

// issue mints an access and a refresh token for the grant in the family.
func (s *Server) issue(ctx context.Context, tx *store.UserTx, k store.APIKey, family ulid.ULID, resource string, scopes []string) (map[string]any, error) {
	access, accessHash, err := auth.NewOAuthToken(auth.OAuthAccessPrefix)
	if err != nil {
		return nil, err
	}
	refresh, refreshHash, err := auth.NewOAuthToken(auth.OAuthRefreshPrefix)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if err := tx.InsertOAuthTokens(ctx,
		store.NewOAuthToken{Kind: store.OAuthTokenAccess, Hash: accessHash, APIKeyID: k.ID, FamilyID: family,
			Resource: resource, Scopes: scopes, ExpiresAt: now.Add(AccessTokenTTL)},
		store.NewOAuthToken{Kind: store.OAuthTokenRefresh, Hash: refreshHash, APIKeyID: k.ID, FamilyID: family,
			Resource: resource, Scopes: scopes, ExpiresAt: now.Add(RefreshTokenTTL)}); err != nil {
		return nil, err
	}
	return map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(AccessTokenTTL.Seconds()),
		"refresh_token": refresh, "scope": strings.Join(scopes, " ")}, nil
}

func (s *Server) refreshGrant(r *http.Request) (map[string]any, *oauthError) {
	ctx := r.Context()
	f := r.PostForm
	token, clientID := f.Get("refresh_token"), f.Get("client_id")
	if token == "" {
		return nil, badRequest("refresh_token is required")
	}
	// A public client names itself on every refresh (OAuth 2.1 4.3), and it must
	// be the grant's client.
	if clientID == "" {
		return nil, badRequest("client_id is required")
	}
	// A first-party client's refresh token (mrdr_) and a first-party client_id go
	// together, and only together (ADR-061 section 6): an mrr_ token with a
	// first-party client_id, and an mrdr_ token with any other, are invalid_grant.
	// With app sign-in off none of this applies and the path below is unchanged.
	if s.apps != nil {
		_, listed := s.apps.listed(clientID)
		isDevice := strings.HasPrefix(token, auth.DeviceRefreshPrefix)
		if listed != isDevice {
			return nil, badGrant("the refresh token is not valid")
		}
		if listed {
			// The app's resource is <issuer>/jmap, checked in its own branch.
			return s.appRefreshGrant(r)
		}
	}
	// The agent's resource is <issuer>/mcp.
	if res := f.Get("resource"); res != "" && !s.resourceMatches(res) {
		return nil, &oauthError{http.StatusBadRequest, "invalid_target", "the resource must be " + s.resource}
	}
	// Only a well-formed refresh token reaches the database.
	if !auth.WellFormedOAuthToken(token, auth.OAuthRefreshPrefix) {
		return nil, badGrant("the refresh token is not valid")
	}
	// Lock, check, stamp and issue in ONE transaction (ADR-050 section 11): a
	// fault anywhere commits nothing, so the token stays redeemable and the
	// client's retry is a first use and not a reuse.
	var out map[string]any
	var gerr *oauthError
	red, err := s.st.RotateOAuthRefresh(ctx, hashOf(token), func(tx *store.UserTx, rt store.OAuthRefresh) error {
		k, ok, err := tx.GetAPIKey(ctx, rt.APIKeyID)
		if err != nil {
			return err
		}
		if !ok || !k.Active() || k.Kind != store.KeyKindOAuth || k.OAuthClientID != clientID {
			gerr = badGrant("the grant is no longer active")
			return store.ErrOAuthRedeemRefused
		}
		// The scope may never be widened: naming a scope the grant does not hold
		// is refused. A narrower request is ignored, and the response says so:
		// the gate enforces the grant's own current scopes whatever a token was
		// asked for, so the response reports exactly those (RFC 6749 5.1 lets
		// the server issue a different scope as long as it says which).
		for _, x := range strings.Fields(f.Get("scope")) {
			if !slices.Contains(k.Scopes, x) {
				gerr = &oauthError{http.StatusBadRequest, "invalid_scope", "a refresh cannot widen the scope"}
				return store.ErrOAuthRedeemRefused
			}
		}
		out, err = s.issue(ctx, tx, k, rt.FamilyID, rt.Resource, k.Scopes)
		return err
	})
	if err != nil {
		s.log.ErrorContext(ctx, "oauth: refresh", "err", err)
		return nil, serverFault()
	}
	rt := red.Token
	switch {
	case !red.Found || rt.Revoked:
		return nil, badGrant("the refresh token is not valid")
	case red.Refused:
		return nil, gerr
	case rt.Reuse:
		// Rotation: a token already used is presented again. Whoever holds the
		// other copy, both sessions end; the grant stays (ADR-050 section 3).
		s.revokeFamilyAnomaly(ctx, rt.UserID, rt.APIKeyID, rt.FamilyID, store.AnomalyRefreshReuse, "oauth.refresh_reuse", clientIP(r))
		return nil, badGrant("the refresh token was already used")
	case !red.Stamped:
		return nil, badGrant("the refresh token is not valid")
	}
	return out, nil
}

// revokeFamilyAnomaly ends a family (every access and refresh token from one
// authorization), records the anomaly in api_key_events and the audit log, and
// pushes the alert for a reused refresh token. The grant itself stays.
func (s *Server) revokeFamilyAnomaly(ctx context.Context, userID, keyID, family ulid.ULID, anomaly, action, ip string) {
	ctx = context.WithoutCancel(ctx)
	var key store.APIKey
	err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		n, err := tx.RevokeOAuthFamily(ctx, family)
		if err != nil {
			return err
		}
		k, ok, err := tx.GetAPIKey(ctx, keyID)
		if err != nil || !ok {
			return err
		}
		key = k
		if _, err := tx.InsertAPIKeyEvent(ctx, store.APIKeyEvent{KeyID: keyID, Method: "oauth/token",
			Outcome: store.KeyOutcomeAnomaly, Anomaly: anomaly, ClientIP: ip,
			Summary: map[string]any{"familyId": family.String(), "tokensRevoked": n}}); err != nil {
			return err
		}
		return tx.AuditAPIKeySystem(ctx, action, keyID, map[string]any{"familyId": family.String(), "tokensRevoked": n})
	})
	if err != nil {
		s.log.ErrorContext(ctx, "oauth: could not record a family revocation", "anomaly", anomaly, "err", err)
		return
	}
	if anomaly == store.AnomalyRefreshReuse && s.alert != nil && key.ID != (ulid.ULID{}) {
		s.alert(userID, key)
	}
}
