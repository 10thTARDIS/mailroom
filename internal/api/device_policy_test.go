// SPDX-License-Identifier: AGPL-3.0-only

package api

// First-party app devices (ADR-061 sections 6 and 6a, section 8's "Audience and
// class" and "Device authority" controls). A device is not a key and not a
// browser, and nothing here may fall back to "no key policy means a session
// with a person's whole authority". Each layer has its own test, written to turn
// red when THAT layer alone is removed.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// deviceDecisionProblems is the walking check, over any table, so a test can
// prove it FAILS on a table with a hole.
func deviceDecisionProblems(methods map[string]bool, keys map[string]keyPolicy, devs map[string]deviceDecision) []string {
	var out []string
	for name := range methods {
		pol, ok := keys[name]
		if !ok {
			out = append(out, name+": no key line")
			continue
		}
		d, hasDev := devs[name]
		switch {
		case pol.sessionOnly || pol.notForKeys:
			if !hasDev {
				out = append(out, name+": a sessionOnly or notForKeys method with no device decision")
			} else if d.reason == "" {
				out = append(out, name+": a device decision with no reason")
			}
		case hasDev:
			out = append(out, name+": has a device decision but is reachable another way (dead line)")
		}
	}
	for name := range devs {
		if !methods[name] {
			out = append(out, name+": a device decision for a method that does not exist")
		}
	}
	sort.Strings(out)
	return out
}

func allMethodNames() map[string]bool {
	a := New(nil)
	all := map[string]bool{}
	for name := range a.methods {
		all[name] = true
	}
	for name := range methodCapabilities {
		all[name] = true
	}
	return all
}

// The walking test: every method that ADR-042 keeps from agents has an explicit
// device decision with a reason (ADR-061 section 6a), and the decisions are the
// ones the ADR lists.
func TestEveryDeviceDecisionIsExplicit(t *testing.T) {
	all := allMethodNames()
	if len(all) < 90 {
		t.Fatalf("only %d methods found: the walk is not looking at the dispatcher", len(all))
	}
	if p := deviceDecisionProblems(all, keyPolicies, devicePolicies); len(p) > 0 {
		t.Errorf("device decisions (device_policy.go) disagree with the scope table:\n%s", strings.Join(p, "\n"))
	}
	// The ADR's increment-1 allow list, exactly: every sessionOnly line outside it
	// is denied.
	allowSession := map[string]bool{
		"Account/get": true, "Account/query": true, "Account/changes": true, "Account/getHealth": true,
		"Activity/list": true, "UserKey/get": true, "SignedInDevice/get": true, "SignedInDevice/set": true,
		"Mailbox/set": true, "Rule/set": true, "Rule/apply": true, "Triage/set": true, "Triage/open": true,
		"Email/replyToInvite": true,
		// v2.1: a read receipt, sent only when a person presses Send.
		"MDN/send": true,
		// v2.2: a one-click unsubscribe, sent only when a person confirms (ADR-070).
		"Unsubscribe/check": true, "Unsubscribe/send": true, "Assist/get": true, "Assist/turnOff": true,
		"Assist/summarize": true, "Assist/findDates": true, "Assist/translate": true, "Assist/draftReplies": true, "Assist/improve": true, "Assist/search": true,
		// Added by the operator (Q122, 2026-12-12).
		"Account/syncNow": true, "Account/retryStuckChanges": true, "Account/dismissStuckChanges": true,
		"Account/retryImportFailures": true, "Account/dismissImportFailures": true,
	}
	for name, pol := range keyPolicies {
		if !pol.sessionOnly {
			continue
		}
		got, _ := deviceMayCall(name)
		if got != allowSession[name] {
			t.Errorf("sessionOnly %s: device allowed = %v, ADR-061 section 6a says %v", name, got, allowSession[name])
		}
	}
	for _, name := range []string{"ContactKey/get", "ContactKey/history", "RecipientKey/lookup", "OutOfOffice/get",
		"ServerFilters/get", "Blob/previewText", "MDN/parse"} {
		if ok, _ := deviceMayCall(name); !ok {
			t.Errorf("%s: the ADR's allow list names it, but a device is denied", name)
		}
	}
	// What the ADR denies in increment 1 by name.
	for _, name := range []string{"ApiKey/get", "ApiKey/set", "ApiKey/getEvents", "OAuthClient/get", "OAuthClient/set",
		"OAuthFamily/set", "PendingAction/set", "UserKey/generate", "UserKey/import", "UserKey/set", "UserKey/extend",
		"UserKey/revoke", "UserKey/export", "UserKey/replace", "ContactKey/decide", "ContactKey/import", "ContactKey/set",
		"Identity/set", "Account/set", "Account/oauthStart", "Account/oauthDisconnect", "OutOfOffice/set",
		"ServerFilters/set", "Email/releaseAttachment", "WebPushSubscription/get", "WebPushSubscription/set",
		"Setup/apply", "Setup/undo"} {
		if ok, _ := deviceMayCall(name); ok {
			t.Errorf("%s: the ADR denies it to a device in increment 1, but it is allowed", name)
		}
	}
}

