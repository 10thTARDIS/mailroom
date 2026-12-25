// SPDX-License-Identifier: AGPL-3.0-only

package mdn

import (
	"strings"
	"testing"

	"mailroom/internal/mime"
)

func crlf(s string) []byte { return []byte(strings.ReplaceAll(s, "\n", "\r\n")) }

func parseMsg(t *testing.T, s string) *mime.Message {
	t.Helper()
	m, _ := mime.ParseBytes(crlf(s))
	if m == nil {
		t.Fatal("mime.ParseBytes returned nil")
	}
	return m
}

// ---- DetectRequest ------------------------------------------------------

func TestDetectRequest(t *testing.T) {
	cases := []struct {
		name    string
		msg     string
		ok      bool
		problem string
		addr    string
	}{
		{"no header", "From: a@example.com\nSubject: hi\n\nbody\n", false, "", ""},
		{"plain request", "From: a@example.com\nDisposition-Notification-To: a@example.com\nSubject: hi\n\nbody\n",
			true, "", "a@example.com"},
		{"named request with matching return-path",
			"Return-Path: <a@example.com>\nFrom: A <a@example.com>\nDisposition-Notification-To: \"A\" <A@Example.com>\n\nbody\n",
			true, "", "A@Example.com"},
		{"return-path differs", "Return-Path: <bounce+1@mail.example.net>\nFrom: a@example.com\nDisposition-Notification-To: a@example.com\n\nbody\n",
			true, ProblemReturnPath, "a@example.com"},
		{"null return-path", "Return-Path: <>\nFrom: a@example.com\nDisposition-Notification-To: a@example.com\n\nbody\n",
			true, ProblemReturnPath, "a@example.com"},
		{"two addresses", "From: a@example.com\nDisposition-Notification-To: a@example.com, b@example.com\n\nbody\n",
			true, ProblemMultiple, ""},
		{"two fields", "From: a@example.com\nDisposition-Notification-To: a@example.com\nDisposition-Notification-To: b@example.com\n\nbody\n",
			true, ProblemMultiple, ""},
		{"not an address", "From: a@example.com\nDisposition-Notification-To: yes please\n\nbody\n",
			true, ProblemInvalid, ""},
		{"a report never asks", "From: a@example.com\nDisposition-Notification-To: a@example.com\nMIME-Version: 1.0\n" +
			"Content-Type: multipart/report; report-type=disposition-notification; boundary=B\n\n--B\nContent-Type: text/plain\n\nhi\n--B--\n",
			true, ProblemIsReport, "a@example.com"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, ok := DetectRequest(parseMsg(t, c.msg))
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, c.ok, req)
			}
			if !ok {
				return
			}
			if req.Problem != c.problem {
				t.Errorf("problem = %q, want %q", req.Problem, c.problem)
			}
			if req.Address != c.addr {
				t.Errorf("address = %q, want %q", req.Address, c.addr)
			}
			if got := req.Answerable(); got != (c.problem == "") {
				t.Errorf("Answerable = %v with problem %q", got, c.problem)
			}
		})
	}
}

func TestDetectRequestNilAndHostile(t *testing.T) {
	if _, ok := DetectRequest(nil); ok {
		t.Error("nil message reported a request")
	}
	// A hostile name is bounded and stripped of control characters.
	long := strings.Repeat("N", 5000)
	req, ok := DetectRequest(parseMsg(t, "From: a@example.com\nDisposition-Notification-To: \""+long+"\" <a@example.com>\n\nbody\n"))
	if !ok || len(req.Name) > maxNameLen {
		t.Errorf("name not bounded: ok=%v len=%d", ok, len(req.Name))
	}
}

// ---- Parse: real-world-shaped MDNs, written synthetically ----------------

const thunderbirdMDN = `From: Reader <reader@example.net>
To: sender@example.com
Subject: Return Receipt (displayed) - Quarterly plan
Message-ID: <receipt-tb@example.net>
MIME-Version: 1.0
Content-Type: multipart/report; report-type=disposition-notification; boundary="TB"

--TB
Content-Type: text/plain; charset=utf-8

This is a Return Receipt for the mail that you sent to reader@example.net.

Note: This Return Receipt only acknowledges that the message was displayed.

--TB
Content-Type: message/disposition-notification; name="MDNPart2.txt"
Content-Disposition: inline

Reporting-UA: ThunderbirdLike 99.0
Original-Recipient: rfc822;reader@example.net
Final-Recipient: rfc822;reader@example.net
Original-Message-ID: <plan-1@example.com>
Disposition: manual-action/MDN-sent-manually; displayed

--TB--
`

