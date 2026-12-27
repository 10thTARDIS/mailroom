// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// What a lost edit made again does to the contact, and to the card once it is sent.
func TestAgain(t *testing.T) {
	tel := func(label, value string) *store.EditedDetail {
		return &store.EditedDetail{Kind: "phone", Label: label, Value: value}
	}
	day := func(v string) *store.EditedDetail { return &store.EditedDetail{Kind: "birthday", Value: v} }
	type details = []store.DetailEdit
	name := func(was, now string) *store.NameEdit { return &store.NameEdit{Was: was, Now: now} }
	for what, tc := range map[string]struct {
		there   []string
		here    []store.EditedDetail
		waiting []store.CardFields
		lost    store.CardFields
		contact string // the name, when it changes, and the details
		card    []string
	}{
		"a name":                  {there: []string{"FN:Theirs"}, lost: store.CardFields{Name: name("Ann", "Mine")}, contact: "Mine", card: []string{"FN:Mine"}},
		"a name they have by now": {there: []string{"FN:Mine"}, lost: store.CardFields{Name: name("Ann", "Mine")}, contact: "Mine", card: []string{"FN:Mine"}},
		"a name, with a newer one on its way": {there: []string{"FN:Theirs"}, waiting: []store.CardFields{{Name: name("Theirs", "Newer")}},
			lost: store.CardFields{Name: name("Ann", "Mine")}, contact: "Mine", card: []string{"FN:Mine"}},
		"a number changed there": {there: []string{"TEL:9"}, here: []store.EditedDetail{*tel("", "9")},
			lost: store.CardFields{Details: details{{Was: tel("", "1"), Now: tel("", "2")}}}, contact: "9 2", card: []string{"TEL:9", "TEL:2"}},
		"a number that was refused": {there: []string{"TEL:1"}, here: []store.EditedDetail{*tel("", "2")},
			lost: store.CardFields{Details: details{{Was: tel("", "1"), Now: tel("", "2")}}}, contact: "2", card: []string{"TEL:2"}},
		"a number they have by now": {there: []string{"TEL:2"}, here: []store.EditedDetail{*tel("", "2")},
			lost: store.CardFields{Details: details{{Was: tel("", "1"), Now: tel("", "2")}}}, contact: "2", card: []string{"TEL:2"}},
		"a label": {there: []string{"TEL;TYPE=CELL:1"}, here: []store.EditedDetail{*tel("mobile", "1")},
			lost: store.CardFields{Details: details{{Was: tel("home", "1"), Now: tel("work", "1")}}}, contact: "work:1", card: []string{"TEL;TYPE=WORK:1"}},
		"a removal that was refused": {there: []string{"TEL:1", "TEL:2"}, here: []store.EditedDetail{*tel("", "2")},
			lost: store.CardFields{Details: details{{Was: tel("", "1")}}}, contact: "2", card: []string{"TEL:2"}},
		"a removal, back here since": {there: []string{"TEL:1", "TEL:2"}, here: []store.EditedDetail{*tel("", "1"), *tel("", "2")},
			lost: store.CardFields{Details: details{{Was: tel("", "1")}}}, contact: "2", card: []string{"TEL:2"}},
		"there is one birthday": {there: []string{"BDAY:2002-02-02"}, here: []store.EditedDetail{*day("2002-02-02")},
			lost: store.CardFields{Details: details{{Was: day("2000-01-01"), Now: day("2001-01-01")}}}, contact: "2001-01-01", card: []string{"BDAY:2001-01-01"}},
	} {
		raw := []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(tc.there, "\r\n") + "\r\nEND:VCARD\r\n")
		there := Read(carddav.Card{Raw: raw})
		var edits []store.CardEdit
		for _, f := range tc.waiting {
			edits = append(edits, store.CardEdit{Fields: f})
		}
		var here []store.ContactDetail
		for _, d := range tc.here {
			x := d.Detail()
			x.ID = store.NewULID()
			here = append(here, x)
		}
		patch, fields := again(tc.lost, there, edits, here)
		var got []string
		if patch.UserName != nil {
			got = append(got, *patch.UserName)
		}
		if patch.Details != nil {
			for _, d := range *patch.Details {
				got = append(got, strings.TrimPrefix(d.Label+":"+d.Value, ":"))
			}
		}
		if s := strings.Join(got, " "); s != tc.contact {
			t.Errorf("%s: the contact shows %q, want %q", what, s, tc.contact)
		}
		if !fields.Empty() {
			edits = append(edits, store.CardEdit{Fields: fields})
		}
		m, err := mergeEdits(raw, storedCard{name: there.Name}, edits, time.Now())
		if err != nil {
			t.Errorf("%s: %v", what, err)
			continue
		}
		if r := fmt.Sprint(m.reasons); strings.Trim(r, "[ ]") != "" {
			t.Errorf("%s: lost again: %s", what, r)
		}
		var lines []string
		for _, l := range strings.Split(strings.TrimSpace(string(m.raw)), "\r\n") {
			if !strings.HasPrefix(l, "BEGIN") && !strings.HasPrefix(l, "END") && !strings.HasPrefix(l, "VERSION") && !strings.HasPrefix(l, "REV") {
				lines = append(lines, l)
			}
		}
		if s, want := strings.Join(lines, "|"), strings.Join(tc.card, "|"); s != want {
			t.Errorf("%s: the card says %s, want %s", what, s, want)
		}
	}
}