// NEGATIVE CONTROL for the walking test: a table with a hole must be reported.
func TestDeviceWalkFailsOnAHole(t *testing.T) {
	all := allMethodNames()
	holey := map[string]deviceDecision{}
	for k, v := range devicePolicies {
		holey[k] = v
	}
	delete(holey, "ApiKey/set")
	holey["Core/echo"] = deviceAllow("a dead line")
	holey["Mailbox/set"] = deviceDecision{allow: true}
	holey["No/such"] = deviceAllow("x")
	p := strings.Join(deviceDecisionProblems(all, keyPolicies, holey), "\n")
	for _, want := range []string{"ApiKey/set: a sessionOnly", "Core/echo: has a device decision", "Mailbox/set: a device decision with no reason", "No/such"} {
		if !strings.Contains(p, want) {
			t.Errorf("the walk did not report %q:\n%s", want, p)
		}
	}
	// And a method with no decision is DENIED at runtime, not allowed.
	saved, had := devicePolicies["Rule/get"]
	delete(devicePolicies, "Rule/get")
	defer func() {
		if had {
			devicePolicies["Rule/get"] = saved
		}
	}()
	if ok, why := deviceMayCall("Rule/get"); ok {
		t.Errorf("a notForKeys method with no device decision was allowed (%s): the default must be deny", why)
	}
	if ok, _ := deviceMayCall("No/such"); ok {
		t.Error("an unknown method was allowed to a device")
	}
}

func deviceCtx(user ulid.ULID) context.Context {
	return auth.ContextWithDeviceForTest(context.Background(), auth.SessionRef{ID: ulid.Make(), UserID: user})
}

// invoke applies the device decision to every call: a denied method is
// browserRequired and its handler never runs; an allowed one runs; a deviceOnly
// one runs for a device; and the same denied method runs for a browser session.
func TestInvokeAppliesTheDeviceDecision(t *testing.T) {
	a := New(nil)
	user := ulid.Make()
	ran := 0
	fn := func(context.Context, ulid.ULID, json.RawMessage) (json.RawMessage, *MethodError) {
		ran++
		return json.RawMessage(`{}`), nil
	}
	dev, browser := deviceCtx(user), auth.ContextWithPrincipalForTest(
		auth.ContextWithSessionForTest(context.Background(), auth.SessionRef{ID: ulid.Make(), UserID: user}),
		auth.Principal{Kind: auth.PrincipalSession, UserID: user})
	for name, d := range devicePolicies {
		ran = 0
		_, mErr := a.invoke(dev, user, name, nil, fn)
		if d.allow {
			if mErr != nil || ran != 1 {
				t.Errorf("%s: allowed to a device but invoke gave %+v (ran %d)", name, mErr, ran)
			}
		} else {
			if mErr == nil || mErr.Type != errBrowserRequired || ran != 0 {
				t.Errorf("%s: denied to a device but invoke gave %+v (ran %d), want browserRequired", name, mErr, ran)
			}
			// The browser session does it.
			ran = 0
			if _, mErr := a.invoke(browser, user, name, nil, fn); mErr != nil || ran != 1 {
				t.Errorf("%s: the browser session was refused (%+v)", name, mErr)
			}
		}
	}
	// An ordinary key-reachable method is open to a device.
	if _, mErr := a.invoke(dev, user, "Core/echo", nil, fn); mErr != nil {
		t.Errorf("Core/echo by a device: %+v", mErr)
	}
	// deviceOnly: a device yes, a browser session no.
	ran = 0
	if _, mErr := a.invoke(dev, user, "AppDevice/get", nil, fn); mErr != nil || ran != 1 {
		t.Errorf("AppDevice/get by a device: %+v", mErr)
	}
	ran = 0
	if _, mErr := a.invoke(browser, user, "AppDevice/get", nil, fn); mErr == nil || mErr.Type != errForbidden || ran != 0 {
		t.Errorf("AppDevice/get by a browser session: %+v (ran %d), want forbidden", mErr, ran)
	}
	// A key and an OAuth agent token: no key line, so forbidden and audited (the
	// store is nil here: the refusal comes first).
	keyCtx := withPrincipal(auth.ContextWithKeyForTest(context.Background(), user, ulid.Make()),
		newPrincipal(store.APIKey{ID: ulid.Make(), Scopes: allScopes}, ""))
	ran = 0
	if _, mErr := a.invoke(keyCtx, user, "AppDevice/get", nil, fn); mErr == nil || mErr.Type != errForbidden || ran != 0 {
		t.Errorf("AppDevice/get by a key: %+v (ran %d), want forbidden", mErr, ran)
	}
	// A context whose principal contradicts itself, and one that is a key with an
	// app session, are refused whatever the method is.
	mixed := withPrincipal(auth.ContextWithKeyForTest(deviceCtx(user), user, ulid.Make()), newPrincipal(store.APIKey{ID: ulid.Make()}, ""))
	if _, mErr := a.invoke(mixed, user, "Core/echo", nil, fn); mErr == nil {
		t.Error("a request carrying both a key and an app session was served")
	}
	bad := auth.ContextWithPrincipalForTest(context.Background(), auth.Principal{Kind: auth.PrincipalAPIKey})
	ctxUser := auth.ContextWithPrincipalForTest(auth.ContextWithDeviceForTest(context.Background(), auth.SessionRef{ID: ulid.Make(), UserID: user}),
		auth.Principal{Kind: auth.PrincipalSession})
	for _, c := range []context.Context{bad, ctxUser} {
		if _, mErr := a.invoke(c, user, "Core/echo", nil, fn); mErr == nil {
			t.Error("a request with a contradictory principal was served")
		}
	}
}