const outlookMDN = `From: "Reader, Example" <reader@example.net>
To: sender@example.com
Subject: Read: Quarterly plan
Message-ID: <receipt-ol@example.net>
MIME-Version: 1.0
Content-Type: multipart/report; report-type=disposition-notification; boundary="OL"

--OL
Content-Type: text/plain; charset="us-ascii"

Your message

  To:  Reader, Example
  Subject: Quarterly plan
  Sent: 08 December 2026 09:00

was read on 08 December 2026 10:14.

--OL
Content-Type: message/disposition-notification

Reporting-UA: OfficeSuite;
Final-Recipient: rfc822;reader@example.net
Original-Message-ID: <plan-1@example.com>
Disposition: manual-action/MDN-sent-manually; displayed

--OL--
`

const appleMDN = `From: reader@example.net
To: sender@example.com
Subject: Re: Quarterly plan
Message-ID: <receipt-ap@example.net>
MIME-Version: 1.0
Content-Type: multipart/report; report-type=disposition-notification; boundary="AP"

--AP
Content-Type: text/plain; charset=us-ascii

The message sent on 8 Dec 2026 to reader@example.net was deleted without being read.

--AP
Content-Type: message/disposition-notification

Reporting-UA: Mail 99.0 (synthetic)
Original-Recipient: rfc822;reader@example.net
Final-Recipient: rfc822;reader@example.net
Original-Message-ID: <plan-1@example.com>
Disposition: manual-action/MDN-sent-manually; deleted
Error: the message was deleted unread

--AP--
`

func TestParseRealWorldShapes(t *testing.T) {
	cases := []struct {
		name, msg, typ, recipient string
	}{
		{"thunderbird-shaped", thunderbirdMDN, "displayed", "reader@example.net"},
		{"outlook-shaped", outlookMDN, "displayed", "reader@example.net"},
		{"apple-shaped, deleted unread", appleMDN, "deleted", "reader@example.net"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep, ok := Parse(parseMsg(t, c.msg))
			if !ok {
				t.Fatal("not recognised as an MDN")
			}
			if rep.OriginalMessageID != "plan-1@example.com" {
				t.Errorf("original message id = %q", rep.OriginalMessageID)
			}
			if rep.Type != c.typ {
				t.Errorf("type = %q, want %q", rep.Type, c.typ)
			}
			if rep.FinalRecipient != c.recipient {
				t.Errorf("final recipient = %q", rep.FinalRecipient)
			}
			if rep.ActionMode != ActionManual || rep.SendingMode != SendingManual {
				t.Errorf("modes = %q/%q", rep.ActionMode, rep.SendingMode)
			}
			if !rep.Complete() {
				t.Error("a well-formed MDN is not Complete")
			}
			if rep.Text == "" {
				t.Error("the human-readable part was not recovered")
			}
		})
	}
	rep, _ := Parse(parseMsg(t, appleMDN))
	if len(rep.Errors) != 1 {
		t.Errorf("errors = %v, want the one Error field", rep.Errors)
	}
}

func TestParseNotAnMDN(t *testing.T) {
	for name, msg := range map[string]string{
		"plain":  "From: a@example.com\n\nhello\n",
		"a DSN":  "From: MAILER-DAEMON@example.com\nContent-Type: multipart/report; report-type=delivery-status; boundary=B\n\n--B\nContent-Type: text/plain\n\nx\n--B--\n",
		"reply":  "From: a@example.com\nSubject: Read: not a receipt\n\nhello\n",
		"nested": "From: a@example.com\nContent-Type: multipart/mixed; boundary=B\n\n--B\nContent-Type: text/plain\n\nx\n--B--\n",
	} {
		if _, ok := Parse(parseMsg(t, msg)); ok {
			t.Errorf("%s was recognised as an MDN", name)
		}
	}
	if _, ok := Parse(nil); ok {
		t.Error("nil was recognised")
	}
}

