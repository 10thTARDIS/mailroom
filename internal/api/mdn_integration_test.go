// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// READ RECEIPTS END TO END (RFC 8098 / RFC 9007). Real bytes through the real
// ingest, the real Email/get, the real MDN/send and the submission path.
//
// The headline control is NEGATIVE: ingesting and reading a message that asks
// for a receipt sends nothing, ever. Only MDN/send does, and it refuses an
// automatic disposition.

import (
	"context"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
)

func requestMail(returnPath, id string) []byte {
	rp := ""
	if returnPath != "" {
		rp = "Return-Path: <" + returnPath + ">\n"
	}
	return []byte(strings.ReplaceAll(rp+`From: Sender <sender@example.com>
To: `+inviteeAddr+`
Subject: Please confirm
Message-ID: <`+id+`>
Date: Thu, 15 Oct 2026 09:30:00 +0000
Disposition-Notification-To: sender@example.com
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8

Hello.
`, "\n", "\r\n"))
}

func receiptProps(t *testing.T, h *composeHarness, f apiFixture, id ulid.ULID) map[string]any {
	t.Helper()
	res := call(t, h.api.emailGet, f.UserID, map[string]any{
		"ids": []string{id.String()}, "properties": []string{"id", "keywords", "receiptRequest"},
	})
	return res["list"].([]any)[0].(map[string]any)
}

func mdnCountRows(t *testing.T, h *composeHarness, q string, args ...any) int {
	t.Helper()
	return calRows(t, h, q, args...)
}

// NEGATIVE CONTROL: opening a message that asks for a receipt sends nothing.
func TestReceiptRequestIsDetectedAndNothingIsSent(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")

	ok := ingestMail(t, h, a, requestMail("sender@example.com", "rr-ok@example.com"))
	mismatch := ingestMail(t, h, a, requestMail("bounce+7@lists.example.net", "rr-mm@example.com"))

	for i := 0; i < 3; i++ { // reading it repeatedly is still reading
		rr, _ := receiptProps(t, h, a, ok)["receiptRequest"].(map[string]any)
		if rr == nil || rr["answerable"] != true || rr["address"] != "sender@example.com" {
			t.Fatalf("receiptRequest = %#v", rr)
		}
	}
	if rr, _ := receiptProps(t, h, a, mismatch)["receiptRequest"].(map[string]any); rr == nil ||
		rr["answerable"] != false || rr["problem"] != "returnPathMismatch" {
		t.Fatalf("a Return-Path mismatch must not be offered: %#v", rr)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.submissions WHERE user_id=$1`, a.UserID.String()); n != 0 {
		t.Fatalf("%d submissions after only receiving and reading a request", n)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.messages WHERE user_id=$1 AND is_draft`, a.UserID.String()); n != 0 {
		t.Fatalf("%d drafts after only receiving and reading a request", n)
	}
}

func TestMDNSendIsManualOnlyAndMarksAnswered(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	id := ingestMail(t, h, a, requestMail("sender@example.com", "rr-send@example.com"))

	disp := func(action, sending, typ string) map[string]any {
		return map[string]any{"send": map[string]any{"r1": map[string]any{
			"forEmailId":  id.String(),
			"disposition": map[string]any{"actionMode": action, "sendingMode": sending, "type": typ},
		}}}
	}
	// Automatic is refused, and nothing is written.
	res := call(t, h.api.mdnSend, a.UserID, disp("automatic-action", "MDN-sent-automatically", "displayed"))
	if e := setError(t, res, "notSent", "r1"); e["type"] != setInvalidProps {
		t.Fatalf("automatic disposition: %#v", e)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.submissions WHERE user_id=$1`, a.UserID.String()); n != 0 {
		t.Fatalf("a refused receipt left %d submissions", n)
	}

	before := mdnCountRows(t, h, `SELECT count(*) FROM app.change_log WHERE object_type='Email' AND object_id=$1`, id.String())
	res = call(t, h.api.mdnSend, a.UserID, disp("manual-action", "MDN-sent-manually", "displayed"))
	if _, ok := res["sent"].(map[string]any)["r1"]; !ok {
		t.Fatalf("result = %#v", res)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.submissions WHERE user_id=$1 AND state='scheduled'`, a.UserID.String()); n != 1 {
		t.Fatalf("%d scheduled submissions, want exactly one receipt", n)
	}
	if d := mdnCountRows(t, h, `SELECT count(*) FROM app.change_log WHERE object_type='Email' AND object_id=$1`, id.String()) - before; d != 1 {
		t.Fatalf("sending appended %d change rows to the answered message, want 1", d)
	}
	props := receiptProps(t, h, a, id)
	kw, _ := props["keywords"].(map[string]any)
	found := false
	for k := range kw {
		found = found || strings.EqualFold(k, keywordMDNSent)
	}
	if !found {
		t.Fatalf("$mdnsent not set: %#v", kw)
	}
	if rr, _ := props["receiptRequest"].(map[string]any); rr == nil || rr["answerable"] != false || rr["problem"] != "answered" {
		t.Fatalf("after answering, receiptRequest = %#v", rr)
	}
	// Asking again: mdnAlreadySent, and no second submission.
	res = call(t, h.api.mdnSend, a.UserID, disp("manual-action", "MDN-sent-manually", "displayed"))
	if e := setError(t, res, "notSent", "r1"); e["type"] != setMDNAlreadySent {
		t.Fatalf("second send: %#v", e)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.submissions WHERE user_id=$1`, a.UserID.String()); n != 1 {
		t.Fatalf("%d submissions after a repeated send", n)
	}
}

func TestMDNSendRefusesJunkAndMismatchedRequests(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	mm := ingestMail(t, h, a, requestMail("bounce+7@lists.example.net", "rr-mm2@example.com"))
	res := call(t, h.api.mdnSend, a.UserID, map[string]any{"send": map[string]any{"r1": map[string]any{
		"forEmailId":  mm.String(),
		"disposition": map[string]any{"actionMode": "manual-action", "sendingMode": "MDN-sent-manually", "type": "displayed"},
	}}})
	if e := setError(t, res, "notSent", "r1"); e["type"] != setForbidden {
		t.Fatalf("mismatched request: %#v", e)
	}
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.submissions WHERE user_id=$1`, a.UserID.String()); n != 0 {
		t.Fatalf("%d submissions", n)
	}
}

