// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// One-click unsubscribe (#390, ADR-070) against a real Postgres and blob store,
// with really signed messages. Only the last step, the connection, is a double:
// internal/unsubscribe tests that against a real server.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/dkimverify"
	"mailroom/internal/store"
	"mailroom/internal/unsubscribe"
)

// fakeSender is the sender's server.
type fakeSender struct {
	mu     sync.Mutex
	urls   []string
	status int
	hold   chan struct{} // when set, an answer waits for it
	cut    context.CancelFunc
}

func (f *fakeSender) Do(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.urls = append(f.urls, r.URL.String())
	status, hold, cut := f.status, f.hold, f.cut
	f.mu.Unlock()
	if cut != nil {
		cut() // the person closes the page
	}
	if hold != nil {
		<-hold
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	if status == 0 {
		return nil, errors.New("no route to https://secret.example/token")
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
}

func (f *fakeSender) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.urls)
}

const unsubToken = "tok-3f9a"

type signedMail struct {
	prv ed25519.PrivateKey
	rec string
}

func newSignedMail(t *testing.T) signedMail {
	t.Helper()
	pub, prv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signedMail{prv, "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)}
}

func (s signedMail) prover() unsubscribe.Prover {
	return dkimverify.New(dkimverify.Options{LookupTXT: func(context.Context, string) ([]string, error) { return []string{s.rec}, nil }})
}

func (s signedMail) raw(t *testing.T, subject, host string) []byte {
	t.Helper()
	msg := "List-Unsubscribe: <https://" + host + "/u/" + unsubToken + ">\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
		"From: Alice <alice@example.com>\r\nTo: you@example.org\r\nSubject: " + subject + "\r\n\r\nbody\r\n"
	var out bytes.Buffer
	if err := dkim.Sign(&out, strings.NewReader(msg), &dkim.SignOptions{Domain: "example.com", Selector: "s1", Signer: s.prv,
		HeaderKeys: []string{"From", "Subject", "List-Unsubscribe", "List-Unsubscribe-Post"}}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func (h *composeHarness) oneClickWith(f *fakeSender, s signedMail) {
	WithOneClickUnsubscribe(f, s.prover)(h.api)
}

func unsubCall(t *testing.T, h *composeHarness, ctx context.Context, method string, as ulid.ULID, args map[string]any) (map[string]any, *MethodError) {
	t.Helper()
	raw, mErr := h.api.methods[method](ctx, as, mustJSON(t, args))
	if mErr != nil {
		return nil, mErr
	}
	if strings.Contains(string(raw), unsubToken) {
		t.Errorf("%s returned the address: %s", method, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func TestOneClickUnsubscribe(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "oneclick-"+store.NewULID().String())
	s := newSignedMail(t)
	sender := &fakeSender{status: 200}
	h.oneClickWith(sender, s)
	id := seedRawMessage(t, h, u, s.raw(t, "one", "u.example.com")).String()
	do := func(method string, args map[string]any) map[string]any {
		t.Helper()
		res, mErr := unsubCall(t, h, ctx, method, u.UserID, args)
		if mErr != nil {
			t.Fatalf("%s %v: %+v", method, args, mErr)
		}
		return res
	}

	c := do("Unsubscribe/check", map[string]any{"emailId": id})
	if c["oneClick"] != true || c["host"] != "u.example.com" || c["reason"] != nil || c["lastRequest"] != nil {
		t.Fatalf("check = %v", c)
	}
	if sender.count() != 0 {
		t.Fatal("a check sent something")
	}

	// The person was asked about another host: nothing goes out.
	if _, mErr := unsubCall(t, h, ctx, "Unsubscribe/send", u.UserID, map[string]any{"emailId": id, "host": "other.example"}); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("wrong host: %+v", mErr)
	}
	r := do("Unsubscribe/send", map[string]any{"emailId": id, "host": "u.example.com"})
	req, _ := r["request"].(map[string]any)
	if r["sent"] != true || req["outcome"] != "accepted" || sender.count() != 1 {
		t.Fatalf("send = %v, %d requests", r, sender.count())
	}
	if want := "https://u.example.com/u/" + unsubToken; sender.urls[0] != want {
		t.Errorf("went to %q, want %q", sender.urls[0], want)
	}

	// Again within a day, from another message of the same list too.
	id2 := seedRawMessage(t, h, u, s.raw(t, "two", "u.example.com")).String()
	for _, m := range []string{id, id2} {
		if c := do("Unsubscribe/check", map[string]any{"emailId": m}); c["lastRequest"].(map[string]any)["id"] != req["id"] {
			t.Errorf("check after sending = %v", c)
		}
		again := do("Unsubscribe/send", map[string]any{"emailId": m, "host": "u.example.com"})
		if again["sent"] != false || again["reason"] != "alreadySent" || again["request"].(map[string]any)["id"] != req["id"] {
			t.Errorf("second press = %v", again)
		}
	}
	if sender.count() != 1 {
		t.Fatalf("%d requests after the second press, want 1", sender.count())
	}
	// Told, and asked again. No answer this time, and no error text with the address.
	sender.status = 0
	r = do("Unsubscribe/send", map[string]any{"emailId": id2, "host": "u.example.com", "lastRequestId": req["id"]})
	if r["sent"] != true || r["request"].(map[string]any)["outcome"] != "unreachable" || sender.count() != 2 {
		t.Errorf("send again = %v, %d requests", r, sender.count())
	}

	// Activity has both, with the sender and the host and not the address.
	raw, mErr := h.api.activityList(ctx, u.UserID, mustJSON(t, map[string]any{"sources": []string{"unsubscribe"}}))
	if mErr != nil {
		t.Fatal(mErr)
	}
	if strings.Contains(string(raw), unsubToken) {
		t.Errorf("Activity carries the address: %s", raw)
	}
	var act struct{ List []activityEntry }
	if err := json.Unmarshal(raw, &act); err != nil {
		t.Fatal(err)
	}
	if len(act.List) != 2 {
		t.Fatalf("Activity = %s", raw)
	}
	for i, want := range []string{"unreachable", "accepted"} {
		e := act.List[i]
		if e.Source != "unsubscribe" || *e.Outcome != want || *e.KeyName != "alice@example.com" || *e.Method != "u.example.com" ||
			e.Object == nil || !e.Object.Exists {
			t.Errorf("entry %d = %+v, want %s", i, e, want)
		}
	}
}

// Presses at once, while the sender's server is slow, send one request.
func TestOneClickUnsubscribeDoublePress(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "oneclickd-"+store.NewULID().String())
	s := newSignedMail(t)
	sender := &fakeSender{status: 200, hold: make(chan struct{})}
	h.oneClickWith(sender, s)
	id := seedRawMessage(t, h, u, s.raw(t, "one", "u.example.com")).String()
	const n = 4
	res := make(chan bool, n)
	for range n {
		go func() {
			raw, mErr := h.api.unsubscribeSend(context.Background(), u.UserID, mustJSON(t, map[string]any{"emailId": id, "host": "u.example.com"}))
			if mErr != nil {
				t.Errorf("send: %+v", mErr)
			}
			res <- strings.Contains(string(raw), `"sent":true`)
		}()
	}
	for range n - 1 { // the others answer while the first still waits
		if <-res {
			t.Error("a second press was sent")
		}
	}
	close(sender.hold)
	if !<-res || sender.count() != 1 {
		t.Errorf("%d requests, want 1", sender.count())
	}
}

// Closing the page after the request went out doesn't lose its answer.
func TestOneClickUnsubscribeSurvivesALeavingPerson(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "oneclickl-"+store.NewULID().String())
	s := newSignedMail(t)
	ctx, cancel := context.WithCancel(context.Background())
	sender := &fakeSender{status: 204, cut: cancel}
	h.oneClickWith(sender, s)
	id := seedRawMessage(t, h, u, s.raw(t, "one", "u.example.com")).String()
	_, _ = h.api.unsubscribeSend(ctx, u.UserID, mustJSON(t, map[string]any{"emailId": id, "host": "u.example.com"}))
	if ctx.Err() == nil {
		t.Fatal("the fixture never canceled")
	}
	var outcome string
	superScan2(t, &rlsHarness{composeHarness: h}, `SELECT outcome FROM app.unsubscribe_requests WHERE user_id = $1`, []any{u.UserID.String()}, &outcome)
	if outcome != "accepted" {
		t.Errorf("outcome = %q", outcome)
	}
}

func TestOneClickUnsubscribeRefusals(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "oneclickr-"+store.NewULID().String())
	s, other := newSignedMail(t), newSignedMail(t)
	sender := &fakeSender{status: 200}
	h.oneClickWith(sender, s)
	add := func(raw []byte) string { return seedRawMessage(t, h, u, raw).String() }
	twice := append([]byte("List-Unsubscribe: <https://evil.example/x>\r\n"), s.raw(t, "twice", "u.example.com")...)
	mine := add(s.raw(t, "mine", "u.example.com"))
	if _, err := h.super.Exec(ctx, `UPDATE app.messages SET local_mailbox_id = $2 WHERE id = $1`, mine, u.InboxID.String()); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, id, check, send string
	}{
		{"a second header above the signed one", add(twice), "ambiguous", "ambiguous"},
		{"no headers", add([]byte("From: a@example.com\r\n\r\nx\r\n")), "notOffered", "notOffered"},
		// The offer reads what is stored; only pressing checks the signature.
		{"signed with another key", add(other.raw(t, "forged", "u.example.com")), "", "notVerified"},
		{"the user's own message", mine, "notOffered", "notOffered"},
	} {
		got, mErr := unsubCall(t, h, ctx, "Unsubscribe/check", u.UserID, map[string]any{"emailId": c.id})
		if mErr != nil {
			t.Fatalf("%s: check: %+v", c.name, mErr)
		}
		if why, _ := got["reason"].(string); why != c.check || (got["oneClick"] == true) != (c.check == "") {
			t.Errorf("%s: check = %v, want %q", c.name, got, c.check)
		}
		got, mErr = unsubCall(t, h, ctx, "Unsubscribe/send", u.UserID, map[string]any{"emailId": c.id, "host": "u.example.com"})
		if mErr != nil {
			t.Fatalf("%s: send: %+v", c.name, mErr)
		}
		if got["sent"] != false || got["reason"] != c.send || got["request"] != nil {
			t.Errorf("%s: send = %v, want %q", c.name, got, c.send)
		}
	}
	if sender.count() != 0 {
		t.Errorf("%d requests went out", sender.count())
	}
	var n int
	superScan2(t, &rlsHarness{composeHarness: h}, `SELECT count(*) FROM app.unsubscribe_requests WHERE user_id = $1`, []any{u.UserID.String()}, &n)
	if n != 0 {
		t.Errorf("%d requests recorded for refusals", n)
	}
	// A server without it says so.
	h.api.oneClick = nil
	for _, m := range []string{"Unsubscribe/check", "Unsubscribe/send"} {
		if got, mErr := unsubCall(t, h, ctx, m, u.UserID, map[string]any{"emailId": mine, "host": "u.example.com"}); mErr != nil || got["reason"] != "unavailable" {
			t.Errorf("%s unwired = %v, %+v", m, got, mErr)
		}
	}
}