// The method-level guards refuse a device by themselves, so removing the check in
// invoke alone does not open them (ADR-061 section 8).
func TestMethodLevelGuardsRefuseADeviceOnTheirOwn(t *testing.T) {
	a := New(nil)
	user := ulid.Make()
	dev := deviceCtx(user)
	for _, name := range []string{"ApiKey/get", "ApiKey/set", "ApiKey/getEvents", "OAuthClient/get", "OAuthClient/set", "OAuthFamily/set"} {
		if mErr := sessionOnlyGuard(dev, name); mErr == nil || mErr.Type != errBrowserRequired {
			t.Errorf("sessionOnlyGuard(%s) for a device = %+v, want browserRequired", name, mErr)
		}
	}
	if mErr := sessionOnlyGuard(dev, "Activity/list"); mErr != nil {
		t.Errorf("sessionOnlyGuard(Activity/list) refused a device the ADR allows: %+v", mErr)
	}
	// Control: the browser session passes every guard.
	browser := auth.ContextWithPrincipalForTest(context.Background(), auth.Principal{Kind: auth.PrincipalSession, UserID: user})
	for _, name := range []string{"ApiKey/get", "OAuthFamily/set", "Activity/list"} {
		if mErr := sessionOnlyGuard(browser, name); mErr != nil {
			t.Errorf("sessionOnlyGuard(%s) refused a browser session: %+v", name, mErr)
		}
	}
	// PendingAction/set (approving an agent's held send or delete) reached
	// directly, as the approved-hold path does.
	if _, mErr := a.pendingSet(dev, user, []byte(`{}`)); mErr == nil || mErr.Type != errBrowserRequired {
		t.Errorf("pendingSet by a device = %+v, want browserRequired", mErr)
	}
	for name, call := range map[string]func() *MethodError{
		"Account/oauthStart":      func() *MethodError { _, e := a.accountOAuthStart(dev, user, []byte(`{}`)); return e },
		"Account/oauthDisconnect": func() *MethodError { _, e := a.accountOAuthDisconnect(dev, user, []byte(`{}`)); return e },
	} {
		if mErr := call(); mErr == nil || mErr.Type != errBrowserRequired {
			t.Errorf("%s by a device = %+v, want browserRequired", name, mErr)
		}
	}
}

