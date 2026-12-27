// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// Three ways for every field: what the user saw, what they made it, and what the
// server has now.
func TestMergeEdits(t *testing.T) {
	d := func(kind, label, value string) *store.EditedDetail {
		return &store.EditedDetail{Kind: kind, Label: label, Value: value}
	}
	tel := func(label, value string) *store.EditedDetail { return d("phone", label, value) }
	street := func(s string) *store.EditedDetail {
		return &store.EditedDetail{Kind: "address", Value: s, Parts: []string{"", "", s, "", "", "", ""}}
	}
	type edits = []store.CardFields
	det := func(ds ...store.DetailEdit) store.CardFields { return store.CardFields{Details: ds} }
	name := func(was, now string) store.CardFields {
		return store.CardFields{Name: &store.NameEdit{Was: was, Now: now}}
	}
	for what, tc := range map[string]struct {
		there  []string // the lines the server has
		edits  edits
		want   []string // nil: nothing to send
		reason string
		lost   string
	}{
		"a name":                       {[]string{"FN:Ada"}, edits{name("Ada", "Ada B")}, []string{"FN:Ada B"}, "", ""},
		"a name changed there too":     {[]string{"FN:Ida"}, edits{name("Ada", "Ada B")}, nil, "changedThere", "Ada B"},
		"the same name there":          {[]string{"FN:Ada B"}, edits{name("Ada", "Ada B")}, nil, "", ""},
		"a name that never was theirs": {[]string{"FN:Ida"}, edits{name("My friend", "Ada B")}, nil, "", ""},
		"a name twice":                 {[]string{"FN:Ada"}, edits{name("Ada", "B"), name("B", "C")}, []string{"FN:C"}, "", ""},
		"a name twice, the first sent": {[]string{"FN:B"}, edits{name("Ada", "B"), name("B", "C")}, []string{"FN:C"}, "", ""},
		"a number": {[]string{"FN:Ida", "TEL;TYPE=HOME;PREF=1:1", "TEL:7"}, edits{det(store.DetailEdit{Was: tel("home", "1"), Now: tel("home", "2")})},
			[]string{"FN:Ida", "TEL;TYPE=HOME;PREF=1:2", "TEL:7"}, "", ""},
		"a number changed there too":  {[]string{"TEL:3"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")})}, nil, "changedThere", "2"},
		"a number sent already":       {[]string{"TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")})}, nil, "", ""},
		"a number, relabeled there":   {[]string{"TEL;TYPE=WORK:1"}, edits{det(store.DetailEdit{Was: tel("home", "1"), Now: tel("home", "2")})}, []string{"TEL;TYPE=WORK:2"}, "", ""},
		"a label":                     {[]string{"TEL;TYPE=HOME:1"}, edits{det(store.DetailEdit{Was: tel("home", "1"), Now: tel("work", "1")})}, []string{"TEL;TYPE=WORK:1"}, "", ""},
		"a label changed there too":   {[]string{"TEL;TYPE=CELL:1"}, edits{det(store.DetailEdit{Was: tel("home", "1"), Now: tel("work", "1")})}, nil, "changedThere", "1"},
		"a new number":                {[]string{"TEL:1"}, edits{det(store.DetailEdit{Now: tel("", "2")})}, []string{"TEL:1", "TEL:2"}, "", ""},
		"a new number they have too":  {[]string{"TEL:2"}, edits{det(store.DetailEdit{Now: tel("", "2")})}, nil, "", ""},
		"removed":                     {[]string{"TEL:1", "TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1")})}, []string{"TEL:2"}, "", ""},
		"removed there too":           {[]string{"TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1")})}, nil, "", ""},
		"Mailroom's own, not in it":   {[]string{"TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "3"), Own: true})}, nil, "", ""},
		"Mailroom's own, and in it":   {[]string{"TEL:1"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "3"), Own: true})}, []string{"TEL:3"}, "", ""},
		"a link, completed on import": {[]string{"URL:www.example.com"}, edits{det(store.DetailEdit{Was: d("url", "", "https://www.example.com"), Now: d("url", "", "https://b.example")})}, []string{"URL:https://b.example"}, "", ""},
		"an address":                  {[]string{"ADR:;;1 Road;;;;"}, edits{det(store.DetailEdit{Was: street("1 Road"), Now: street("2 Road")})}, []string{"ADR:;;2 Road;;;;"}, "", ""},
		"three times, the second sent": {[]string{"FN:B", "TEL:2"}, edits{
			{Name: &store.NameEdit{Was: "Ada", Now: "A"}, Details: []store.DetailEdit{{Was: tel("", "0"), Now: tel("", "1")}}},
			{Name: &store.NameEdit{Was: "A", Now: "B"}, Details: []store.DetailEdit{{Was: tel("", "1"), Now: tel("", "2")}}},
			{Name: &store.NameEdit{Was: "B", Now: "C"}, Details: []store.DetailEdit{{Was: tel("", "2"), Now: tel("work", "3")}}}},
			[]string{"FN:C", "TEL;TYPE=WORK:3"}, "", ""},
		"there and back":                  {[]string{"TEL:1"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")}), det(store.DetailEdit{Was: tel("", "2"), Now: tel("", "1")})}, nil, "", ""},
		"there and back, half sent":       {[]string{"TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")}), det(store.DetailEdit{Was: tel("", "2"), Now: tel("", "1")})}, []string{"TEL:1"}, "", ""},
		"added and removed, sent between": {[]string{"FN:x", "TEL:2"}, edits{det(store.DetailEdit{Now: tel("", "2")}), det(store.DetailEdit{Was: tel("", "2")})}, []string{"FN:x"}, "", ""},
		"a good one beside a bad one":     {[]string{"TEL:1"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")}, store.DetailEdit{Now: d("url", "", "https://a.example\nTEL:2")})}, []string{"TEL:2"}, "cantHold", "https://a.example\nTEL:2"},
		"one of two values alike":         {[]string{"TEL:1", "TEL;TYPE=WORK:1"}, edits{det(store.DetailEdit{Was: tel("work", "1")})}, []string{"TEL:1"}, "", ""},
		"half of it changed there":        {[]string{"FN:Ida", "TEL:1"}, edits{{Name: &store.NameEdit{Was: "Ada", Now: "B"}, Details: []store.DetailEdit{{Was: tel("", "1"), Now: tel("", "2")}}}}, []string{"FN:Ida", "TEL:2"}, "changedThere", "B"},
		"a value a card can't hold":       {[]string{"TEL:1"}, edits{det(store.DetailEdit{Now: d("url", "", "https://a.example\nTEL:2")})}, nil, "cantHold", "https://a.example\nTEL:2"},
		"one swapped for the other's":     {[]string{"TEL:1", "TEL:2"}, edits{det(store.DetailEdit{Was: tel("", "1"), Now: tel("", "2")}, store.DetailEdit{Was: tel("", "2"), Now: tel("", "1")})}, []string{"TEL:2", "TEL:1"}, "", ""},
	} {
		card := func(lines []string) string {
			return "BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
		}
		var in []store.CardEdit
		for _, f := range tc.edits {
			in = append(in, store.CardEdit{Fields: f})
		}
		got, err := mergeEdits([]byte(card(tc.there)), storedCard{name: "Ada"}, in, time.Now())
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		want := tc.want
		if want == nil {
			want = tc.there
		}
		if string(got.raw) != card(want) || got.changed != (tc.want != nil) {
			t.Errorf("%s: changed %t\n%q\nwant\n%q", what, got.changed, got.raw, card(want))
		}
		lost := ""
		for i, r := range got.reasons {
			if r != "" && r != tc.reason || r == "" != got.lost[i].Empty() {
				t.Errorf("%s: reason %q with %+v", what, r, got.lost[i])
			}
			if n := got.lost[i].Name; n != nil {
				lost += n.Now
			}
			for _, d := range got.lost[i].Details {
				lost += d.Now.Value
			}
		}
		if lost != tc.lost || (tc.reason != "") != (strings.Join(got.reasons, "") != "") {
			t.Errorf("%s: lost %q %q, want %q %q", what, lost, got.reasons, tc.lost, tc.reason)
		}
	}
	if _, err := mergeEdits([]byte("BEGIN:VCARD\r\nVERSION:2.1\r\nFN:Ada\r\nEND:VCARD\r\n"), storedCard{name: "Ada"}, []store.CardEdit{{}}, time.Now()); !errors.Is(err, vcard.ErrReadOnly) {
		t.Errorf("a card that must not be written to: %v", err)
	}
	if len(itemKinds) != len(store.DetailKinds)+1 { // and email addresses
		t.Error("a kind of detail has no place in a card")
	}
}

