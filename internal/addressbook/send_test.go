// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
		got, err := mergeEdits([]byte(card(tc.there)), "Ada", in, time.Now())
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
	if _, err := mergeEdits([]byte("BEGIN:VCARD\r\nVERSION:2.1\r\nFN:Ada\r\nEND:VCARD\r\n"), "Ada", []store.CardEdit{{}}, time.Now()); !errors.Is(err, vcard.ErrReadOnly) {
		t.Errorf("a card that must not be written to: %v", err)
	}
	if fmt.Sprint(len(itemKinds)) != fmt.Sprint(len(store.DetailKinds)) {
		t.Error("a kind of detail has no place in a card")
	}
}
