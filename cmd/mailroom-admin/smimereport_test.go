// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"

	"mailroom/internal/mime"
)

func smimeRaw(headers, body string) []byte {
	return []byte("From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nDate: Mon, 02 Jan 2023 10:00:00 +0000\r\nMIME-Version: 1.0\r\n" +
		headers + "\r\n\r\n" + body)
}

func smimeMulti(ctHeader, innerType string) []byte {
	return smimeRaw(ctHeader, "--B\r\nContent-Type: text/plain\r\n\r\nhello\r\n--B\r\nContent-Type: "+innerType+
		"\r\nContent-Transfer-Encoding: base64\r\n\r\nAAAA\r\n--B--\r\n")
}

type smimeCase struct {
	name string
	raw  []byte
	want smimeForms
}

func smimeCases() []smimeCase {
	pk := func(typ string) []byte {
		return smimeRaw("Content-Type: "+typ+"\r\nContent-Transfer-Encoding: base64", "AAAA\r\n")
	}
	return []smimeCase{
		{"enveloped", pk(`application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m`), smimeForms{Enveloped: true}},
		{"enveloped x-", pk(`application/x-pkcs7-mime; smime-type=enveloped-data`), smimeForms{Enveloped: true}},
		{"signed opaque", pk(`application/pkcs7-mime; smime-type=signed-data; name=smime.p7m`), smimeForms{SignedOp: true}},
		{"signed opaque x-", pk(`application/x-pkcs7-mime; smime-type=signed-data`), smimeForms{SignedOp: true}},
		{"no smime-type", pk(`application/pkcs7-mime`), smimeForms{OtherMIME: true}},
		{"detached", smimeMulti(`Content-Type: multipart/signed; protocol="application/pkcs7-signature"; micalg=sha-256; boundary=B`, "application/pkcs7-signature"), smimeForms{Detached: true}},
		{"detached x-", smimeMulti(`Content-Type: multipart/signed; protocol="application/x-pkcs7-signature"; micalg=sha1; boundary=B`, "application/x-pkcs7-signature"), smimeForms{Detached: true}},
		{"nested part", smimeMulti(`Content-Type: multipart/mixed; boundary=B`, "application/pkcs7-mime; smime-type=enveloped-data"), smimeForms{Enveloped: true}},
		{"pgp/mime signed", smimeMulti(`Content-Type: multipart/signed; protocol="application/pgp-signature"; micalg=pgp-sha256; boundary=B`, "application/pgp-signature"), smimeForms{}},
		{"plain", smimeRaw("Content-Type: text/plain", "hi\r\n"), smimeForms{}},
	}
}

func TestClassifySMIMEEachFormExactlyOnce(t *testing.T) {
	for _, c := range smimeCases() {
		t.Run(c.name, func(t *testing.T) {
			msg, err := mime.ParseBytes(c.raw)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if got := classifySMIME(msg); got != c.want {
				t.Fatalf("classify = %+v, want %+v", got, c.want)
			}
		})
	}
}

func smimeTally(t *testing.T) *smimeAgg {
	t.Helper()
	a := newSMIMEAgg()
	for _, c := range smimeCases() {
		msg, err := mime.ParseBytes(c.raw)
		if err != nil {
			t.Fatal(err)
		}
		a.examined++
		a.add(classifySMIME(msg), "Sender-"+c.name+"@example.com", "2023")
	}
	return a
}

func TestSMIMEAggCountsAndPrints(t *testing.T) {
	a := smimeTally(t)
	// enveloped: "enveloped", "enveloped x-", "nested part" = 3; signed opaque 2; other 1; detached 2.
	if a.enveloped != 3 || a.signedOp != 2 || a.otherMIME != 1 || a.detached != 2 || a.smime != 8 {
		t.Fatalf("counts = %+v", a)
	}
	var sb strings.Builder
	old := reportOut
	reportOut = &sb
	defer func() { reportOut = old }()
	a.print("user x", false)
	out := sb.String()
	for _, want := range []string{"messages examined                    10", "could not be read or parsed          0", "distinct S/MIME correspondents       8", "2023"} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "@example.com") {
		t.Errorf("correspondent addresses printed without --verbose:\n%s", out)
	}
	sb.Reset()
	a.print("user x", true)
	if !strings.Contains(sb.String(), "sender-detached@example.com") {
		t.Errorf("--verbose did not list correspondents:\n%s", sb.String())
	}
}

func TestSMIMEReportStatesZeroExamined(t *testing.T) {
	var sb strings.Builder
	old := reportOut
	reportOut = &sb
	defer func() { reportOut = old }()
	newSMIMEAgg().print("user x", false)
	if !strings.Contains(sb.String(), "vacuous (0 of 0)") {
		t.Errorf("empty corpus not flagged:\n%s", sb.String())
	}
}

// A From address is sender-controlled: --verbose must not pass terminal control
// sequences through to the operator's terminal.
func TestSMIMEVerboseEscapesCorrespondents(t *testing.T) {
	a := newSMIMEAgg()
	a.add(smimeForms{Detached: true}, "evil\x1b]0;pwned\x07@example.com", "2023")
	var sb strings.Builder
	old := reportOut
	reportOut = &sb
	defer func() { reportOut = old }()
	a.print("user x", true)
	if strings.ContainsAny(sb.String(), "\x1b\x07") {
		t.Fatalf("raw control characters reached the output: %q", sb.String())
	}
	if !strings.Contains(sb.String(), "pwned") {
		t.Fatalf("the address was not listed at all, so the test proves nothing: %q", sb.String())
	}
}