// The photo, three ways too: what the card had, what the user chose, what it has now.
func TestMergePhoto(t *testing.T) {
	line := func(pic string) string {
		return "PHOTO;ENCODING=b;TYPE=JPEG:" + base64.StdEncoding.EncodeToString([]byte(pic))
	}
	put := func(pics ...string) (out []store.CardEdit) {
		for _, p := range pics {
			out = append(out, store.CardEdit{Fields: store.CardFields{Photo: &store.PhotoEdit{Now: photoDigest([]byte(p))}}})
		}
		return out
	}
	const link = "PHOTO;VALUE=uri:https://example.com/a.jpg"
	for what, tc := range map[string]struct {
		stored, there string // a PHOTO line
		edits         []store.CardEdit
		want          string // the PHOTO line sent, "none", or "" when nothing is
		reason        string
	}{
		"a first photo":               {"", "", put("new"), line("new"), ""},
		"another photo":               {line("old"), line("old"), put("new"), line("new"), ""},
		"in place of an address":      {link, link, put("new"), line("new"), ""},
		"none":                        {line("old"), line("old"), put(""), "none", ""},
		"none, gone there too":        {line("old"), "", put(""), "", ""},
		"there already":               {line("old"), line("new"), put("new"), "", ""},
		"an earlier one got there":    {line("old"), line("mid"), put("mid", "new"), line("new"), ""},
		"an earlier removal did":      {line("old"), "", put("", "new"), line("new"), ""},
		"changed there":               {line("old"), line("theirs"), put("new"), "", "changedThere"},
		"removed there":               {line("old"), "", put("new"), "", "changedThere"},
		"removed here, changed there": {line("old"), line("theirs"), put(""), "", "changedThere"},
		"the picture is gone here":    {"", "", put("other"), "", "cantHold"},
	} {
		card := func(photo string) []byte {
			s := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:1\r\nFN:Ada\r\nN:;Ada;;;\r\n"
			if photo != "" {
				s += photo + "\r\n"
			}
			return []byte(s + "END:VCARD\r\n")
		}
		had := storedCard{name: "Ada", photo: Read(carddav.Card{Raw: card(tc.stored)}).Photo}
		if last := tc.edits[len(tc.edits)-1].Fields.Photo.Now; last == photoDigest([]byte("new")) {
			had.picture = []byte("new")
		}
		// With an edit of the name, so that each finds the other's work in place.
		tc.edits[0].Fields.Name = &store.NameEdit{Was: "Ada", Now: "Ada B"}
		got, err := mergeEdits(card(tc.there), had, tc.edits, time.Now())
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		last := len(tc.edits) - 1
		if got.reasons[last] != tc.reason || (got.lost[last].Photo != nil) != (tc.reason != "") {
			t.Errorf("%s: %q %+v", what, got.reasons[last], got.lost[last])
		}
		want := map[string]string{"": tc.there, "none": ""}[tc.want]
		if tc.want != "" && tc.want != "none" {
			want = tc.want
		}
		now := Read(carddav.Card{Raw: got.raw})
		if now.Photo != Read(carddav.Card{Raw: card(want)}).Photo || now.Name != "Ada B" {
			t.Errorf("%s: sent %s", what, got.raw)
		}
	}
}
