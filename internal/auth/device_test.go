// SPDX-License-Identifier: AGPL-3.0-only

package auth

// First-party app devices in the auth package (ADR-061): the typed principal, the
// bearer gate's device kind, the callback's device branch and the per-request
// device check. Each assertion is written so that removing the layer it names
// turns it red (the delegate's probe table lists which).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func TestPrincipalFromContext(t *testing.T) {
	user, key, sid := ulid.Make(), ulid.Make(), ulid.Make()
	bare := contextWithUserID(context.Background(), user)
	cases := []struct {
		name string
		ctx  context.Context
		want PrincipalKind
	}{
		{"a bare context is a session (legacy tests, dev-auth)", bare, PrincipalSession},
		{"a browser session", contextWithSession(bare, SessionRef{ID: sid, UserID: user}), PrincipalSession},
		{"a key", context.WithValue(bare, apiKeyIDContextKey, key), PrincipalAPIKey},
		{"a device", ContextWithDeviceForTest(context.Background(), SessionRef{ID: sid, UserID: user}), PrincipalAppDevice},
		{"an app session without a principal is still a device",
			contextWithSession(bare, SessionRef{ID: sid, UserID: user, Kind: SessionKindApp}), PrincipalAppDevice},
		{"a key AND an app session",
			context.WithValue(ContextWithDeviceForTest(context.Background(), SessionRef{ID: sid, UserID: user}), apiKeyIDContextKey, key),
			PrincipalUnknown},
		{"an explicit key principal on a device context",
			contextWithPrincipal(ContextWithDeviceForTest(context.Background(), SessionRef{ID: sid, UserID: user}), Principal{Kind: PrincipalAPIKey}),
			PrincipalUnknown},
		{"an explicit session principal on a device context",
			contextWithPrincipal(ContextWithDeviceForTest(context.Background(), SessionRef{ID: sid, UserID: user}), Principal{Kind: PrincipalSession}),
			PrincipalUnknown},
		{"an explicit device principal with no app session", contextWithPrincipal(bare, Principal{Kind: PrincipalAppDevice}), PrincipalUnknown},
		{"an explicit principal of the zero kind", contextWithPrincipal(bare, Principal{}), PrincipalUnknown},
	}
	for _, c := range cases {
		if got := PrincipalFromContext(c.ctx).Kind; got != c.want {
			t.Errorf("%s: kind = %v, want %v", c.name, got, c.want)
		}
	}
	// A device principal never carries a key id.
	if p := PrincipalFromContext(ContextWithDeviceForTest(context.Background(), SessionRef{ID: sid, UserID: user})); p.KeyID != (ulid.ULID{}) {
		t.Errorf("a device principal carries a key id: %v", p.KeyID)
	}
}

// ---- the bearer gate -----------------------------------------------------------

type gateRig struct {
	gate                   *BearerGate
	apiLookups, devLookups atomic.Int32
	devToken               string
	keyToken               string
	reached                *http.Request
	next, session          http.Handler
	user                   ulid.ULID
	checked                atomic.Int32
	checkOutcome           DeviceOutcome
}

func newGateRig(t *testing.T) *gateRig {
	t.Helper()
	r := &gateRig{user: ulid.Make()}
	var hash [32]byte
	var err error
	r.devToken, hash, err = NewDeviceToken(DeviceAccessPrefix)
	if err != nil {
		t.Fatal(err)
	}
	var keyHash [32]byte
	r.keyToken, keyHash, _, err = NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	sess := SessionRef{ID: ulid.Make(), UserID: r.user, LastCheckedAt: time.Now()}
	r.gate = &BearerGate{
		Resolve: func(_ context.Context, h [32]byte) (ulid.ULID, ulid.ULID, bool, error) {
			r.apiLookups.Add(1)
			return r.user, ulid.Make(), h == keyHash, nil
		},
		ResolveDevice: func(_ context.Context, h [32]byte) (SessionRef, bool, error) {
			r.devLookups.Add(1)
			return sess, h == hash, nil
		},
		DevicePathAllowed: func(req *http.Request) bool {
			return req.URL.Path == "/jmap" || req.URL.Path == "/jmap/session"
		},
		CheckDevice: func(_ *http.Request, ref SessionRef) (SessionRef, DeviceOutcome) {
			r.checked.Add(1)
			return ref, r.checkOutcome
		},
	}
	r.next = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { r.reached = req; w.WriteHeader(http.StatusOK) })
	r.session = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(599) })
	return r
}