// A device is not a key: invoke refuses the combination, and keyPolicyGate (which
// loads a key's policy) is not what admits a device.
func TestADeviceIsNotAKey(t *testing.T) {
	user := ulid.Make()
	ctx := deviceCtx(user)
	if _, isKey := auth.APIKeyIDFromContext(ctx); isKey {
		t.Fatal("a device context carries a key id")
	}
	if principalFrom(ctx) != nil {
		t.Fatal("a device context carries a key policy")
	}
	if pr := auth.PrincipalFromContext(ctx); pr.Kind != auth.PrincipalAppDevice || pr.Session.Kind != auth.SessionKindApp {
		t.Fatalf("principal = %+v", pr)
	}
}

// ---- the bearer gate and the principal gate in front of the real handler -------

func deviceGateFor(t *testing.T, user ulid.ULID, mutate func(*auth.BearerGate)) (token string, h http.Handler) {
	t.Helper()
	tok, hash, err := auth.NewDeviceToken(auth.DeviceAccessPrefix)
	if err != nil {
		t.Fatal(err)
	}
	gate := &auth.BearerGate{
		Resolve: func(context.Context, [32]byte) (ulid.ULID, ulid.ULID, bool, error) {
			return ulid.ULID{}, ulid.ULID{}, false, nil
		},
		ResolveDevice: func(_ context.Context, h [32]byte) (auth.SessionRef, bool, error) {
			return auth.SessionRef{ID: ulid.MustParse("01J00000000000000000000001"), UserID: user, Kind: auth.SessionKindApp}, h == hash, nil
		},
		DevicePathAllowed: DevicePathAllowed,
	}
	if mutate != nil {
		mutate(gate)
	}
	return tok, gate.Wrap(New(nil).Handler(), http.NotFoundHandler())
}

func doDevice(h http.Handler, tok, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// A live mrd_ token on /mcp is refused, once per layer: the bearer gate's route
// predicate (401), then the principal gate (401), then the MCP handler (403, by
// name), then the bridge. Each assertion is written so that removing ONLY that
// layer changes the answer (the probe table of the delegate's report).
func TestDeviceTokenOnMCPIsRefusedByEveryLayer(t *testing.T) {
	user := ulid.Make()
	tok, h := deviceGateFor(t, user, nil)
	// All three in place: the gate's 401.
	if w := doDevice(h, tok, http.MethodPost, "/mcp", `{}`); w.Code != http.StatusUnauthorized {
		t.Errorf("mrd_ on /mcp = %d, want the bearer gate's 401", w.Code)
	}
	// The bearer gate's predicate removed (it allows /mcp): the principal gate
	// still answers 401 (not 403 from the handler, not a served request).
	tok2, h2 := deviceGateFor(t, user, func(g *auth.BearerGate) {
		g.DevicePathAllowed = func(r *http.Request) bool { return DevicePathAllowed(r) || r.URL.Path == MCPPath }
	})
	if w := doDevice(h2, tok2, http.MethodPost, "/mcp", `{}`); w.Code != http.StatusUnauthorized {
		t.Errorf("with the gate's predicate widened, mrd_ on /mcp = %d, want the PRINCIPAL gate's 401", w.Code)
	}
	// The MCP handler by itself (no gate, no principal gate): 403, by name.
	a := New(nil)
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	r = r.WithContext(deviceCtx(user))
	w := httptest.NewRecorder()
	a.mcpHandler().ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "device token") {
		t.Errorf("the MCP handler by itself: %d %q, want 403 naming the device token", w.Code, w.Body.String())
	}
	// And the bridge, called directly.
	if _, err := (mcpBridge{a}).Call(deviceCtx(user), nil); err != errMCPDevice {
		t.Errorf("mcpBridge.Call by a device = %v, want errMCPDevice", err)
	}
}

