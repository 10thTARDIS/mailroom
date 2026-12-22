// SPDX-License-Identifier: AGPL-3.0-only

package compose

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

// attachedParts parses built bytes and returns every part of the top-level
// multipart/mixed with its media type, filename and DECODED content.
type builtPart struct {
	mediaType string
	filename  string
	data      []byte
}

func partsOf(t *testing.T, raw []byte) []builtPart {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("parse built message: %v", err)
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		t.Fatalf("top-level type = %q (%v), want a multipart", mt, err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var out []builtPart
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		body, _ := io.ReadAll(p)
		pmt, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		if strings.EqualFold(p.Header.Get("Content-Transfer-Encoding"), "base64") {
			dec, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(body)), ""))
			if err != nil {
				t.Fatalf("decode part: %v", err)
			}
			body = dec
		}
		out = append(out, builtPart{mediaType: pmt, filename: p.FileName(), data: body})
	}
}

// Forward as attachment (ADR-051 §8 item 7): the original rides along as a
// message/rfc822 part whose decoded bytes are EXACTLY the stored message,
// including bytes a text pipeline would damage (bare LF, 8-bit, a long line, a
// trailing blank line).
func TestMessageAttachedWholeIsByteIdentical(t *testing.T) {
	original := []byte("From: Alice <alice@example.net>\r\nTo: you@example.com\r\nSubject: Booking confirmation\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" +
		"<table role=\"presentation\"><tr><td>caf\xc3\xa9 \xe2\x82\xac</td></tr></table>\n" +
		strings.Repeat("x", 3000) + "\r\n\r\n")

	b := mustBuild(t, Draft{
		From:     Address{Email: "me@example.com"},
		To:       []Address{{Email: "friend@example.net"}},
		Subject:  "Fwd: Booking confirmation",
		TextBody: "",
		Attachments: []Attachment{{
			Name: "Booking confirmation.eml", Type: "message/rfc822", Data: original,
		}},
	})

	var found *builtPart
	for _, p := range partsOf(t, b.Raw) {
		if p.mediaType == "message/rfc822" {
			p := p
			found = &p
		}
	}
	if found == nil {
		t.Fatalf("no message/rfc822 part in the built message:\n%.400s", b.Raw)
	}
	if found.filename != "Booking confirmation.eml" {
		t.Errorf("filename = %q", found.filename)
	}
	if !bytes.Equal(found.data, original) {
		t.Fatalf("the attached message is not byte-identical to the original (%d bytes vs %d)", len(found.data), len(original))
	}
	if !b.HasAttachments {
		t.Error("HasAttachments must be true for a forward as attachment")
	}
}

// The Bcc strip a forwarded message goes through (internal/api resolveAttachments)
// is compose.SendPayload: a sent copy loses only its Bcc field, a received
// message (no Bcc) is returned byte for byte.
func TestSendPayloadForAForwardedMessage(t *testing.T) {
	received := []byte("From: a@example.net\r\nTo: me@example.com\r\nSubject: x\r\n\r\nbody\r\n")
	if !bytes.Equal(SendPayload(received), received) {
		t.Fatal("a received message must stay byte-identical")
	}
	sent := []byte("From: me@example.com\r\nBcc: hidden@example.org,\r\n other@example.org\r\nSubject: x\r\n\r\nBcc: in the body stays\r\n")
	got := string(SendPayload(sent))
	want := "From: me@example.com\r\nSubject: x\r\n\r\nBcc: in the body stays\r\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
