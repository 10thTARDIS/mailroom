// SPDX-License-Identifier: AGPL-3.0-only

package webhook

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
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
	s := NewSender([]string{"Automation.example.com", "10.0.0.5", "169.254.169.254"})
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
	s := NewSender([]string{"localhost"})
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
		res, err := NewSender([]string{"localhost"}).Send(context.Background(), request(r.at("localhost", "/")))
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
	res, err := NewSender([]string{"localhost"}).Send(context.Background(), request(r.at("localhost", "/")))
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
	if res, err := open.Send(context.Background(), request(strings.Replace(r.at("localhost", "/"), "http:", "https:", 1))); err != nil || res.Reason != ReasonDenied {
		t.Errorf("https to a host not listed: %+v, %v", res, err)
	}
	if r.count() != 0 {
		t.Fatalf("the receiver got %d requests", r.count())
	}
	if res, _ := NewSender([]string{"localhost"}).Send(context.Background(), request(r.at("localhost", "/"))); res.Reason != Accepted || r.count() != 1 {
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
	res, err := NewSender([]string{"localhost"}).Send(context.Background(), request("https://localhost:"+u.Port()+"/"))
	if err != nil || res.Reason != ReasonTLS {
		t.Errorf("%+v, %v; want %s", res, err, ReasonTLS)
	}
}

func TestSendGivesUpInTime(t *testing.T) {
	r := newReceiver(t, func(_ http.ResponseWriter, q *http.Request) { <-q.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err := NewSender([]string{"localhost"}).Send(ctx, request(r.at("localhost", "/")))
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
