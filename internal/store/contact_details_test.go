// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"errors"
	"strings"
	"testing"
)

func TestCleanContactDetails(t *testing.T) {
	ok := func(d ContactDetail, want string) {
		t.Helper()
		got, err := cleanContactDetails([]ContactDetail{d})
		if err != nil || got[0].Value != want {
			t.Errorf("%+v: got %+v, %v; want value %q", d, got, err, want)
		}
	}
	id := NewULID()
	bad := func(why string, ds ...ContactDetail) {
		t.Helper()
		if got, err := cleanContactDetails(ds); !errors.Is(err, ErrContactDetailInvalid) {
			t.Errorf("%s: got %+v, %v; want a refusal", why, got, err)
		}
	}
	ok(ContactDetail{Kind: DetailPhone, Value: "  +1 555\u202e 0100 "}, "+1 555 0100")
	ok(ContactDetail{Kind: DetailBirthday, Value: "1990-12-31"}, "1990-12-31")
	ok(ContactDetail{Kind: DetailBirthday, Value: "--02-29"}, "--02-29")
	ok(ContactDetail{Kind: DetailURL, Value: "http://example.com"}, "http://example.com")
	ok(ContactDetail{Kind: DetailAddress, Value: "ignored", Parts: &PostalAddress{Locality: "Town"}}, "Town")
	ok(ContactDetail{Kind: DetailNote, Value: strings.Repeat("n", MaxContactNotes)}, strings.Repeat("n", MaxContactNotes))

	bad("unknown kind", ContactDetail{Kind: "fax", Value: "1"})
	bad("empty", ContactDetail{Kind: DetailPhone, Value: "  "})
	bad("empty address", ContactDetail{Kind: DetailAddress, Parts: &PostalAddress{}})
	bad("address without parts", ContactDetail{Kind: DetailAddress, Value: "Town"})
	bad("parts on a phone", ContactDetail{Kind: DetailPhone, Value: "1", Parts: &PostalAddress{Locality: "Town"}})
	bad("not a day", ContactDetail{Kind: DetailBirthday, Value: "2023-02-29"})
	bad("not a date", ContactDetail{Kind: DetailBirthday, Value: "May 1"})
	bad("script link", ContactDetail{Kind: DetailURL, Value: "javascript:alert(1)"})
	bad("bare host", ContactDetail{Kind: DetailURL, Value: "example.com"})
	bad("long value", ContactDetail{Kind: DetailPhone, Value: strings.Repeat("1", MaxContactDetailValue+1)})
	bad("long note", ContactDetail{Kind: DetailNote, Value: strings.Repeat("n", MaxContactNotes+1)})
	bad("long label", ContactDetail{Kind: DetailPhone, Value: "1", Label: strings.Repeat("l", MaxContactDetailLabel+1)})
	bad("the same id twice", ContactDetail{ID: id, Kind: DetailPhone, Value: "1"}, ContactDetail{ID: id, Kind: DetailPhone, Value: "2"})
}
