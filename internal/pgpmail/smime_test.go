// SPDX-License-Identifier: AGPL-3.0-only

package pgpmail

import (
	"testing"

	"mailroom/internal/mime"
)

func parseSMIME(t *testing.T, raw string) *mime.Message {
	t.Helper()
	m, err := mime.ParseBytes([]byte(raw))
	if err != nil || m == nil {
		t.Fatalf("parse: %v", err)
	}
	return m
}

const smimeHead = "From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n"

const smimeSignedMsg = smimeHead +
	"Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; micalg=sha-256; boundary=B\r\n\r\n" +
	"--B\r\nContent-Type: text/plain\r\n\r\nHello there.\r\n" +
	"--B\r\nContent-Type: application/pkcs7-signature; name=smime.p7s\r\n" +
	"Content-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=smime.p7s\r\n\r\nAAAA\r\n--B--\r\n"

func smimeMail(ct string) string {
	return smimeHead + "Content-Type: " + ct + "\r\nContent-Transfer-Encoding: base64\r\n\r\nAAAA\r\n"
}

func TestClassifySMIME(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want SMIMEForm
	}{
		{"detached signature", smimeSignedMsg, SMIMESignedForm},
		{"enveloped-data", smimeMail(`application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m`), SMIMEEncryptedForm},
		{"no smime-type", smimeMail(`application/pkcs7-mime; name=smime.p7m`), SMIMEEncryptedForm},
		{"x- spelling, no type", smimeMail(`application/x-pkcs7-mime`), SMIMEEncryptedForm},
		{"other type but named smime.p7m", smimeMail(`application/pkcs7-mime; smime-type=compressed-data; name=smime.p7m`), SMIMEEncryptedForm},
		{"signed-data", smimeMail(`application/pkcs7-mime; smime-type=signed-data; name=smime.p7m`), SMIMEOpaqueSignedForm},
		{"certs-only is not explained", smimeMail(`application/pkcs7-mime; smime-type=certs-only`), SMIMENone},
		{"an ordinary message", smimeHead + "Content-Type: text/plain\r\n\r\nhi\r\n", SMIMENone},
		{"a PGP signed message", smimeHead + "Content-Type: multipart/signed; protocol=\"application/pgp-signature\"; boundary=B\r\n\r\n" +
			"--B\r\nContent-Type: text/plain\r\n\r\nhi\r\n--B\r\nContent-Type: application/pgp-signature\r\n\r\nx\r\n--B--\r\n", SMIMENone},
	}
	for _, c := range cases {
		got, _ := ClassifySMIME(parseSMIME(t, c.raw).Structure)
		if got != c.want {
			t.Errorf("%s: form %q, want %q", c.name, got, c.want)
		}
	}
}

func TestClassifySMIMESignatureLeaf(t *testing.T) {
	form, sig := ClassifySMIME(parseSMIME(t, smimeSignedMsg).Structure)
	if form != SMIMESignedForm || sig == nil || sig.Filename != "smime.p7s" {
		t.Fatalf("form %q, signature %+v; want the smime.p7s leaf", form, sig)
	}
	if _, s := ClassifySMIME(parseSMIME(t, smimeMail(`application/pkcs7-mime; smime-type=enveloped-data`)).Structure); s != nil {
		t.Errorf("an encrypted message has no signature leaf, got %+v", s)
	}
}

// The outermost form wins: an encrypted message is not described by whatever
// label a nested part carries.
func TestClassifySMIMEOutermostWins(t *testing.T) {
	raw := smimeHead + "Content-Type: multipart/mixed; boundary=M\r\n\r\n--M\r\n" +
		"Content-Type: application/pkcs7-mime; smime-type=enveloped-data\r\n\r\nAAAA\r\n" +
		"--M\r\nContent-Type: application/pkcs7-mime; smime-type=signed-data\r\n\r\nAAAA\r\n--M--\r\n"
	if got, _ := ClassifySMIME(parseSMIME(t, raw).Structure); got != SMIMEEncryptedForm {
		t.Errorf("form %q, want the first (encrypted) one", got)
	}
}
