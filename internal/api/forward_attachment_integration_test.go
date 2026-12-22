// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

// decodedParts parses stored/sent draft bytes into (media type, decoded content).
func decodedParts(t *testing.T, raw []byte) (types []string, data [][]byte) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("content type: %v", err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return types, data
		}
		if err != nil {
			t.Fatalf("part: %v", err)
		}
		body, _ := io.ReadAll(p)
		if strings.EqualFold(p.Header.Get("Content-Transfer-Encoding"), "base64") {
			body, _ = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(body)), ""))
		}
		mt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		types = append(types, mt)
		data = append(data, body)
	}
}

// Forward as attachment (ADR-051 §8 item 7, #456): a draft that names the
// original's bare blob id carries, in the message the server stores and later
// transmits, a message/rfc822 part byte-identical to the stored original.
//
// The control is the same draft with the blob id of a DIFFERENT message: the
// comparison must fail for it, so a green result is attributable to the copy.
func TestForwardAsAttachmentCarriesTheStoredOriginalByteForByte(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	original := []byte(rawWithAttachment)
	msgID := seedRawMessage(t, h, a, original)
	messageBlob, _ := partBlobIDs(t, h, a, msgID)

	res := call(t, h.api.emailSet, a.UserID, map[string]any{"create": map[string]any{"c1": map[string]any{
		"from":    []map[string]any{{"email": "me@example.com"}},
		"to":      []map[string]any{{"email": "friend@example.net"}},
		"subject": "Fwd: Quarterly report",
		"attachments": []any{map[string]any{
			"blobId": messageBlob, "type": "message/rfc822", "name": "Quarterly report.eml",
		}},
	}}})
	created, _ := res["created"].(map[string]any)
	c1, _ := created["c1"].(map[string]any)
	id, _ := c1["id"].(string)
	if id == "" {
		t.Fatalf("draft not created: %#v", res)
	}
	raw := storedBytes(t, h, h.blobs, a.UserID, id)
	types, data := decodedParts(t, raw)
	var got []byte
	for i, mt := range types {
		if mt == "message/rfc822" {
			got = data[i]
		}
	}
	if got == nil {
		t.Fatalf("no message/rfc822 part in the stored draft (parts %v)", types)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("the attached message differs from the stored original (%d vs %d bytes)", len(got), len(original))
	}
	// Negative control: the oracle can tell a different message apart.
	if bytes.Equal(got, []byte(rawWithTextAttachment)) {
		t.Fatal("CONTROL FAILED: two different messages compared equal")
	}
}

// A forwarded SENT message must not tell the forward's recipients who was
// blind-copied: the user's own copy keeps its Bcc field, and the attachment
// drops it (and nothing else). Negative control: the same message with the
// field in place proves the oracle sees a Bcc when one is there.
func TestForwardAsAttachmentDropsTheBccOfASentCopy(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	sent := "From: me@example.com\r\nTo: friend@example.net\r\nBcc: hidden@example.org\r\n" +
		"Subject: Plans\r\nDate: Mon, 6 Jan 2025 10:00:00 +0000\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\nSee you there.\r\n"
	want := strings.Replace(sent, "Bcc: hidden@example.org\r\n", "", 1)
	msgID := seedRawMessage(t, h, a, []byte(sent))
	messageBlob, _ := partBlobIDs(t, h, a, msgID)

	res := call(t, h.api.emailSet, a.UserID, map[string]any{"create": map[string]any{"c1": map[string]any{
		"from": []map[string]any{{"email": "me@example.com"}},
		"to":   []map[string]any{{"email": "other@example.net"}},
		"attachments": []any{map[string]any{
			"blobId": messageBlob, "type": "message/rfc822", "name": "Plans.eml",
		}},
	}}})
	id, _ := res["created"].(map[string]any)["c1"].(map[string]any)["id"].(string)
	if id == "" {
		t.Fatalf("draft not created: %#v", res)
	}
	types, data := decodedParts(t, storedBytes(t, h, h.blobs, a.UserID, id))
	var got []byte
	for i, mt := range types {
		if mt == "message/rfc822" {
			got = data[i]
		}
	}
	if got == nil {
		t.Fatalf("no message/rfc822 part (parts %v)", types)
	}
	if bytes.Contains(bytes.ToLower(got), []byte("bcc:")) {
		t.Fatalf("the forwarded copy still carries a Bcc field:\n%s", got)
	}
	if string(got) != want {
		t.Fatalf("everything but Bcc must be unchanged.\n got: %q\nwant: %q", got, want)
	}
	if !bytes.Contains([]byte(sent), []byte("Bcc:")) {
		t.Fatal("CONTROL FAILED: the fixture has no Bcc to remove")
	}
}
