// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// FIRST-PARTY APP SIGN-IN END TO END (ADR-061, increment 1). Every test drives the
// composed stack over real HTTP, the way an app and its browser do: authorize in
// a "browser" (a cookie stands in for the session gate), the consent POST, the
// code read from the 303's Location, the token endpoint, and then /jmap and
// friends behind the REAL bearer gate and the REAL store resolvers. The client's
// metadata document is served from a TLS host the egress Doer trusts.
//
// The provider's side (the device round trip) is simulated by calling the same
// hook the OIDC callback calls (CompleteDeviceRoundTrip); the callback's own
// branch is tested in internal/auth.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/crypto"
	"mailroom/internal/oauthserver"
	"mailroom/internal/store"
	"mailroom/internal/xoauth2"
)

const (
	appIOS      = "https://apps.example.com/ios.json"
	appDev      = "https://apps.example.com/dev.json"
	appAgent    = "https://apps.example.com/agent.json"
	appCB       = "https://apps.example.com/cb"
	appCustomCB = "com.example.apps:/oauth/cb"
)

type appHarness struct {
	*agentHarness
	srv     *httptest.Server
	os      *oauthserver.Server
	issuer  string
	cimd    *httptest.Server
	browser *http.Client
	a, b    apiFixture

	docMu sync.Mutex
	docs  map[string]map[string]any // path -> document override fields (nil value deletes)

	provider bool
	rtMu     sync.Mutex
	rtUser   ulid.ULID
	rtReq    ulid.ULID
	rtRaw    string
	rtCount  int
	recheck  atomic.Int32 // an oauthserver.RecheckResult

	mu      sync.Mutex
	revoked []ulid.ULID // owner ids whose provider token was revoked
	events  []oauthserver.DeviceEvent
	changes []oauthserver.AppClientChange
	limiter *auth.FailureLimiter
	master  []byte
}

type appOpts struct {
	provider  bool
	clients   []string // nil: the default list (ios and dev); empty non-nil: off
	custom    []string
	signinOff bool
	burst     int
	refill    time.Duration
	off       bool // no App config at all
}

type rewriteDoer struct {
	c    *http.Client
	host string
}

func (d rewriteDoer) Do(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host = "https", d.host
	return d.c.Do(r2)
}

func newAppHarness(t *testing.T, o appOpts) *appHarness {
	t.Helper()
	h := &appHarness{agentHarness: newAgentHarness(t), provider: o.provider, docs: map[string]map[string]any{},
		master: bytes.Repeat([]byte{7}, 32)}
	h.a, h.b = seedTwo(t, h.super)
	h.browser = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	h.cimd = httptest.NewTLSServer(http.HandlerFunc(h.serveDoc))
	t.Cleanup(h.cimd.Close)
	doer := rewriteDoer{c: h.cimd.Client(), host: h.cimd.Listener.Addr().String()}

	srv := httptest.NewUnstartedServer(nil)
	h.issuer = "http://" + srv.Listener.Addr().String()
	burst := o.burst
	if burst == 0 {
		burst = 1000
	}
	refill := o.refill
	if refill == 0 {
		refill = time.Hour
	}
	h.limiter = auth.NewFailureLimiter(burst, refill)
	// The cached metadata documents are shared by every test in the database: start
	// each harness from none, so each fetches (and compares) its own.
	if _, err := h.super.Exec(context.Background(), `DELETE FROM app.oauth_cimd_cache`); err != nil {
		t.Fatal(err)
	}
	cfg := oauthserver.Config{Issuer: h.issuer, Store: h.store, Policy: OAuthPolicy(), Approve: ApproveOAuthGrant,
		Alert: h.api.AlertOAuthRefreshReuse, CIMD: doer, CIMDTimeout: 2 * time.Second, Limiter: h.limiter}
	if !o.off {
		list := o.clients
		if list == nil {
			list = []string{appIOS, appDev}
		}
		clients, err := oauthserver.ParseAppClients(list)
		if err != nil {
			t.Fatal(err)
		}
		dev := oauthserver.DeviceDeps{
			Seal: h.seal, Open: h.open,
			RevokeProvider: func(_, owner ulid.ULID, _ []byte) {
				h.mu.Lock()
				h.revoked = append(h.revoked, owner)
				h.mu.Unlock()
			},
			Event: func(_ context.Context, e oauthserver.DeviceEvent) {
				h.mu.Lock()
				h.events = append(h.events, e)
				h.mu.Unlock()
			},
			RecheckInterval: 15 * time.Minute,
		}
		if o.provider {
			dev.RoundTrip = func(w http.ResponseWriter, r *http.Request, user, req ulid.ULID, raw string) error {
				h.rtMu.Lock()
				h.rtUser, h.rtReq, h.rtRaw = user, req, raw
				h.rtCount++
				h.rtMu.Unlock()
				w.WriteHeader(http.StatusFound) // "the browser is off at the provider"
				return nil
			}
			dev.Recheck = func(context.Context, auth.SessionRef) oauthserver.RecheckResult {
				return oauthserver.RecheckResult(h.recheck.Load())
			}
		}
		cfg.App = oauthserver.AppConfig{Clients: clients, CustomSchemeClients: o.custom, SignInOff: o.signinOff, Device: dev,
			DPoPNonceKey: dpopTestNonceKey,
			ClientChanged: func(_ context.Context, c oauthserver.AppClientChange) {
				h.mu.Lock()
				h.changes = append(h.changes, c)
				h.mu.Unlock()
			}}
	}
	var err error
	h.os, err = oauthserver.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.api.SetMCPResourceMetadata(h.os.MetadataURL())
	h.api.streamRecheck = 100 * time.Millisecond
	h.api.sessionLive = func(ctx context.Context, sid, uid ulid.ULID) (bool, error) {
		var live bool
		err := h.store.UserTx(ctx, uid, func(tx *store.UserTx) error {
			var e error
			live, e = tx.SessionLive(ctx, sid, 12*time.Hour, time.Now())
			return e
		})
		return live, err
	}
	apiH := h.api.Handler()
	session := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie(auth.DefaultSessionCookieName); err == nil && strings.HasPrefix(c.Value, "u:") {
				if id, perr := ulid.Parse(strings.TrimPrefix(c.Value, "u:")); perr == nil {
					auth.DevAuth(next, id).ServeHTTP(w, r)
					return
				}
			}
			http.Redirect(w, r, "/auth/login", http.StatusFound)
		})
	}
	gate := &auth.BearerGate{Resolve: h.store.ResolveAPIKeyToken, ResolveOAuth: h.store.ResolveOAuthAccessToken,
		OAuthPath: MCPPath, ChallengePath: MCPPath, Challenge: h.os.Challenge(),
		Limiter: auth.NewFailureLimiter(1000, time.Millisecond)}
	if h.os.AppEnabled() {
		gate.ResolveDevice = func(ctx context.Context, hash [32]byte) (auth.SessionRef, bool, error) {
			ref, ok, err := h.store.ResolveDeviceAccessToken(ctx, hash)
			return auth.SessionRef{ID: ref.ID, UserID: ref.UserID, LastCheckedAt: ref.LastCheckedAt, DPoPJKT: ref.DPoPJKT}, ok, err
		}
		gate.CheckDPoP = h.os.CheckDeviceDPoP
		gate.DevicePathAllowed = DevicePathAllowed
		gate.CheckDevice = auth.DeviceTouchOnly(touchOnlyStore{st: h.store}, nil)
	}
	apiSession := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(auth.DefaultSessionCookieName); err == nil && strings.HasPrefix(c.Value, "u:") {
			id, _ := ulid.Parse(strings.TrimPrefix(c.Value, "u:"))
			auth.DevAuth(apiH, id).ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/oauth-authorization-server", h.os.AuthorizationServer())
	mux.Handle("GET /oauth/authorize", session(h.os.Authorize()))
	mux.Handle("POST /oauth/consent", session(h.os.Consent()))
	mux.Handle("POST /oauth/token", h.os.Token())
	mux.Handle("POST /oauth/revoke", h.os.Revoke())
	mux.Handle("GET /auth/logout", session(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "logged out") })))
	mux.Handle("/mcp", MCPChallengeWith(gate.Wrap(apiH, apiSession), auth.DefaultSessionCookieName, h.os.Challenge()))
	for _, p := range []string{"/jmap", "/jmap/session", "/.well-known/jmap", "/jmap/eventsource/", "/jmap/download/", "/jmap/upload/",
		"/jmap/preview/", "/jmap/proxy/"} {
		mux.Handle(p, gate.Wrap(apiH, apiSession))
	}
	srv.Config.Handler = mux
	srv.Start()
	t.Cleanup(srv.Close)
	h.srv = srv
	return h
}

// touchOnlyStore is the SessionStore the touch-only device check needs: Touch,
// and nothing else (a call to anything else would panic, loudly).
type touchOnlyStore struct {
	auth.SessionStore
	st *store.Store
}

