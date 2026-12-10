// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"context"
	"strings"
	"testing"

	"mailroom/internal/store"
)

func TestParseAppClients(t *testing.T) {
	pin := RedirectsPin([]string{"https://apps.example.com/cb"})
	got, err := ParseAppClients([]string{" https://apps.example.com/ios.json ", "https://apps.example.com/android.json#sha256=" + strings.ToUpper(pin), ""})
	if err != nil || len(got) != 2 || got[0].PinSHA256 != "" || got[1].PinSHA256 != pin {
		t.Fatalf("ParseAppClients = %+v %v", got, err)
	}
	for name, bad := range map[string]string{
		"http":             "http://apps.example.com/ios.json",
		"no path":          "https://apps.example.com/",
		"a fragment":       "https://apps.example.com/ios.json#frag",
		"a short pin":      "https://apps.example.com/ios.json#sha256=abcd",
		"a non-hex pin":    "https://apps.example.com/ios.json#sha256=" + strings.Repeat("z", 64),
		"another fragment": "https://apps.example.com/ios.json#md5=" + strings.Repeat("a", 64),
		"dot segments":     "https://apps.example.com/a/../ios.json",
		"userinfo":         "https://u:p@apps.example.com/ios.json",
	} {
		if _, err := ParseAppClients([]string{bad}); err == nil {
			t.Errorf("%s: %q was accepted", name, bad)
		}
	}
	if _, err := ParseAppClients([]string{"https://apps.example.com/a.json", "https://apps.example.com/a.json"}); err == nil {
		t.Error("a duplicate entry was accepted")
	}
}

func TestRedirectsPinIsOrderIndependent(t *testing.T) {
	if RedirectsPin([]string{"b", "a"}) != RedirectsPin([]string{"a", "b"}) {
		t.Error("the pin depends on order")
	}
	if RedirectsPin([]string{"a", "b"}) == RedirectsPin([]string{"a", "b", "c"}) {
		t.Error("the pin ignores a new redirect URI")
	}
}

func TestValidateAppRedirectURI(t *testing.T) {
	const host = "apps.example.com"
	type c struct {
		uri    string
		custom bool
		ok     bool
	}
	for name, cases := range map[string][]c{
		"claimed https": {
			{"https://apps.example.com/cb", false, true},
			{"https://apps.example.com/a/b/cb", false, true},
			{"https://APPS.example.com/cb", false, true}, // host is case-insensitive
			{"https://apps.example.com/", false, false},
			{"https://apps.example.com", false, false},
			{"https://apps.example.com.evil.example/cb", false, false},
			{"https://evil.apps.example.com/cb", false, false},
			{"https://apps.example.com:8443/cb", false, false},
			{"https://u@apps.example.com/cb", false, false},
			{"https://apps.example.com/cb#x", false, false},
			{"http://apps.example.com/cb", false, false},
		},
		"loopback is never first-party": {
			{"http://127.0.0.1/cb", false, false}, {"http://127.0.0.1:8123/cb", true, false},
			{"http://localhost/cb", false, false}, {"http://[::1]/cb", true, false},
		},
		"private-use scheme": {
			{"com.example.apps:/oauth/callback", true, true},
			{"com.example.apps:/oauth/callback", false, false}, // not opted in
			{"com.example.apps:/x", true, true},
			{"com.example.apps://oauth/callback", true, false},      // a double slash
			{"com.example.apps://apps.example.com/cb", true, false}, // an authority
			{"com.example.apps:/oauth/callback?x=1", true, false},   // a query
			{"com.example.apps:/oauth/callback#f", true, false},     // a fragment
			{"com.example.apps:", true, false},                      // no path
			{"com.example.apps:oauth", true, false},                 // opaque
			{"org.example.apps:/oauth/callback", true, false},       // a different reversed host
			{"apps.example.com:/oauth/callback", true, false},       // the host unreversed
			{"COM.EXAMPLE.APPS:/oauth/callback", true, false},       // not lowercase
			{"com.example.apps.evil:/oauth/callback", true, false},
			{"myapp:/cb", true, false},
		},
		"junk": {
			{"", false, false}, {"/cb", false, false}, {"https://apps.example.com/c b", false, false},
			{"https://apps.example.com/c\\b", false, false}, {"javascript:alert(1)", true, false},
		},
	} {
		for _, k := range cases {
			if got := ValidateAppRedirectURI(k.uri, host, k.custom) == nil; got != k.ok {
				t.Errorf("%s: %q (custom opt-in %v) = %v, want %v", name, k.uri, k.custom, got, k.ok)
			}
		}
	}
	// Matching is byte for byte over the REGISTERED list.
	reg := []string{"https://apps.example.com/cb", "com.example.apps:/oauth/callback"}
	for presented, want := range map[string]bool{
		"https://apps.example.com/cb":      true,
		"com.example.apps:/oauth/callback": true,
		"https://apps.example.com/cb/":     false,
		"https://apps.example.com/cb?x=1":  false,
		"https://apps.example.com/other":   false,
	} {
		if got := MatchAppRedirectURI(reg, presented, host, true); got != want {
			t.Errorf("MatchAppRedirectURI(%q) = %v, want %v", presented, got, want)
		}
	}
	// The agent validator keeps refusing private-use schemes (ADR-050 unchanged).
	if ValidateRedirectURI("com.example.apps:/oauth/callback") == nil {
		t.Error("the agent redirect validator accepts a private-use scheme")
	}
	if !strings.HasPrefix(reversedHost("apps.example.com"), "com.example.apps") || reversedHost("Apps.Example.COM") != "com.example.apps" {
		t.Errorf("reversedHost = %q", reversedHost("Apps.Example.COM"))
	}
}

