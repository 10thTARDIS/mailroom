// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// text writes a card from its lines.
func text(lines ...string) []byte {
	return []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n")
}

func readText(url string, lines ...string) ReadCard {
	return Read(carddav.Card{URL: url, ETag: `"1"`, Raw: text(lines...)})
}

func TestRead(t *testing.T) {
	c := readText("u", "FN:Ada", "item1.EMAIL;type=pref:Ada@Example.com", "EMAIL:ada@example.com", "EMAIL:not an address", "EMAIL:x@", "EMAIL:<bo@example.com>")
	if !slices.Equal(c.Addresses, []string{"ada@example.com", "bo@example.com"}) || c.BadAddresses != 2 || c.Unreadable != "" || c.ReadOnly || c.Person.Name != "Ada" {
		t.Errorf("read %+v", c)
	}
	var many []string
	for i := range maxCardAddresses + 3 {
		many = append(many, fmt.Sprintf("EMAIL:%d@example.com", i))
	}
	if c := readText("u", many...); len(c.Addresses) != maxCardAddresses || c.BadAddresses != 3 {
		t.Errorf("over the limit: %d used, %d not", len(c.Addresses), c.BadAddresses)
	}
	if c := Read(carddav.Card{Raw: []byte("hello")}); c.Unreadable == "" {
		t.Error("not a card, and read")
	}
}

func TestMatch(t *testing.T) {
	ada, bea, cy := store.NewULID(), store.NewULID(), store.NewULID()
	known := func() store.AddressBookMatching {
		return store.AddressBookMatching{
			Holder:   map[string]ulid.ULID{"ada@example.com": ada, "ada@work.example": ada, "bea@example.com": bea, "cy@example.com": cy},
			Contacts: map[ulid.ULID]store.MatchContact{ada: {}, bea: {Saved: true, UserName: "Bea B."}, cy: {}},
			Own:      map[string]bool{"me@example.com": true},
			Linked:   map[ulid.ULID]bool{cy: true},
		}
	}
	mail := func(addrs ...string) []string {
		out := []string{"FN:Someone"}
		for _, a := range addrs {
			out = append(out, "EMAIL:"+a)
		}
		return out
	}
	type want struct {
		c     Case
		to    ulid.ULID // the known contact linked to
		ask   int
		saves bool
		keeps bool
		own   int
	}
	for name, tc := range map[string]struct {
		cards [][]string
		want  []want
	}{
		"unknown":                        {[][]string{mail("new@example.com")}, []want{{c: CaseNew, saves: true}}},
		"one contact":                    {[][]string{mail("ada@example.com", "ada@work.example", "new@example.com")}, []want{{c: CaseLink, to: ada, saves: true}}},
		"saved, and named by the user":   {[][]string{mail("bea@example.com")}, []want{{c: CaseLink, to: bea, keeps: true}}},
		"the same name":                  {[][]string{{"FN:Bea B.", "EMAIL:bea@example.com"}}, []want{{c: CaseLink, to: bea}}},
		"several contacts":               {[][]string{mail("ada@example.com", "bea@example.com")}, []want{{c: CaseSeveral, ask: 2}}},
		"linked in an earlier sync":      {[][]string{mail("cy@example.com")}, []want{{c: CaseSecond, ask: 1}}},
		"no address":                     {[][]string{{"FN:Phone Only", "TEL:1"}}, []want{{c: CaseNoAddress, saves: true}}},
		"a name is no match":             {[][]string{{"FN:Bea B."}}, []want{{c: CaseNoAddress, saves: true}}},
		"only the user's own":            {[][]string{mail("me@example.com")}, []want{{c: CaseNoAddress, saves: true, own: 1}}},
		"the user's own and one more":    {[][]string{mail("me@example.com", "ada@example.com")}, []want{{c: CaseLink, to: ada, saves: true, own: 1}}},
		"group":                          {[][]string{{"FN:Family", "X-ADDRESSBOOKSERVER-KIND:group", "EMAIL:ada@example.com"}, mail("ada@example.com")}, []want{{c: CaseGroup}, {c: CaseLink, to: ada, saves: true}}},
		"two cards, one contact":         {[][]string{mail("ada@example.com"), mail("ada@work.example")}, []want{{c: CaseLink, to: ada, saves: true}, {c: CaseSecond, ask: 1}}},
		"two new cards share an address": {[][]string{mail("x@example.com"), mail("x@example.com", "y@example.com")}, []want{{c: CaseNew, saves: true}, {c: CaseSecond, ask: 1}}},
		// The first card's new address belongs to Ada once it is linked.
		"an address learned from a card": {[][]string{mail("ada@example.com", "x@example.com"), mail("x@example.com", "bea@example.com")}, []want{{c: CaseLink, to: ada, saves: true}, {c: CaseSeveral, ask: 2}}},
		// Nothing is linked by a card the user is asked about, its new address included.
		"a question claims nothing": {[][]string{mail("ada@example.com", "bea@example.com", "x@example.com"), mail("x@example.com"), mail("ada@example.com")}, []want{{c: CaseSeveral, ask: 2}, {c: CaseNew, saves: true}, {c: CaseLink, to: ada, saves: true}}},
	} {
		k := known()
		var cards []ReadCard
		for i, lines := range tc.cards {
			cards = append(cards, readText(fmt.Sprintf("%d", i), lines...))
		}
		slices.Reverse(cards) // the server's order does not matter
		got := Match(cards, k)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: %d outcomes", name, len(got))
		}
		for i, w := range tc.want {
			o := got[i]
			made := o.Case == CaseNew || o.Case == CaseNoAddress
			if o.Case != w.c || len(o.Ask) != w.ask || o.Saves != w.saves || o.KeepsName != w.keeps || o.Own != w.own ||
				!made && o.Contact != w.to || made && (o.Contact == ulid.ULID{} || o.Contact == ada || o.Contact == bea || o.Contact == cy) {
				t.Errorf("%s, card %d: %+v\nwant %+v", name, i, o, w)
			}
		}
		if len(k.Holder) != 4 || len(k.Linked) != 1 {
			t.Errorf("%s: Match changed what it was given", name)
		}
	}
	if o := Match([]ReadCard{Read(carddav.Card{Raw: []byte("hello")})}, known()); o[0].Case != CaseUnreadable || o[0].Contact != (ulid.ULID{}) {
		t.Errorf("unreadable: %+v", o[0])
	}
}