func (r *gateRig) do(method, path, token string, cookie bool) *httptest.ResponseRecorder {
	r.reached = nil
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if cookie {
		req.AddCookie(&http.Cookie{Name: DefaultSessionCookieName, Value: "s1.x"})
	}
	rr := httptest.NewRecorder()
	r.gate.Wrap(r.next, r.session).ServeHTTP(rr, req)
	return rr
}

func TestBearerGateDeviceKind(t *testing.T) {
	r := newGateRig(t)
	// Accepted on the device list, with a device principal, an app session and NO key.
	rr := r.do("POST", "/jmap", r.devToken, false)
	if rr.Code != 200 || r.reached == nil {
		t.Fatalf("a live device token on /jmap: %d", rr.Code)
	}
	ctx := r.reached.Context()
	if p := PrincipalFromContext(ctx); p.Kind != PrincipalAppDevice || p.UserID != r.user || p.Session.Kind != SessionKindApp {
		t.Errorf("principal = %+v", p)
	}
	if _, isKey := APIKeyIDFromContext(ctx); isKey {
		t.Error("a device request carries a key id")
	}
	if ref, ok := SessionFromContext(ctx); !ok || ref.Kind != SessionKindApp {
		t.Errorf("session = %+v %v, want an app session", ref, ok)
	}
	if uid, _ := UserIDFromContext(ctx); uid != r.user {
		t.Error("no user id for a device request")
	}
	if r.checked.Load() != 1 {
		t.Errorf("the per-request device check ran %d times, want 1", r.checked.Load())
	}
	// A key request is an API-key principal.
	if rr := r.do("POST", "/jmap", r.keyToken, false); rr.Code != 200 || PrincipalFromContext(r.reached.Context()).Kind != PrincipalAPIKey {
		t.Errorf("a key: %d, principal %v", rr.Code, PrincipalFromContext(r.reached.Context()).Kind)
	}

	// Refused with the gate's uniform 401, whatever the cause.
	uniform := func(name string, rr *httptest.ResponseRecorder, wantReached bool) {
		t.Helper()
		if rr.Code != http.StatusUnauthorized || rr.Header().Get("WWW-Authenticate") != `Bearer realm="mailroom"` || rr.Body.String() != "unauthorized\n" {
			t.Errorf("%s: %d %q %q, want the uniform 401", name, rr.Code, rr.Header().Get("WWW-Authenticate"), rr.Body.String())
		}
		if r.reached != nil {
			t.Errorf("%s: the request reached the handler", name)
		}
	}
	uniform("a device token on /mcp (outside the route predicate)", r.do("POST", "/mcp", r.devToken, false), false)
	uniform("a device token on a browser route", r.do("GET", "/oauth/authorize", r.devToken, false), false)
	uniform("a device token plus a session cookie", r.do("POST", "/jmap", r.devToken, true), false)
	uniform("a refresh token as a bearer", r.do("POST", "/jmap", DeviceRefreshPrefix+strings.Repeat("a", 52), false), false)
	uniform("an OAuth refresh token as a bearer", r.do("POST", "/jmap", OAuthRefreshPrefix+strings.Repeat("a", 52), false), false)
	uniform("an unknown device token", r.do("POST", "/jmap", DeviceAccessPrefix+strings.Repeat("a", 52), false), false)
	uniform("a malformed device token", r.do("POST", "/jmap", DeviceAccessPrefix+"short", false), false)
	// A lying prefix resolves nothing: a key presented as a device token and the
	// reverse are each unknown in the other's table.
	uniform("a key's secret behind a device prefix", r.do("POST", "/jmap", DeviceAccessPrefix+strings.TrimPrefix(r.keyToken, APITokenPrefix), false), false)
	uniform("a device secret behind the key prefix", r.do("POST", "/jmap", APITokenPrefix+strings.TrimPrefix(r.devToken, DeviceAccessPrefix), false), false)

	// EXACTLY ONE lookup per presented credential, in the table its prefix names.
	r.apiLookups.Store(0)
	r.devLookups.Store(0)
	r.do("POST", "/jmap", r.devToken, false)
	if r.devLookups.Load() != 1 || r.apiLookups.Load() != 0 {
		t.Errorf("a device token: %d device lookups and %d key lookups, want 1 and 0", r.devLookups.Load(), r.apiLookups.Load())
	}
	r.apiLookups.Store(0)
	r.devLookups.Store(0)
	r.do("POST", "/mcp", r.devToken, false) // refused on the route, AFTER the lookup
	if r.devLookups.Load() != 1 {
		t.Errorf("a refused device token did %d lookups, want exactly 1 (a refusal on shape or route before the database is a timing signal)", r.devLookups.Load())
	}
	r.apiLookups.Store(0)
	r.devLookups.Store(0)
	r.do("POST", "/jmap", r.keyToken, false)
	if r.apiLookups.Load() != 1 || r.devLookups.Load() != 0 {
		t.Errorf("a key: %d key lookups and %d device lookups, want 1 and 0", r.apiLookups.Load(), r.devLookups.Load())
	}

	// Fail closed: no route predicate means no route.
	r.gate.DevicePathAllowed = nil
	uniform("a device token with no route predicate configured", r.do("POST", "/jmap", r.devToken, false), false)
	r.gate.DevicePathAllowed = func(*http.Request) bool { return true }
	r.checkOutcome = DeviceRefused
	uniform("a device the provider refused", r.do("POST", "/jmap", r.devToken, false), false)
	r.checkOutcome = DeviceStoreError
	if rr := r.do("POST", "/jmap", r.devToken, false); rr.Code != http.StatusServiceUnavailable {
		t.Errorf("a failed device check: %d, want 503 (a 401 would read as signed out)", rr.Code)
	}
}

