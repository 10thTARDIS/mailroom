// SPDX-License-Identifier: AGPL-3.0-only

package unsubscribe

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mailroom/internal/egress"
	"mailroom/internal/egress/egresstest"
)

// The real client against a real TLS server. The guarded client offers no way
// to trust a test certificate, on purpose, so the process trusts it instead:
// SSL_CERT_FILE is read once, before the first connection.
func TestMain(m *testing.M) { os.Exit(run(m)) }

func run(m *testing.M) int {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	dir, err := os.MkdirTemp("", "unsub")
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	f := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(f, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		log.Fatal(err)
	}
	_ = os.Setenv("SSL_CERT_FILE", f)
	return m.Run()
}

func anyPort(*url.URL) error { return nil }

func offerFor(t *testing.T, raw string) *Offer {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &Offer{Address: u, Host: u.Hostname()}
}

// loopbackClient is NewClient with loopback admitted, and nothing else changed.
func loopbackClient() *egress.Client {
	p := policy()
	p.Exempt = netip.Addr.IsLoopback
	return egress.New(p)
}

type seen struct {
	mu   sync.Mutex
	reqs []string
}

func (s *seen) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.reqs...)
}

func server(t *testing.T, s *seen, answer http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, fmt.Sprintf("%s %s %q type=%q agent=%q cookie=%q auth=%q referer=%q", r.Method, r.URL.RequestURI(), b,
			r.Header.Get("Content-Type"), r.UserAgent(), r.Header.Get("Cookie"), r.Header.Get("Authorization"), r.Referer()))
		s.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSendMakesTheOneRequest(t *testing.T) {
	var s seen
	srv := server(t, &s, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
	out, status := send(context.Background(), loopbackClient(), offerFor(t, srv.URL+"/u/tok?x=1"), anyPort)
	if out != Accepted || status != 202 {
		t.Errorf("outcome %q, status %d", out, status)
	}
	want := `POST /u/tok?x=1 "List-Unsubscribe=One-Click" type="application/x-www-form-urlencoded" agent="Mailroom" cookie="" auth="" referer=""`
	if got := s.list(); len(got) != 1 || got[0] != want {
		t.Errorf("the server saw %q, want one %q", got, want)
	}
}

func TestSendFollowsNoRedirectAndNeverRetries(t *testing.T) {
	for _, code := range []int{301, 302, 303, 307, 308, 400, 404, 429, 500, 503} {
		var s seen
		srv := server(t, &s, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("Location", "/elsewhere")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(code)
		})
		out, status := send(context.Background(), loopbackClient(), offerFor(t, srv.URL+"/u"), anyPort)
		if out != Refused || status != code {
			t.Errorf("%d: outcome %q, status %d", code, out, status)
		}
		if got := s.list(); len(got) != 1 {
			t.Errorf("%d: the server saw %d requests: %q", code, len(got), got)
		}
	}
}

func TestSendDoesNotWaitForTheBody(t *testing.T) {
	var s seen
	stop := make(chan struct{})
	srv := server(t, &s, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-stop
	})
	t.Cleanup(func() { close(stop) })
	start := time.Now()
	if out, _ := send(context.Background(), loopbackClient(), offerFor(t, srv.URL+"/u"), anyPort); out != Accepted {
		t.Errorf("outcome %q", out)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("waited %s for a body nobody reads", d)
	}
}

func TestSendIsUnreachableWithoutAnAnswer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var s seen
	stop := make(chan struct{})
	srv := server(t, &s, func(http.ResponseWriter, *http.Request) { <-stop })
	t.Cleanup(func() { close(stop) })
	if out, status := send(ctx, loopbackClient(), offerFor(t, srv.URL+"/u"), anyPort); out != Unreachable || status != 0 {
		t.Errorf("outcome %q, status %d", out, status)
	}
	if len(s.list()) != 1 {
		t.Errorf("the server saw %d requests, want 1", len(s.list()))
	}
}

// The shipped client never connects to the operator's own network.
func TestSendNeverConnectsToAPrivateAddress(t *testing.T) {
	l := egresstest.Listen(t, nil)
	target := offerFor(t, fmt.Sprintf("https://127.0.0.1:%d/u", l.Port()))
	if out, _ := send(context.Background(), NewClient(), target, anyPort); out != Unreachable {
		t.Errorf("outcome %q", out)
	}
	if n := l.Connections(t); n != 0 {
		t.Errorf("%d connections reached a private address", n)
	}
	// Control: the same address, admitted, is connected to.
	_, _ = send(context.Background(), loopbackClient(), target, anyPort)
	if n := l.Connections(t); n != 1 {
		t.Errorf("control: %d connections, want 1", n)
	}
}

// Send, unlike send, holds the address to https on port 443.
func TestSendRefusesAnotherPort(t *testing.T) {
	l := egresstest.Listen(t, nil)
	if out, _ := Send(context.Background(), loopbackClient(), offerFor(t, fmt.Sprintf("https://127.0.0.1:%d/u", l.Port()))); out != Unreachable {
		t.Errorf("outcome %q", out)
	}
	if n := l.Connections(t); n != 0 {
		t.Errorf("%d connections", n)
	}
	if !strings.Contains(checkAddress(offerFor(t, "http://news.example.net/u").Address).Error(), "not permitted") {
		t.Error("http accepted")
	}
}