func (s touchOnlyStore) Touch(ctx context.Context, ref auth.SessionRef, addr string, at time.Time) error {
	return s.st.UserTx(ctx, ref.UserID, func(tx *store.UserTx) error { return tx.TouchSession(ctx, ref.ID, addr, at) })
}

// seal and open are the real envelope, bound to the user, the owner and the purpose
// exactly as cmd/mailroom's session store does.
func (h *appHarness) aad(user, owner ulid.ULID, purpose string) []byte {
	return append(append(append(user[:0:0], user[:]...), owner[:]...), append([]byte{0}, purpose...)...)
}

func (h *appHarness) seal(_ context.Context, user, owner ulid.ULID, purpose, plain string) ([]byte, error) {
	key, err := crypto.DeriveKey(h.master, user[:], "mailroom-session-v1")
	if err != nil {
		return nil, err
	}
	return crypto.Seal(key, nil, []byte(plain), h.aad(user, owner, purpose))
}

func (h *appHarness) open(_ context.Context, user, owner ulid.ULID, purpose string, ct []byte) (string, error) {
	key, err := crypto.DeriveKey(h.master, user[:], "mailroom-session-v1")
	if err != nil {
		return "", err
	}
	pt, err := crypto.Open(key, ct, h.aad(user, owner, purpose))
	return string(pt), err
}

// serveDoc serves the client metadata documents.
func (h *appHarness) serveDoc(w http.ResponseWriter, r *http.Request) {
	id := "https://apps.example.com" + r.URL.Path
	doc := map[string]any{"client_id": id, "client_name": "Mailroom for iOS", "application_type": "native",
		"redirect_uris": []string{appCB}, "token_endpoint_auth_method": "none"}
	switch r.URL.Path {
	case "/dev.json":
		doc["client_name"] = "Mailroom Dev"
		doc["redirect_uris"] = []string{appCB, appCustomCB}
	case "/agent.json":
		doc["client_name"] = "Example Assistant"
	}
	h.docMu.Lock()
	for k, v := range h.docs[r.URL.Path] {
		if v == nil {
			delete(doc, k)
		} else {
			doc[k] = v
		}
	}
	h.docMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func (h *appHarness) setDoc(t *testing.T, path string, over map[string]any) {
	t.Helper()
	h.docMu.Lock()
	h.docs[path] = over
	h.docMu.Unlock()
	if _, err := h.super.Exec(context.Background(), `DELETE FROM app.oauth_cimd_cache`); err != nil {
		t.Fatal(err)
	}
}

func (h *appHarness) do(t *testing.T, req *http.Request) (*http.Response, string) {
	t.Helper()
	resp, err := h.browser.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (h *appHarness) authorizeURL(clientID, challenge string, over url.Values) string {
	q := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {appCB},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "state": {"st-1"},
		"resource": {h.issuer + "/jmap"}, "device_name": {"Test phone"}, "platform": {"ios"}}
	for k, v := range over {
		if v == nil {
			q.Del(k)
		} else {
			q[k] = v
		}
	}
	return h.srv.URL + "/oauth/authorize?" + q.Encode()
}

func (h *appHarness) authorize(t *testing.T, user ulid.ULID, rawURL string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, rawURL, nil)
	if user != (ulid.ULID{}) {
		req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	}
	return h.do(t, req)
}

func (h *appHarness) decide(t *testing.T, user ulid.ULID, reqID, action string) (*http.Response, string) {
	t.Helper()
	form := url.Values{"request": {reqID}, "action": {action}}
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/consent", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	return h.do(t, req)
}

func (h *appHarness) token(t *testing.T, form url.Values) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, body := h.do(t, req)
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	return resp.StatusCode, out, resp.Header
}

// appCode runs authorize and approve for the client and returns the code.
func (h *appHarness) appCode(t *testing.T, user ulid.ULID, clientID string, over url.Values) (code, verifier, redirect string) {
	t.Helper()
	verifier, challenge := pkce()
	if redirect = over.Get("redirect_uri"); redirect == "" {
		redirect = appCB
	}
	resp, body := h.authorize(t, user, h.authorizeURL(clientID, challenge, over))
	if h.provider {
		if resp.StatusCode != http.StatusFound {
			t.Fatalf("authorize (provider mode): status %d: %.300s", resp.StatusCode, body)
		}
		body = h.completeRoundTrip(t)
	} else if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: status %d: %.300s", resp.StatusCode, body)
	}
	resp, body = h.decide(t, user, requestID(t, body), "approve")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve: status %d: %.300s", resp.StatusCode, body)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Query().Get("code") == "" {
		t.Fatalf("approve redirected to %q", resp.Header.Get("Location"))
	}
	if loc.Query().Get("iss") != h.issuer || loc.Query().Get("state") != "st-1" {
		t.Errorf("redirect lacks iss/state: %s", loc)
	}
	return loc.Query().Get("code"), verifier, redirect
}

// completeRoundTrip is the provider coming back: it calls the hook the OIDC
// callback calls, and returns the consent page the response carries.
func (h *appHarness) completeRoundTrip(t *testing.T) string {
	t.Helper()
	h.rtMu.Lock()
	user, req, raw := h.rtUser, h.rtReq, h.rtRaw
	h.rtMu.Unlock()
	w := httptest.NewRecorder()
	h.os.CompleteDeviceRoundTrip(w, httptest.NewRequest(http.MethodGet, "/auth/callback", nil), auth.DeviceRoundTrip{
		UserID: user, RequestID: req, RawRequest: raw, RefreshToken: xoauth2.Secret("provider-refresh-" + req.String()),
		IDToken: xoauth2.Secret("provider-id-" + req.String())})
	if w.Code != http.StatusOK {
		t.Fatalf("the round trip's completion: %d %.300s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

func (h *appHarness) exchange(t *testing.T, code, verifier, clientID, redirect string) (int, map[string]any) {
	st, out, _ := h.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {clientID}, "redirect_uri": {redirect}})
	return st, out
}

type appTokens struct{ access, refresh, clientID string }

// signIn runs the whole flow and returns the device's tokens.
func (h *appHarness) signIn(t *testing.T, user ulid.ULID, clientID string) appTokens {
	t.Helper()
	code, verifier, redirect := h.appCode(t, user, clientID, nil)
	st, out := h.exchange(t, code, verifier, clientID, redirect)
	if st != http.StatusOK {
		t.Fatalf("token: %d %v", st, out)
	}
	return appTokens{access: out["access_token"].(string), refresh: out["refresh_token"].(string), clientID: clientID}
}

func (h *appHarness) refresh(t *testing.T, refresh, clientID, attempt string) (int, map[string]any) {
	t.Helper()
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}}
	if attempt != "" {
		form.Set("attempt_id", attempt)
	}
	st, out, _ := h.token(t, form)
	return st, out
}

const attempt1 = "attempt-0000000001"

// bearer sends a request with the token and returns the status.
func (h *appHarness) bearer(t *testing.T, method, path, token, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, b := h.do(t, req)
	return resp.StatusCode, b
}

func (h *appHarness) jmap(t *testing.T, token string, calls string) (int, string) {
	return h.bearer(t, http.MethodPost, "/jmap", token,
		`{"using":["urn:ietf:params:jmap:core","urn:ietf:params:jmap:mail","`+methodCapabilities["ApiKey/get"]+`","`+methodCapabilities["AppDevice/get"]+`"],"methodCalls":[`+calls+`]}`)
}

// agentAccessToken runs ADR-050's flow for an AGENT client and returns its mra_ token.
func (h *appHarness) agentAccessToken(t *testing.T, user ulid.ULID) string {
	t.Helper()
	verifier, challenge := pkce()
	resp, body := h.authorize(t, user, h.authorizeURL(appAgent, challenge, url.Values{"resource": {h.issuer + "/mcp"}, "scope": {"mail:read"}}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("agent authorize: %d %.200s", resp.StatusCode, body)
	}
	form := url.Values{"request": {requestID(t, body)}, "action": {"approve"}, "scope": {"mail:read"}, "accounts_mode": {"all"},
		"rate": {"60"}, "budget": {"500"}, "suspend": {"1"}}
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/consent", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	resp, body = h.do(t, req)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || loc.Query().Get("code") == "" {
		t.Fatalf("agent approve: %d %.200s", resp.StatusCode, body)
	}
	st, out := h.exchange(t, loc.Query().Get("code"), verifier, appAgent, appCB)
	if st != 200 || !strings.HasPrefix(fmt.Sprint(out["access_token"]), "mra_") {
		t.Fatalf("agent token: %d %v", st, out)
	}
	return out["access_token"].(string)
}

