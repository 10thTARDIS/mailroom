// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/egress"
	"mailroom/internal/egress/egresstest"
)

// The example the Standard Webhooks libraries test themselves with.
func TestSignIsTheStandards(t *testing.T) {
	got, err := Sign([]string{"whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"}, "msg_p5jXN8AQM9LWM0D4loKWxJek",
		time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if want := "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="; err != nil || got != want {
		t.Errorf("Sign = %q, %v; want %q", got, err, want)
	}
}

func TestSecrets(t *testing.T) {
	a, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewSecret()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(a, "whsec_"))
	if err != nil || len(raw) != 32 || !strings.HasPrefix(a, "whsec_") || a == b {
		t.Fatalf("secrets %q and %q", a, b)
	}
	at, body := time.Unix(1, 0), []byte("x")
	both, err := Sign([]string{a, b}, "id", at, body)
	if err != nil {
		t.Fatal(err)
	}
	one, _ := Sign([]string{a}, "id", at, body)
	two, _ := Sign([]string{b}, "id", at, body)
	if both != one+" "+two || one == two {
		t.Errorf("two secrets sign as %q", both)
	}
	for _, bad := range []string{"", "whsec_", "whsec_!!", "whsec_AAAA"} {
		_, err := Sign([]string{bad}, "id", at, body)
		if err == nil || (len(bad) > 6 && strings.Contains(err.Error(), bad[6:])) {
			t.Errorf("secret %q: %v", bad, err)
		}
	}
	if _, err := Sign(nil, "id", at, body); err == nil {
		t.Error("signed with nothing")
	}
}

type fixedKey struct{}

func (fixedKey) MasterKey(context.Context) ([]byte, error) {
	return []byte(strings.Repeat("k", 32)), nil
}

func TestSealedValuesOpenOnlyWhereTheyBelong(t *testing.T) {
	ctx, s := context.Background(), Sealer{Keys: fixedKey{}}
	u, h, other := ulid.Make(), ulid.Make(), ulid.Make()
	ct, err := s.SealSecret(ctx, u, h, "the secret")
	if err != nil || strings.Contains(string(ct), "secret") {
		t.Fatalf("SealSecret: %v", err)
	}
	if got, err := s.OpenSecret(ctx, u, h, ct); err != nil || got != "the secret" {
		t.Errorf("OpenSecret = %q, %v", got, err)
	}
	if _, err := s.OpenSecret(ctx, u, other, ct); err == nil {
		t.Error("opened for another webhook")
	}
	if _, err := s.OpenSecret(ctx, other, h, ct); err == nil {
		t.Error("opened for another user")
	}
	if _, err := s.OpenAddress(ctx, u, h, ct); err == nil {
		t.Error("a secret opened as an address")
	}
	ct, err = s.SealAddress(ctx, u, h, "https://example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.OpenAddress(ctx, u, h, ct); err != nil || got != "https://example.com/x" {
		t.Errorf("OpenAddress = %q, %v", got, err)
	}
}

func TestCheckAddress(t *testing.T) {
	s := NewSender([]string{"Automation.example.com", "10.0.0.5:5678", "169.254.169.254"})
	for in, host := range map[string]string{
		"https://hooks.example.com/a?key=1": "hooks.example.com",
		"https://hooks.example.com:8443/":   "hooks.example.com:8443",
		"http://automation.example.com/x":   "automation.example.com",
		"http://AUTOMATION.example.com./x":  "AUTOMATION.example.com.",
		"https://automation.example.com/x":  "automation.example.com",
		"http://10.0.0.5:5678/hook":         "10.0.0.5:5678",
	} {
		if got, err := s.CheckAddress(in); err != nil || got != host {
			t.Errorf("%s: %q, %v; want %q", in, got, err, host)
		}
	}
	refused := []string{
		"", "hooks.example.com", "ftp://hooks.example.com", "https://", "https:///x", "https:x", "mailto:a@example.com",
		"http://hooks.example.com/x",
		"https://user@hooks.example.com/", "https://user:pw@hooks.example.com/",
		"https://hooks.example.com/#a", "https://hooks.example.com/#",
		"https://hooks.example.com/" + strings.Repeat("a", MaxAddressLen),
	}
	for _, addr := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.6", "172.16.0.1", "100.64.0.1", "[::1]", "[fd00::1]", "[fe80::1]",
		"[::ffff:10.0.0.1]", "[::ffff:169.254.169.254]", "169.254.169.254" /* listed, and still refused */} {
		refused = append(refused, "https://"+addr+"/")
	}
	refused = append(refused, "http://"+"169.254.169.254/")
	for _, in := range refused {
		_, err := s.CheckAddress(in)
		var ea *ErrAddress
		if !errors.As(err, &ea) {
			t.Errorf("%.60s: %v, want a refusal", in, err)
		}
	}
}

