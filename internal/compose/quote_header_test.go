// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"os"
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

// A draft that quotes its original as plain text needs the user's acceptance
// before it is sent (#456); the stored header says which state it is in.
func TestQuotePlainConsentIsReadFromTheStoredDraft(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	build := func(quote string) []byte {
		return mustBuild(t, Draft{From: Address{Email: "me@example.com"}, To: []Address{{Email: "f@example.net"}},
			TextBody: "hi", QuoteOf: quote}).Raw
	}
	for name, tc := range map[string]struct {
		quote string
		want  bool
	}{
		"no quote":                {"", false},
		"quoted as HTML":          {id + " reply", false},
		"plain, not accepted":     {id + " forward " + QuotePlainValue(false), true},
		"plain, user accepted it": {id + " forward " + QuotePlainValue(true), false},
	} {
		if got := QuoteNeedsConsent(build(tc.quote)); got != tc.want {
			t.Errorf("%s: QuoteNeedsConsent = %v, want %v", name, got, tc.want)
		}
	}
	// A "plain" word in the BODY is not the header.
	body := mustBuild(t, Draft{From: Address{Email: "me@example.com"}, TextBody: QuoteOfHeader + ": " + id + " reply plain"}).Raw
	if QuoteNeedsConsent(body) {
		t.Error("only the header counts, not a line of the body")
	}
}

// The send-time check must stay in PlanSubmit (the integration test that sends a
// fallback draft needs a database; this fails without one).
func TestPlanSubmitChecksQuoteConsent(t *testing.T) {
	src, err := os.ReadFile("compose.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(src)
	i := strings.Index(s, "func (c *Composer) PlanSubmit(")
	if i < 0 || !strings.Contains(s[i:i+4000], "if QuoteNeedsConsent(raw) {") {
		t.Fatal("PlanSubmit no longer refuses a plain-text fallback the user has not accepted")
	}
}