func TestParseAppDocument(t *testing.T) {
	const id = "https://apps.example.com/ios.json"
	ok := `{"client_id":"` + id + `","client_name":"Mailroom","application_type":"native","redirect_uris":["https://apps.example.com/cb"],"token_endpoint_auth_method":"none"}`
	d, err := parseAppDocument(id, []byte(ok), false)
	if err != nil || d.Name != "Mailroom" || d.ApplicationType != "native" {
		t.Fatalf("a valid document: %+v %v", d, err)
	}
	// token_endpoint_auth_method absent is fine.
	if _, err := parseAppDocument(id, []byte(strings.Replace(ok, `,"token_endpoint_auth_method":"none"`, "", 1)), false); err != nil {
		t.Errorf("an absent auth method: %v", err)
	}
	mutate := func(from, to string) []byte { return []byte(strings.Replace(ok, from, to, 1)) }
	for name, body := range map[string][]byte{
		"a different client_id":    mutate(`"client_id":"`+id+`"`, `"client_id":"https://apps.example.com/x.json"`),
		"not native":               mutate(`"native"`, `"web"`),
		"no application_type":      mutate(`"application_type":"native",`, ""),
		"a confidential client":    mutate(`"none"`, `"client_secret_basic"`),
		"no name":                  mutate(`"client_name":"Mailroom"`, `"client_name":""`),
		"a bidirectional name":     mutate(`"Mailroom"`, `"Mail\u202eroom"`),
		"no redirect URIs":         mutate(`["https://apps.example.com/cb"]`, `[]`),
		"another host":             mutate(`https://apps.example.com/cb`, `https://evil.example.com/cb`),
		"loopback":                 mutate(`https://apps.example.com/cb`, `http://127.0.0.1/cb`),
		"a private-use, no opt-in": mutate(`https://apps.example.com/cb`, `com.example.apps:/cb`),
		"not JSON":                 []byte(`<html>`),
	} {
		if _, err := parseAppDocument(id, body, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := parseAppDocument(id, mutate(`https://apps.example.com/cb`, `com.example.apps:/cb`), true); err != nil {
		t.Errorf("a private-use document for an opted-in client: %v", err)
	}
}

func TestCleanDeviceNameAndPlatform(t *testing.T) {
	for in, want := range map[string]string{
		"Test phone":                "Test phone",
		"":                          "Unnamed device",
		"   ":                       "Unnamed device",
		"a\u202eb\u200bc\x00d\x1be": "abcde",
		"<script>x</script>":        "<script>x</script>", // text: escaped when rendered, never interpreted
		strings.Repeat("é", 150):    strings.Repeat("é", 100),
		"bad\xffutf8":               "badutf8",
	} {
		if got := cleanDeviceName(in); got != want {
			t.Errorf("cleanDeviceName(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"iOS": "ios", " Android ": "android", "<b>": "other", "": "other", "plan9": "other"} {
		if got := cleanPlatform(in); got != want {
			t.Errorf("cleanPlatform(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidAttemptID(t *testing.T) {
	for in, want := range map[string]bool{"": false, "short": false, strings.Repeat("a", 15): false, strings.Repeat("a", 16): true,
		strings.Repeat("A1-_.~", 21) + "ab": true, strings.Repeat("a", 129): false, "attempt id with spaces ok?": false, "attempt/slash/0000000": false} {
		if got := validAttemptID(in); got != want {
			t.Errorf("validAttemptID(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestResourcesAreDistinct(t *testing.T) {
	s := &Server{resource: "https://mail.example.com/mcp", jmapResource: "https://mail.example.com/jmap"}
	for presented, want := range map[string][2]bool{
		"":                                  {true, true},
		"https://mail.example.com/mcp":      {true, false},
		"https://mail.example.com/mcp/":     {true, false},
		"https://mail.example.com/jmap":     {false, true},
		"https://MAIL.example.com/jmap/":    {false, true},
		"https://mail.example.com/jmapx":    {false, false},
		"https://mail.example.com/jmap?x=1": {false, false},
	} {
		if got := s.resourceMatches(presented); got != want[0] {
			t.Errorf("agent resource %q = %v, want %v", presented, got, want[0])
		}
		if got := s.jmapResourceMatches(presented); got != want[1] {
			t.Errorf("app resource %q = %v, want %v", presented, got, want[1])
		}
	}
}

func TestAppReturnDisplay(t *testing.T) {
	if got := appReturnDisplay("https://Apps.Example.com/cb", "https://apps.example.com/m.json"); got != "apps.example.com" {
		t.Errorf("claimed: %q", got)
	}
	if got := appReturnDisplay("com.example.apps:/oauth/cb", "https://apps.example.com/m.json"); got != "com.example.apps:" {
		t.Errorf("private-use: %q", got)
	}
}

func TestNewRefusesAppSignInWithoutASealer(t *testing.T) {
	clients, err := ParseAppClients([]string{"https://apps.example.com/m.json"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Issuer: "https://mail.example.com", Store: new(store.Store),
		Approve: func(context.Context, *store.UserTx, GrantApproval) (store.APIKey, string, error) {
			return store.APIKey{}, "", nil
		},
		App: AppConfig{Clients: clients}}
	if _, err := New(cfg); err == nil {
		t.Error("app sign-in was built with no sealer")
	}
	cfg.App = AppConfig{}
	if s, err := New(cfg); err != nil || s.AppEnabled() {
		t.Errorf("the zero App config: enabled=%v err=%v, want off", s != nil && s.AppEnabled(), err)
	}
}

func TestParseAppClientsDPoPRequired(t *testing.T) {
	pin := RedirectsPin([]string{"https://apps.example.com/cb"})
	got, err := ParseAppClients([]string{
		"https://apps.example.com/a.json",
		"https://apps.example.com/b.json#dpop=required",
		"https://apps.example.com/c.json#sha256=" + pin + "&dpop=required",
		"https://apps.example.com/d.json#dpop=required&sha256=" + pin,
		"https://apps.example.com/e.json#sha256=" + pin,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		req bool
		pin string
	}{{false, ""}, {true, ""}, {true, pin}, {true, pin}, {false, pin}}
	for i, w := range want {
		if got[i].DPoPRequired != w.req || got[i].PinSHA256 != w.pin {
			t.Errorf("entry %d = %+v, want required=%v pin=%q", i, got[i], w.req, w.pin)
		}
	}
	// A misspelt option must fail loudly: it would otherwise leave a published
	// build unconstrained without anyone noticing.
	for _, bad := range []string{"#dpop=requierd", "#dpop=required&dpop=required&x=1", "#dpop=", "#DPoP=required", "#sha256=" + pin + "&sha256=" + pin} {
		if _, err := ParseAppClients([]string{"https://apps.example.com/a.json" + bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