// With app sign-in off (no device resolver) a device-shaped token is just an
// unknown credential: the same 401 as before, and no device lookup.
func TestBearerGateDeviceKindIsOffWithoutAResolver(t *testing.T) {
	r := newGateRig(t)
	r.gate.ResolveDevice = nil
	rr := r.do("POST", "/jmap", r.devToken, false)
	if rr.Code != http.StatusUnauthorized || r.reached != nil {
		t.Fatalf("a device token with app sign-in off: %d", rr.Code)
	}
	if r.apiLookups.Load() != 1 || r.devLookups.Load() != 0 {
		t.Errorf("lookups: %d key, %d device, want 1 and 0 (the token is looked up as an unknown key)", r.apiLookups.Load(), r.devLookups.Load())
	}
}

// A device token on a browser route is not a session: the cookie middleware never
// reads Authorization, and a device session cannot be presented as a cookie.
func TestMiddlewareDoesNotAcceptADeviceToken(t *testing.T) {
	a := testAuthenticator(t, true)
	token, _, err := NewDeviceToken(DeviceAccessPrefix)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	h := a.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	for _, c := range []struct{ name, header string }{
		{"as a bearer", "Bearer " + token},
		{"as a raw header", token},
	} {
		req := httptest.NewRequest(http.MethodGet, "/oauth/consent", nil)
		req.Header.Set("Authorization", c.header)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized || called {
			t.Errorf("%s: %d (reached %v), want 401", c.name, rr.Code, called)
		}
	}
	// As a COOKIE it is not a well-formed session value either.
	rr, called := runMiddleware(a, &http.Cookie{Name: a.cfg.SessionCookieName, Value: token})
	if rr.Code != http.StatusUnauthorized || called {
		t.Errorf("a device token as the session cookie: %d", rr.Code)
	}
}

// ---- the callback's device branch --------------------------------------------------

type roundTripRecorder struct {
	calls []DeviceRoundTrip
}

func (r *roundTripRecorder) hooks() DeviceHooks {
	return DeviceHooks{Complete: func(w http.ResponseWriter, _ *http.Request, rt DeviceRoundTrip) {
		r.calls = append(r.calls, rt)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("consent page"))
	}}
}

func deviceState(h *callbackHarness, user ulid.ULID, kind string) flowState {
	return flowState{Kind: kind, State: "state-123", Nonce: "nonce-123", Verifier: "verifier-123",
		UserID: user.String(), RequestID: ulid.Make().String(), RawRequest: "mrq_raw",
		Expiry: time.Now().Add(time.Minute)}
}

