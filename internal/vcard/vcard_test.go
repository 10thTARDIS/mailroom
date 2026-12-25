// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// card wraps lines in a card, with the line ends the RFCs ask for.
func card(version string, lines ...string) string {
	return "BEGIN:VCARD\r\nVERSION:" + version + "\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
}

func parse(t *testing.T, raw string) *Card {
	t.Helper()
	c, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("%v in:\n%s", err, raw)
	}
	if got := string(c.Bytes()); got != raw {
		t.Errorf("bytes changed:\n%q\nwant\n%q", got, raw)
	}
	return c
}

// The shapes the libraries got wrong (ADR-066, the probe table) and those real
// address books send. All synthetic.
func TestPerson(t *testing.T) {
	for name, tc := range map[string]struct {
		raw  string
		want Person
	}{
		"apple groups and labels": {card("3.0", "N:Example;Pat;;;", "FN:Pat Example",
			"item1.EMAIL;type=INTERNET;type=pref:pat@example.com", "item1.X-ABLabel:_$!<Other>!$_",
			"item2.TEL:+1 555 0100", "ITEM2.X-ABLabel:Boat", "EMAIL;type=INTERNET;type=WORK:pat@example.org"),
			Person{Name: "Pat Example", Emails: []Entry{{"other", "pat@example.com"}, {"work", "pat@example.org"}},
				Phones: []Entry{{"Boat", "+1 555 0100"}}}},
		"folded, also inside a character": {card("3.0", "FN:J\xc3\r\n \xbcrgen Bei", "NOTE:one\\ntwo\\, th\r\n ree"),
			Person{Name: "Jürgen Bei", Notes: []string{"one\ntwo, three"}}},
		"bare line feeds and tabs": {strings.ReplaceAll(card("3.0", "FN:Pat", "NOTE:a\r\n\tb"), "\r\n", "\n"),
			Person{Name: "Pat", Notes: []string{"ab"}}},
		"an escaped semicolon stays in its part": {card("3.0", "FN:Pat", `ADR;TYPE=HOME:;;1 Main St\; Rear;Town\, North;;12345;Wales`),
			Person{Name: "Pat", Addresses: []PostalAddress{{"home", [7]string{"", "", "1 Main St; Rear", "Town, North", "", "12345", "Wales"}}}}},
		"quoted-printable with soft breaks": {card("3.0", "FN:Pat", "NOTE;ENCODING=QUOTED-PRINTABLE:caf=C3=A9 and=\r\n more=\r\nover=0Alines"),
			Person{Name: "Pat", Notes: []string{"café andmoreover\nlines"}}},
		"4.0 forms": {card("4.0", "KIND:individual", "FN:Pat", "UID:urn:uuid:1", `TEL;VALUE=uri;TYPE="voice,cell":tel:+1-555-0100;ext=12`,
			"EMAIL:mailto:pat@example.com", "BDAY:--0229"),
			Person{UID: "urn:uuid:1", Name: "Pat", Phones: []Entry{{"mobile", "+1-555-0100 ext. 12"}},
				Emails: []Entry{{"", "pat@example.com"}}, Birthday: "--02-29"}},
		"a quoted parameter with a colon": {card("4.0", "FN:Pat", `ADR;LABEL="A: B; C";TYPE=work:;;Street;;;;`),
			Person{Name: "Pat", Addresses: []PostalAddress{{"work", [7]string{2: "Street"}}}}},
		"no FN": {card("3.0", "N:Example;Pat;Q.;Dr.;Jr.", "ORG:Example Ltd;Shipping;", "TITLE:Clerk", "NICKNAME:Patty,P\\,Q"),
			Person{Name: "Dr. Pat Q. Example Jr.", Organizations: []string{"Example Ltd, Shipping"}, Titles: []string{"Clerk"}, Nicknames: []string{"Patty", "P,Q"}}},
		"a group": {card("3.0", "FN:Team", "X-ADDRESSBOOKSERVER-KIND:group", "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:1"),
			Person{Name: "Team", IsGroup: true}},
		"a url and a path keep their characters": {card("3.0", "FN:Pat", `URL;TYPE=WORK:https://example.com/a;b?c=1\,2`, `NOTE:C:\Temp\files`),
			Person{Name: "Pat", URLs: []Entry{{"work", "https://example.com/a;b?c=1,2"}}, Notes: []string{`C:\Temp\files`}}},
		"home fax, and types nobody reads": {card("3.0", "FN:Pat", "TEL;TYPE=FAX;TYPE=HOME;TYPE=PREF:1", "TEL;TYPE=VOICE:2"),
			Person{Name: "Pat", Phones: []Entry{{"home fax", "1"}, {"", "2"}}}},
		"empty values": {card("3.0", "FN:", "N:;;;;", "EMAIL:", "ADR:;;;;;;", "ORG:;"), Person{}},
	} {
		c := parse(t, tc.raw)
		if got := c.Person(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, tc.want)
		}
		if c.NotUnderstood != "" {
			t.Errorf("%s: may not be written to: %s", name, c.NotUnderstood)
		}
	}
}

