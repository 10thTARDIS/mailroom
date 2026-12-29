// SPDX-License-Identifier: AGPL-3.0-only

package notify

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSenderLine(t *testing.T) {
	const rlo = "\u202e"
	cases := []struct{ what, name, address, want string }{
		{"an ordinary name stands alone", "Ada Lovelace", "ada@example.com", "Ada Lovelace"},
		{"no name: the address", "", "ada@example.com", "ada@example.com"},
		{"a name of spaces is no name", "  ", "ada@example.com", "ada@example.com"},
		{"nobody", "", "", ""},
		{"a name that is an address shows the real one", "security@bank.example", "x@evil.example", "security@bank.example <x@evil.example>"},
		{"a name with a direction control does too, without it", "Bank" + rlo + "gnp", "x@evil.example", "Bankgnp <x@evil.example>"},
		{"line breaks become spaces", "Ada\r\nLovelace\t", "ada@example.com", "Ada Lovelace"},
		{"direction hints belong to the name", "\u200fشيماء", "s@example.com", "\u200fشيماء"},
	}
	for _, c := range cases {
		if got := SenderLine(c.name, c.address); got != c.want {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

// A long name must never push the real address off the end.
func TestSenderLineKeepsTheAddress(t *testing.T) {
	long := "security@bank.example" + strings.Repeat(" service", 40)
	got := SenderLine(long, "x@evil.example")
	if !strings.HasSuffix(got, "… <x@evil.example>") || utf8.RuneCountInString(got) > maxSender {
		t.Errorf("long name: %q (%d)", got, utf8.RuneCountInString(got))
	}
	got = SenderLine(long, strings.Repeat("a", 200)+"@evil.example")
	if !strings.HasSuffix(got, "@evil.example>") || !strings.HasPrefix(got, "security@b") || utf8.RuneCountInString(got) > maxSender {
		t.Errorf("long address: %q (%d)", got, utf8.RuneCountInString(got))
	}
}

func TestLinesAreCut(t *testing.T) {
	if got := SenderLine(strings.Repeat("é", 81), "a@example.com"); utf8.RuneCountInString(got) != maxSender || !strings.HasSuffix(got, "é…") {
		t.Errorf("name of 81: %q", got)
	}
	if s := strings.Repeat("é", maxSubject); SubjectLine(s) != s {
		t.Error("a subject at the limit was cut")
	}
	if got := SubjectLine(strings.Repeat("😀", 500)); utf8.RuneCountInString(got) != maxSubject || !utf8.ValidString(got) {
		t.Errorf("subject of 500: %d characters", utf8.RuneCountInString(got))
	}
	if got := SubjectLine("Re:\u2066 a\nb\xff"); got != "Re: a b\uFFFD" {
		t.Errorf("subject: %q", got)
	}
}