// B's message, named by A: not found, nothing sent and nothing recorded, with
// A's own message as the control.
func probeUnsubscribe(method string) func(t *testing.T, h *rlsHarness, a, b rlsUser) {
	return func(t *testing.T, h *rlsHarness, a, b rlsUser) {
		s := newSignedMail(t)
		sender := &fakeSender{status: 200}
		h.oneClickWith(sender, s)
		run := store.NewULID().String()
		mine := seedRawMessage(t, h.composeHarness, a.apiFixture, s.raw(t, "a-"+run, "u.example.com"))
		theirs := seedRawMessage(t, h.composeHarness, b.apiFixture, s.raw(t, "b-"+run, "u.example.com"))
		// The other probes count A's messages in the shared harness.
		t.Cleanup(func() {
			if _, err := h.super.Exec(context.Background(), `DELETE FROM app.messages WHERE id = ANY($1)`,
				[]string{mine.String(), theirs.String()}); err != nil {
				t.Errorf("clean up: %v", err)
			}
		})
		if _, mErr := invokeAs(t, h, method, a.UserID, map[string]any{"emailId": theirs.String(), "host": "u.example.com"}); mErr == nil || mErr.Type != errNotFound {
			t.Errorf("%s on B's message = %+v, want notFound", method, mErr)
		}
		if sender.count() != 0 {
			t.Errorf("%s on B's message sent %d requests", method, sender.count())
		}
		if _, mErr := invokeAs(t, h, method, a.UserID, map[string]any{"emailId": mine.String(), "host": "u.example.com"}); mErr != nil {
			t.Errorf("control: %s on A's own message: %+v", method, mErr)
		}
	}
}
