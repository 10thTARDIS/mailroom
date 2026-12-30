// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// The stand-ins below answer as each service's documentation says. Nobody has checked them
// against a real account yet.

// standIn answers every host with h, and keeps what was asked.
type standIn struct {
	h    http.Handler
	seen []string // "METHOD https://host/path"
	last *http.Request
	body string
	err  error
}

func (s *standIn) Do(r *http.Request) (*http.Response, error) {
	s.seen = append(s.seen, r.Method+" "+r.URL.String())
	s.last = r
	if r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		s.body = string(b)
		r.Body = io.NopCloser(strings.NewReader(s.body))
	}
	if s.err != nil {
		return nil, s.err
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func answer(w http.ResponseWriter, status int, body string) {
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func open(t *testing.T, s Settings, h http.Handler) (Service, *standIn) {
	t.Helper()
	in := &standIn{h: h}
	if s.Key == "" {
		s.Key = "k3y"
	}
	svc, err := New(s, in)
	if err != nil {
		t.Fatal(err)
	}
	return svc, in
}

var ctx = context.Background()

func TestSimpleLogin(t *testing.T) {
	enabled := true
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/user_info", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, `{"name":"x"}`) })
	mux.HandleFunc("POST /api/alias/random/new", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 201, `{"id":42,"email":"Tidy.Fox@alias.example.com","enabled":true}`)
	})
	mux.HandleFunc("POST /api/aliases/42/toggle", func(w http.ResponseWriter, _ *http.Request) {
		enabled = !enabled
		answer(w, 200, fmt.Sprintf(`{"enabled":%v}`, enabled))
	})
	mux.HandleFunc("DELETE /api/aliases/42", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, `{"deleted":true}`) })
	mux.HandleFunc("POST /api/aliases/42/contacts", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 200, `{"id":1,"reverse_alias":"\"x\" <ra+1@relay.example.com>","reverse_alias_address":"ra+1@relay.example.com","existed":true}`)
	})
	s, in := open(t, Settings{Kind: SimpleLogin}, mux)
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if got := in.last.Header["Authentication"]; len(got) != 1 || got[0] != "k3y" {
		t.Errorf("Authentication = %q", got)
	}
	a, err := s.Create(ctx, Request{Note: "Garden shop"})
	if err != nil || a != (Address{ID: "42", Email: "tidy.fox@alias.example.com"}) || in.body != `{"note":"Garden shop"}` {
		t.Fatalf("%+v %v %s", a, err, in.body)
	}
	// It can only switch, so each wish has to hold from either state.
	for _, on := range []bool{true, false, false, true} {
		if err := s.SetEnabled(ctx, a, on); err != nil || enabled != on {
			t.Errorf("SetEnabled(%v): %v, now %v", on, err, enabled)
		}
	}
	if to, err := s.Relay(ctx, a, "hello@store.example"); err != nil || to != "ra+1@relay.example.com" || in.body != `{"contact":"hello@store.example"}` {
		t.Errorf("%q %v %s", to, err, in.body)
	}
	if err := s.Delete(ctx, a); err != nil {
		t.Error(err)
	}
	if err := s.Delete(ctx, Address{ID: "43"}); err != nil {
		t.Errorf("one that is gone: %v", err)
	}
	if err := s.SetEnabled(ctx, Address{ID: "43"}, true); !errors.Is(err, ErrGone) {
		t.Errorf("turning on one that is gone: %v", err)
	}
	for _, u := range in.seen {
		if !strings.Contains(u, " https://app.simplelogin.io/api/") {
			t.Errorf("asked %s", u)
		}
	}
}

