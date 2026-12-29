// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"mailroom/internal/webpush"
)

const origin = "https://push.example.com"

var phoneToken = strings.Repeat("ab12", 16)

// standIn is Apple: HTTP/2 over TLS, and strict about what Apple is strict about.
type standIn struct {
	*httptest.Server
	mu     sync.Mutex
	got    []*http.Request
	bodies [][]byte
	probes []*http.Request
	status int
	reason string
}

func (s *standIn) answer(status int, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.reason = status, reason
}

func (s *standIn) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

type bench struct {
	t     *testing.T
	apple *standIn
	key   *ecdsa.PrivateKey
	relay *Relay
	http  http.Handler
	log   *bytes.Buffer
	now   time.Time
	vapid *webpush.VAPIDKey
}

func newBench(t *testing.T, change func(*Config)) *bench {
	t.Helper()
	b := &bench{t: t, log: &bytes.Buffer{}, now: time.Now()}
	b.apple = &standIn{status: http.StatusOK}
	b.apple.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		b.apple.mu.Lock()
		defer b.apple.mu.Unlock()
		if r.Header.Get("apns-push-type") == "background" {
			b.apple.probes = append(b.apple.probes, r)
			if string(body) != `{"aps":{"content-available":1}}` || r.Header.Get("apns-priority") != "5" {
				t.Errorf("a question about a phone that Apple would refuse, or that shows: %s %v", body, r.Header)
			}
		} else {
			b.apple.got = append(b.apple.got, r)
			b.apple.bodies = append(b.apple.bodies, body)
		}
		if b.apple.status == http.StatusMovedPermanently {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(b.apple.status)
		if b.apple.status != http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]string{"reason": b.apple.reason})
		}
	}))
	b.apple.EnableHTTP2 = true
	b.apple.StartTLS()
	t.Cleanup(b.apple.Close)

	var err error
	if b.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	b.vapid = serverKey(t, 1)
	c := Config{Origin: origin, Book: openBook(t, filepath.Join(t.TempDir(), "book")), Limits: DefaultLimits(),
		Apple:  &AppleKey{Key: b.key, KeyID: "ABCDE12345", TeamID: "FGHIJ67890", Topic: "com.example.mail"},
		Log:    slog.New(slog.NewTextHandler(b.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Client: b.apple.Client(), Now: func() time.Time { return b.now }}
	if change != nil {
		change(&c)
	}
	b.relay = New(c)
	if b.relay.apple != nil {
		b.relay.apple.production, b.relay.apple.sandbox = b.apple.URL, b.apple.URL+"/sandbox"
	}
	b.http = b.relay.Handler()
	return b
}

func serverKey(t *testing.T, seed byte) *webpush.VAPIDKey {
	t.Helper()
	k, err := webpush.DeriveVAPIDKey(bytes.Repeat([]byte{seed}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func (b *bench) do(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	b.http.ServeHTTP(rec, r)
	return rec
}

func (b *bench) ask(body string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/endpoints", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(r)
	}
	return b.do(r)
}

func (b *bench) endpoint(sandbox bool) string {
	b.t.Helper()
	body, _ := json.Marshal(map[string]any{"token": phoneToken, "sandbox": sandbox, "vapidKey": b.vapid.PublicKeyBase64URL()})
	rec := b.ask(string(body), nil)
	var out struct{ Endpoint string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusCreated || !strings.HasPrefix(out.Endpoint, origin+"/p/") {
		b.t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	return out.Endpoint
}

// phone is the app's half: the keys it gives its server, and reading what arrives.
type phone struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newPhone(t *testing.T) phone {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return phone{k, auth}
}

// open is RFC 8291 section 3 from the receiving side, written from the RFC and not with
// the sender's code.
func (p phone) open(t *testing.T, body []byte) string {
	t.Helper()
	salt, from, sealed := body[:16], body[21:86], body[86:]
	pub, err := ecdh.P256().NewPublicKey(from)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := p.key.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	derive := func(secret, salt []byte, info string, n int) []byte {
		out, err := hkdf.Key(sha256.New, secret, salt, info, n)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	ikm := derive(shared, p.auth, "WebPush: info\x00"+string(p.key.PublicKey().Bytes())+string(from), 32)
	block, err := aes.NewCipher(derive(ikm, salt, "Content-Encoding: aes128gcm\x00", 16))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	text, err := gcm.Open(nil, derive(ikm, salt, "Content-Encoding: nonce\x00", 12), sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimRight(text, "\x00\x02"))
}

// handlerClient sends the server's request straight into the relay.
type handlerClient struct {
	h    http.Handler
	last *httptest.ResponseRecorder
}

func (c *handlerClient) Do(r *http.Request) (*http.Response, error) {
	in := httptest.NewRequest(r.Method, r.URL.Path, r.Body)
	in.Header = r.Header
	c.last = httptest.NewRecorder()
	c.h.ServeHTTP(c.last, in)
	return c.last.Result(), nil
}

func (b *bench) send(from *webpush.VAPIDKey, p phone, endpoint, text string) (webpush.Result, int) {
	b.t.Helper()
	c := &handlerClient{h: b.http}
	enc := base64.RawURLEncoding.EncodeToString
	res, _ := webpush.NewSender(from, c, "").Send(context.Background(),
		webpush.Subscription{Endpoint: endpoint, P256dh: enc(p.key.PublicKey().Bytes()), Auth: enc(p.auth)}, []byte(text))
	return res, c.last.Code
}

// From Mailroom's own sender to the phone, and nobody in between can read it (#295).
func TestMessageReachesThePhoneAndOnlyThePhone(t *testing.T) {
	b := newBench(t, nil)
	p := newPhone(t)
	endpoint := b.endpoint(false)
	const text = `{"title":"Zanzibar Quill","body":"The marmalade contract"}`
	if res, code := b.send(b.vapid, p, endpoint, text); res != webpush.Delivered || code != http.StatusCreated {
		t.Fatalf("send: %v %d, log %s", res, code, b.log)
	}
	r, body := b.apple.got[0], b.apple.bodies[0]
	var out struct {
		APS struct {
			Alert          map[string]string `json:"alert"`
			MutableContent int               `json:"mutable-content"`
		} `json:"aps"`
		M string `json:"m"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(out.M)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.open(t, sealed); got != text {
		t.Errorf("the phone reads %q", got)
	}
	if out.APS.MutableContent != 1 || out.APS.Alert["body"] == "" {
		t.Errorf("without these the phone never decrypts, or shows nothing: %s", body)
	}
	for _, word := range []string{"Zanzibar", "Quill", "marmalade", "contract"} {
		if bytes.Contains(body, []byte(word)) || strings.Contains(b.log.String(), word) {
			t.Errorf("%q can be read on the way", word)
		}
	}

	h := r.Header
	if r.ProtoMajor != 2 || r.URL.Path != "/3/device/"+phoneToken || h.Get("apns-topic") != "com.example.mail" ||
		h.Get("apns-push-type") != "alert" || h.Get("apns-priority") != "10" || h.Get("apns-expiration") == "" {
		t.Errorf("Apple was asked: %s %s %v", r.Proto, r.URL.Path, h)
	}
	token, err := jose.ParseSignedCompact(strings.TrimPrefix(h.Get("Authorization"), "bearer "), []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := token.Verify(&b.key.PublicKey)
	if err != nil || !bytes.Contains(claims, []byte(`"iss":"FGHIJ67890"`)) || token.Signatures[0].Header.KeyID != "ABCDE12345" {
		t.Errorf("provider token: %s %v", claims, err)
	}
}

func TestTheLargestMessageFits(t *testing.T) {
	b := newBench(t, nil)
	p, endpoint := newPhone(t), b.endpoint(false)
	const overhead = 86 + 1 + 16
	if res, code := b.send(b.vapid, p, endpoint, strings.Repeat("x", MaxMessage-overhead)); res != webpush.Delivered {
		t.Errorf("the largest allowed message: %v %d %s", res, code, b.log)
	} else if n := len(b.apple.bodies[0]); n > 4096 {
		t.Errorf("Apple was sent %d bytes", n)
	}
	if _, code := b.send(b.vapid, p, endpoint, strings.Repeat("x", MaxMessage-overhead+1)); code != http.StatusRequestEntityTooLarge {
		t.Errorf("one byte more: %d", code)
	}
}

func TestOnlyTheServerThePhoneChoseCanSend(t *testing.T) {
	b := newBench(t, nil)
	p, endpoint := newPhone(t), b.endpoint(false)
	if res, code := b.send(serverKey(t, 2), p, endpoint, "x"); code != http.StatusForbidden || res == webpush.Gone {
		t.Errorf("another server: %v %d", res, code)
	}
	raw := func(change func(http.Header), body []byte) int {
		auth, err := b.vapid.AuthorizationHeader(endpoint, "")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, strings.TrimPrefix(endpoint, origin), bytes.NewReader(body))
		r.Header.Set("Authorization", auth)
		r.Header.Set("Content-Encoding", "aes128gcm")
		r.Header.Set("TTL", "60")
		change(r.Header)
		return b.do(r).Code
	}
	sealed := append(make([]byte, 20), 65, 4)
	sealed = append(sealed, make([]byte, 100)...)
	if code := raw(func(http.Header) {}, sealed); code != http.StatusCreated {
		t.Fatalf("control: %d", code)
	}
	before := b.apple.count()
	for what, c := range map[string]struct {
		change func(http.Header)
		body   []byte
		want   int
	}{
		"no authorization":    {func(h http.Header) { h.Del("Authorization") }, sealed, 401},
		"plain text":          {func(http.Header) {}, []byte(strings.Repeat("Dear Ann, the contract is ", 8)), 400},
		"no encryption named": {func(h http.Header) { h.Del("Content-Encoding") }, sealed, 415},
		"the old encryption":  {func(h http.Header) { h.Set("Content-Encoding", "aesgcm") }, sealed, 415},
		"no TTL":              {func(h http.Header) { h.Del("TTL") }, sealed, 400},
		"a negative TTL":      {func(h http.Header) { h.Set("TTL", "-1") }, sealed, 400},
		"a strange urgency":   {func(h http.Header) { h.Set("Urgency", "now") }, sealed, 400},
		"a long topic":        {func(h http.Header) { h.Set("Topic", strings.Repeat("a", 33)) }, sealed, 400},
		"nothing in it":       {func(http.Header) {}, nil, 400},
	} {
		if code := raw(c.change, c.body); code != c.want {
			t.Errorf("%s: %d, want %d", what, code, c.want)
		}
	}
	if b.apple.count() != before {
		t.Error("something refused still went to Apple")
	}

	raw(func(h http.Header) { h.Set("Urgency", "low"); h.Set("Topic", "abc"); h.Set("TTL", "0") }, sealed)
	h := b.apple.got[len(b.apple.got)-1].Header
	if h.Get("apns-priority") != "5" || h.Get("apns-collapse-id") != "abc" || h.Get("apns-expiration") != "0" {
		t.Errorf("urgency, topic and TTL for Apple: %v", h)
	}
}

func TestWhatApplesAnswersMean(t *testing.T) {
	for _, c := range []struct {
		status int
		reason string
		want   int
		stays  bool
	}{
		{410, "Unregistered", 410, false},
		{400, "BadDeviceToken", 410, false},
		{400, "DeviceTokenNotForTopic", 502, true}, // a wrong setting here must not delete every phone
		{403, "InvalidProviderToken", 502, true},
		{400, "PayloadEmpty", 502, true},
		{429, "TooManyRequests", 503, true},
		{503, "ServiceUnavailable", 503, true},
		{301, "", 502, true},
	} {
		b := newBench(t, nil)
		p, endpoint := newPhone(t), b.endpoint(false)
		b.apple.answer(c.status, c.reason)
		res, code := b.send(b.vapid, p, endpoint, "x")
		if code != c.want || (res == webpush.Gone) == c.stays {
			t.Errorf("%d %s: answered %d (%v), want %d", c.status, c.reason, code, res, c.want)
		}
		if n := b.apple.count(); n != 1 {
			t.Errorf("%d %s: %d requests; one was asked for, and a redirect is not followed", c.status, c.reason, n)
		}
		b.apple.answer(200, "")
		if _, code = b.send(b.vapid, p, endpoint, "x"); (code == http.StatusCreated) != c.stays {
			t.Errorf("%d %s: afterwards %d, stays should be %v", c.status, c.reason, code, c.stays)
		}
	}
}

func TestHealthSaysWhenAppleRefuses(t *testing.T) {
	b := newBench(t, nil)
	p, endpoint := newPhone(t), b.endpoint(false)
	apple := func() string { return b.do(httptest.NewRequest(http.MethodGet, "/healthz", nil)).Body.String() }
	if !strings.Contains(apple(), `"ready"`) {
		t.Errorf("at the start: %s", apple())
	}
	b.apple.answer(403, "InvalidProviderToken")
	b.send(b.vapid, p, endpoint, "x")
	b.send(b.vapid, p, endpoint, "x")
	if !strings.Contains(apple(), `"refused"`) || strings.Count(b.log.String(), "level=ERROR") != 1 {
		t.Errorf("refused: %s, log %s", apple(), b.log)
	}
	b.apple.answer(200, "")
	b.send(b.vapid, p, endpoint, "x")
	if !strings.Contains(apple(), `"ready"`) {
		t.Errorf("accepted again: %s", apple())
	}
}

// Without Apple's key it starts, says so and sends nothing (#295's control).
func TestNotSetUp(t *testing.T) {
	b := newBench(t, func(c *Config) { c.Apple = nil })
	if rec := b.do(httptest.NewRequest(http.MethodGet, "/healthz", nil)); rec.Code != 200 || !strings.Contains(rec.Body.String(), "not set up") {
		t.Errorf("health: %d %s", rec.Code, rec.Body)
	}
	body, _ := json.Marshal(map[string]any{"token": phoneToken, "vapidKey": b.vapid.PublicKeyBase64URL()})
	if rec := b.ask(string(body), nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("create: %d", rec.Code)
	}
	_ = b.relay.book.Add(Entry{Name: "n", Token: phoneToken, Key: b.vapid.PublicKeyBase64URL()}, 20)
	if res, code := b.send(b.vapid, newPhone(t), origin+"/p/n", "x"); code != http.StatusServiceUnavailable || res != webpush.Transient {
		t.Errorf("send: %v %d", res, code)
	}
}

func TestEndpoints(t *testing.T) {
	b := newBench(t, nil)
	p := newPhone(t)
	one, two := b.endpoint(true), b.endpoint(false)
	if one == two || len(one) < len(origin)+30 {
		t.Fatalf("endpoints %s %s", one, two)
	}
	b.send(b.vapid, p, one, "x")
	if got := b.apple.got[0].URL.Path; got != "/sandbox/3/device/"+phoneToken {
		t.Errorf("a phone of the test system was sent to %s", got)
	}
	path := strings.TrimPrefix(one, origin)
	if rec := b.do(httptest.NewRequest(http.MethodDelete, path, nil)); rec.Code != http.StatusNoContent {
		t.Errorf("delete: %d", rec.Code)
	}
	if res, _ := b.send(b.vapid, p, one, "x"); res != webpush.Gone {
		t.Errorf("a deleted endpoint: %v, so the server would keep it", res)
	}
	if res, _ := b.send(b.vapid, p, two, "x"); res != webpush.Delivered {
		t.Errorf("the other one: %v", res)
	}

	key := b.vapid.PublicKeyBase64URL()
	for what, body := range map[string]string{
		"no token":           `{"vapidKey":"` + key + `"}`,
		"a path as token":    `{"token":"../../` + phoneToken + `","vapidKey":"` + key + `"}`,
		"a short token":      `{"token":"abcd","vapidKey":"` + key + `"}`,
		"no key":             `{"token":"` + phoneToken + `"}`,
		"a key that is none": `{"token":"` + phoneToken + `","vapidKey":"abc"}`,
		"not JSON":           `token=1`,
	} {
		if rec := b.ask(body, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", what, rec.Code)
		}
	}
	if rec := b.ask(`{}`, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a form's type: %d", rec.Code)
	}
}

// Made-up tokens never get into the book, and a fault at Apple is not taken for an answer.
func TestOnlyRealPhonesGetAnEndpoint(t *testing.T) {
	b := newBench(t, nil)
	body, _ := json.Marshal(map[string]any{"token": phoneToken, "sandbox": true, "vapidKey": b.vapid.PublicKeyBase64URL()})
	for _, c := range []struct {
		status int
		reason string
		want   int
	}{{400, "BadDeviceToken", 400}, {410, "Unregistered", 400}, {403, "InvalidProviderToken", 502}, {503, "", 503}, {429, "", 503}} {
		b.apple.answer(c.status, c.reason)
		if rec := b.ask(string(body), nil); rec.Code != c.want || b.relay.book.Len() != 0 {
			t.Errorf("Apple says %d %s: %d, %d stored; want %d and none", c.status, c.reason, rec.Code, b.relay.book.Len(), c.want)
		}
	}
	b.apple.answer(200, "")
	if rec := b.ask(string(body), nil); rec.Code != http.StatusCreated || b.relay.book.Len() != 1 {
		t.Errorf("a real phone: %d", rec.Code)
	}
	if last := b.apple.probes[len(b.apple.probes)-1]; last.URL.Path != "/sandbox/3/device/"+phoneToken {
		t.Errorf("asked about %s", last.URL.Path)
	}
}

// Somebody with a wide network has very many of the usual size. They must not add up to
// what is there for everyone, and what is refused must leave nothing behind: with a full
// table nobody new could get in.
func TestWideNetworksAreLimitedToo(t *testing.T) {
	l := DefaultLimits()
	var now time.Time
	for _, c := range []struct {
		width string
		addr  func(i int) string
		want  int
	}{
		{"/56", func(i int) string { return fmt.Sprintf("2001:db8:2:%x::1", i%256) }, 4 * l.NewEndpoints},
		{"/48", func(i int) string { return fmt.Sprintf("2001:db8:1:%x::1", i) }, 16 * l.NewEndpoints},
		{"/32", func(i int) string { return fmt.Sprintf("2001:db8:%x:1::1", i) }, 64 * l.NewEndpoints},
	} {
		now = time.Unix(1_800_000_000, 0)
		h := newHourly(func() time.Time { return now })
		n := 0
		for i := range 60_000 {
			if _, ok := h.allow(newEndpointLimits(c.addr(i), l)...); ok {
				n++
			}
		}
		if n != c.want || 2*n > l.NewEndpointsAll {
			t.Errorf("one %s got %d of %d, want %d", c.width, n, l.NewEndpointsAll, c.want)
		}
		if most := (len(addressWidths) + 1) * n; len(h.seen) > most {
			t.Errorf("one %s left %d keys for %d allowed", c.width, len(h.seen), n)
		}
		for _, other := range []string{"2001:db9::1", "192.0.2.1", "::ffff:192.0.2.2"} {
			if _, ok := h.allow(newEndpointLimits(other, l)...); !ok {
				t.Errorf("after one %s, %s was refused", c.width, other)
			}
		}
		now = now.Add(time.Hour)
		if _, ok := h.allow(newEndpointLimits(c.addr(0), l)...); !ok || len(h.seen) != len(addressWidths)+1 {
			t.Errorf("in the next hour: %v, %d keys", ok, len(h.seen))
		}
	}
}

func TestLimits(t *testing.T) {
	b := newBench(t, func(c *Config) {
		c.Limits = Limits{Messages: 2, NewEndpoints: 2, NewEndpointsAll: 5}
		c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	})
	b.now = time.Unix(1_800_000_000, 0).Truncate(time.Hour)
	body, _ := json.Marshal(map[string]any{"token": phoneToken, "vapidKey": b.vapid.PublicKeyBase64URL()})
	from := func(remote, forwarded string) int {
		return b.ask(string(body), func(r *http.Request) {
			r.RemoteAddr = remote
			if forwarded != "" {
				r.Header.Set("X-Forwarded-For", forwarded)
			}
		}).Code
	}
	for i, c := range []struct {
		remote, forwarded string
		want              int
	}{
		{"10.0.0.1:1", "2001:db8:1:2::1", 201},
		{"10.0.0.1:1", "2001:db8:1:2:ffff::9", 201},
		{"10.0.0.1:1", "2001:db8:1:2:3::4", 429},          // the same /64
		{"10.0.0.1:1", "192.0.2.1, 2001:db8:1:2::5", 429}, // what the caller wrote itself
		{"198.51.100.1:1", "192.0.2.77", 201},             // not through the proxy: its own address
		{"198.51.100.1:1", "192.0.2.78", 201},
		{"198.51.100.1:1", "192.0.2.79", 429},
		{"10.0.0.1:1", "192.0.2.1", 201},
		{"10.0.0.1:1", "192.0.2.2", 429}, // the limit for everyone
	} {
		if got := from(c.remote, c.forwarded); got != c.want {
			t.Errorf("request %d (%s, %s): %d, want %d", i, c.remote, c.forwarded, got, c.want)
		}
	}
	b.now = b.now.Add(time.Hour)
	if got := from("10.0.0.1:1", "192.0.2.2"); got != 201 {
		t.Errorf("in the next hour: %d", got)
	}

	b = newBench(t, func(c *Config) { c.Limits.Messages = 2 })
	b.now = time.Unix(b.now.Unix(), 0)
	p, one, two := newPhone(t), b.endpoint(false), b.endpoint(false)
	b.now = time.Now()
	var codes []int
	for _, ep := range []string{one, one, one, two} {
		_, code := b.send(b.vapid, p, ep, "x")
		codes = append(codes, code)
	}
	if codes[1] != 201 || codes[2] != 429 || codes[3] != 201 || b.apple.count() != 3 {
		t.Errorf("messages: %v, Apple got %d", codes, b.apple.count())
	}
}

func TestUnusedEndpointsGo(t *testing.T) {
	b := newBench(t, nil)
	p, used, unused := newPhone(t), b.endpoint(false), b.endpoint(false)
	start := b.now
	later := func(days int) { b.now = start.Add(time.Duration(days) * 24 * time.Hour) }
	sweep := func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		b.relay.Run(ctx)
	}
	later(90)
	sweep()
	if b.relay.book.Len() != 2 {
		t.Fatalf("on day 90: %d left, want both", b.relay.book.Len())
	}
	// The sender signs with the real clock, so the day of use is written directly.
	_ = b.relay.book.Used(strings.TrimPrefix(used, origin+"/p/"), b.relay.today())
	later(91)
	sweep()
	b.now = start
	if res, _ := b.send(b.vapid, p, used, "x"); res != webpush.Delivered {
		t.Errorf("the used one: %v", res)
	}
	if res, _ := b.send(b.vapid, p, unused, "x"); res != webpush.Gone {
		t.Errorf("the unused one: %v", res)
	}
}

// Whatever happens, no line of the log names a phone, an endpoint or a server.
func TestTheLogNamesNobody(t *testing.T) {
	b := newBench(t, nil)
	p, endpoint := newPhone(t), b.endpoint(false)
	for _, c := range []struct {
		status int
		reason string
	}{{200, ""}, {403, "x"}, {429, ""}, {400, "Odd"}, {500, ""}} {
		b.apple.answer(c.status, c.reason)
		b.send(b.vapid, p, endpoint, "x")
	}
	b.apple.Close() // no answer at all: Go's own error quotes the whole address
	if _, code := b.send(b.vapid, p, endpoint, "x"); code != http.StatusServiceUnavailable {
		t.Errorf("without Apple: %d", code)
	}
	body, _ := json.Marshal(map[string]any{"token": phoneToken, "vapidKey": b.vapid.PublicKeyBase64URL()})
	if rec := b.ask(string(body), nil); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), phoneToken) {
		t.Errorf("an endpoint without Apple: %d %s", rec.Code, rec.Body)
	}
	log := b.log.String()
	if !strings.Contains(log, "level=ERROR") || !strings.Contains(log, "level=WARN") {
		t.Fatalf("the control: something was logged, or this proves nothing: %q", log)
	}
	for what, secret := range map[string]string{"the phone": phoneToken, "the endpoint": strings.TrimPrefix(endpoint, origin+"/p/"), "the server": b.vapid.PublicKeyBase64URL(), "an address": "192.0.2.1"} {
		if strings.Contains(log, secret) {
			t.Errorf("the log names %s: %s", what, log)
		}
	}
	if _, err := b.relay.apple.send(context.Background(), Entry{Token: phoneToken}, message{body: []byte("x")}); err == nil || strings.Contains(err.Error(), phoneToken) {
		t.Errorf("the error of a failed request: %v", err)
	}
}

func TestAppleTokenIsReusedAndRenewed(t *testing.T) {
	b := newBench(t, nil)
	at := func(d time.Duration) string {
		b.now = b.now.Add(d)
		tok, err := b.relay.apple.providerToken()
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	first := at(0)
	if at(39*time.Minute) != first {
		t.Error("a new token within twenty minutes is refused by Apple")
	}
	if at(2*time.Minute) == first {
		t.Error("the token was used past its time")
	}
}