func (h *appHarness) sessionRows(t *testing.T, user ulid.ULID, kind string) int {
	t.Helper()
	var n int
	if err := h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.sessions WHERE user_id = $1 AND kind = $2`,
		user.String(), kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (h *appHarness) deviceID(t *testing.T, user ulid.ULID) ulid.ULID {
	t.Helper()
	var id string
	if err := h.super.QueryRow(context.Background(), `SELECT id FROM app.sessions WHERE user_id = $1 AND kind = 'app' ORDER BY created_at DESC LIMIT 1`,
		user.String()).Scan(&id); err != nil {
		t.Fatalf("no device row: %v", err)
	}
	return ulid.MustParse(id)
}

// ---- the flow ---------------------------------------------------------------

func TestAppSignInEndToEndUnderDevAuth(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	verifier, challenge := pkce()
	resp, body := h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("authorize: %d %.300s", resp.StatusCode, body)
	}
	for _, want := range []string{"Mailroom for iOS", "apps.example.com", "Test phone", "name given by the app",
		"This app will be signed in as you on this device, with access to your mail, until you sign it out."} {
		if !strings.Contains(body, want) {
			t.Errorf("the consent page lacks %q: %s", want, body)
		}
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("the consent page may be framed: CSP %q", csp)
	}
	// Approved but not redeemed: no device exists yet.
	resp, body = h.decide(t, user, requestID(t, body), "approve")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve: %d %.300s", resp.StatusCode, body)
	}
	if n := h.sessionRows(t, user, "app"); n != 0 {
		t.Fatalf("an approved but unredeemed consent created %d devices", n)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if loc.Scheme+"://"+loc.Host+loc.Path != appCB || loc.Query().Get("iss") != h.issuer {
		t.Errorf("redirect = %s", loc)
	}
	st, out := h.exchange(t, loc.Query().Get("code"), verifier, appIOS, appCB)
	if st != http.StatusOK {
		t.Fatalf("token: %d %v", st, out)
	}
	access, refresh := out["access_token"].(string), out["refresh_token"].(string)
	if !strings.HasPrefix(access, "mrd_") || !strings.HasPrefix(refresh, "mrdr_") || out["token_type"] != "Bearer" ||
		out["expires_in"] != float64(3600) || out["scope"] != nil {
		t.Fatalf("token response = %v", out)
	}
	if n := h.sessionRows(t, user, "app"); n != 1 {
		t.Fatalf("redemption created %d devices, want 1", n)
	}
	var cname, chost, dname, platform string
	if err := h.super.QueryRow(context.Background(), `SELECT client_name, client_host, device_name, platform FROM app.sessions WHERE user_id=$1 AND kind='app'`,
		user.String()).Scan(&cname, &chost, &dname, &platform); err != nil {
		t.Fatal(err)
	}
	if cname != "Mailroom for iOS" || chost != "apps.example.com" || dname != "Test phone" || platform != "ios" {
		t.Errorf("device row = %q %q %q %q", cname, chost, dname, platform)
	}
	// The token works on the app's routes...
	if st, b := h.bearer(t, http.MethodGet, "/jmap/session", access, ""); st != 200 || !strings.Contains(b, user.String()) {
		t.Fatalf("GET /jmap/session by the device: %d %.200s", st, b)
	}
	if st, b := h.jmap(t, access, `["Core/echo",{"x":7},"0"]`); st != 200 || !strings.Contains(b, `"x":7`) {
		t.Fatalf("Core/echo by the device: %d %.200s", st, b)
	}
	// ...a denied method is browserRequired and a deviceOnly one is answered.
	if _, b := h.jmap(t, access, `["ApiKey/get",{},"0"]`); !strings.Contains(b, "browserRequired") {
		t.Errorf("ApiKey/get by the device: %.300s", b)
	}
	if _, b := h.jmap(t, access, `["AppDevice/get",{},"0"]`); !strings.Contains(b, "Test phone") {
		t.Errorf("AppDevice/get by the device: %.300s", b)
	}
	// The device path records use (at most once a minute).
	var seen time.Time
	_ = h.super.QueryRow(context.Background(), `SELECT last_seen_at FROM app.sessions WHERE user_id=$1 AND kind='app'`, user.String()).Scan(&seen)
	if _, err := h.super.Exec(context.Background(), `UPDATE app.sessions SET last_seen_at = now() - interval '1 hour' WHERE user_id=$1 AND kind='app'`, user.String()); err != nil {
		t.Fatal(err)
	}
	h.bearer(t, http.MethodGet, "/jmap/session", access, "")
	var after time.Time
	_ = h.super.QueryRow(context.Background(), `SELECT last_seen_at FROM app.sessions WHERE user_id=$1 AND kind='app'`, user.String()).Scan(&after)
	if time.Since(after) > time.Minute {
		t.Errorf("the device path did not touch the device (last seen %s ago)", time.Since(after))
	}
	// Refresh: a new pair; the old refresh token is spent.
	st, out = h.refresh(t, refresh, appIOS, attempt1)
	if st != 200 || out["refresh_token"] == refresh || !strings.HasPrefix(out["access_token"].(string), "mrd_") {
		t.Fatalf("refresh: %d %v", st, out)
	}
	// A code, once redeemed, is not a device's credential on any other route: the
	// token endpoint only. And the consent request id is single use.
	if resp, _ := h.decide(t, user, "mrq_gone", "approve"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("an unknown request id: %d", resp.StatusCode)
	}
}

func TestAppSignInProviderRoundTripGatesApproval(t *testing.T) {
	h := newAppHarness(t, appOpts{provider: true})
	user := h.a.UserID
	// A browser session exists; the device flow must leave it exactly as it was.
	var bsess string
	if err := h.super.QueryRow(context.Background(), `INSERT INTO app.sessions (id, user_id, token_hash, user_agent)
		VALUES ($1, $2, $3, 'Browser') RETURNING id`, store.NewULID().String(), user.String(),
		bytes.Repeat([]byte{9}, 32)).Scan(&bsess); err != nil {
		t.Fatal(err)
	}
	snap := func() string {
		var s string
		_ = h.super.QueryRow(context.Background(), `SELECT count(*)::text || '/' || max(last_checked_at)::text || '/' || coalesce(max(revoked_reason),'') ||
			'/' || max(generation)::text FROM app.sessions WHERE user_id=$1 AND kind='browser'`, user.String()).Scan(&s)
		return s
	}
	before := snap()

	verifier, challenge := pkce()
	resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil))
	if resp.StatusCode != http.StatusFound || h.rtCount != 1 {
		t.Fatalf("authorize did not start the device round trip: %d (round trips %d)", resp.StatusCode, h.rtCount)
	}
	// Approve WITHOUT the round trip: refused. The consent page of this request id
	// has not been shown yet, so mint what the page would carry: the raw id.
	h.rtMu.Lock()
	raw := h.rtRaw
	h.rtMu.Unlock()
	if resp, body := h.decide(t, user, raw, "approve"); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "did not finish") {
		t.Fatalf("approve without a completed round trip: %d %.300s", resp.StatusCode, body)
	}
	var codes int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.oauth_codes WHERE user_id=$1 AND client_class='app'`, user.String()).Scan(&codes)
	if codes != 0 {
		t.Fatalf("a refused approval stored %d codes", codes)
	}
	// The round trip completes (and a replayed completion is refused).
	body := h.completeRoundTrip(t)
	w := httptest.NewRecorder()
	h.os.CompleteDeviceRoundTrip(w, httptest.NewRequest(http.MethodGet, "/auth/callback", nil), auth.DeviceRoundTrip{
		UserID: user, RequestID: h.rtReq, RawRequest: raw, RefreshToken: xoauth2.Secret("again")})
	if w.Code != http.StatusBadRequest {
		t.Errorf("a replayed round trip completion: %d", w.Code)
	}
	// A different user's completion for this request is refused too.
	w = httptest.NewRecorder()
	h.os.CompleteDeviceRoundTrip(w, httptest.NewRequest(http.MethodGet, "/auth/callback", nil), auth.DeviceRoundTrip{
		UserID: h.b.UserID, RequestID: h.rtReq, RawRequest: raw, RefreshToken: xoauth2.Secret("other")})
	if w.Code != http.StatusBadRequest {
		t.Errorf("user B completing A's round trip: %d", w.Code)
	}
	resp, body = h.decide(t, user, requestID(t, body), "approve")
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve after the round trip: %d %.300s", resp.StatusCode, body)
	}
	loc, _ := url.Parse(resp.Header.Get("Location"))
	st, out := h.exchange(t, loc.Query().Get("code"), verifier, appIOS, appCB)
	if st != 200 {
		t.Fatalf("token: %d %v", st, out)
	}
	// The device holds its OWN provider refresh token, sealed under its own session
	// id; the request no longer holds one.
	dev := h.deviceID(t, user)
	var ct []byte
	var checked time.Time
	if err := h.super.QueryRow(context.Background(), `SELECT refresh_ct, last_checked_at FROM app.sessions WHERE id=$1`, dev.String()).Scan(&ct, &checked); err != nil {
		t.Fatal(err)
	}
	if pt, err := h.open(context.Background(), user, dev, oauthserver.PurposeRefresh, ct); err != nil || !strings.HasPrefix(pt, "provider-refresh-") {
		t.Errorf("the device's sealed provider token: %q %v", pt, err)
	}
	if _, err := h.open(context.Background(), user, h.rtReq, oauthserver.PurposeRefresh, ct); err == nil {
		t.Error("the device's token still opens as the REQUEST's (it was not re-sealed)")
	}
	var left int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.oauth_requests WHERE id=$1 AND provider_refresh_ct IS NOT NULL`, h.rtReq.String()).Scan(&left)
	if left != 0 {
		t.Error("the request still holds the provider token after the device took it")
	}
	// THE APPROVING BROWSER'S SESSION: unchanged, nothing replaced.
	if after := snap(); after != before {
		t.Errorf("the browser session changed: %q -> %q", before, after)
	}
	_ = bsess
}

func TestAppSignInDenyRevokesTheProviderToken(t *testing.T) {
	h := newAppHarness(t, appOpts{provider: true})
	user := h.a.UserID
	_, challenge := pkce()
	h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil))
	body := h.completeRoundTrip(t)
	resp, _ := h.decide(t, user, requestID(t, body), "deny")
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || loc.Query().Get("error") != "access_denied" {
		t.Fatalf("deny: %d %s", resp.StatusCode, loc)
	}
	h.mu.Lock()
	n := len(h.revoked)
	h.mu.Unlock()
	if n != 1 {
		t.Errorf("a denied request's provider token was revoked %d times, want once", n)
	}
	var left int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.oauth_requests WHERE id=$1 AND provider_refresh_ct IS NOT NULL`, h.rtReq.String()).Scan(&left)
	if left != 0 {
		t.Error("a denied request still holds a provider token")
	}
	if n := h.sessionRows(t, user, "app"); n != 0 {
		t.Errorf("a denied request created %d devices", n)
	}
}