// receiver answers as told and remembers what it got.
type receiver struct {
	*httptest.Server
	mu     sync.Mutex
	got    []*http.Request
	bodies []string
	answer func(http.ResponseWriter, *http.Request)
}

// sender is a Sender whose operator listed this receiver.
func (r *receiver) sender() *Sender {
	u, _ := url.Parse(r.URL)
	return NewSender([]string{"localhost:" + u.Port()})
}

func newReceiver(t *testing.T, answer func(http.ResponseWriter, *http.Request)) *receiver {
	t.Helper()
	r := &receiver{answer: answer}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		r.mu.Lock()
		r.got, r.bodies = append(r.got, q), append(r.bodies, string(b))
		r.mu.Unlock()
		if r.answer != nil {
			r.answer(w, q)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

// at is the receiver's address with its host written as a name.
func (r *receiver) at(host, path string) string {
	u, _ := url.Parse(r.URL)
	return "http://" + host + ":" + u.Port() + path
}

func (r *receiver) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.got) }

func request(address string) Request {
	return Request{Address: address, ID: "msg_1", Body: []byte(`{"a":1}`), Secrets: []string{"whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"}}
}

func TestSendIsWhatAReceiverChecks(t *testing.T) {
	r := newReceiver(t, nil)
	s := r.sender()
	res, err := s.Send(context.Background(), request(r.at("localhost", "/hook?key=1")))
	if err != nil || res != (Result{Status: 200}) {
		t.Fatalf("Send = %+v, %v", res, err)
	}
	q := r.got[0]
	if q.Method != "POST" || q.URL.RequestURI() != "/hook?key=1" || q.Header.Get("Content-Type") != "application/json" ||
		q.Header.Get("User-Agent") != "Mailroom-Webhook" || r.bodies[0] != `{"a":1}` {
		t.Errorf("got %s %s %v %q", q.Method, q.URL, q.Header, r.bodies[0])
	}
	sec, err := time.ParseDuration(q.Header.Get("webhook-timestamp") + "s")
	if err != nil || time.Since(time.Unix(int64(sec.Seconds()), 0)).Abs() > time.Minute {
		t.Errorf("timestamp %q", q.Header.Get("webhook-timestamp"))
	}
	want, _ := Sign(request("").Secrets, q.Header.Get("webhook-id"), time.Unix(int64(sec.Seconds()), 0), []byte(r.bodies[0]))
	if q.Header.Get("webhook-signature") != want || q.Header.Get("webhook-id") != "msg_1" {
		t.Errorf("signature %q, want %q", q.Header.Get("webhook-signature"), want)
	}
}

func TestSendResults(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer func(http.ResponseWriter, *http.Request)
		want   Result
	}{
		{"204", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }, Result{Status: 204}},
		{"500", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }, Result{Reason: ReasonStatus, Status: 500}},
		{"410", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(410) }, Result{Reason: ReasonGone, Status: 410}},
		{"429, later", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Retry-After", "90"); w.WriteHeader(429) },
			Result{Reason: ReasonStatus, Status: 429, RetryAfter: 90 * time.Second}},
		{"a hang-up", func(w http.ResponseWriter, _ *http.Request) { panic(http.ErrAbortHandler) }, Result{Reason: ReasonNoWay}},
		{"an endless answer", func(w http.ResponseWriter, q *http.Request) {
			for q.Context().Err() == nil {
				if _, err := w.Write(make([]byte, 4096)); err != nil {
					return
				}
			}
		}, Result{Status: 200}},
	} {
		r := newReceiver(t, c.answer)
		t0 := time.Now()
		res, err := r.sender().Send(context.Background(), request(r.at("localhost", "/")))
		if err != nil || res != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, res, err, c.want)
		}
		if d := time.Since(t0); d > 5*time.Second {
			t.Errorf("%s: took %v", c.name, d)
		}
	}
}