func TestCallbackDeviceBranch(t *testing.T) {
	setup := func(t *testing.T) (*callbackHarness, *roundTripRecorder, *http.Cookie, flowState) {
		h := newCallbackHarness(t)
		rec := &roundTripRecorder{}
		h.a.SetDeviceHooks(rec.hooks())
		browser := signIn(t, h.a, h.resolveID, "browser-id-token")
		fs := deviceState(h, h.resolveID, flowKindDevice)
		currentTokenSpec = tokenResponseSpec{wantCode: "auth-code-123", wantVerifier: fs.Verifier,
			idToken: h.signIDToken(h.baseClaims("user-sub-1", fs.Nonce)), refreshToken: "device-provider-refresh"}
		return h, rec, browser, fs
	}
	rowsOf := func(h *callbackHarness) map[ulid.ULID]string {
		out := map[ulid.ULID]string{}
		f := fakeOf(h.a)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, row := range f.rows {
			out[row.ref.ID] = row.revokedAs
		}
		return out
	}

	t.Run("success leaves the browser session exactly as it was", func(t *testing.T) {
		h, rec, browser, fs := setup(t)
		before := rowsOf(h)
		rr := h.run(fs, browser)
		if rr.Code != http.StatusOK || rr.Body.String() != "consent page" || len(rec.calls) != 1 {
			t.Fatalf("device callback: %d %q (hook calls %d)", rr.Code, rr.Body.String(), len(rec.calls))
		}
		got := rec.calls[0]
		if got.UserID != h.resolveID || got.RawRequest != "mrq_raw" || got.RefreshToken.Reveal() != "device-provider-refresh" ||
			got.IDToken.Reveal() != currentTokenSpec.idToken {
			t.Errorf("round trip = %+v", got)
		}
		// NO new session, nothing revoked or replaced, no session cookie of any kind.
		after := rowsOf(h)
		if len(after) != len(before) {
			t.Errorf("session rows %d -> %d: the device flow created or removed a browser session", len(before), len(after))
		}
		for id, reason := range after {
			if reason != "" {
				t.Errorf("session %s was revoked as %q by the device flow", id, reason)
			}
		}
		if c := issuedSession(rr, h.a); c != nil {
			t.Errorf("the device flow set a session cookie: %+v", c)
		}
		for _, c := range rr.Result().Cookies() {
			if c.Name == h.a.cfg.SessionCookieName {
				t.Errorf("the device flow touched the session cookie: %+v", c)
			}
		}
		if rr, called := runMiddleware(h.a, browser); rr.Code != http.StatusOK && !called {
			t.Errorf("the approving browser's cookie stopped working (%d)", rr.Code)
		}
		// The flow state is single use.
		var cleared bool
		for _, c := range rr.Result().Cookies() {
			if c.Name == h.a.cfg.StateCookieName && c.MaxAge < 0 {
				cleared = true
			}
		}
		if !cleared {
			t.Error("the flow state cookie was not cleared")
		}
	})

	t.Run("a different provider user is refused", func(t *testing.T) {
		h, rec, browser, fs := setup(t)
		fs.UserID = ulid.Make().String() // the request belongs to someone else
		rr := h.run(fs, browser)
		if len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a round trip for another user's request completed: %d (hook calls %d)", rr.Code, len(rec.calls))
		}
		// The provider authenticated user X (resolveID) but the browser's session is Y's.
		h2, rec2, _, fs2 := setup(t)
		other := signIn(t, h2.a, ulid.Make(), "")
		if rr := h2.run(fs2, other); len(rec2.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a round trip presented by another user's browser session completed: %d", rr.Code)
		}
	})

	t.Run("the provider authenticated another person than the request's and the browser's user", func(t *testing.T) {
		h, rec, _, fs := setup(t)
		// The request and the approving browser are the SAME user (other); the
		// provider, though, signed in someone else (h.resolveID). Only the check of
		// the ID token's subject against the request's owner can refuse this.
		other := ulid.Make()
		browser := signIn(t, h.a, other, "")
		fs.UserID = other.String()
		if rr := h.run(fs, browser); len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a round trip authenticating a different person completed: %d", rr.Code)
		}
	})

	t.Run("no browser session is refused", func(t *testing.T) {
		h, rec, _, fs := setup(t)
		if rr := h.run(fs, nil); len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a round trip with no browser session completed: %d", rr.Code)
		}
	})

	t.Run("a wrong state or nonce is refused", func(t *testing.T) {
		h, rec, browser, fs := setup(t)
		req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=forged&code=auth-code-123", nil)
		setStateCookie(t, h.a, req, fs)
		req.AddCookie(browser)
		rr := httptest.NewRecorder()
		h.a.CallbackHandler(rr, req)
		if len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a wrong state completed: %d", rr.Code)
		}
		h, rec, browser, fs = setup(t)
		currentTokenSpec.idToken = h.signIDToken(h.baseClaims("user-sub-1", "another-nonce"))
		if rr := h.run(fs, browser); len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a wrong nonce completed: %d", rr.Code)
		}
	})

	t.Run("a resolver refusal is refused", func(t *testing.T) {
		h, rec, browser, fs := setup(t)
		h.resolveErr = &resolveDeniedError{}
		if rr := h.run(fs, browser); len(rec.calls) != 0 || rr.Code == http.StatusOK {
			t.Errorf("a refused identity completed a device flow: %d", rr.Code)
		}
	})

	t.Run("a device state with no hooks, and an unknown kind, are refused", func(t *testing.T) {
		h := newCallbackHarness(t)
		browser := signIn(t, h.a, h.resolveID, "")
		fs := deviceState(h, h.resolveID, flowKindDevice)
		currentTokenSpec = tokenResponseSpec{idToken: h.signIDToken(h.baseClaims("user-sub-1", fs.Nonce))}
		if rr := h.run(fs, browser); rr.Code == http.StatusOK || rr.Code == http.StatusFound && issuedSession(rr, h.a) != nil {
			t.Errorf("app sign-in off: the device state was served (%d)", rr.Code)
		}
		fs = deviceState(h, h.resolveID, "something-else")
		currentTokenSpec = tokenResponseSpec{idToken: h.signIDToken(h.baseClaims("user-sub-1", fs.Nonce))}
		rr := h.run(fs, browser)
		if issuedSession(rr, h.a) != nil || fakeOf(h.a).count() != 1 {
			t.Errorf("an unknown flow-state kind created a session or fell through to the login branch (rows %d)", fakeOf(h.a).count())
		}
	})

	t.Run("a login state still logs in and replaces", func(t *testing.T) {
		h, rec, browser, fs := setup(t)
		fs.Kind = flowKindLogin
		rr := h.run(fs, browser)
		if issuedSession(rr, h.a) == nil || len(rec.calls) != 0 {
			t.Errorf("the login branch is broken by the device branch: %d", rr.Code)
		}
	})
}

