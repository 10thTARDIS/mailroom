// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"strings"
	"testing"

	"mailroom/internal/mdn"
	"mailroom/internal/mime"
)

func receiptDraft() Draft {
	return Draft{
		From:     Address{Email: "me@example.com"},
		To:       []Address{{Email: "you@example.net"}},
		Subject:  "Plan",
		TextBody: "hello",
	}
}

// With the option off the header is absent; with it on, it names the sender.
// This is the control both ways: a builder that always wrote the header, or
// never did, fails one half.
func TestRequestReceiptHeader(t *testing.T) {
	off := mustBuild(t, receiptDraft())
	if strings.Contains(strings.ToLower(string(off.Raw)), "disposition-notification-to") {
		t.Fatalf("a message that did not ask for a receipt carries the header:\n%s", off.Raw)
	}

	d := receiptDraft()
	d.RequestReceipt = true
	on := mustBuild(t, d)
	if !strings.Contains(string(on.Raw), "\r\nDisposition-Notification-To: me@example.com\r\n") {
		t.Fatalf("the requested receipt header is missing:\n%s", on.Raw)
	}
	// What a recipient's program sees must pass the receiving side's own checks.
	m, _ := mime.ParseBytes(on.Raw)
	req, ok := mdn.DetectRequest(m)
	if !ok || !req.Answerable() || req.Address != "me@example.com" {
		t.Errorf("DetectRequest on what we built: ok=%v %+v", ok, req)
	}
}

// An MDN is a multipart/report that the reading side recognizes, and it never
// carries a request of its own.
func TestReceiptBodyIsAnMDN(t *testing.T) {
	report, err := mdn.BuildReport(mdn.BuildInput{ReportingUA: "Mailroom", FinalRecipient: "me@example.com",
		OriginalMessageID: "orig@example.net", Type: "displayed"})
	if err != nil {
		t.Fatal(err)
	}
	d := receiptDraft()
	d.TextBody = "The message was displayed."
	d.RequestReceipt = true // must be ignored for a receipt
	d.Receipt = &ReceiptPart{Report: report}
	b := mustBuild(t, d)

	if strings.Contains(strings.ToLower(string(b.Raw)), "disposition-notification-to") {
		t.Errorf("an MDN asked for an MDN:\n%s", b.Raw)
	}
	m, _ := mime.ParseBytes(b.Raw)
	rep, ok := mdn.Parse(m)
	if !ok || !rep.Complete() || rep.Type != "displayed" || rep.OriginalMessageID != "orig@example.net" {
		t.Fatalf("what we built does not parse as an MDN: ok=%v %+v\n%s", ok, rep, b.Raw)
	}
	if _, isRequest := mdn.DetectRequest(m); isRequest {
		t.Error("an MDN reads as a receipt request")
	}
}
