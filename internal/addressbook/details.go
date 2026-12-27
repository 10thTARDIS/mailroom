// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"strings"
	"unicode/utf8"

	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// details turns what a card says of a person into contact details, in the order
// a contact shows them. A value a contact can't hold is left out and counted: one
// bad value must not cost the rest of the card, and the card itself is kept.
func details(p vcard.Person) (out []store.ContactDetail, leftOut int) {
	add := func(d store.ContactDetail) {
		if r := []rune(d.Label); len(r) > store.MaxContactDetailLabel {
			d.Label = string(r[:store.MaxContactDetailLabel])
		}
		clean, err := store.CleanContactDetail(d)
		if err != nil || len(out) == store.MaxContactDetails {
			leftOut++
			return
		}
		out = append(out, clean)
	}
	for _, e := range p.Phones {
		add(store.ContactDetail{Kind: store.DetailPhone, Label: e.Label, Value: e.Value})
	}
	for _, a := range p.Addresses {
		add(store.ContactDetail{Kind: store.DetailAddress, Label: a.Label, Parts: &store.PostalAddress{
			POBox: a.Parts[0], Extended: a.Parts[1], Street: a.Parts[2], Locality: a.Parts[3],
			Region: a.Parts[4], PostalCode: a.Parts[5], Country: a.Parts[6]}})
	}
	for _, e := range p.URLs {
		add(store.ContactDetail{Kind: store.DetailURL, Label: e.Label, Value: link(e.Value)})
	}
	for _, l := range []struct {
		kind   string
		values []string
	}{{store.DetailOrganization, p.Organizations}, {store.DetailTitle, p.Titles}, {store.DetailNickname, p.Nicknames}, {store.DetailNote, p.Notes}} {
		for _, v := range l.values {
			add(store.ContactDetail{Kind: l.kind, Value: v})
		}
		if l.kind == store.DetailTitle && p.Birthday != "" {
			add(store.ContactDetail{Kind: store.DetailBirthday, Value: p.Birthday})
		}
	}
	return out, leftOut
}

// link completes a web address typed without its scheme, as people do in address
// books. Anything else is left for the check to refuse.
func link(v string) string {
	v = strings.TrimSpace(v)
	host, _, _ := strings.Cut(v, "/")
	if utf8.ValidString(v) && strings.Contains(host, ".") && !strings.ContainsAny(host, ":@ ") {
		return "https://" + v
	}
	return v
}