func TestAddy(t *testing.T) {
	state := ""
	mux := http.NewServeMux()
	mux.HandleFunc("GET /mail/api/v1/account-details", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, `{"data":{}}`) })
	mux.HandleFunc("GET /mail/api/v1/domain-options", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 200, `{"data":["a.example","b.example"],"defaultAliasDomain":"b.example","defaultAliasFormat":"random_words"}`)
	})
	mux.HandleFunc("POST /mail/api/v1/aliases", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 201, `{"data":{"id":"50c9","email":"tidy.fox@b.example"}}`)
	})
	mux.HandleFunc("POST /mail/api/v1/active-aliases", func(w http.ResponseWriter, _ *http.Request) { state = "on"; answer(w, 200, `{}`) })
	mux.HandleFunc("DELETE /mail/api/v1/active-aliases/50c9", func(w http.ResponseWriter, _ *http.Request) { state = "off"; answer(w, 204, "") })
	mux.HandleFunc("DELETE /mail/api/v1/aliases/50c9", func(w http.ResponseWriter, _ *http.Request) { answer(w, 204, "") })
	s, in := open(t, Settings{Kind: Addy, URL: "https://own.example/mail/"}, mux)
	if err := s.Check(ctx); err != nil || in.last.Header.Get("Authorization") != "Bearer k3y" {
		t.Fatal(err, in.last.Header)
	}
	a, err := s.Create(ctx, Request{Note: "Shop"})
	if err != nil || a != (Address{ID: "50c9", Email: "tidy.fox@b.example"}) || in.body != `{"description":"Shop","domain":"b.example","format":"random_words"}` {
		t.Fatalf("%+v %v %s", a, err, in.body)
	}
	if err := s.SetEnabled(ctx, a, false); err != nil || state != "off" {
		t.Error(err, state)
	}
	if err := s.SetEnabled(ctx, a, true); err != nil || state != "on" || in.body != `{"id":"50c9"}` {
		t.Error(err, state, in.body)
	}
	if err := s.Delete(ctx, a); err != nil {
		t.Error(err)
	}
	if to, err := s.Relay(ctx, a, "Hello@Store.example"); err != nil || to != "tidy.fox+hello=store.example@b.example" {
		t.Error(to, err)
	}
	for _, bad := range []string{"", "x", "a@b.example\r\nBcc: c@d.example", "a@b.example, c@d.example"} {
		if to, err := s.Relay(ctx, a, bad); err == nil {
			t.Errorf("Relay(%q) = %q", bad, to)
		}
	}
}

func TestFastmail(t *testing.T) {
	session := `{"apiUrl":"https://api.fastmail.com/jmap/api/","primaryAccounts":{"https://www.fastmail.com/dev/maskedemail":"u1"}}`
	var states []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jmap/session", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, session) })
	mux.HandleFunc("POST /jmap/api/", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Using       []string
			MethodCalls [][]json.RawMessage
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		var args struct {
			AccountID string
			Create    map[string]map[string]string
			Update    map[string]map[string]string
		}
		_ = json.Unmarshal(in.MethodCalls[0][1], &args)
		if args.AccountID != "u1" || len(in.Using) != 2 {
			t.Errorf("asked %s", in.MethodCalls)
		}
		switch {
		case args.Create["n"]["description"] == "too many":
			answer(w, 200, `{"methodResponses":[["MaskedEmail/set",{"notCreated":{"n":{"type":"rateLimit"}}},"a"]]}`)
		case args.Create != nil:
			states = append(states, args.Create["n"]["state"])
			answer(w, 200, `{"methodResponses":[["MaskedEmail/set",{"created":{"n":{"id":"m-7","email":"tidy.fox7@fastmail.example"}}},"a"]]}`)
		case args.Update["m-7"] != nil:
			states = append(states, args.Update["m-7"]["state"])
			answer(w, 200, `{"methodResponses":[["MaskedEmail/set",{"updated":{"m-7":null}},"a"]]}`)
		default:
			answer(w, 200, `{"methodResponses":[["MaskedEmail/set",{"notUpdated":{"m-8":{"type":"notFound"}}},"a"]]}`)
		}
	})
	s, in := open(t, Settings{Kind: Fastmail}, mux)
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := s.Create(ctx, Request{Note: "Shop"})
	if err != nil || a != (Address{ID: "m-7", Email: "tidy.fox7@fastmail.example", CanSend: true}) {
		t.Fatalf("%+v %v", a, err)
	}
	for _, f := range []func() error{
		func() error { return s.SetEnabled(ctx, a, false) }, func() error { return s.SetEnabled(ctx, a, true) }, func() error { return s.Delete(ctx, a) },
	} {
		if err := f(); err != nil {
			t.Error(err)
		}
	}
	if got := strings.Join(states, " "); got != "enabled disabled enabled deleted" {
		t.Errorf("states: %s", got)
	}
	if _, err := s.Create(ctx, Request{Note: "too many"}); !errors.Is(err, ErrBusy) {
		t.Error(err)
	}
	if err := s.Delete(ctx, Address{ID: "m-8"}); err != nil {
		t.Errorf("one that is gone: %v", err)
	}
	if err := s.SetEnabled(ctx, Address{ID: "m-8"}, true); !errors.Is(err, ErrGone) {
		t.Error(err)
	}
	if _, err := s.Relay(ctx, a, "x@y.example"); !errors.Is(err, ErrNoRelay) {
		t.Error(err)
	}

	// The token goes to Fastmail alone, whatever the session says.
	for _, bad := range []string{"https://evil.example/jmap/api/", "http://api.fastmail.com/jmap/api/", "https://api.fastmail.com.evil.example/"} {
		session = `{"apiUrl":"` + bad + `","primaryAccounts":{"https://www.fastmail.com/dev/maskedemail":"u1"}}`
		n := len(in.seen)
		if _, err := s.Create(ctx, Request{}); !errors.Is(err, ErrReach) || len(in.seen) != n+1 {
			t.Errorf("%s: %v, asked %v", bad, err, in.seen[n:])
		}
	}
	// A token that was made without Masked Email signs in and can do nothing.
	session = `{"apiUrl":"https://api.fastmail.com/jmap/api/","primaryAccounts":{}}`
	if err := s.Check(ctx); !errors.Is(err, ErrKey) {
		t.Error(err)
	}
}

