// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"os"
	"strings"
	"testing"
)

// A forwarded SENT message must not carry its Bcc field (#456). The unit-level
// guard: the function resolveAttachments runs every attachment through, and a
// check that resolveAttachments really does run them through it (the
// integration test needs a database; this one fails without one).
func TestAttachedMessageLosesItsBccAndNothingElse(t *testing.T) {
	sent := []byte("From: me@example.com\r\nTo: f@example.net\r\nBcc: hidden@example.org\r\nSubject: s\r\n\r\nbody\r\n")
	got := attachedBytes(sent, true, "")
	if strings.Contains(strings.ToLower(string(got)), "bcc:") {
		t.Fatalf("the Bcc field survived:\n%s", got)
	}
	if want := strings.Replace(string(sent), "Bcc: hidden@example.org\r\n", "", 1); string(got) != want {
		t.Fatalf("something other than Bcc changed:\n%q", got)
	}
	// Received mail, a part, and an upload that is not a message are untouched.
	received := []byte("From: a@example.net\r\nTo: me@example.com\r\n\r\nx")
	if string(attachedBytes(received, true, "")) != string(received) {
		t.Error("a received message must stay byte-identical")
	}
	if string(attachedBytes(sent, true, "2")) != string(sent) || string(attachedBytes(sent, false, "")) != string(sent) {
		t.Error("only a whole stored message is filtered")
	}
}

func TestResolveAttachmentsFiltersEveryAttachmentThroughAttachedBytes(t *testing.T) {
	src, err := os.ReadFile("draft.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	i := strings.Index(s, "func (a *API) resolveAttachments(")
	j := strings.Index(s, "// attachedBytes is what")
	if i < 0 || j < i || !strings.Contains(s[i:j], "data = attachedBytes(data, isMessage, ref.part)") {
		t.Fatal("resolveAttachments no longer passes a whole message through attachedBytes (its Bcc would be forwarded)")
	}
}
