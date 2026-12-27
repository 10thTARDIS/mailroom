// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"strings"
	"testing"

	"mailroom/internal/mime"
)

// An S/MIME part is binary and adds no search text (#431). The base64 decodes to
// a word, so a part that was read as text would put it in the index.
func TestSMIMEPartsAddNoSearchText(t *testing.T) {
	head := "From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n"
	for name, raw := range map[string]string{
		"encrypted": head + "Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=smime.p7m\r\n" +
			"Content-Transfer-Encoding: base64\r\n\r\nc2VjcmV0d29yZA==\r\n",
		"signature": head + "Content-Type: multipart/signed; protocol=\"application/pkcs7-signature\"; boundary=B\r\n\r\n" +
			"--B\r\nContent-Type: text/plain\r\n\r\nvisible\r\n" +
			"--B\r\nContent-Type: application/pkcs7-signature; name=smime.p7s\r\nContent-Transfer-Encoding: base64\r\n\r\nc2VjcmV0d29yZA==\r\n--B--\r\n",
	} {
		m, _ := mime.ParseBytes([]byte(raw))
		got := bodyText(m)
		if strings.Contains(got, "secretword") {
			t.Errorf("%s: the S/MIME part's content reached the index: %q", name, got)
		}
		if name == "encrypted" && got != "" {
			t.Errorf("encrypted: body text = %q, want none", got)
		}
		if name == "signature" && got != "visible" {
			t.Errorf("signature: body text = %q, want the body only", got)
		}
	}
	// Control: the same bytes as text/plain are indexed, so the check can fail.
	ctl := "From: a@example.com\r\nSubject: s\r\nContent-Type: text/plain\r\nContent-Transfer-Encoding: base64\r\n\r\nc2VjcmV0d29yZA==\r\n"
	m, _ := mime.ParseBytes([]byte(ctl))
	if !strings.Contains(bodyText(m), "secretword") {
		t.Fatal("CONTROL FAILED: text content does not reach the index in this fixture")
	}
}