func TestMigadu(t *testing.T) {
	aliases, identities, both := map[string]bool{}, map[string]bool{}, true
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/domains/me.example/mailboxes/me", func(w http.ResponseWriter, _ *http.Request) { answer(w, 200, `{}`) })
	mux.HandleFunc("POST /v1/domains/me.example/aliases", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			LocalPart    string `json:"local_part"`
			Destinations string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Destinations != "me@me.example" || aliases[in.LocalPart] {
			answer(w, 400, `{"error":"no"}`)
			return
		}
		aliases[in.LocalPart] = true
		answer(w, 200, `{}`)
	})
	one := func(m map[string]bool, del bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !m[r.PathValue("n")] {
				answer(w, 404, "")
				return
			}
			if del {
				delete(m, r.PathValue("n"))
			}
			answer(w, 200, `{}`)
		}
	}
	mux.HandleFunc("GET /v1/domains/me.example/aliases/{n}", one(aliases, false))
	mux.HandleFunc("DELETE /v1/domains/me.example/aliases/{n}", one(aliases, true))
	mux.HandleFunc("DELETE /v1/domains/me.example/mailboxes/me/identities/{n}", one(identities, true))
	mux.HandleFunc("POST /v1/domains/me.example/mailboxes/me/identities", func(w http.ResponseWriter, _ *http.Request) {
		if !both {
			answer(w, 400, `{}`)
			return
		}
		identities["shop.x"] = true
		answer(w, 200, `{}`)
	})
	s, in := open(t, Settings{Kind: Migadu, User: "admin@me.example", Mailbox: "Me@me.example"}, mux)
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if got := in.last.Header.Get("Authorization"); got != "Basic "+base64.StdEncoding.EncodeToString([]byte("admin@me.example:k3y")) {
		t.Errorf("Authorization = %q", got)
	}
	a, err := s.Create(ctx, Request{Note: "Shop", LocalPart: "shop.x"})
	if err != nil || a != (Address{ID: "shop.x", Email: "shop.x@me.example", CanSend: true}) || !aliases["shop.x"] {
		t.Fatalf("%+v %v", a, err)
	}
	for _, on := range []bool{true, false, false, true} {
		if err := s.SetEnabled(ctx, a, on); err != nil || aliases["shop.x"] != on {
			t.Errorf("SetEnabled(%v): %v, alias %v", on, err, aliases["shop.x"])
		}
	}
	if err := s.Delete(ctx, a); err != nil || len(aliases)+len(identities) != 0 {
		t.Error(err, aliases, identities)
	}
	// When an alias and an identity can't share a name, the address still receives.
	both = false
	if a, err = s.Create(ctx, Request{LocalPart: "shop.x"}); err != nil || a.CanSend || !aliases["shop.x"] {
		t.Errorf("%+v %v", a, err)
	}
	// Somebody's real address must never be taken over.
	aliases["info"] = true
	if _, err := s.Create(ctx, Request{LocalPart: "info"}); !errors.Is(err, ErrRefused) {
		t.Error(err)
	}
}

// Every service turns a bad answer into the same few errors, and none of them repeats it.
func TestErrorsSayNothingOfTheAnswer(t *testing.T) {
	for _, s := range []Settings{{Kind: SimpleLogin}, {Kind: Addy}, {Kind: Fastmail}, {Kind: Migadu, User: "a@me.example", Mailbox: "me@me.example"}} {
		for status, want := range map[int]error{401: ErrKey, 402: ErrPlan, 403: ErrPlan, 404: ErrGone, 422: ErrRefused, 429: ErrBusy, 500: ErrReach, 302: ErrReach} {
			svc, _ := open(t, s, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answer(w, status, `{"error":"s3cret k3y"}`) }))
			_, err := svc.Create(ctx, Request{Note: "n", LocalPart: "l"})
			if !errors.Is(err, want) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s, %d: %v, want %v", s.Kind, status, err, want)
			}
		}
		svc, in := open(t, s, nil)
		in.err = errors.New("dial tcp 10.0.0.5:443: refused, key k3y")
		if err := svc.Check(ctx); !errors.Is(err, ErrReach) || strings.Contains(err.Error(), "10.0.0.5") {
			t.Errorf("%s without a connection: %v", s.Kind, err)
		}
	}
}