func TestSendNeverFollowsARedirect(t *testing.T) {
	target := newReceiver(t, nil)
	r := newReceiver(t, func(w http.ResponseWriter, q *http.Request) {
		http.Redirect(w, q, target.at("localhost", "/"), http.StatusTemporaryRedirect)
	})
	ru, _ := url.Parse(r.URL)
	tu, _ := url.Parse(target.URL)
	res, err := NewSender([]string{"localhost:" + ru.Port(), "localhost:" + tu.Port()}).Send(context.Background(), request(r.at("localhost", "/")))
	if err != nil || res != (Result{Reason: ReasonMoved, Status: 307}) || target.count() != 0 {
		t.Errorf("%+v, %v; the target got %d requests", res, err, target.count())
	}
}

// A name that leads to this machine is refused at the connection, and the receiver there
// would have got the request: with the name listed, it does.
func TestSendRefusesAPrivateHostThatIsNotListed(t *testing.T) {
	r := newReceiver(t, nil)
	open := NewSender(nil)
	if res, err := open.Send(context.Background(), request(r.at("localhost", "/"))); err != nil || res.Reason != ReasonDenied {
		t.Errorf("http to a host not listed: %+v, %v", res, err)
	}
	if res, err := open.Send(context.Background(), request(strings.Replace(r.at("localhost", "/"), "http:", "https:", 1))); err != nil || res.Reason != ReasonNoWay {
		t.Errorf("https to a host not listed: %+v, %v", res, err)
	}
	if r.count() != 0 {
		t.Fatalf("the receiver got %d requests", r.count())
	}
	if res, _ := r.sender().Send(context.Background(), request(r.at("localhost", "/"))); res.Reason != Accepted || r.count() != 1 {
		t.Errorf("listed: %+v, %d requests; the refusals above prove nothing without this", res, r.count())
	}
}

// Plain http goes only to the private network, listed or not.
func TestPlainHTTPNeverLeavesTheNetwork(t *testing.T) {
	s := NewSender([]string{"203.0.113.9"})
	for _, a := range []string{"http://203.0.113.9/", "http://203.0.113.9:8080/x"} {
		if _, err := s.CheckAddress(a); err == nil {
			t.Errorf("%s: accepted", a)
		}
	}
	if !s.plainPolicy.PrivateOnly {
		t.Error("a listed name that leads to a public address would get plain http")
	}
}

func TestSendSaysWhenTheCertificateIsWrong(t *testing.T) {
	r := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer r.Close()
	u, _ := url.Parse(r.URL)
	res, err := NewSender([]string{"localhost:" + u.Port()}).Send(context.Background(), request("https://localhost:"+u.Port()+"/"))
	if err != nil || res.Reason != ReasonTLS {
		t.Errorf("%+v, %v; want %s", res, err, ReasonTLS)
	}
}