// A device is served on the routes an app needs, and refused (the gate's uniform
// 401) everywhere else, whatever else the request carries.
func TestDevicePathPredicate(t *testing.T) {
	user := ulid.Make()
	tok, h := deviceGateFor(t, user, nil)
	for _, c := range []struct {
		method, path string
		ok           bool
	}{
		{"POST", "/jmap", true}, {"GET", "/jmap/session", true}, {"GET", "/.well-known/jmap", true},
		{"GET", "/jmap/download/a/b/c", true}, {"POST", "/jmap/upload/a/", true}, {"GET", "/jmap/preview/a/b/c", true},
		{"GET", "/jmap/proxy/a/b/c", true}, {"GET", "/jmap/eventsource/?types=*", true},
		{"POST", "/mcp", false}, {"GET", "/mcp", false}, {"DELETE", "/mcp", false},
		{"GET", "/oauth/authorize", false}, {"POST", "/oauth/consent", false}, {"GET", "/auth/logout", false},
		{"POST", "/oauth/token", false}, {"GET", "/", false}, {"GET", "/jmap", false}, {"POST", "/jmap/session", false},
		{"GET", "/jmap/download", false}, {"POST", "/jmap/download/a/b/c", false},
	} {
		got := DevicePathAllowed(httptest.NewRequest(c.method, c.path, nil))
		if got != c.ok {
			t.Errorf("DevicePathAllowed(%s %s) = %v, want %v", c.method, c.path, got, c.ok)
		}
	}
	// Served: Core/echo through the real handler.
	w := doDevice(h, tok, http.MethodPost, "/jmap", `{"using":["urn:ietf:params:jmap:core"],"methodCalls":[["Core/echo",{"x":1},"0"]]}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"x":1`) {
		t.Fatalf("a device calling Core/echo: %d %q", w.Code, w.Body.String())
	}
	// A denied method answers browserRequired in the JMAP response.
	w = doDevice(h, tok, http.MethodPost, "/jmap", `{"using":["urn:ietf:params:jmap:core","`+methodCapabilities["ApiKey/get"]+`"],"methodCalls":[["ApiKey/get",{},"0"]]}`)
	if !strings.Contains(w.Body.String(), "browserRequired") && !strings.Contains(w.Body.String(), "unknownMethod") {
		t.Errorf("ApiKey/get by a device: %d %q", w.Code, w.Body.String())
	}
	// A token in a query string is not read: the request is unauthenticated (the
	// fall-through handler answers, not the device path).
	r := httptest.NewRequest(http.MethodPost, "/jmap?access_token="+tok, strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotFound { // the sessionGated stand-in
		t.Errorf("access_token in the query: %d, want the unauthenticated fall-through (404 stand-in)", rec.Code)
	}
}

// The principal gate: a device off its list, a contradictory context and an
// unknown kind are refused with the uniform 401; sessions and keys pass.
func TestPrincipalGate(t *testing.T) {
	a := New(nil)
	user := ulid.Make()
	served := 0
	h := a.principalGate(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
	try := func(ctx context.Context, path string) int {
		r := httptest.NewRequest(http.MethodPost, path, nil).WithContext(ctx)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	session := auth.ContextWithPrincipalForTest(auth.ContextWithSessionForTest(context.Background(),
		auth.SessionRef{ID: ulid.Make(), UserID: user}), auth.Principal{Kind: auth.PrincipalSession, UserID: user})
	if c := try(session, "/jmap"); c != http.StatusOK || served != 1 {
		t.Errorf("a session: %d (served %d)", c, served)
	}
	if c := try(deviceCtx(user), "/jmap"); c != http.StatusOK {
		t.Errorf("a device on /jmap: %d", c)
	}
	served = 0
	for _, path := range []string{"/mcp", "/oauth/consent", "/jmap/nope"} {
		if c := try(deviceCtx(user), path); c != http.StatusUnauthorized {
			t.Errorf("a device on %s: %d, want 401", path, c)
		}
	}
	if c := try(auth.ContextWithKeyForTest(deviceCtx(user), user, ulid.Make()), "/jmap"); c != http.StatusUnauthorized {
		t.Errorf("a key AND an app session: %d, want 401", c)
	}
	unknown := auth.ContextWithPrincipalForTest(deviceCtx(user), auth.Principal{Kind: auth.PrincipalUnknown})
	if c := try(unknown, "/jmap"); c != http.StatusUnauthorized {
		t.Errorf("an unknown principal: %d, want 401", c)
	}
	if served != 0 {
		t.Errorf("the gate let %d refused requests through", served)
	}
	// Anonymous (no user): the handlers' own 401 applies, not this gate's.
	if c := try(context.Background(), "/jmap"); c != http.StatusOK {
		t.Errorf("no user: %d, want pass-through", c)
	}
}

func TestRateLimiterGivesADeviceItsOwnBucket(t *testing.T) {
	rl := NewRateLimiter(RateLimitConfig{PerSecond: 0.001, Burst: 3})
	user := ulid.Make()
	dev1, dev2 := ulid.Make(), ulid.Make()
	for i := 0; i < 3; i++ {
		if ok, _ := rl.AllowDevice(user, dev1); !ok {
			t.Fatalf("device 1 refused at %d", i)
		}
	}
	if ok, _ := rl.AllowDevice(user, dev1); ok {
		t.Error("device 1 was not limited")
	}
	if ok, _ := rl.AllowDevice(user, dev2); !ok {
		t.Error("device 2 spent device 1's bucket")
	}
	if ok, _ := rl.Allow(user); !ok {
		t.Error("the browser session spent a device's bucket")
	}
	// Through the middleware: a device's requests are counted against its session.
	var served int
	h := rl.middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { served++ }))
	ctx := deviceCtx(user)
	pr := auth.PrincipalFromContext(ctx)
	for i := 0; i < 5; i++ {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/jmap/session", nil).WithContext(ctx))
	}
	if served != 3 {
		t.Errorf("a device was served %d times through the middleware, want its 3-token burst", served)
	}
	if ok, _ := rl.Allow(user); !ok {
		t.Error("the device's requests spent the user's session bucket")
	}
	_ = pr
}

// The dispatcher is the only way into a method: no registered method handler
// calls another registered method's function directly. The one place that runs a
// method as another principal, the approved-hold path, goes through
// a.methods[...] and runKeyCall under the key's own principal, and is invisible
// to this search by design (ADR-061 section 6).
func TestNoMethodHandlerCallsAnotherDirectly(t *testing.T) {
	src, err := os.ReadFile("service.go")
	if err != nil {
		t.Fatal(err)
	}
	reg := regexp.MustCompile(`"[A-Za-z]+/[A-Za-z]+":\s+a\.([A-Za-z0-9_]+),`)
	handlers := map[string]bool{}
	for _, m := range reg.FindAllStringSubmatch(string(src), -1) {
		handlers[m[1]] = true
	}
	if len(handlers) < 90 {
		t.Fatalf("found %d registered handlers: the search is not looking at the registration", len(handlers))
	}
	files, _ := filepath.Glob("*.go")
	var found []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "//") {
				continue
			}
			for h := range handlers {
				if strings.Contains(line, "a."+h+"(") && !strings.HasPrefix(trim, "func ") {
					found = append(found, f+":"+itoa(i+1)+": "+trim)
				}
			}
		}
	}
	if len(found) > 0 {
		t.Errorf("a registered method handler is called directly, bypassing invoke and its principal and device decisions:\n%s",
			strings.Join(found, "\n"))
	}
	// NEGATIVE CONTROL: the search does see a direct call.
	if !strings.Contains("x := a.apiKeyGet(ctx, u, args)", "a.apiKeyGet(") || !handlers["apiKeyGet"] {
		t.Error("the control line is not recognised: the search cannot see a direct call")
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Every handler-level check of the caller's principal is listed. A new
// principalFrom call site is a new place that must apply the device decision (or
// is only about keys); this fails until a person has looked and updated the list.
func TestPrincipalFromCallSitesAreReviewed(t *testing.T) {
	reviewed := map[string]int{
		// Key-only behavior (restrictions, paging, key-specific refusals): a
		// device acts as a session here, which is the intent.
		"changes.go": 1, "contact.go": 3, "decrypt.go": 1, "email.go": 10, "label.go": 1, "mailbox.go": 1,
		// session.go: the restricted key's name, isReadOnly, disposable addresses, calendars, webhooks, and AI help, which a key
		// never sees and a device does.
		"session.go": 6, "submission.go": 2, "agent_restrict.go": 2,
		// Contact photos are for a person and their app (ADR-072 section 5).
		"contact_create.go": 1, "contact_photo.go": 2,
		// quoteOf is refused to every key; a device acts as a session (#456).
		"quote.go": 1,
		// A search by contact group is refused to keys, as groups are (ADR-079); a
		// device may read them.
		"search.go": 1,
		// guardLinks is ignored for a key: an agent always reads real hrefs (#318).
		"link_findings.go": 1,
		// Session-only guards, each paired with deviceGuard / sessionOnlyGuard.
		"account_oauth.go": 2, "agent_keys.go": 1, "agent_pending.go": 3, "triage_open.go": 1,
		// The gate itself and the bridge.
		"agent_gate.go": 1, "mcp_bridge.go": 1,
	}
	files, _ := filepath.Glob("*.go")
	got := map[string]int{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, line := range strings.Split(string(b), "\n") {
			if t := strings.TrimSpace(line); !strings.HasPrefix(t, "//") && strings.Contains(line, "principalFrom(") && !strings.HasPrefix(t, "func ") {
				got[f]++
			}
		}
	}
	for f, n := range got {
		if reviewed[f] != n {
			t.Errorf("%s has %d principalFrom call(s), reviewed %d: apply the device decision (deviceGuard) where it guards session-only authority, then update this list", f, n, reviewed[f])
		}
	}
	for f, n := range reviewed {
		if got[f] != n {
			t.Errorf("%s: reviewed %d principalFrom call(s) but found %d", f, n, got[f])
		}
	}
}

func TestDeviceBucketsAreFreed(t *testing.T) {
	rl := NewRateLimiter(RateLimitConfig{PerSecond: 1, Burst: 3})
	now := time.Now()
	rl.now = func() time.Time { return now }
	user := ulid.Make()
	signedOut, idle, live := ulid.Make(), ulid.Make(), ulid.Make()
	for _, d := range []ulid.ULID{signedOut, idle, live} {
		rl.AllowDevice(user, d)
	}
	rl.Allow(user) // the session bucket is never a device bucket
	if len(rl.buckets) != 4 {
		t.Fatalf("buckets = %d", len(rl.buckets))
	}
	rl.ForgetDevice(user, signedOut)
	if len(rl.buckets) != 3 {
		t.Errorf("ForgetDevice left %d buckets, want 3", len(rl.buckets))
	}
	// An hour later only one device is used; the idle one is evicted, the session
	// bucket stays.
	now = now.Add(2 * time.Hour)
	rl.AllowDevice(user, live)
	if _, ok := rl.buckets[bucketKey{user: user, device: idle}]; ok {
		t.Error("an idle device bucket was kept")
	}
	if _, ok := rl.buckets[bucketKey{user: user, device: live}]; !ok {
		t.Error("the live device's bucket was evicted")
	}
	if _, ok := rl.buckets[bucketKey{user: user}]; !ok {
		t.Error("the session bucket was evicted")
	}
}

// The grep above sees a direct CALL. This sees the two other ways to reach a
// handler without invoke: a method VALUE (a.apiKeyGet passed around or stored)
// and dispatch through the methods map. Each use outside the registration is
// listed; the one place that runs a method as another principal, the
// approved-hold path, does so through runKeyCall under the key's own principal,
// which re-applies the key's whole policy (a device is never that principal).
func TestMethodsAreReachedOnlyThroughInvoke(t *testing.T) {
	src, err := os.ReadFile("service.go")
	if err != nil {
		t.Fatal(err)
	}
	reg := regexp.MustCompile(`"[A-Za-z]+/[A-Za-z]+":\s+a\.([A-Za-z0-9_]+),`)
	handlers := map[string]bool{}
	for _, m := range reg.FindAllStringSubmatch(string(src), -1) {
		handlers[m[1]] = true
	}
	valueRe := map[string]*regexp.Regexp{}
	for h := range handlers {
		valueRe[h] = regexp.MustCompile(`\ba\.` + h + `\b`)
	}
	files, _ := filepath.Glob("*.go")
	mapUse := map[string]int{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "//") || strings.HasPrefix(trim, "func ") || reg.MatchString(line) {
				continue
			}
			for h := range handlers {
				if valueRe[h].MatchString(line) {
					t.Errorf("%s:%d uses handler %s outside its registration (a method value or a call): %s", f, i+1, h, trim)
				}
			}
			if strings.Contains(line, "a.methods[") {
				mapUse[f]++
				if f == "agent_pending.go" {
					// The approved-hold path: the very next statements run the method
					// through runKeyCall under the key's principal.
					rest := strings.Join(lines[i:min(i+30, len(lines))], "\n")
					if !strings.Contains(rest, "a.runKeyCall(") {
						t.Errorf("agent_pending.go:%d dispatches through the methods map without runKeyCall nearby", i+1)
					}
				}
			}
		}
	}
	want := map[string]int{"request.go": 2, "agent_pending.go": 1, "search.go": 2}
	for f, n := range mapUse {
		if want[f] != n {
			t.Errorf("%s uses a.methods[...] %d time(s), reviewed %d: dispatch must go through invoke (or runKeyCall under a key's principal); update this list deliberately", f, n, want[f])
		}
	}
	for f, n := range want {
		if mapUse[f] != n {
			t.Errorf("%s: reviewed %d use(s) of a.methods[...], found %d", f, n, mapUse[f])
		}
	}
}

