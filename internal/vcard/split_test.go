// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	card := func(name string) string {
		return "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:" + name + "\r\nEND:VCARD\r\n"
	}
	for name, tc := range map[string]struct {
		file  string
		want  []string // each card's name; "!" for one that can't be read
		stray int
	}{
		"empty":             {"", nil, 0},
		"one":               {card("Ann"), []string{"Ann"}, 0},
		"several":           {card("Ann") + "\r\n\r\n" + card("Bob") + card("Cy"), []string{"Ann", "Bob", "Cy"}, 0},
		"byte order mark":   {"\ufeff" + card("Ann") + card("Bob"), []string{"Ann", "Bob"}, 0},
		"bare line ends":    {strings.ReplaceAll(card("Ann")+card("Bob"), "\r\n", "\n"), []string{"Ann", "Bob"}, 0},
		"lower case":        {"begin:vcard\nVERSION:3.0\nFN:Ann\nend:vcard\n" + card("Bob"), []string{"Ann", "Bob"}, 0},
		"no END":            {"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann\r\n" + card("Bob"), []string{"!", "Bob"}, 0},
		"no END at the end": {card("Ann") + "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob\r\n", []string{"Ann", "!"}, 0},
		"text around":       {"hello\n" + card("Ann") + "bye\n", []string{"Ann"}, 2},
		"no card":           {"just\ntext\n", nil, 2},
		// The fold makes "BEGIN:VCARD" part of a note.
		"in a value":       {"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann\r\nNOTE:x\r\n BEGIN:VCARD\r\nEND:VCARD\r\n" + card("Bob"), []string{"Ann", "Bob"}, 0},
		"a card in one":    {"BEGIN:VCARD\r\nVERSION:2.1\r\nFN:Ann\r\nAGENT:\r\nBEGIN:VCARD\r\nVERSION:2.1\r\nFN:Zed\r\nEND:VCARD\r\nEND:VCARD\r\n" + card("Bob"), []string{"!", "Bob"}, 0},
		"no last line end": {strings.TrimSpace(card("Ann")), []string{"Ann"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			stray, err := Split([]byte(tc.file), func(raw []byte) error {
				c, err := Parse(raw)
				if err != nil {
					got = append(got, "!")
					return nil
				}
				got = append(got, c.Person().Name)
				return nil
			})
			if err != nil || stray != tc.stray || strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("got %q, %d stray, %v; want %q, %d stray", got, stray, err, tc.want, tc.stray)
			}
		})
	}
}