// ---- the per-request device check ----------------------------------------------------

func TestCheckDevice(t *testing.T) {
	a := testAuthenticator(t, true)
	a.cfg.RenewInterval = DefaultRenewInterval
	user := ulid.Make()
	cookie := signIn(t, a, user, "")
	row := fakeOf(a).rowFor(cookie.Value)
	req := httptest.NewRequest(http.MethodGet, "/jmap/session", nil)

	// A fresh device: served and touched.
	ref := row.ref
	ref.LastCheckedAt = time.Now()
	if _, outcome := a.CheckDevice(req, ref); outcome != DeviceOK {
		t.Fatalf("fresh: %v", outcome)
	}
	if fakeOf(a).touchCalls != 1 {
		t.Errorf("a served device was touched %d times, want 1", fakeOf(a).touchCalls)
	}
	// Unconfirmed past the outage allowance with no way to renew (no refresh
	// token): refused and ended as expired, and NOT touched.
	row.ref.LastCheckedAt = time.Now().Add(-13 * time.Hour) // the store's view, which a renewal reads
	ref = row.ref
	if _, outcome := a.CheckDevice(req, ref); outcome != DeviceRefused {
		t.Errorf("stale past the allowance: %v, want refused", outcome)
	}
	if row.revokedAs != revokeExpired {
		t.Errorf("the stale device was revoked as %q, want expired", row.revokedAs)
	}
	// RecheckDevice: within the allowance OK, past it unavailable, and it never
	// revokes for age.
	row2 := fakeOf(a).rowFor(signIn(t, a, user, "").Value)
	row2.ref.LastCheckedAt = time.Now().Add(-time.Hour)
	ref2 := row2.ref
	if got := a.RecheckDevice(context.Background(), ref2); got != DeviceRecheckOK {
		t.Errorf("recheck within the allowance: %v", got)
	}
	row2.ref.LastCheckedAt = time.Now().Add(-13 * time.Hour)
	ref2 = row2.ref
	if got := a.RecheckDevice(context.Background(), ref2); got != DeviceRecheckUnavailable {
		t.Errorf("recheck past the allowance: %v, want unavailable", got)
	}
	if row2.revokedAs != "" {
		t.Errorf("RecheckDevice revoked the device (%q): a refresh that cannot reach the provider must leave it alone", row2.revokedAs)
	}
}