func TestSendGivesUpInTime(t *testing.T) {
	r := newReceiver(t, func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err := r.sender().Send(ctx, request(r.at("localhost", "/")))
	if err != nil || res.Reason != ReasonSlow {
		t.Errorf("%+v, %v; want %s", res, err, ReasonSlow)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for in, want := range map[string]time.Duration{
		"": 0, "x": 0, "-5": 0, "0": 0, "120": 2 * time.Minute, "999999999999999999": maxRetryAfter, "86401": maxRetryAfter,
		now.Add(time.Minute).Format(http.TimeFormat): time.Minute, now.Add(-time.Minute).Format(http.TimeFormat): 0,
		now.Add(90 * time.Hour).Format(http.TimeFormat): maxRetryAfter,
	} {
		if got := retryAfter(in, now); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// THE GUARD, FROM A WEBHOOK'S POINT OF VIEW (#372). A real https receiver stands in for
// whatever is at the refused address. Every case is sent twice: as Mailroom does, and with
// the guard taken away. The second one arrives, so the first would have.

var hookServer *httptest.Server

// TestMain starts the https receiver before anything reads the system's certificates, and
// has its certificate trusted. It is valid for example.com.
func TestMain(m *testing.M) {
	hookServer = httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	f, err := os.CreateTemp("", "hook-*.pem")
	if err != nil {
		panic(err)
	}
	if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: hookServer.Certificate().Raw}); err != nil {
		panic(err)
	}
	_ = f.Close()
	_ = os.Setenv("SSL_CERT_FILE", f.Name())
	code := m.Run()
	hookServer.Close()
	_ = os.Remove(f.Name())
	os.Exit(code)
}

// wire makes a Sender find addrs for every name, and connects what gets past the guard to
// server. It returns the addresses that did.
func wire(t *testing.T, s *Sender, server string, addrs ...string) *[]string {
	t.Helper()
	var dialed []string
	for _, c := range []*egress.Client{s.open, s.listedTLS, s.listedPlain} {
		c.UseNetwork(egresstest.NewResolver(t, addrs), func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return (&net.Dialer{}).DialContext(ctx, network, server)
		})
	}
	return &dialed
}

// unguarded is a Sender that connects anywhere.
func unguarded() *Sender {
	s := NewSender(nil)
	s.open = egress.New(egress.Policy{Timeout: Timeout, MaxBytes: maxAnswer, MaxRedirects: -1,
		Exempt: func(netip.Addr) bool { return true }})
	return s
}

var refusedAddresses = map[string][]string{
	"loopback":                   {"127.0.0.1"},
	"loopback, elsewhere":        {"127.8.8.8"},
	"loopback, IPv6":             {"::1"},
	"unspecified":                {"0.0.0.0"},
	"link-local":                 {"169.254.10.10"},
	"link-local, IPv6":           {"fe80::1"},
	"cloud metadata":             {"169.254.169.254"},
	"cloud metadata, IPv6":       {"fd00:ec2::254"},
	"RFC 1918, 10":               {"10.0.0.5"},
	"RFC 1918, 172.16":           {"172.16.0.5"},
	"RFC 1918, 192.168":          {"192.168.0.5"},
	"shared address space":       {"100.64.0.5"},
	"unique local":               {"fc00::5"},
	"IPv4-mapped loopback":       {"::ffff:127.0.0.1"},
	"IPv4-mapped private":        {"::ffff:10.0.0.5"},
	"IPv4-compatible loopback":   {"::127.0.0.1"},
	"IPv4-compatible private":    {"::10.0.0.5"},
	"NAT64 around a private one": {"64:ff9b::a00:5"},
	"public, then private":       {"93.184.216.34", "10.0.0.5"},
	"private, then public":       {"10.0.0.5", "93.184.216.34"},
}

func TestSendConnectsToNoAddressOfItsOwnNetwork(t *testing.T) {
	server := hookServer.Listener.Addr().String()
	ok := NewSender(nil)
	dialed := wire(t, ok, server, "93.184.216.34")
	if res, err := ok.Send(context.Background(), request("https://example.com/hook")); err != nil || res != (Result{Status: 200}) || len(*dialed) != 1 {
		t.Fatalf("a public address: %+v, %v, %v", res, err, *dialed)
	}
	for name, addrs := range refusedAddresses {
		s := NewSender([]string{"another.example.org"}) // listing one host opens no other
		dialed := wire(t, s, server, addrs...)
		if res, err := s.Send(context.Background(), request("https://example.com/hook")); err != nil || res != (Result{Reason: ReasonNoWay}) || len(*dialed) != 0 {
			t.Errorf("%s: %+v, %v, connected to %v", name, res, err, *dialed)
		}
		open := unguarded()
		wire(t, open, server, addrs...)
		if res, err := open.Send(context.Background(), request("https://example.com/hook")); err != nil || res != (Result{Status: 200}) {
			t.Errorf("%s: without the guard it does not arrive either (%+v, %v), so the refusal proves nothing", name, res, err)
		}
	}
}

// A listed host may be on the private network, and still never at a link-local address.
func TestSendToAListedHost(t *testing.T) {
	server := hookServer.Listener.Addr().String()
	for addr, want := range map[string]Result{
		"10.0.0.5": {Status: 200}, "fc00::5": {Status: 200}, "93.184.216.34": {Status: 200},
		"169.254.169.254": {Reason: ReasonNoWay}, "fe80::1": {Reason: ReasonNoWay}, "::ffff:169.254.169.254": {Reason: ReasonNoWay},
	} {
		s := NewSender([]string{"example.com"})
		dialed := wire(t, s, server, addr)
		if res, err := s.Send(context.Background(), request("https://example.com/hook")); err != nil || res != want || (len(*dialed) == 1) != (want.Status == 200) {
			t.Errorf("https, %s: %+v, %v, connected to %v", addr, res, err, *dialed)
		}
	}
	r := newReceiver(t, nil)
	for addr, want := range map[string]Result{"10.0.0.5": {Status: 200}, "93.184.216.34": {Reason: ReasonNoWay}, "169.254.169.254": {Reason: ReasonNoWay}} {
		s := NewSender([]string{"example.com"})
		dialed := wire(t, s, r.Listener.Addr().String(), addr)
		if res, err := s.Send(context.Background(), request("http://example.com/hook")); err != nil || res != want || (len(*dialed) == 1) != (want.Status == 200) {
			t.Errorf("http, %s: %+v, %v, connected to %v", addr, res, err, *dialed)
		}
	}
}

// The name is asked once, and what was checked is what is connected to.
func TestSendIsNotFooledByANameThatChanges(t *testing.T) {
	s := NewSender(nil)
	var dialed []string
	r := egresstest.NewResolver(t, []string{"93.184.216.34"}, []string{"10.0.0.5"})
	s.open.UseNetwork(r, func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		return nil, errors.New("test: goes nowhere")
	})
	if res, _ := s.Send(context.Background(), request("https://example.com/hook")); res.Reason != ReasonNoWay || r.Calls() != 1 || len(dialed) != 1 || dialed[0] != "93.184.216.34:443" {
		t.Errorf("%+v, %d lookups, connected to %v", res, r.Calls(), dialed)
	}
	if res, _ := s.Send(context.Background(), request("https://example.com/hook")); res.Reason != ReasonNoWay || len(dialed) != 1 {
		t.Errorf("the next request: %+v, connected to %v", res, dialed)
	}
}