// A malformed MDN is recognized but not Complete, so it is never recorded and
// the message stays ordinary mail. None of these may panic.
func TestParseMalformedDegrades(t *testing.T) {
	cases := map[string]string{
		"wrapper only, no notification part": "From: r@example.net\nContent-Type: multipart/report; report-type=disposition-notification; boundary=B\n\n--B\nContent-Type: text/plain\n\nread\n--B--\n",
		"no original message id":             "From: r@example.net\nContent-Type: multipart/report; boundary=B\n\n--B\nContent-Type: message/disposition-notification\n\nFinal-Recipient: rfc822;r@example.net\nDisposition: manual-action/MDN-sent-manually; displayed\n--B--\n",
		"unknown type":                       "From: r@example.net\nContent-Type: multipart/report; boundary=B\n\n--B\nContent-Type: message/disposition-notification\n\nOriginal-Message-ID: <x@example.com>\nDisposition: manual-action/MDN-sent-manually; frobnicated\n--B--\n",
		"garbage fields":                     "From: r@example.net\nContent-Type: multipart/report; boundary=B\n\n--B\nContent-Type: message/disposition-notification\n\n:::\n\n\x00\x01\nDisposition\n--B--\n",
		"truncated":                          "From: r@example.net\nContent-Type: multipart/report; report-type=disposition-notification; boundary=B\n\n--B\nContent-Type: message/disposition-notificat",
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			rep, ok := Parse(parseMsg(t, msg))
			if ok && rep.Complete() {
				t.Errorf("a malformed MDN reported Complete: %+v", rep)
			}
		})
	}
}

func TestParseDispositionForms(t *testing.T) {
	for in, want := range map[string][3]string{
		"manual-action/MDN-sent-manually; displayed":               {"manual-action", "mdn-sent-manually", "displayed"},
		"automatic-action/MDN-sent-automatically; deleted":         {"automatic-action", "mdn-sent-automatically", "deleted"},
		"manual-action/MDN-sent-manually; processed/error,warning": {"manual-action", "mdn-sent-manually", "processed"},
		"displayed": {"", "", "displayed"},
		"manual-action/MDN-sent-manually; teleported": {"manual-action", "mdn-sent-manually", ""},
		"": {"", "", ""},
	} {
		a, s, ty := parseDisposition(in)
		if [3]string{a, s, ty} != want {
			t.Errorf("parseDisposition(%q) = %q %q %q, want %v", in, a, s, ty, want)
		}
	}
}

// ---- BuildReport --------------------------------------------------------

func TestBuildReportIsAlwaysManual(t *testing.T) {
	b, err := BuildReport(BuildInput{ReportingUA: "Mailroom", FinalRecipient: "me@example.com",
		OriginalMessageID: "<m1@example.com>", Type: "displayed"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		"Final-Recipient: rfc822; me@example.com\r\n",
		"Original-Message-ID: <m1@example.com>\r\n",
		"Disposition: manual-action/MDN-sent-manually; displayed\r\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("report lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(strings.ToLower(s), "automatic") {
		t.Errorf("a report must never name an automatic mode:\n%s", s)
	}
}

func TestBuildReportRefusesWhatItCannotSay(t *testing.T) {
	if _, err := BuildReport(BuildInput{FinalRecipient: "me@example.com", OriginalMessageID: "m", Type: "teleported"}); err == nil {
		t.Error("an unknown disposition type was accepted")
	}
	if _, err := BuildReport(BuildInput{Type: "displayed"}); err == nil {
		t.Error("a report with no recipient or message id was accepted")
	}
	// A header-injection attempt cannot start a new field.
	b, err := BuildReport(BuildInput{FinalRecipient: "me@example.com\r\nBcc: x@example.com",
		OriginalMessageID: "m@example.com", Type: "displayed"})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\r\n") {
		if strings.HasPrefix(line, "Bcc:") {
			t.Errorf("injected a field: %q", line)
		}
	}
}

// What Mailroom writes, Mailroom reads: the round trip through the real MIME
// parser, so the writer and reader cannot drift apart.
func TestBuildReportRoundTrips(t *testing.T) {
	body, err := BuildReport(BuildInput{ReportingUA: "Mailroom", FinalRecipient: "me@example.com",
		OriginalRecipient: "alias@example.com", OriginalMessageID: "m1@example.com", Type: "deleted"})
	if err != nil {
		t.Fatal(err)
	}
	msg := "From: me@example.com\nMIME-Version: 1.0\nContent-Type: multipart/report; report-type=disposition-notification; boundary=B\n\n" +
		"--B\nContent-Type: text/plain\n\nx\n--B\nContent-Type: message/disposition-notification\n\n" +
		strings.ReplaceAll(string(body), "\r\n", "\n") + "\n--B--\n"
	rep, ok := Parse(parseMsg(t, msg))
	if !ok || !rep.Complete() || rep.Type != "deleted" || rep.OriginalMessageID != "m1@example.com" ||
		rep.FinalRecipient != "me@example.com" || rep.OriginalRecipient != "alias@example.com" {
		t.Errorf("round trip: ok=%v %+v", ok, rep)
	}
}