// ---- class, resource and redirect rules ---------------------------------------

func TestAClientIsInExactlyOneClass(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	_, challenge := pkce()
	// An UNLISTED metadata document declaring application_type native is still an
	// agent client: the ADR-050 consent page, with its scopes.
	resp, body := h.authorize(t, user, h.authorizeURL(appAgent, challenge, url.Values{"resource": {h.issuer + "/mcp"}, "scope": {"mail:read"}}))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `name="scope"`) || strings.Contains(body, "signed in as you on this device") {
		t.Fatalf("an unlisted native client did not get the agent consent: %d %.400s", resp.StatusCode, body)
	}
	var class string
	if err := h.super.QueryRow(context.Background(), `SELECT client_class FROM app.oauth_requests WHERE user_id=$1 AND client_id=$2`, user.String(), appAgent).Scan(&class); err != nil || class != "agent" {
		t.Errorf("the unlisted client's request class = %q (%v)", class, err)
	}
	// A listed client never reaches the agent consent: its page has no scopes.
	resp, body = h.authorize(t, user, h.authorizeURL(appIOS, challenge, url.Values{"scope": {"mail:read mail:delete"}}))
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `name="scope"`) || strings.Contains(body, "Approve ") {
		t.Errorf("a listed client was offered scopes: %.400s", body)
	}
	// resource: a first-party client asking for /mcp and an agent client asking
	// for /jmap are invalid_target (redirected, with error and iss).
	for name, c := range map[string]struct{ client, resource string }{
		"app asks /mcp": {appIOS, h.issuer + "/mcp"}, "agent asks /jmap": {appAgent, h.issuer + "/jmap"}} {
		redirect := appCB
		resp, _ := h.authorize(t, user, h.authorizeURL(c.client, challenge, url.Values{"resource": {c.resource}, "redirect_uri": {redirect}}))
		loc, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != http.StatusSeeOther || loc.Query().Get("error") != "invalid_target" {
			t.Errorf("%s: %d %s, want invalid_target", name, resp.StatusCode, loc)
		}
	}
	// The token endpoint says the same for a resource named at redemption.
	st, out := h.exchange2(t, appIOS, url.Values{"resource": {h.issuer + "/mcp"}})
	if st != 400 || out["error"] != "invalid_target" {
		t.Errorf("app code grant naming /mcp: %d %v", st, out)
	}
	// A first-party code yields only mrd_/mrdr_, and a refresh token of the other
	// kind with either client_id is invalid_grant.
	tok := h.signIn(t, user, appIOS)
	if !strings.HasPrefix(tok.access, "mrd_") || !strings.HasPrefix(tok.refresh, "mrdr_") {
		t.Fatalf("a first-party code yielded %q %q", tok.access[:4], tok.refresh[:5])
	}
	agentRefresh := "mrr_" + strings.Repeat("a", 52)
	for name, c := range map[string]struct{ token, client string }{
		"mrr_ with a first-party client_id":        {agentRefresh, appIOS},
		"mrdr_ with an agent client_id":            {tok.refresh, appAgent},
		"mrdr_ with an unknown client_id":          {tok.refresh, "https://nobody.example.com/x.json"},
		"mrdr_ with ANOTHER first-party client_id": {tok.refresh, appDev},
	} {
		st, out := h.refresh(t, c.token, c.client, attempt1)
		if st != 400 || out["error"] != "invalid_grant" {
			t.Errorf("%s: %d %v, want invalid_grant", name, st, out)
		}
	}
	// And the refused attempts did not spend the device's refresh token.
	if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Errorf("the device's refresh token after refused mismatches: %d %v", st, out)
	}
}

// exchange2 redeems a fresh code for client with extra token-endpoint parameters.
func (h *appHarness) exchange2(t *testing.T, clientID string, extra url.Values) (int, map[string]any) {
	t.Helper()
	code, verifier, redirect := h.appCode(t, h.a.UserID, clientID, nil)
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {clientID}, "redirect_uri": {redirect}}
	for k, v := range extra {
		form[k] = v
	}
	st, out, _ := h.token(t, form)
	return st, out
}

func TestAppRedirectRules(t *testing.T) {
	h := newAppHarness(t, appOpts{custom: []string{appDev}})
	_, challenge := pkce()
	h.setDoc(t, "/dev.json", map[string]any{"redirect_uris": []string{appCB, appCustomCB}})
	// The authorization endpoint charges refusals to the signed-in user; a fresh user
	// per attempt keeps this table of refusals from tripping that limiter.
	fresh := func() ulid.ULID {
		return seedAPIUser(t, h.super, "rr-"+store.NewULID().String()).UserID
	}
	refused := func(name, client, redirect string) {
		t.Helper()
		resp, body := h.authorize(t, fresh(), h.authorizeURL(client, challenge, url.Values{"redirect_uri": {redirect}}))
		// Never redirected to an unregistered address: Mailroom's own page.
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get("Location") != "" {
			t.Errorf("%s: %d (Location %q) %.120s, want Mailroom's own error page", name, resp.StatusCode, resp.Header.Get("Location"), body)
		}
	}
	accepted := func(name, client, redirect string) {
		t.Helper()
		resp, body := h.authorize(t, fresh(), h.authorizeURL(client, challenge, url.Values{"redirect_uri": {redirect}}))
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d %.200s, want the consent page", name, resp.StatusCode, body)
		}
	}
	accepted("the claimed https URL", appIOS, appCB)
	refused("a near miss (path)", appIOS, appCB+"x")
	refused("a near miss (host)", appIOS, "https://apps.example.com.evil.example/cb")
	refused("a near miss (scheme)", appIOS, "http://apps.example.com/cb")
	refused("loopback", appIOS, "http://127.0.0.1:8123/cb")
	refused("unregistered", appIOS, "https://apps.example.com/other")
	refused("a private-use scheme for a client not opted in (not even registered)", appIOS, appCustomCB)
	// The opted-in client: the exact form passes; every deviation is refused even
	// if the document registered it (the document is refused outright then).
	accepted("the exact private-use form", appDev, appCustomCB)
	refused("a private-use form NOT in the document", appDev, "com.example.apps:/other")
	for name, bad := range map[string]string{
		"a double slash":            "com.example.apps://oauth/cb",
		"an authority":              "com.example.apps://apps.example.com/oauth/cb",
		"a query":                   "com.example.apps:/oauth/cb?x=1",
		"a different reversed host": "org.example.apps:/oauth/cb",
		"uppercase":                 "COM.EXAMPLE.APPS:/oauth/cb",
		"the host unreversed":       "apps.example.com:/oauth/cb",
	} {
		h.setDoc(t, "/dev.json", map[string]any{"redirect_uris": []string{appCB, bad}})
		refused(name+" (registered in the document)", appDev, bad)
		// The document with such a URI is refused as a whole.
		resp, body := h.authorize(t, fresh(), h.authorizeURL(appDev, challenge, url.Values{"redirect_uri": {appCB}}))
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: a document registering it was accepted: %d %.120s", name, resp.StatusCode, body)
		}
	}
	// A private-use redirect in a document of a client that is NOT opted in refuses
	// the document.
	h.setDoc(t, "/ios.json", map[string]any{"redirect_uris": []string{appCB, "com.example.apps:/oauth/cb"}})
	refused("a document registering a private-use URI without the opt-in", appIOS, appCB)
	h.setDoc(t, "/ios.json", map[string]any{"redirect_uris": []string{appCB, "http://127.0.0.1/cb"}})
	refused("a document registering loopback", appIOS, appCB)
	h.setDoc(t, "/ios.json", map[string]any{"redirect_uris": []string{"https://evil.example.com/cb"}})
	refused("a document registering another host", appIOS, "https://evil.example.com/cb")
	h.setDoc(t, "/ios.json", map[string]any{"application_type": "web"})
	refused("a document that is not native", appIOS, appCB)
	h.setDoc(t, "/ios.json", map[string]any{"token_endpoint_auth_method": "client_secret_basic"})
	refused("a confidential client", appIOS, appCB)
	h.setDoc(t, "/ios.json", map[string]any{"client_id": "https://apps.example.com/other.json"})
	refused("a document naming another client_id", appIOS, appCB)
}