func TestBirthday(t *testing.T) {
	for in, want := range map[string]string{
		"BDAY:1996-04-15": "1996-04-15", "BDAY:19960415": "1996-04-15", "BDAY:1996-04-15T00:00:00Z": "1996-04-15",
		"BDAY:--0415": "--04-15", "BDAY:--04-15": "--04-15", "BDAY;X-APPLE-OMIT-YEAR=1604:1604-04-15": "--04-15",
		"BDAY;VALUE=text:circa 1800": "", "BDAY:1996-02-30": "", "BDAY:1996-04": "", "BDAY:": "",
	} {
		if got := parse(t, card("3.0", "FN:Pat", in)).Person().Birthday; got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
}

// Shown as far as possible, kept to the byte, and never written to.
func TestNotUnderstood(t *testing.T) {
	for name, raw := range map[string]string{
		"a line with no colon": card("3.0", "FN:Pat", "this is not a property"),
		"version 2.1":          card("2.1", "FN:Pat", "TEL;HOME;VOICE:1"),
		"an odd character set": card("3.0", "FN:Pat", "NOTE;CHARSET=KOI8-R:\xc1"),
		"not UTF-8":            card("3.0", "FN:Pat", "NOTE:caf\xe9"),
	} {
		c := parse(t, raw)
		if c.NotUnderstood == "" || c.Person().Name != "Pat" {
			t.Errorf("%s: %q, %+v", name, c.NotUnderstood, c.Person())
		}
	}
	p := parse(t, card("2.1", "FN;CHARSET=ISO-8859-1;QUOTED-PRINTABLE:J=FCrgen", "TEL;HOME:1")).Person()
	if p.Name != "Jürgen" || p.Phones[0].Label != "home" {
		t.Errorf("a 2.1 card = %+v", p)
	}
}

func TestParseRefuses(t *testing.T) {
	one := card("3.0", "FN:Pat")
	for name, tc := range map[string]struct {
		raw  string
		want error
	}{
		"nothing": {"", ErrNotCard}, "a web page": {"<html>", ErrNotCard}, "two cards": {one + one, ErrNotCard},
		"no end": {strings.TrimSuffix(one, "END:VCARD\r\n"), ErrNotCard}, "a card in a card": {card("3.0", "BEGIN:VCARD"), ErrNotCard},
		"after the end": {one + "NOTE:x\r\n", ErrNotCard}, "no version": {"BEGIN:VCARD\r\nFN:Pat\r\nEND:VCARD\r\n", ErrVersion},
		"a later version": {card("5.0", "FN:Pat"), ErrVersion},
		"too large":       {card("3.0", "NOTE:"+strings.Repeat("x", MaxBytes)), ErrTooLarge},
		"too many lines":  {card("3.0", strings.Repeat("X-A:1\r\n", maxProperties)), ErrTooLarge},
	} {
		if _, err := Parse([]byte(tc.raw)); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	parse(t, "\ufeff\r\n"+one+"\r\n")
	parse(t, "\ufeff"+one)
}

// The largest card allowed, in the shapes that cost most to read, takes
// time in proportion to its size: a server cannot stall a sync with one card. The
// limit is far above the real figure (under half a second), for the race
// detector on a busy machine; a quadratic reader needs minutes.
func TestParseIsLinear(t *testing.T) {
	fill := func(unit string) string { return strings.Repeat(unit, (MaxBytes-200)/len(unit)) }
	for name, lines := range map[string]string{
		"folds":            "NOTE:" + fill("\r\n "),
		"soft breaks":      "NOTE;ENCODING=QUOTED-PRINTABLE:" + fill("=\r\n"),
		"escapes":          "NOTE:" + fill(`\n`),
		"parts":            "ADR:" + fill(";"),
		"parameters":       "TEL" + fill(";TYPE=a") + ":1",
		"parameter values": "TEL;TYPE=" + fill("a,") + ":1",
		"quotes":           "TEL;A=" + fill(`"`) + ":1",
		"extensions":       "TEL;VALUE=uri:tel:1" + fill(";ext=a"),
		"nicknames":        "NICKNAME:" + fill("a,"),
		"spaces in a name": "N:" + fill("a "),
		"long lines":       fill("X-A;TYPE=" + strings.Repeat("b,", 200) + ":1\r\n"),
		"bad UTF-8":        "NOTE:" + fill("\xff"),
	} {
		start := time.Now()
		if c, err := Parse([]byte(card("3.0", lines))); err == nil {
			c.Person()
			// And to edit: the name, and the first thing there is.
			sam, changes := "Sam", []Change{}
			if items := c.Items(); len(items) > 0 {
				changes = append(changes, Change{Old: &items[0]})
			}
			if _, err := c.Edit(&sam, changes, start); err != nil && !errors.Is(err, ErrReadOnly) && !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: %v", name, err)
			}
		} else if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%s took %v", name, d)
		} else {
			t.Logf("%s: %v", name, d)
		}
	}
}

// Whatever a server sends, a card that parses gives back every byte.
func FuzzParse(f *testing.F) {
	f.Add([]byte(card("3.0", "item1.EMAIL;type=pref:a@example.com", "NOTE;ENCODING=QUOTED-PRINTABLE:a=\r\nb", "X:\r\n y")))
	f.Add([]byte(card("4.0", `TEL;TYPE="a,b":tel:1;ext=2`, "BDAY:--0415")))
	f.Add([]byte(card("2.1", "FN;QUOTED-PRINTABLE:=")))
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, err := Parse(raw)
		if err != nil {
			return
		}
		if string(c.Bytes()) != string(raw) {
			t.Fatalf("bytes changed: %q -> %q", raw, c.Bytes())
		}
		c.Person()
	})
}
