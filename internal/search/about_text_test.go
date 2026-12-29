// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"testing"

	"mailroom/internal/mime"
)

func TestAboutText(t *testing.T) {
	const head = "MIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"
	for name, c := range map[string]struct{ raw, want string }{
		"one of the two": {
			"The boiler is broken.\r\n--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>The boiler is <b>broken</b>.</p>",
			"The boiler is broken."},
		"the page when the text says nothing": {
			"See the web version.\r\n--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>The boiler is broken, and the plumber can only come on Thursday afternoon.</p>",
			"The boiler is broken, and the plumber can only come on Thursday afternoon."},
		"no links": {
			"Pay here: https://pay.example/x?y=AbC_12 today, or www.pay.example/z",
			"Pay here:   today, or"},
	} {
		raw := head + c.raw + "\r\n--b--\r\n"
		m, err := mime.ParseBytes([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got := aboutText(m); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// What newsletters pad their preview with.
	if got := cleanAbout("Sale&zwnj;&#847;&shy;\u200c\u034f &amp; more"); got != "Sale & more" {
		t.Errorf("padding: %q", got)
	}
}