// ---- outgoing ----------------------------------------------------------

func sendWithReceiptOption(t *testing.T, h *composeHarness, a apiFixture, want bool) (emailID, subID string) {
	t.Helper()
	create := map[string]any{
		"from": []map[string]any{{"email": inviteeAddr}}, "to": []map[string]any{{"email": "reader@example.net"}},
		"subject": "Plan", "bodyValues": map[string]any{"1": map[string]any{"value": "hi"}},
		"textBody": []map[string]any{{"partId": "1", "type": "text/plain"}},
	}
	if want {
		create["requestReceipt"] = true
	}
	res := call(t, h.api.emailSet, a.UserID, map[string]any{"create": map[string]any{"d": create}})
	emailID = res["created"].(map[string]any)["d"].(map[string]any)["id"].(string)
	sres := call(t, h.api.submissionSet, a.UserID, map[string]any{"create": map[string]any{"s": map[string]any{"emailId": emailID}}})
	subID = sres["created"].(map[string]any)["s"].(map[string]any)["id"].(string)
	return emailID, subID
}

func sentMessageID(t *testing.T, h *composeHarness, a apiFixture, emailID string) string {
	t.Helper()
	res := call(t, h.api.emailGet, a.UserID, map[string]any{"ids": []string{emailID}, "properties": []string{"messageId", "header:Disposition-Notification-To:asText"}})
	m := res["list"].([]any)[0].(map[string]any)
	if ids, _ := m["messageId"].([]any); len(ids) == 1 {
		return ids[0].(string)
	}
	t.Fatalf("no messageId: %#v", m)
	return ""
}

func TestRequestReceiptOptionAddsTheHeaderOnlyWhenOn(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	for _, want := range []bool{false, true} {
		id, _ := sendWithReceiptOption(t, h, a, want)
		res := call(t, h.api.emailGet, a.UserID, map[string]any{"ids": []string{id},
			"properties": []string{"header:Disposition-Notification-To:asText"}})
		v := res["list"].([]any)[0].(map[string]any)["header:Disposition-Notification-To:asText"]
		if want && (v == nil || !strings.Contains(v.(string), inviteeAddr)) {
			t.Fatalf("option on: header = %#v", v)
		}
		if !want && v != nil {
			t.Fatalf("option off: header = %#v, want absent", v)
		}
	}
}

func mdnMail(from, auth, finalRecipient, origID, typ, id string) []byte {
	a := ""
	if auth != "" {
		a = "Authentication-Results: " + trustedID + "; " + auth + "\n"
	}
	return []byte(strings.ReplaceAll(a+`From: `+from+`
To: `+inviteeAddr+`
Subject: Read: Plan
Message-ID: <`+id+`>
Date: Thu, 15 Oct 2026 10:30:00 +0000
MIME-Version: 1.0
Content-Type: multipart/report; report-type=disposition-notification; boundary="B"

--B
Content-Type: text/plain

Your message was displayed.
--B
Content-Type: message/disposition-notification

Reporting-UA: Example
Final-Recipient: rfc822;`+finalRecipient+`
Original-Message-ID: <`+origID+`>
Disposition: manual-action/MDN-sent-manually; `+typ+`

--B--
`, "\n", "\r\n"))
}

