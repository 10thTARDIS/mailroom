// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"strings"
	"testing"
)

// A draft that quotes an original records it in QuoteOfHeader (so a resumed draft
// knows it), and the transmitted bytes do not carry it (it is bookkeeping, not
// mail) while everything else is untouched.
func TestQuoteOfHeaderIsStoredAndNeverTransmitted(t *testing.T) {
	const val = "01JABCDEFGHJKMNPQRSTVWXYZ0 forward"
	b := mustBuild(t, Draft{
		From: Address{Email: "me@example.com"}, To: []Address{{Email: "friend@example.net"}},
		Subject: "Fwd: x", TextBody: "hi", QuoteOf: val,
	})
	if !strings.Contains(string(b.Raw), QuoteOfHeader+": "+val+"\r\n") {
		t.Fatalf("the stored draft must carry the header:\n%s", b.Raw)
	}
	sent := string(SendPayload(b.Raw))
	if strings.Contains(strings.ToLower(sent), strings.ToLower(QuoteOfHeader)) {
		t.Fatalf("the transmitted message carries the header:\n%s", sent)
	}
	if want := strings.Replace(string(b.Raw), QuoteOfHeader+": "+val+"\r\n", "", 1); sent != want {
		t.Fatal("SendPayload changed something other than the header")
	}
	// A draft that quotes nothing has no such header.
	plain := mustBuild(t, Draft{From: Address{Email: "me@example.com"}, TextBody: "hi"})
	if strings.Contains(string(plain.Raw), QuoteOfHeader) {
		t.Fatal("a draft that quotes nothing must not carry the header")
	}
}