func TestAppPKCEAndRequestRules(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	_, challenge := pkce()
	errOf := func(over url.Values) string {
		t.Helper()
		resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, over))
		loc, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != http.StatusSeeOther {
			return fmt.Sprintf("status %d", resp.StatusCode)
		}
		return loc.Query().Get("error")
	}
	for name, c := range map[string]struct {
		over url.Values
		want string
	}{
		"PKCE missing":      {url.Values{"code_challenge": nil}, "invalid_request"},
		"PKCE plain":        {url.Values{"code_challenge_method": {"plain"}}, "invalid_request"},
		"PKCE not set":      {url.Values{"code_challenge_method": nil}, "invalid_request"},
		"a short challenge": {url.Values{"code_challenge": {"abc"}}, "invalid_request"},
		"response_type":     {url.Values{"response_type": {"token"}}, "unsupported_response_type"},
	} {
		if got := errOf(c.over); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// A repeated parameter is refused on Mailroom's own page.
	req, _ := http.NewRequest(http.MethodGet, h.authorizeURL(appIOS, challenge, nil)+"&state=two", nil)
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	if resp, _ := h.do(t, req); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a repeated parameter: %d", resp.StatusCode)
	}
	// Consent: no CSRF defence bypass (a cross-site POST), another user's request id,
	// and a replay are all refused.
	_, body := h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil))
	rid := requestID(t, body)
	form := url.Values{"request": {rid}, "action": {"approve"}}
	post := func(who ulid.ULID, hdr map[string]string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/consent", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + who.String()})
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, _ := h.do(t, req)
		return resp
	}
	if resp := post(user, map[string]string{"Origin": "https://evil.example.com", "Sec-Fetch-Site": "cross-site"}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a cross-site consent POST: %d, want 403", resp.StatusCode)
	}
	if resp := post(h.b.UserID, nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("user B approving A's request: %d, want refused", resp.StatusCode)
	}
	if resp := post(user, nil); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("the real approval: %d", resp.StatusCode)
	}
	if resp := post(user, nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a replayed approval: %d, want refused", resp.StatusCode)
	}
	// Client and device names carrying markup, controls and bidirectional marks are
	// cleaned and rendered as text.
	_, body = h.authorize(t, user, h.authorizeURL(appIOS, challenge, url.Values{
		"device_name": {"<script>alert(1)</script>\u202e\x00evil\u200b" + strings.Repeat("x", 300)}, "platform": {"<b>"}}))
	if strings.Contains(body, "<script>") || strings.Contains(body, "\u202e") || strings.Contains(body, "\u200b") {
		t.Errorf("an unclean device name reached the page: %.600s", body)
	}
	var dn, pf string
	_ = h.super.QueryRow(context.Background(), `SELECT device_name, platform FROM app.oauth_requests WHERE user_id=$1 AND client_class='app' ORDER BY created_at DESC LIMIT 1`, user.String()).Scan(&dn, &pf)
	if len([]rune(dn)) > 100 || strings.ContainsAny(dn, "\u202e\x00\u200b") || pf != "other" {
		t.Errorf("stored device name/platform = %q / %q", dn, pf)
	}
}

// ---- the token endpoint -------------------------------------------------------

func TestAppCodeGrantVerifiesBeforeBurningAndReplayRevokes(t *testing.T) {
	h := newAppHarness(t, appOpts{burst: 3, refill: 100 * time.Millisecond})
	user := h.a.UserID
	code, verifier, redirect := h.appCode(t, user, appIOS, nil)
	// A wrong verifier, client and redirect are refused, charge the limiter, and
	// leave the code live.
	bad := []url.Values{
		{"code_verifier": {strings.Repeat("A", 43)}},
		{"client_id": {appDev}},
	}
	for i, over := range bad {
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
			"client_id": {appIOS}, "redirect_uri": {redirect}}
		for k, v := range over {
			form[k] = v
		}
		if st, out, _ := h.token(t, form); st != 400 || out["error"] != "invalid_grant" {
			t.Errorf("mismatch %d: %d %v", i, st, out)
		}
	}
	if st, out, _ := h.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {appIOS}, "redirect_uri": {appCB + "x"}}); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("redirect mismatch: %d %v", st, out)
	}
	if blocked, _ := h.limiter.Blocked("127.0.0.1"); !blocked {
		t.Error("three refused redemptions did not charge the failure limiter (burst 3)")
	}
	time.Sleep(400 * time.Millisecond) // the bucket refills; the later refusals are charged too
	// ...and the rightful redemption is not refused for the limiter's sake (the
	// limiter is consulted only on the failure path), nor for a replay.
	st, out := h.exchange(t, code, verifier, appIOS, redirect)
	if st != 200 {
		t.Fatalf("the rightful redemption after the mismatches: %d %v", st, out)
	}
	refreshTok := out["refresh_token"].(string)
	if n := h.countRevoked(t, user, "code_replay"); n != 0 {
		t.Errorf("a wrong-verifier attempt caused %d code_replay revocations", n)
	}
	access := out["access_token"].(string)
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", access, ""); st != 200 {
		t.Fatalf("the device after redemption: %d", st)
	}
	// A second presentation AFTER a successful redemption revokes that device.
	if st, out := h.exchange(t, code, verifier, appIOS, redirect); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("the replay: %d %v", st, out)
	}
	if n := h.countRevoked(t, user, "code_replay"); n != 1 {
		t.Errorf("code_replay revocations = %d, want 1", n)
	}
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", access, ""); st != 401 {
		t.Errorf("the replayed code's device still works: %d", st)
	}
	if st, _ := h.refresh(t, refreshTok, appIOS, attempt1); st != 400 {
		t.Errorf("a revoked device refreshed: %d", st)
	}
}