// Every method denied to a device that carries state (credentials, forwards,
// identities, keys, quarantine, push registrations) refuses a device in its OWN
// handler, so removing invoke's decision alone does not open it. The handler is
// called directly, as a path that skipped invoke would.
func TestDeniedMethodsRefuseADeviceInTheirOwnHandler(t *testing.T) {
	a := New(nil)
	user := ulid.Make()
	dev := deviceCtx(user)
	for _, name := range []string{"Identity/set", "ServerFilters/set", "OutOfOffice/set", "UserKey/generate", "UserKey/import",
		"UserKey/set", "UserKey/extend", "UserKey/revoke", "UserKey/export", "UserKey/replace", "Email/releaseAttachment",
		"Setup/apply", "Setup/undo", "WebPushSubscription/get", "WebPushSubscription/set", "ContactKey/decide",
		"ContactKey/import", "ContactKey/set", "ContactKey/refresh", "Account/set", "RemoteAllow/set"} {
		if ok, _ := deviceMayCall(name); ok {
			t.Errorf("%s is not denied to a device", name)
		}
		fn, ok := a.methods[name]
		if !ok {
			t.Errorf("%s is not registered", name)
			continue
		}
		if _, mErr := fn(dev, user, []byte(`{}`)); mErr == nil || mErr.Type != errBrowserRequired {
			t.Errorf("%s: its handler gave a device %+v, want browserRequired", name, mErr)
		}
	}
}