func TestDeviceTouchOnly(t *testing.T) {
	a := testAuthenticator(t, true)
	check := DeviceTouchOnly(a.cfg.SessionStore, nil)
	req := httptest.NewRequest(http.MethodGet, "/jmap/session", nil)
	req.RemoteAddr = "192.0.2.4:1000"
	ref := SessionRef{ID: ulid.Make(), UserID: ulid.Make(), LastCheckedAt: time.Now().Add(-100 * 24 * time.Hour)}
	got, outcome := check(req, ref)
	if outcome != DeviceOK || got != ref {
		t.Errorf("dev-auth device check: %v %+v: never renewed, never aged out", outcome, got)
	}
	if fakeOf(a).touchCalls != 1 {
		t.Errorf("touches = %d, want 1", fakeOf(a).touchCalls)
	}
}

// A device is renewed against the provider exactly as a browser session is, on
// the access path (CheckDevice) and at a refresh (RecheckDevice): a confirmation
// stamps it, and a provider refusal revokes it and is reported.
func TestDeviceRenewalAgainstTheProvider(t *testing.T) {
	var refused []SessionRef
	hooks := DeviceHooks{Refused: func(_ context.Context, ref SessionRef) { refused = append(refused, ref) }}
	deviceRef := func(h *renewHarness) SessionRef {
		ref := h.row().ref
		ref.Kind = SessionKindApp
		return ref
	}
	req := httptest.NewRequest(http.MethodGet, "/jmap/session", nil)

	t.Run("a stale device is confirmed by a renewal on the access path", func(t *testing.T) {
		h := newRenewHarness(t)
		h.a.SetDeviceHooks(hooks)
		h.age(time.Hour)
		ref, outcome := h.a.CheckDevice(req, deviceRef(h))
		if outcome != DeviceOK || h.tokenHits() != 1 || time.Since(ref.LastCheckedAt) > time.Minute {
			t.Fatalf("outcome %v, provider hits %d, last checked %s ago", outcome, h.tokenHits(), time.Since(ref.LastCheckedAt))
		}
		// A fresh one makes no provider call.
		h.age(time.Minute)
		if _, outcome := h.a.CheckDevice(req, deviceRef(h)); outcome != DeviceOK || h.tokenHits() != 1 {
			t.Errorf("a fresh device: %v, provider hits %d", outcome, h.tokenHits())
		}
	})
	t.Run("a provider refusal revokes the device on the access path", func(t *testing.T) {
		h := newRenewHarness(t)
		refused = nil
		h.a.SetDeviceHooks(hooks)
		h.answer = oauthError(http.StatusBadRequest, "invalid_grant", "the user is gone")
		h.age(time.Hour)
		if _, outcome := h.a.CheckDevice(req, deviceRef(h)); outcome != DeviceRefused {
			t.Fatalf("outcome %v, want refused", outcome)
		}
		if h.row().revokedAs != revokeRefused || len(refused) != 1 {
			t.Errorf("revoked as %q, refusals reported %d, want refused and 1", h.row().revokedAs, len(refused))
		}
	})
	t.Run("a provider refusal revokes the device at a refresh too", func(t *testing.T) {
		h := newRenewHarness(t)
		refused = nil
		h.a.SetDeviceHooks(hooks)
		h.answer = oauthError(http.StatusBadRequest, "invalid_grant", "the user is gone")
		h.age(time.Hour)
		if got := h.a.RecheckDevice(context.Background(), deviceRef(h)); got != DeviceRecheckRefused {
			t.Fatalf("RecheckDevice = %v, want refused", got)
		}
		if h.row().revokedAs != revokeRefused || len(refused) != 1 {
			t.Errorf("revoked as %q, refusals reported %d", h.row().revokedAs, len(refused))
		}
	})
	t.Run("a refresh confirms a stale device", func(t *testing.T) {
		h := newRenewHarness(t)
		h.age(time.Hour)
		if got := h.a.RecheckDevice(context.Background(), deviceRef(h)); got != DeviceRecheckOK || h.tokenHits() != 1 {
			t.Errorf("RecheckDevice = %v with %d provider hits", got, h.tokenHits())
		}
	})
}