func (h *appHarness) countRevoked(t *testing.T, user ulid.ULID, reason string) int {
	t.Helper()
	var n int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.sessions WHERE user_id=$1 AND kind='app' AND revoked_reason=$2`, user.String(), reason).Scan(&n)
	return n
}

func TestAppRefreshRotationRetryAndReuse(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)

	if st, out := h.refresh(t, tok.refresh, appIOS, ""); st != 400 || out["error"] != "invalid_request" {
		t.Errorf("a refresh with no attempt_id: %d %v", st, out)
	}
	st, first := h.refresh(t, tok.refresh, appIOS, attempt1)
	if st != 200 {
		t.Fatalf("refresh: %d %v", st, first)
	}
	// The same attempt_id again (a lost response): the SAME pair, no reuse.
	st, again := h.refresh(t, tok.refresh, appIOS, attempt1)
	if st != 200 || again["access_token"] != first["access_token"] || again["refresh_token"] != first["refresh_token"] {
		t.Fatalf("an idempotent retry: %d %v vs %v", st, again, first)
	}
	if n := h.countRevoked(t, user, "refresh_reuse"); n != 0 {
		t.Fatalf("a retry revoked the device (%d)", n)
	}
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", first["access_token"].(string), ""); st != 200 {
		t.Fatalf("the retried pair does not work: %d", st)
	}
	// Another attempt_id: reuse. The whole device goes, newest access token included.
	if st, out := h.refresh(t, tok.refresh, appIOS, "attempt-0000000002"); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("reuse: %d %v", st, out)
	}
	if n := h.countRevoked(t, user, "refresh_reuse"); n != 1 {
		t.Errorf("refresh_reuse revocations = %d, want 1", n)
	}
	for name, tk := range map[string]string{"the original access": tok.access, "the newest access": first["access_token"].(string)} {
		if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tk, ""); st != 401 {
			t.Errorf("%s token after reuse: %d, want 401", name, st)
		}
	}
	if st, out := h.refresh(t, first["refresh_token"].(string), appIOS, "attempt-0000000003"); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("the newest refresh token after reuse: %d %v", st, out)
	}
	h.mu.Lock()
	var causes []string
	for _, e := range h.events {
		if e.Kind == store.DeviceAuditReuse {
			causes = append(causes, e.Cause)
		}
	}
	h.mu.Unlock()
	if len(causes) != 1 || causes[0] == "" {
		t.Errorf("reuse events = %v, want one with a cause", causes)
	}
	var audits int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.audit_log WHERE user_id=$1 AND action='device.refresh_reuse'`, user.String()).Scan(&audits)
	if audits != 1 {
		t.Errorf("reuse audit rows = %d", audits)
	}
	// A retry after the 60-second window is reuse too.
	tok2 := h.signIn(t, user, appIOS)
	if st, _ := h.refresh(t, tok2.refresh, appIOS, attempt1); st != 200 {
		t.Fatal("refresh")
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.device_tokens SET used_at = now() - interval '61 seconds' WHERE used_at IS NOT NULL AND user_id=$1 AND revoked_at IS NULL`, user.String()); err != nil {
		t.Fatal(err)
	}
	if st, out := h.refresh(t, tok2.refresh, appIOS, attempt1); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("a retry after 60 s: %d %v, want reuse", st, out)
	}
}

func TestAppRefreshProviderUnavailableLeavesTheTokenRedeemable(t *testing.T) {
	h := newAppHarness(t, appOpts{provider: true})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	// The device's last confirmation is stale, and the provider cannot be reached
	// past the allowance.
	if _, err := h.super.Exec(context.Background(), `UPDATE app.sessions SET last_checked_at = now() - interval '1 hour' WHERE user_id=$1 AND kind='app'`, user.String()); err != nil {
		t.Fatal(err)
	}
	h.recheck.Store(int32(oauthserver.RecheckUnavailable))
	st, out, hd := h.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.refresh}, "client_id": {appIOS}, "attempt_id": {attempt1}})
	if st != http.StatusServiceUnavailable || out["error"] != "temporarily_unavailable" || hd.Get("Retry-After") == "" {
		t.Fatalf("provider down: %d %v", st, out)
	}
	if n := h.countRevoked(t, user, "refresh_reuse"); n != 0 {
		t.Fatal("an unavailable provider revoked the device")
	}
	var used int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.device_tokens WHERE user_id=$1 AND kind='refresh' AND used_at IS NOT NULL`, user.String()).Scan(&used)
	var rows int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.device_tokens WHERE user_id=$1`, user.String()).Scan(&rows)
	if used != 0 || rows != 2 {
		t.Fatalf("the failed refresh left state: %d used, %d token rows (want 0 and the original 2)", used, rows)
	}
	// The retry, with the provider back, succeeds as a first use.
	h.recheck.Store(int32(oauthserver.RecheckOK))
	if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Fatalf("the retry after the outage: %d %v", st, out)
	}
	if n := h.countRevoked(t, user, "refresh_reuse"); n != 0 {
		t.Error("the retry after an outage was read as reuse")
	}
	// A provider that REFUSES the user: invalid_grant (the real Authenticator has
	// revoked the device by then).
	tok2 := h.signIn(t, user, appIOS)
	if _, err := h.super.Exec(context.Background(), `UPDATE app.sessions SET last_checked_at = now() - interval '1 hour' WHERE user_id=$1 AND kind='app' AND revoked_at IS NULL`, user.String()); err != nil {
		t.Fatal(err)
	}
	h.recheck.Store(int32(oauthserver.RecheckRefused))
	if st, out := h.refresh(t, tok2.refresh, appIOS, attempt1); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("provider refusal: %d %v", st, out)
	}
}

// ---- immediate revocation --------------------------------------------------------

func TestDeviceRevocationIsImmediate(t *testing.T) {
	for _, how := range []string{"sign-out from the devices list", "oauth revoke (refresh)", "user disabled"} {
		t.Run(how, func(t *testing.T) {
			h := newAppHarness(t, appOpts{})
			user := h.a.UserID
			_, bctx := makeSession(t, h.apiHarness, user, uaFirefoxLinux, "192.0.2.1", nil)
			tok := h.signIn(t, user, appIOS)
			dev := h.deviceID(t, user)
			if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != 200 {
				t.Fatalf("before: %d", st)
			}
			// An open stream, to see it close.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, h.srv.URL+"/jmap/eventsource/?types=Email&ping=0", nil)
			req.Header.Set("Authorization", "Bearer "+tok.access)
			resp, err := http.DefaultClient.Do(req)
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("stream: %v %v", resp, err)
			}
			defer func() { _ = resp.Body.Close() }()
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				br := bufio.NewReader(resp.Body)
				for {
					if _, err := br.ReadString('\n'); err != nil {
						return
					}
				}
			}()
			select {
			case <-ended:
				t.Fatal("the stream ended before anything was revoked")
			case <-time.After(400 * time.Millisecond):
			}
			// A push registration is bound to the device and goes with it.
			if _, err := h.super.Exec(context.Background(), `INSERT INTO app.push_subscriptions (id, user_id, endpoint, keys_p256dh, keys_auth, session_id)
				VALUES ($1, $2, 'https://push.example.com/dev', 'p', 'a', $3)`, store.NewULID().String(), user.String(), dev.String()); err != nil {
				t.Fatal(err)
			}

			switch how {
			case "sign-out from the devices list":
				res := callCtx(t, bctx, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{dev.String()}})
				if !strInArr(res["destroyed"], dev.String()) {
					t.Fatalf("destroy: %v", res)
				}
			case "oauth revoke (refresh)":
				req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/revoke", strings.NewReader(url.Values{"token": {tok.refresh}}.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if resp, _ := h.do(t, req); resp.StatusCode != 200 {
					t.Fatalf("revoke: %d", resp.StatusCode)
				}
			case "user disabled":
				if _, err := h.super.Exec(context.Background(), `UPDATE app.users SET disabled_at = now() WHERE id=$1`, user.String()); err != nil {
					t.Fatal(err)
				}
			}
			// The VERY NEXT request is refused, whatever the access token's expiry.
			if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != 401 {
				t.Errorf("the next request: %d, want 401", st)
			}
			if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 400 || out["error"] != "invalid_grant" {
				t.Errorf("the next refresh: %d %v, want invalid_grant", st, out)
			}
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Error("the open stream did not close within a re-check interval")
			}
			if how != "user disabled" {
				var n int
				_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.push_subscriptions WHERE session_id=$1`, dev.String()).Scan(&n)
				if n != 0 {
					t.Errorf("%d push registrations survived the sign-out", n)
				}
				var live int
				_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.device_tokens WHERE session_id=$1 AND revoked_at IS NULL`, dev.String()).Scan(&live)
				if live != 0 {
					t.Errorf("%d device tokens are still live", live)
				}
			}
		})
	}
}

// Revoking an ACCESS token revokes that token and nothing else (RFC 7009); the
// device is signed out by revoking its refresh token.
func TestRevokingAnAccessTokenRevokesOnlyIt(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/revoke", strings.NewReader(url.Values{"token": {tok.access}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := h.do(t, req); resp.StatusCode != 200 {
		t.Fatalf("revoke: %d", resp.StatusCode)
	}
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != 401 {
		t.Errorf("a revoked access token: %d, want 401", st)
	}
	if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Errorf("the device's refresh after its access token was revoked: %d %v", st, out)
	}
}

func TestExpiredDeviceIsRefused(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	if _, err := h.super.Exec(context.Background(), `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute' WHERE user_id=$1 AND kind='refresh'`, user.String()); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != 401 {
		t.Errorf("an expired device's access token: %d, want 401", st)
	}
	if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("an expired device's refresh: %d %v", st, out)
	}
}

func TestRemovedClientCannotRedeemAnEarlierCode(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	code, verifier, redirect := h.appCode(t, user, appIOS, nil)
	// The operator removes the client from the list: the same data, a server whose
	// list lacks it.
	clients, _ := oauthserver.ParseAppClients([]string{appDev})
	os2, err := oauthserver.New(oauthserver.Config{Issuer: h.issuer, Store: h.store, Policy: OAuthPolicy(), Approve: ApproveOAuthGrant,
		Limiter: auth.NewFailureLimiter(1000, time.Millisecond),
		App:     oauthserver.AppConfig{Clients: clients, Device: oauthserver.DeviceDeps{Seal: h.seal, Open: h.open}}})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {appIOS}, "redirect_uri": {redirect}}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	os2.Token().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "invalid_grant") {
		t.Fatalf("a removed client's code: %d %s", w.Code, w.Body.String())
	}
	if n := h.sessionRows(t, user, "app"); n != 0 {
		t.Errorf("a removed client signed a device in (%d)", n)
	}
	// Refused without burning: the code is still live for the client when relisted.
	if st, out := h.exchange(t, code, verifier, appIOS, redirect); st != 200 {
		t.Errorf("the code was burned by the refusal: %d %v", st, out)
	}
}

// ---- the bearer gate matrix --------------------------------------------------------