func receiptsOf(t *testing.T, h *composeHarness, a apiFixture, emailID string) []any {
	t.Helper()
	res := call(t, h.api.emailGet, a.UserID, map[string]any{"ids": []string{emailID}, "properties": []string{"receipts"}})
	r, _ := res["list"].([]any)[0].(map[string]any)["receipts"].([]any)
	return r
}

// The forged MDN is the negative control for verification: the right Message-ID
// and the real recipient in Final-Recipient, from an address nobody
// authenticated, is recorded as a CLAIM and never as a fact.
func TestReceiptsAreVerifiedOnlyWhenTheSenderIsAuthenticatedAndARecipient(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	emailID, subID := sendWithReceiptOption(t, h, a, true)
	orig := sentMessageID(t, h, a, emailID)

	// 1. Forged: no authentication, Final-Recipient names the real recipient.
	ingestMail(t, h, a, mdnMail("Attacker <attacker@example.invalid>", "", "reader@example.net", orig, "displayed", "mdn-forged@example.invalid"))
	rs := receiptsOf(t, h, a, emailID)
	if len(rs) != 1 || rs[0].(map[string]any)["verified"] != false {
		t.Fatalf("forged MDN: %#v, want one UNVERIFIED claim", rs)
	}
	sub := call(t, h.api.submissionGet, a.UserID, map[string]any{"ids": []string{subID}})["list"].([]any)[0].(map[string]any)
	if ds, _ := sub["deliveryStatus"].(map[string]any); ds["reader@example.net"] != nil &&
		ds["reader@example.net"].(map[string]any)["displayed"] == "yes" {
		t.Fatalf("a forged MDN turned deliveryStatus.displayed on: %#v", ds)
	}

	// 2. Authenticated, but not someone the message was sent to.
	ingestMail(t, h, a, mdnMail("Mallory <mallory@example.org>", "dmarc=pass header.from=example.org", "mallory@example.org", orig, "displayed", "mdn-stranger@example.org"))
	// 3. Authenticated from the real recipient.
	ingestMail(t, h, a, mdnMail("Reader <reader@example.net>", "dmarc=pass header.from=example.net", "reader@example.net", orig, "displayed", "mdn-real@example.net"))
	rs = receiptsOf(t, h, a, emailID)
	if len(rs) != 3 {
		t.Fatalf("receipts = %#v, want 3 recorded", rs)
	}
	verified := 0
	for _, r := range rs {
		m := r.(map[string]any)
		if m["verified"] == true {
			verified++
			if m["recipient"] != "reader@example.net" {
				t.Fatalf("verified receipt for %v", m["recipient"])
			}
		}
	}
	if verified != 1 {
		t.Fatalf("%d verified receipts, want exactly the real recipient's", verified)
	}
	sub = call(t, h.api.submissionGet, a.UserID, map[string]any{"ids": []string{subID}})["list"].([]any)[0].(map[string]any)
	if blobs, _ := sub["mdnBlobIds"].([]any); len(blobs) != 3 {
		t.Fatalf("mdnBlobIds = %#v, want the three MDN messages", blobs)
	}

	// MDN/parse reads one of them.
	blobID := rs[0].(map[string]any)["blobId"].(string)
	pres := call(t, h.api.mdnParse, a.UserID, map[string]any{"blobIds": []string{blobID}})
	p := pres["parsed"].(map[string]any)[blobID].(map[string]any)
	if p["forEmailId"] != emailID || p["disposition"].(map[string]any)["type"] != "displayed" {
		t.Fatalf("MDN/parse = %#v", p)
	}
}

// A malformed or unmatched MDN is ordinary mail: ingest succeeds and nothing is
// recorded.
func TestMalformedOrUnmatchedMDNDegradesToOrdinaryMail(t *testing.T) {
	h := newCalendarHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	ctx := context.Background()
	_ = ctx
	ingestMail(t, h, a, mdnMail("reader@example.net", "dmarc=pass header.from=example.net", "reader@example.net", "nobody-sent-this@example.com", "displayed", "mdn-x@example.net"))
	ingestMail(t, h, a, []byte("From: reader@example.net\r\nTo: "+inviteeAddr+"\r\nSubject: Read: x\r\nMessage-ID: <mdn-bad@example.net>\r\n"+
		"Content-Type: multipart/report; report-type=disposition-notification; boundary=B\r\n\r\n--B\r\nContent-Type: message/disposition-notification\r\n\r\n:::\r\n--B--\r\n"))
	if n := mdnCountRows(t, h, `SELECT count(*) FROM app.mdn_events WHERE user_id=$1`, a.UserID.String()); n != 0 {
		t.Fatalf("%d mdn_events recorded for unmatched or malformed MDNs", n)
	}
}
