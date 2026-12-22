// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"strings"
	"testing"
)

func quoteDraft(t *testing.T, h *composeHarness, uid apiFixture, emailID, kind string) map[string]any {
	t.Helper()
	return call(t, h.api.emailSet, uid.UserID, map[string]any{"create": map[string]any{"q": map[string]any{
		"from":       []map[string]any{{"email": "me@example.com"}},
		"to":         []map[string]any{{"email": "friend@example.net"}},
		"subject":    "Re: Your booking",
		"bodyValues": map[string]any{"1": map[string]any{"value": "<p>My note</p>"}},
		"htmlBody":   []map[string]any{{"partId": "1"}},
		"quoteOf":    map[string]any{"emailId": emailID, "kind": kind},
	}}})
}

// The stored draft IS the assembled message (it syncs to the provider's Drafts
// folder as full MIME), a resumed draft reads its original back through the
// quoteOf property, and the other user cannot quote this one's mail.
func TestQuotedDraftIsStoredAssembledAndRefusesAnotherUsersMessage(t *testing.T) {
	h := newComposeHarness(t)
	a, b := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	seedSendable(t, h.super, b, "me@example.com", "")
	orig := seedRawMessage(t, h, a, relatedMessage(bookingHTML, "Booking ABC123 is confirmed."))
	theirs := seedRawMessage(t, h, b, relatedMessage(bookingHTML, "Not yours."))

	res := quoteDraft(t, h, a, orig.String(), "reply")
	id, _ := res["created"].(map[string]any)["q"].(map[string]any)["id"].(string)
	if id == "" {
		t.Fatalf("CONTROL FAILED: quoting one's own message did not create a draft: %#v", res)
	}
	raw := string(storedBytes(t, h, h.blobs, a.UserID, id))
	for _, want := range []string{`role=3D"presentation"`, "My note", "data-mailroom-original", "image/png"} {
		if !strings.Contains(raw, want) && !strings.Contains(strings.ReplaceAll(raw, "=\r\n", ""), strings.ReplaceAll(want, "=3D", "=")) {
			t.Errorf("the stored draft lacks %q", want)
		}
	}
	if !strings.Contains(raw, "X-Mailroom-Quote-Of: "+orig.String()+" reply") {
		t.Error("the stored draft does not record its original")
	}

	got := call(t, h.api.emailGet, a.UserID, map[string]any{"ids": []string{id}, "properties": []string{"id", "quoteOf"}})
	q, _ := got["list"].([]any)[0].(map[string]any)["quoteOf"].(map[string]any)
	if q["emailId"] != orig.String() || q["kind"] != "reply" {
		t.Errorf("quoteOf read back = %#v", q)
	}

	// Another user's message: refused, and nothing is created.
	refused := quoteDraft(t, h, a, theirs.String(), "forward")
	if created, _ := refused["created"].(map[string]any); len(created) != 0 {
		t.Fatalf("a draft was created quoting ANOTHER USER's message: %#v", refused)
	}
	if e := setError(t, refused, "notCreated", "q"); e["type"] != "notFound" {
		t.Errorf("error = %#v, want notFound", e)
	}
}

// ADR-037: an encrypted original is never quoted by the server.
func TestQuotingAnEncryptedOriginalIsRefused(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	enc := []byte("From: a@example.net\r\nTo: me@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/encrypted; protocol=\"application/pgp-encrypted\"; boundary=\"e\"\r\n\r\n" +
		"--e\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n--e\r\n" +
		"Content-Type: application/octet-stream\r\n\r\n-----BEGIN PGP MESSAGE-----\r\nAAAA\r\n-----END PGP MESSAGE-----\r\n--e--\r\n")
	id := seedRawMessage(t, h, a, enc)
	res := quoteDraft(t, h, a, id.String(), "reply")
	if e := setError(t, res, "notCreated", "q"); e["type"] != "invalidProperties" {
		t.Errorf("error = %#v, want invalidProperties", e)
	}
}

// NO SILENT ALTERATION ON SEND (#456): a draft whose original had to fall back to
// plain text is saved (and says so), but its send is refused until the user
// accepts the plain text. Negative control: with acceptPlain the same draft sends.
func TestSendOfAPlainTextFallbackNeedsTheUsersAcceptance(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	orig := seedRawMessage(t, h, a, relatedMessage(bookingHTML, "Booking ABC123 is confirmed."))
	quoteForceUnstable = true
	defer func() { quoteForceUnstable = false }()

	create := func(accept bool) (string, map[string]any) {
		res := call(t, h.api.emailSet, a.UserID, map[string]any{"create": map[string]any{"q": map[string]any{
			"from":    []map[string]any{{"email": "me@example.com"}},
			"to":      []map[string]any{{"email": "friend@example.net"}},
			"subject": "Fwd: Your booking",
			"quoteOf": map[string]any{"emailId": orig.String(), "kind": "forward", "acceptPlain": accept},
		}}})
		obj, _ := res["created"].(map[string]any)["q"].(map[string]any)
		id, _ := obj["id"].(string)
		if id == "" || obj["quoteFallback"] != true {
			t.Fatalf("the save must succeed and say it fell back: %#v", res)
		}
		return id, res
	}
	submit := func(id string) map[string]any {
		return call(t, h.api.submissionSet, a.UserID, map[string]any{"create": map[string]any{"s": map[string]any{
			"emailId": id,
		}}})
	}

	id, _ := create(false)
	res := submit(id)
	if created, _ := res["created"].(map[string]any); len(created) != 0 {
		t.Fatalf("a plain-text fallback was SENT without the user's acceptance: %#v", res)
	}
	e := setError(t, res, "notCreated", "s")
	if d, _ := e["description"].(string); !strings.Contains(d, "Send it as an attachment instead, or send it as plain text") {
		t.Errorf("the refusal must say what to do: %q", d)
	}

	id2, _ := create(true)
	if res := submit(id2); len(res["created"].(map[string]any)) != 1 {
		t.Fatalf("CONTROL FAILED: the accepted draft was not sent: %#v", res)
	}
}
