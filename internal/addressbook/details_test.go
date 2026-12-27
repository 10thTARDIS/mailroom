// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"strings"
	"testing"

	"mailroom/internal/store"
)

func TestDetails(t *testing.T) {
	c := readText("u", "FN:Ada", "NOTE:Met in May\\nat work", "NICKNAME:Addie", "BDAY:1990-04-15", "TITLE:Engineer", "ORG:Example Ltd;Tools",
		"URL:https://example.com", "URL:example.org/a", "URL:mailto:x@example.com", "URL:not a link",
		"ADR;TYPE=home:;;1 Road;Town;;AB1;Land", "TEL;TYPE=work:123", "TEL:"+strings.Repeat("1", store.MaxContactDetailValue+1),
		"item1.TEL:9", "item1.X-ABLabel:"+strings.Repeat("l", store.MaxContactDetailLabel+5))
	var got []string
	for _, d := range c.Details {
		got = append(got, d.Kind+"/"+d.Label+"/"+d.Value)
	}
	want := []string{"phone/work/123", "phone/" + strings.Repeat("l", store.MaxContactDetailLabel) + "/9", "address/home/1 Road, Town, AB1, Land",
		"url//https://example.com", "url//https://example.org/a", "organization//Example Ltd, Tools", "title//Engineer", "birthday//1990-04-15",
		"nickname//Addie", "note//Met in May\nat work"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if c.LeftOut != 3 {
		t.Errorf("%d left out, want 3", c.LeftOut)
	}
	var many []string
	for range store.MaxContactDetails + 2 {
		many = append(many, "TEL:1")
	}
	if c := readText("u", many...); len(c.Details) != store.MaxContactDetails || c.LeftOut != 2 {
		t.Errorf("over the limit: %d kept, %d left out", len(c.Details), c.LeftOut)
	}
	if c := readText("u", "X-ODD:1"); c.Unreadable == "" {
		t.Error("a card with nothing in it would make a contact with nothing in it")
	}
}