// Listing a host opens its web ports, or the one port listed, and no other service there.
func TestListingAHostOpensOnePort(t *testing.T) {
	s := NewSender([]string{"Automation.", "tool:5678", "10.0.0.5", "10.0.0.6:81", "fd00::5", "[fd00::6]:82"})
	for addr, want := range map[string]bool{
		"http://automation/": true, "http://AUTOMATION.:80/": true, "http://automation:6379/": false,
		"http://tool:5678/x": true, "http://tool/": false, "http://tool:5679/": false,
		"http://10.0.0.5/": true, "https://10.0.0.5/": true, "https://10.0.0.5:5432/": false, "http://10.0.0.6:81/": true, "http://10.0.0.6/": false,
		"http://[fd00::5]/": true, "http://[fd00::6]:82/": true, "http://[fd00::6]/": false,
	} {
		if _, err := s.CheckAddress(addr); (err == nil) != want {
			t.Errorf("%s: %v, want accepted %v", addr, err, want)
		}
	}
	// A name that is not refused as written is refused at the connection.
	dialed := wire(t, s, hookServer.Listener.Addr().String(), "10.0.0.5")
	if res, _ := s.Send(context.Background(), request("https://tool:5432/")); res.Reason != ReasonNoWay || len(*dialed) != 0 {
		t.Errorf("https to another port of a listed host: %+v, connected to %v", res, *dialed)
	}
}

// What the person is told does not say whether a name exists inside the network.
func TestARefusedNameLooksLikeOneThatIsNotThere(t *testing.T) {
	there, gone := NewSender(nil), NewSender(nil)
	wire(t, there, "127.0.0.1:1", "10.0.0.5")
	gone.open.UseNetwork(egresstest.NewResolver(t), nil)
	a, _ := there.Send(context.Background(), request("https://db.example.com/"))
	b, _ := gone.Send(context.Background(), request("https://db.example.com/"))
	if a != b || a.Reason == Accepted {
		t.Errorf("a private one: %+v, one that is not there: %+v", a, b)
	}
}