func TestDeviceTokenAcceptedOnlyWhereItShould(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	ctx := context.Background()
	_ = ctx
	// /mcp: 401 from the gate, with the MCP challenge like any other bad token.
	if st, _ := h.bearer(t, http.MethodPost, "/mcp", tok.access, `{}`); st != 401 {
		t.Errorf("mrd_ on /mcp: %d, want 401", st)
	}
	// The refresh token is not a bearer credential, on any route.
	for _, p := range []string{"/jmap/session", "/mcp"} {
		if st, _ := h.bearer(t, http.MethodGet, p, tok.refresh, ""); st != 401 {
			t.Errorf("mrdr_ on %s: %d, want 401", p, st)
		}
	}
	// A session cookie AND a device token: the uniform 401.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/jmap/session", nil)
	req.Header.Set("Authorization", "Bearer "+tok.access)
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	if resp, _ := h.do(t, req); resp.StatusCode != 401 {
		t.Errorf("cookie plus mrd_: %d, want 401", resp.StatusCode)
	}
	// A token in the query string is not read: the request is unauthenticated.
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session?access_token="+tok.access, "", ""); st != 401 {
		t.Errorf("access_token in the query: %d, want 401", st)
	}
	// The browser routes never take a device token as a session.
	for _, c := range []struct{ method, path string }{
		{"GET", "/oauth/authorize?response_type=code&client_id=" + url.QueryEscape(appIOS)},
		{"POST", "/oauth/consent"}, {"GET", "/auth/logout"}} {
		req, _ := http.NewRequest(c.method, h.srv.URL+c.path, strings.NewReader("request=x&action=approve"))
		req.Header.Set("Authorization", "Bearer "+tok.access)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, body := h.do(t, req)
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/auth/login" {
			t.Errorf("%s %s with mrd_: %d %.100s, want the sign-in redirect", c.method, c.path, resp.StatusCode, body)
		}
	}
	// A key and an OAuth agent token can never reach a deviceOnly method, and never
	// reach the device-only routes (download, upload) as before.
	keyTok, _ := h.newKey(t, user, map[string]any{"name": "k", "scopes": []string{"mail:read"}})
	st, b := h.jmap(t, keyTok, `["AppDevice/get",{},"0"]`)
	if st != 200 || !strings.Contains(b, "forbidden") || strings.Contains(b, "Test phone") {
		t.Errorf("AppDevice/get by a key: %d %.300s, want forbidden", st, b)
	}
	// An agent token (an API key, and an OAuth grant's mra_ token) still gets 403 or
	// 401 on every route that was opened to devices (download, upload, preview,
	// proxy, the event stream), now that those routes exist for them.
	agentAccess := h.agentAccessToken(t, user)
	for name, tk := range map[string]string{"an API key": keyTok, "an OAuth agent token": agentAccess} {
		for _, rt := range []struct{ method, path string }{
			{"GET", "/jmap/download/a/b/c"}, {"POST", "/jmap/upload/a/"}, {"GET", "/jmap/preview/a/b/c"},
			{"GET", "/jmap/proxy/a/b/t"}, {"GET", "/jmap/eventsource/?types=Email&ping=0"}} {
			if st, _ := h.bearer(t, rt.method, rt.path, tk, ""); st != 403 && st != 401 {
				t.Errorf("%s on %s %s: %d, want 403 or 401", name, rt.method, rt.path, st)
			}
		}
		// ...and, as before, only keys reach /mcp (and an OAuth token only there).
		_, b := h.jmap(t, tk, `["AppDevice/get",{},"0"]`)
		if strings.Contains(b, "Test phone") {
			t.Errorf("%s read an app device: %.200s", name, b)
		}
	}
	var refused int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.api_key_events WHERE user_id=$1 AND method='AppDevice/get' AND outcome='denied'`, user.String()).Scan(&refused)
	if refused != 2 { // the call above and the one in the agent-token loop
		t.Errorf("the key's refused deviceOnly calls left %d audit rows, want 2", refused)
	}
	// A browser session calling the deviceOnly method is refused.
	req, _ = http.NewRequest(http.MethodPost, h.srv.URL+"/jmap", strings.NewReader(
		`{"using":["urn:ietf:params:jmap:core","`+methodCapabilities["AppDevice/get"]+`"],"methodCalls":[["AppDevice/get",{},"0"]]}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	if _, body := h.do(t, req); !strings.Contains(body, "forbidden") || strings.Contains(body, "Test phone") {
		t.Errorf("AppDevice/get by a browser: %.300s", body)
	}
	// Device authority: SignedInDevice/set from the device, other and *others*.
	_, bctx := makeSession(t, h.apiHarness, user, uaFirefoxLinux, "192.0.2.1", nil)
	_ = bctx
	_, b = h.jmap(t, tok.access, `["SignedInDevice/set",{"destroy":["*others*"]},"0"]`)
	if !strings.Contains(b, "a device can only sign itself out") {
		t.Errorf("a device destroying *others*: %.300s", b)
	}
	// A device naming another user's account.
	_, b = h.jmap(t, tok.access, `["AppDevice/get",{"accountId":"`+h.b.UserID.String()+`"},"0"]`)
	if !strings.Contains(b, "accountNotFound") {
		t.Errorf("a device naming B's account: %.300s", b)
	}
}

// With MAILROOM_APP_CLIENTS unset nothing new is reachable: every route and grant
// answers as before (ADR-061 section 10). The expected answers here are the ones
// the code gave before app sign-in existed.
func TestAppSignInOffChangesNothing(t *testing.T) {
	h := newAppHarness(t, appOpts{off: true})
	user := h.a.UserID
	_, challenge := pkce()
	// A would-be first-party document is just an agent client: the ADR-050 consent
	// page, whatever the document says about itself.
	resp, body := h.authorize(t, user, h.authorizeURL(appAgent, challenge, url.Values{"resource": {h.issuer + "/mcp"}, "scope": {"mail:read"}}))
	if resp.StatusCode != 200 || !strings.Contains(body, `name="scope"`) {
		t.Errorf("an agent client with app sign-in off: %d %.200s", resp.StatusCode, body)
	}
	// Asking for the JMAP resource is invalid_target, as it always was.
	resp, _ = h.authorize(t, user, h.authorizeURL(appAgent, challenge, nil))
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusSeeOther || loc.Query().Get("error") != "invalid_target" {
		t.Errorf("an agent client asking for /jmap: %d %s", resp.StatusCode, loc)
	}
	// Device-shaped tokens are unknown credentials.
	dev := "mrd_" + strings.Repeat("a", 52)
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", dev, ""); st != 401 {
		t.Errorf("mrd_ with app sign-in off: %d", st)
	}
	st, out, _ := h.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"mrdr_" + strings.Repeat("a", 52)}, "client_id": {appIOS}})
	if st != 400 || out["error"] != "invalid_grant" || out["error_description"] != "the refresh token is not valid" {
		t.Errorf("mrdr_ refresh with app sign-in off: %d %v", st, out)
	}
	st, out, _ = h.token(t, url.Values{"grant_type": {"authorization_code"}, "code": {"mrcode_x"}, "code_verifier": {strings.Repeat("A", 43)},
		"client_id": {appIOS}, "redirect_uri": {appCB}})
	if st != 400 || out["error"] != "invalid_grant" || out["error_description"] != "the code is not valid" {
		t.Errorf("a code grant with app sign-in off: %d %v", st, out)
	}
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/revoke", strings.NewReader(url.Values{"token": {dev}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, _ := h.do(t, req); resp.StatusCode != 200 {
		t.Errorf("revoke of a device-shaped token: %d", resp.StatusCode)
	}
	// An app-class table is empty: nothing was stored.
	var n int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.oauth_requests WHERE user_id=$1 AND client_class='app'`, user.String()).Scan(&n)
	if n != 0 {
		t.Errorf("%d app requests were stored with app sign-in off", n)
	}
}

func TestAppSignInSwitchOffRefusesNewButKeepsDevices(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	off := newAppHarnessSharing(t, h, appOpts{signinOff: true})
	_, challenge := pkce()
	resp, _ := off.authorize(t, user, off.authorizeURL(appIOS, challenge, nil))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a new authorization with MAILROOM_APP_SIGNIN=off: %d, want the unknown-client page", resp.StatusCode)
	}
	if st, _ := off.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != 200 {
		t.Errorf("an existing device with MAILROOM_APP_SIGNIN=off: %d, want it to keep working", st)
	}
	if st, out := off.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Errorf("an existing device's refresh with MAILROOM_APP_SIGNIN=off: %d %v", st, out)
	}
}

// newAppHarnessSharing builds a second server over the first one's database.
func newAppHarnessSharing(t *testing.T, base *appHarness, o appOpts) *appHarness {
	t.Helper()
	h := newAppHarness(t, o)
	// Point the new server's users at the base's: the harness seeds its own users,
	// so reuse the base's fixture ids and share the store by serving the same data.
	h.a, h.b = base.a, base.b
	return h
}

// ---- document changes and pins ------------------------------------------------------

func TestListedDocumentChangesArePinnedAndReported(t *testing.T) {
	// Unpinned: a changed redirect_uris is accepted, and logged and reported.
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	_, challenge := pkce()
	if resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil)); resp.StatusCode != 200 {
		t.Fatalf("first fetch: %d", resp.StatusCode)
	}
	h.setDoc(t, "/ios.json", map[string]any{"redirect_uris": []string{appCB, "https://apps.example.com/cb2"}})
	if resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, url.Values{"redirect_uri": {"https://apps.example.com/cb2"}})); resp.StatusCode != 200 {
		t.Fatalf("after the change: %d", resp.StatusCode)
	}
	h.mu.Lock()
	n := len(h.changes)
	var c oauthserver.AppClientChange
	if n > 0 {
		c = h.changes[0]
	}
	h.mu.Unlock()
	if n != 1 || len(c.Old.RedirectURIs) != 1 || len(c.New.RedirectURIs) != 2 || c.ClientID != appIOS {
		t.Errorf("the change report = %d %+v, want old and new values", n, c)
	}
	// The operator's notice (increment 2): recorded, so it outlives the process,
	// and shown in account health to an admin only.
	notices := h.os.AppClientChanges(context.Background())
	if len(notices) != 1 || notices[0].ClientID != appIOS || len(notices[0].New.RedirectURIs) != 2 || notices[0].ChangedAt.IsZero() {
		t.Errorf("recorded notices = %+v", notices)
	}
	h.api.SetAppClientChanges(h.os)
	health := func() map[string]any {
		raw, mErr := h.api.methods["Account/getHealth"](context.Background(), user, []byte(`{}`))
		if mErr != nil {
			t.Fatalf("getHealth: %+v", mErr)
		}
		var res map[string]any
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	if _, has := health()["appClientChanges"]; has {
		t.Error("a non-admin was shown the operator's app document notice")
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.users SET role = 'admin' WHERE id = $1`, user.String()); err != nil {
		t.Fatal(err)
	}
	changes := asArr(health()["appClientChanges"])
	if len(changes) != 1 || changes[0].(map[string]any)["clientId"] != appIOS ||
		len(asArr(changes[0].(map[string]any)["newRedirectUris"])) != 2 {
		t.Errorf("admin's appClientChanges = %v", changes)
	}
	// Pinned: the same change is refused until the pin is updated.
	pin := oauthserver.RedirectsPin([]string{appCB})
	hp := newAppHarness(t, appOpts{clients: []string{appIOS + "#sha256=" + pin}})
	if resp, _ := hp.authorize(t, hp.a.UserID, hp.authorizeURL(appIOS, challenge, nil)); resp.StatusCode != 200 {
		t.Fatalf("pinned, unchanged: %d", resp.StatusCode)
	}
	hp.setDoc(t, "/ios.json", map[string]any{"redirect_uris": []string{appCB, "https://apps.example.com/cb2"}})
	resp, body := hp.authorize(t, hp.a.UserID, hp.authorizeURL(appIOS, challenge, nil))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "no longer match") {
		t.Errorf("pinned, changed: %d %.200s, want refused", resp.StatusCode, body)
	}
	// The pin is the sorted, newline-joined list, so order does not matter.
	if oauthserver.RedirectsPin([]string{"b", "a"}) != oauthserver.RedirectsPin([]string{"a", "b"}) {
		t.Error("the pin depends on the document's order")
	}
}