// A device bound to a key (ADR-062) is served only under the DPoP scheme and only
// when the proof check passes; an unbound one only as Bearer.
func TestBearerGateBoundDevice(t *testing.T) {
	r := newGateRig(t)
	devRef := SessionRef{ID: ulid.Make(), UserID: r.user, LastCheckedAt: time.Now(), DPoPJKT: strings.Repeat("A", 43)}
	hash := HashAPIToken(r.devToken)
	r.gate.ResolveDevice = func(_ context.Context, h [32]byte) (SessionRef, bool, error) { return devRef, h == hash, nil }
	var proofChecks atomic.Int32
	proofOK := true
	r.gate.CheckDPoP = func(_ *http.Request, ref SessionRef, token string) (bool, error) {
		proofChecks.Add(1)
		if ref.DPoPJKT != devRef.DPoPJKT || token != r.devToken {
			t.Errorf("CheckDPoP got key %q and token %q", ref.DPoPJKT, token)
		}
		return proofOK, nil
	}
	send := func(scheme string) *httptest.ResponseRecorder {
		r.reached = nil
		req := httptest.NewRequest("GET", "/jmap/session", nil)
		req.Header.Set("Authorization", scheme+" "+r.devToken)
		req.Header.Set("DPoP", "proof")
		rr := httptest.NewRecorder()
		r.gate.Wrap(r.next, r.session).ServeHTTP(rr, req)
		return rr
	}
	challenged := func(name string, rr *httptest.ResponseRecorder) {
		t.Helper()
		if rr.Code != 401 || !strings.HasPrefix(rr.Header().Get("WWW-Authenticate"), `DPoP `) || !strings.Contains(rr.Header().Get("WWW-Authenticate"), `algs="ES256"`) || r.reached != nil {
			t.Errorf("%s: %d %q (reached %v), want a 401 with the DPoP challenge", name, rr.Code, rr.Header().Get("WWW-Authenticate"), r.reached != nil)
		}
	}
	if rr := send("DPoP"); rr.Code != 200 || r.reached == nil || proofChecks.Load() != 1 {
		t.Fatalf("a bound token with a good proof: %d (proof checks %d)", rr.Code, proofChecks.Load())
	}
	if rr := send("dpop"); rr.Code != 200 {
		t.Errorf("the scheme is case-insensitive: %d", rr.Code)
	}
	challenged("Bearer for a bound token", send("Bearer"))
	proofOK = false
	rr := send("DPoP")
	challenged("a refused proof", rr)
	if !strings.Contains(rr.Header().Get("WWW-Authenticate"), `error="invalid_dpop_proof"`) {
		t.Errorf("a refused proof's challenge = %q", rr.Header().Get("WWW-Authenticate"))
	}
	// Fail closed: with no proof checker a bound device is never served.
	proofOK = true
	r.gate.CheckDPoP = nil
	challenged("a bound token with no checker installed", send("DPoP"))
	// A fault in the checker is a 503, never a 401 (a 401 reads as "signed out").
	r.gate.CheckDPoP = func(*http.Request, SessionRef, string) (bool, error) { return false, context.DeadlineExceeded }
	if rr := send("DPoP"); rr.Code != 503 {
		t.Errorf("a proof-check fault: %d, want 503", rr.Code)
	}
	// An unbound device under the DPoP scheme gets the plain Bearer refusal.
	devRef.DPoPJKT = ""
	rr = send("DPoP")
	if rr.Code != 401 || rr.Header().Get("WWW-Authenticate") != `Bearer realm="mailroom"` {
		t.Errorf("an unbound token under DPoP: %d %q", rr.Code, rr.Header().Get("WWW-Authenticate"))
	}
	if rr := send("Bearer"); rr.Code != 200 {
		t.Errorf("an unbound token as Bearer: %d", rr.Code)
	}
	// An API key under the DPoP scheme is no credential at all.
	req := httptest.NewRequest("GET", "/jmap/session", nil)
	req.Header.Set("Authorization", "DPoP "+r.keyToken)
	req.Header.Set("DPoP", "proof")
	rr = httptest.NewRecorder()
	r.gate.Wrap(r.next, r.session).ServeHTTP(rr, req)
	if rr.Code != 401 {
		t.Errorf("an API key under the DPoP scheme: %d", rr.Code)
	}
}
