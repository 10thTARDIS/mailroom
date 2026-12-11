// SPDX-License-Identifier: AGPL-3.0-only

package mime

import (
	"strings"
	"testing"
)

// NUL BYTES NEVER LEAVE THE PARSER. PostgreSQL cannot store NUL in a text
// value, and a single Subject carrying one stopped a mailbox's import on every
// pass: the thread insert was refused, so the cursor never moved past it.
// Raw, RFC 2047 encoded, in an address name, in a filename and in the body.
func TestParseDropsNULBytes(t *testing.T) {
	raw := "From: =?utf-8?B?QW5uAGU=?= <ann@example.com>\r\n" + // "Ann\x00e"
		"To: bob@example.com\r\n" +
		"Subject: Week\x00ly =?utf-8?B?cmVwAG9ydA==?=\r\n" + // raw NUL, then "rep\x00ort" encoded
		"X-Note: a\x00b\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n" +
		"\r\n" +
		"--b\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"body\x00text\r\n" +
		"--b\r\n" +
		"Content-Type: application/octet-stream\r\n" +
		"Content-Disposition: attachment; filename*=utf-8''re%00port.bin\r\n" +
		"\r\n" +
		"xx\r\n" +
		"--b--\r\n"
	m, err := ParseBytes([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{
		"subject": m.Header.Subject(),
		"get":     m.Header.Get("X-Note"),
		"body":    m.Text,
	}
	if from := m.Header.From(); len(from) > 0 {
		got["from name"] = from[0].Name
	}
	if len(m.Attachments) > 0 {
		got["filename"] = m.Attachments[0].Filename
	}
	for _, k := range []string{"subject", "get", "body", "from name", "filename"} {
		v, ok := got[k]
		if !ok {
			t.Errorf("%s: not parsed", k)
			continue
		}
		if strings.IndexByte(v, 0) >= 0 {
			t.Errorf("%s still carries a NUL: %q", k, v)
		}
	}
	if s := m.Header.Subject(); s != "Weekly report" {
		t.Errorf("subject = %q, want the text without the NULs", s)
	}
	if v := FieldText("a\x00b"); v != "ab" {
		t.Errorf("FieldText = %q", v)
	}
}