// ---- isolation ----------------------------------------------------------------------

func TestAppCodeIsBoundToItsUser(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	code, verifier, redirect := h.appCode(t, h.a.UserID, appIOS, nil)
	// B's own verifier cannot redeem A's code.
	_, challengeB := pkce()
	_ = challengeB
	if st, out := h.exchange(t, code, "B"+strings.Repeat("v", 50), appIOS, redirect); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("a different verifier: %d %v", st, out)
	}
	if st, _ := h.exchange(t, code, verifier, appIOS, redirect); st != 200 {
		t.Fatalf("A's own redemption: %d", st)
	}
	if n := h.sessionRows(t, h.b.UserID, "app"); n != 0 {
		t.Errorf("B has %d devices after A's sign-in", n)
	}
}

// ADR-061 section 1: an app asks for resource=<issuer>/jmap at every step, the
// refresh included; /mcp is refused for a device and /jmap for an agent grant.
func TestAppRefreshResourceIsTheJMAPResource(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS)
	form := func(refresh, resource string) url.Values {
		f := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {appIOS}, "attempt_id": {attempt1}}
		if resource != "" {
			f.Set("resource", resource)
		}
		return f
	}
	if st, out, _ := h.token(t, form(tok.refresh, h.issuer+"/mcp")); st != 400 || out["error"] != "invalid_target" {
		t.Errorf("a device refresh naming /mcp: %d %v, want invalid_target", st, out)
	}
	st, out, _ := h.token(t, form(tok.refresh, h.issuer+"/jmap"))
	if st != 200 {
		t.Fatalf("a device refresh naming /jmap (what ADR-061 tells an app to send): %d %v", st, out)
	}
	// An agent client's refresh still names /mcp.
	agent := h.agentRefreshToken(t, h.a.UserID)
	f := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {agent}, "client_id": {appAgent}, "resource": {h.issuer + "/jmap"}}
	if st, out, _ := h.token(t, f); st != 400 || out["error"] != "invalid_target" {
		t.Errorf("an agent refresh naming /jmap: %d %v, want invalid_target", st, out)
	}
}

// agentRefreshToken runs ADR-050's flow for the agent client and returns its mrr_ token.
func (h *appHarness) agentRefreshToken(t *testing.T, user ulid.ULID) string {
	t.Helper()
	verifier, challenge := pkce()
	_, body := h.authorize(t, user, h.authorizeURL(appAgent, challenge, url.Values{"resource": {h.issuer + "/mcp"}, "scope": {"mail:read"}}))
	form := url.Values{"request": {requestID(t, body)}, "action": {"approve"}, "scope": {"mail:read"}, "accounts_mode": {"all"},
		"rate": {"60"}, "budget": {"500"}, "suspend": {"1"}}
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/consent", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: auth.DefaultSessionCookieName, Value: "u:" + user.String()})
	resp, _ := h.do(t, req)
	loc, _ := url.Parse(resp.Header.Get("Location"))
	st, out := h.exchange(t, loc.Query().Get("code"), verifier, appAgent, appCB)
	if st != 200 {
		t.Fatalf("agent token: %d %v", st, out)
	}
	return out["refresh_token"].(string)
}

// The idempotent retry hands back a sealed pair, so it meets the client checks a
// live refresh does: another listed client cannot collect it.
func TestAppRefreshRetryChecksTheClient(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	tok := h.signIn(t, h.a.UserID, appIOS)
	if st, out := h.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Fatalf("refresh: %d %v", st, out)
	}
	if st, out := h.refresh(t, tok.refresh, appDev, attempt1); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("the retry presented by ANOTHER first-party client: %d %v, want invalid_grant (not the sealed pair)", st, out)
	}
	if n := h.countRevoked(t, h.a.UserID, "refresh_reuse"); n != 0 {
		t.Errorf("a wrong-client retry revoked the device (%d)", n)
	}
	if st, _ := h.refresh(t, tok.refresh, appIOS, attempt1); st != 200 {
		t.Errorf("the rightful retry after the wrong-client attempt: %d", st)
	}
}

// A change to a listed document made while a process was down is noticed after the
// restart: the comparison is seeded from the last document ANY process saw.
func TestListedDocumentChangeAcrossARestartIsReported(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	_, challenge := pkce()
	user := h.a.UserID
	if resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, nil)); resp.StatusCode != 200 {
		t.Fatalf("first fetch: %d", resp.StatusCode)
	}
	// "Restart": a new server over the same database, the document changed while
	// down, and the document cache expired (only the remembered last copy stays).
	h.docMu.Lock()
	h.docs["/ios.json"] = map[string]any{"redirect_uris": []string{appCB, "https://apps.example.com/new"}}
	h.docMu.Unlock()
	if _, err := h.super.Exec(context.Background(), `DELETE FROM app.oauth_cimd_cache WHERE client_id NOT LIKE '%#last'`); err != nil {
		t.Fatal(err)
	}
	var changes []oauthserver.AppClientChange
	clients, _ := oauthserver.ParseAppClients([]string{appIOS})
	os2, err := oauthserver.New(oauthserver.Config{Issuer: h.issuer, Store: h.store, Policy: OAuthPolicy(), Approve: ApproveOAuthGrant,
		CIMD: rewriteDoer{c: h.cimd.Client(), host: h.cimd.Listener.Addr().String()}, Limiter: auth.NewFailureLimiter(1000, time.Millisecond),
		App: oauthserver.AppConfig{Clients: clients, Device: oauthserver.DeviceDeps{Seal: h.seal, Open: h.open},
			ClientChanged: func(_ context.Context, c oauthserver.AppClientChange) { changes = append(changes, c) }}})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, h.authorizeURL(appIOS, challenge, url.Values{"redirect_uri": {"https://apps.example.com/new"}}), nil)
	w := httptest.NewRecorder()
	auth.DevAuth(os2.Authorize(), user).ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("authorize after the restart: %d %.200s", w.Code, w.Body.String())
	}
	if len(changes) != 1 || len(changes[0].Old.RedirectURIs) != 1 || len(changes[0].New.RedirectURIs) != 2 {
		t.Errorf("the change across the restart was not reported: %+v", changes)
	}
}