// What a service calls an address goes into a header, so it has to be one.
func TestAddressesAreChecked(t *testing.T) {
	for _, bad := range []string{"", "x", "a@b.example\\r\\nBcc: c@d.example", "A <a@b.example>", "ä@b.example"} {
		svc, _ := open(t, Settings{Kind: SimpleLogin}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			answer(w, 201, `{"id":1,"email":"`+bad+`","reverse_alias_address":"`+bad+`"}`)
		}))
		if a, err := svc.Create(ctx, Request{}); !errors.Is(err, ErrReach) {
			t.Errorf("Create took %q: %+v %v", bad, a, err)
		}
		if to, err := svc.Relay(ctx, Address{ID: "1"}, "x@y.example"); !errors.Is(err, ErrReach) {
			t.Errorf("Relay took %q: %q %v", bad, to, err)
		}
	}
}

func TestSettings(t *testing.T) {
	c := NewConnector([]string{"alias.home.example"})
	for _, s := range []Settings{
		{Kind: SimpleLogin}, {Kind: "other", Key: "k"}, {Kind: SimpleLogin, Key: "a\nb"},
		{Kind: SimpleLogin, Key: "k", URL: "http://own.example"}, {Kind: Addy, Key: "k", URL: "https://u:p@own.example"},
		{Kind: Addy, Key: "k", URL: "https://own.example/?x=1"}, {Kind: Addy, Key: "k", URL: "https://own.example/x?"},
		{Kind: Addy, Key: "k", URL: "https://own.example/x#"}, {Kind: Addy, Key: "k", URL: "https://own.example/x?/"}, {Kind: Addy, Key: "k", URL: "https://:443"}, {Kind: Addy, Key: "k", URL: "https://10.0.0.5"},
		{Kind: Fastmail, Key: "k", URL: "https://own.example"}, {Kind: Migadu, Key: "k", User: "u", Mailbox: "me@me.example", URL: "https://own.example"},
		{Kind: Migadu, Key: "k", Mailbox: "me@me.example"}, {Kind: Migadu, Key: "k", User: "u:v", Mailbox: "me@me.example"},
		{Kind: Migadu, Key: "k", User: "u", Mailbox: "me"},
	} {
		var bad *ErrSettings
		if _, err := c.Open(s); !errors.As(err, &bad) {
			t.Errorf("%+v: %v", s, err)
		}
	}
	for _, s := range []Settings{{Kind: SimpleLogin, Key: "k"}, {Kind: Addy, Key: "k", URL: " https://own.example/sub/ "}} {
		if _, err := c.Open(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
}

func TestNewLocalPart(t *testing.T) {
	for note, want := range map[string]string{
		"Garden shop!": `garden-shop\.`, "": ``, "  ¡¡ ": ``, "a very long note about a shop": `a-very-long-note-abo\.`, "Café № 7": `caf-7\.`,
	} {
		re := regexp.MustCompile(`^` + want + `[b-z2-9]{8}$`)
		one, err := NewLocalPart(note)
		two, _ := NewLocalPart(note)
		if err != nil || !re.MatchString(one) || one == two {
			t.Errorf("%q: %q and %q, %v", note, one, two, err)
		}
	}
}

type masterKey struct{}

func (masterKey) MasterKey(context.Context) ([]byte, error) {
	return []byte(strings.Repeat("m", 32)), nil
}

func TestSealedKeyOpensOnlyForItsRow(t *testing.T) {
	s := Sealer{Keys: masterKey{}}
	user, row := ulid.MustNew(ulid.Timestamp(time.Now()), nil), ulid.MustNew(1, nil)
	other := ulid.MustNew(2, nil)
	ct, err := s.Seal(ctx, user, row, "k3y")
	if err != nil || strings.Contains(string(ct), "k3y") {
		t.Fatal(err)
	}
	if got, err := s.Open(ctx, user, row, ct); err != nil || got != "k3y" {
		t.Error(got, err)
	}
	if _, err := s.Open(ctx, other, row, ct); err == nil {
		t.Error("opened for another user")
	}
	if _, err := s.Open(ctx, user, other, ct); err == nil {
		t.Error("opened for another service")
	}
}