// A device may not set the three Contact/set markers a key may not (blocking is a
// delete by proxy that outlives the device); the rest of a contact stays editable.
// The check runs before any store access, so a nil transaction proves it.
func TestDeviceMayNotSetContactMarkers(t *testing.T) {
	dev := deviceCtx(ulid.Make())
	for _, key := range []string{"isBlocked", "blockDestination", "isVip"} {
		serr := updateContactMarkers(dev, nil, "01J00000000000000000000001", []byte(`{"`+key+`":true}`))
		if serr == nil || serr.Type != setForbidden || len(serr.Properties) != 1 || serr.Properties[0] != key {
			t.Errorf("%s by a device: %+v, want forbidden", key, serr)
		}
	}
	// Control: the guard is about the principal. A session reaches the store (and
	// here a nil transaction), so it is not stopped at the guard.
	defer func() {
		if recover() == nil {
			t.Error("a session was stopped at the device guard (it should have reached the store)")
		}
	}()
	browser := auth.ContextWithPrincipalForTest(context.Background(), auth.Principal{Kind: auth.PrincipalSession})
	updateContactMarkers(browser, nil, "01J00000000000000000000001", []byte(`{"isBlocked":true}`))
}

// The implicit decisions are exactly the key-reachable (and deviceOnly) lines:
// the methods with NO line in devicePolicies are those and only those, so a
// method that is sessionOnly or notForKeys can never be allowed by omission.
func TestImplicitDeviceAllowIsExactlyTheKeyReachableSet(t *testing.T) {
	implicit := map[string]bool{}
	for name := range allMethodNames() {
		if _, ok := devicePolicies[name]; !ok {
			implicit[name] = true
		}
	}
	for name := range allMethodNames() {
		pol := keyPolicies[name]
		want := pol.keyReachable() || pol.deviceOnly
		if implicit[name] != want {
			t.Errorf("%s: implicitly decided = %v, key-reachable or deviceOnly = %v", name, implicit[name], want)
		}
		if allowed, _ := deviceMayCall(name); implicit[name] && !allowed {
			t.Errorf("%s: an implicit method is denied to a device", name)
		}
	}
}

// A device may not merge or separate contacts: either can carry a block or VIP
// marker onto another address, which TestDeviceMayNotSetContactMarkers refuses
// when set directly (automated review finding on the merge/separate side door).
func TestDeviceMayNotMergeOrSeparateContacts(t *testing.T) {
	dev := deviceCtx(ulid.Make())
	a := &API{}
	for _, tc := range []struct {
		method string
		call   func() *MethodError
	}{
		{"Contact/merge", func() *MethodError { _, e := a.contactMerge(dev, ulid.Make(), []byte(`{}`)); return e }},
		{"Contact/separate", func() *MethodError { _, e := a.contactSeparate(dev, ulid.Make(), []byte(`{}`)); return e }},
	} {
		if ok, _ := deviceMayCall(tc.method); ok {
			t.Errorf("%s: the device policy allows it", tc.method)
		}
		if e := tc.call(); e == nil || e.Type != browserRequired(tc.method).Type {
			t.Errorf("%s in its own handler: %+v, want browserRequired", tc.method, e)
		}
	}
}
