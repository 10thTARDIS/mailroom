// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var editedAt = time.Date(2026, 12, 25, 14, 30, 5, 0, time.UTC)

// find is the item with this value, or the address with this street.
func find(t *testing.T, c *Card, value string) *Item {
	t.Helper()
	for _, i := range c.Items() {
		if i.Value == value || i.Kind == Address && i.Parts[2] == value {
			return &i
		}
	}
	t.Fatalf("no %q in %+v", value, c.Items())
	return nil
}

func to(i *Item, f func(*Item)) *Item { n := *i; f(&n); return &n }

// What each edit does to a card, line by line.
func TestEdit(t *testing.T) {
	name := func(s string) *string { return &s }
	set := func(v string) func(*Item) { return func(i *Item) { i.Value = v } }
	label := func(l string) func(*Item) { return func(i *Item) { i.Label = l } }
	for what, tc := range map[string]struct {
		version string
		lines   []string
		name    *string
		old     string // the value to change
		change  func(*Item)
		add     *Item
		want    []string
	}{
		"a name, with N": {"3.0", []string{"N:Example;Pat;Q.;Dr.;", "FN;CHARSET=UTF-8:Dr. Pat Q. Example", "REV:2020-01-01T00:00:00Z"}, name("Sam Bei, Jr"), "", nil, nil,
			[]string{"N:Jr;Sam Bei\\,;;;", "FN:Sam Bei\\, Jr", "REV:2026-12-25T14:30:05Z"}},
		"a family name of two words stays whole": {"4.0", []string{"FN:Pat van Dam", "N;SORT-AS=\"Dam\":van Dam;Pat;;;", "REV:20200101T000000Z"}, name("Sam van Dam"), "", nil, nil,
			[]string{"FN:Sam van Dam", "N:van Dam;Sam;;;", "REV:20261225T143005Z"}},
		"N that says it already": {"3.0", []string{"FN:P. Example", "N:Example;Pat;;;"}, name("Pat Example"), "", nil, nil, []string{"FN:Pat Example", "N:Example;Pat;;;"}},
		"one word":               {"3.0", []string{"FN:Pat Example", "N:Example;Pat;;;"}, name("Pat"), "", nil, nil, []string{"FN:Pat", "N:;Pat;;;"}},
		"no FN yet":              {"3.0", []string{"N:Example;Pat;;;"}, name("Sam"), "", nil, nil, []string{"FN:Sam", "N:;Sam;;;"}},
		"a number keeps its group, types and odd parameters": {"3.0", []string{"item1.tel;type=CELL;type=pref;X-A=\"b;c\":1", "item1.X-ABLabel:Boat"}, nil, "1", set("+1, 2"), nil,
			[]string{`item1.tel;type=CELL;type=pref;X-A="b;c":+1\, 2`, "item1.X-ABLabel:Boat"}},
		"a tel: URI becomes text":                      {"4.0", []string{`TEL;VALUE=uri;TYPE="voice,cell":tel:+1;ext=12`}, nil, "+1 ext. 12", set("+2 ext. 3"), nil, []string{`TEL;TYPE="voice,cell":+2 ext. 3`}},
		"quoted-printable is not kept for a new value": {"3.0", []string{"NOTE;ENCODING=QUOTED-PRINTABLE;CHARSET=UTF-8:caf=C3=A9=\r\n x"}, nil, "caféx", set("a\nb\\c;d"), nil, []string{`NOTE:a\nb\\c\;d`}},
		"a label of the standard's":                    {"3.0", []string{"TEL;TYPE=HOME,VOICE;PREF=1:1;\r\n 2"}, nil, "1;2", label("work fax"), nil, []string{"TEL;TYPE=VOICE;PREF=1;TYPE=WORK;TYPE=FAX:1;\r\n 2"}},
		"a label of one's own": {"3.0", []string{"item1.X-A:b", "EMAIL;TYPE=INTERNET;TYPE=WORK:a@example.com"}, nil, "a@example.com", label("Boat; red"), nil,
			[]string{"item1.X-A:b", "item2.EMAIL;TYPE=INTERNET:a@example.com", "item2.X-ABLabel:Boat\\; red"}},
		"a label in place of one's own":           {"3.0", []string{"item1.X-ABLabel:Boat", "item1.TEL;TYPE=HOME:1"}, nil, "1", label("other"), nil, []string{"item1.TEL:1", "item1.X-ABLabel:_$!<Other>!$_"}},
		"no label any more":                       {"3.0", []string{"item1.TEL;TYPE=HOME:1", "item1.X-ABLabel:Boat"}, nil, "1", label(""), nil, []string{"item1.TEL:1"}},
		"a label two lines share":                 {"3.0", []string{"item1.TEL:1", "item1.TEL:2", "item1.X-ABLabel:Boat"}, nil, "1", label("home"), nil, []string{"TEL;TYPE=HOME:1", "item1.TEL:2", "item1.X-ABLabel:Boat"}},
		"removed with its label":                  {"3.0", []string{"item1.ADR:;;1 Road;;;;", "item1.X-ABLabel:Boat", "item1.X-ABADR:gb", "NOTE:x"}, nil, "1 Road", nil, nil, []string{"NOTE:x"}},
		"removed, and the label is another's too": {"3.0", []string{"item1.TEL:1", "item1.TEL:2", "item1.X-ABLabel:Boat"}, nil, "1", nil, nil, []string{"item1.TEL:2", "item1.X-ABLabel:Boat"}},
		"an address": {"4.0", []string{`ADR;TYPE=work;LABEL="1 Road\nTown":;;1 Road;Town;;;`}, nil, "1 Road", func(i *Item) { i.Parts[2], i.Parts[6] = "2 Road; Rear", "Wales" }, nil,
			[]string{`ADR;TYPE=work:;;2 Road\; Rear;Town;;;Wales`}},
		"a web address is not escaped": {"3.0", []string{"URL:https://example.com"}, nil, "https://example.com", set("https://example.com/a;b,c"), nil, []string{"URL:https://example.com/a;b,c"}},
		"one nickname of three":        {"3.0", []string{`NICKNAME:Patty,P\,Q,Pip`}, nil, "P,Q", set("R;S"), nil, []string{`NICKNAME:Patty,R\;S,Pip`}},
		"one nickname less":            {"3.0", []string{`NICKNAME:Patty,P\,Q`}, nil, "Patty", nil, nil, []string{`NICKNAME:P\,Q`}},
		"the last nickname":            {"3.0", []string{"NICKNAME:Patty", "NOTE:x"}, nil, "Patty", nil, nil, []string{"NOTE:x"}},
		"a birthday, 4.0":              {"4.0", []string{"BDAY;VALUE=date:19900415"}, nil, "1990-04-15", set("1991-05-16"), nil, []string{"BDAY:19910516"}},
		"no year, 4.0":                 {"4.0", []string{"BDAY:19900415"}, nil, "1990-04-15", set("--02-29"), nil, []string{"BDAY:--0229"}},
		"no year, 3.0":                 {"3.0", []string{"BDAY:1990-04-15"}, nil, "1990-04-15", set("--02-29"), nil, []string{"BDAY;X-APPLE-OMIT-YEAR=1604:1604-02-29"}},
		"a year again, 3.0":            {"3.0", []string{"BDAY;X-APPLE-OMIT-YEAR=1604:1604-02-29"}, nil, "--02-29", set("1992-02-29"), nil, []string{"BDAY:1992-02-29"}},
		"added after its kind":         {"3.0", []string{"TEL:1", "X-Z:y"}, nil, "", nil, &Item{Kind: Phone, Label: "mobile", Value: "2"}, []string{"TEL:1", "TEL;TYPE=CELL:2", "X-Z:y"}},
		"added with a label":           {"3.0", []string{"FN:x"}, nil, "", nil, &Item{Kind: URL, Label: "Boat", Value: "https://b.example"}, []string{"FN:x", "item1.URL:https://b.example", "item1.X-ABLabel:Boat"}},
		"75 bytes to a line, and no more": {"3.0", []string{"FN:x"}, nil, "", nil, &Item{Kind: Note, Value: strings.Repeat("x", 70+74+1)},
			[]string{"FN:x", "NOTE:" + strings.Repeat("x", 70) + "\r\n " + strings.Repeat("x", 74) + "\r\n x"}},
		"folded inside no character": {"3.0", []string{"FN:x"}, nil, "", nil, &Item{Kind: Note, Value: strings.Repeat("é", 60)},
			[]string{"FN:x", "NOTE:" + strings.Repeat("é", 35) + "\r\n " + strings.Repeat("é", 25)}},
	} {
		c := parse(t, card(tc.version, tc.lines...))
		var changes []Change
		if tc.old != "" {
			old := find(t, c, tc.old)
			ch := Change{Old: old}
			if tc.change != nil {
				ch.New = to(old, tc.change)
			}
			changes = append(changes, ch)
		}
		if tc.add != nil {
			changes = append(changes, Change{New: tc.add})
		}
		out, err := c.Edit(tc.name, changes, editedAt)
		if want := card(tc.version, tc.want...); err != nil || string(out) != want {
			t.Errorf("%s: %v\n got %q\nwant %q", what, err, out, want)
		}
		if got := string(c.Bytes()); got != card(tc.version, tc.lines...) {
			t.Errorf("%s: the card itself changed", what)
		}
	}
}

func TestEditRefuses(t *testing.T) {
	c := parse(t, card("3.0", "FN:Pat", "TEL:1", "URL:https://example.com"))
	tel, url := find(t, c, "1"), find(t, c, "https://example.com")
	empty, padded := "", " Sam"
	for what, tc := range map[string]struct {
		name    *string
		changes []Change
	}{
		"no name": {&empty, nil}, "a name with a space in front": {&padded, nil},
		"nothing":                     {nil, []Change{{}}},
		"an empty value":              {nil, []Change{{Old: tel, New: to(tel, func(i *Item) { i.Value = "" })}}},
		"a line break in a link":      {nil, []Change{{Old: url, New: to(url, func(i *Item) { i.Value += "\r\nNOTE:x" })}}},
		"a line break in a new link":  {nil, []Change{{New: &Item{Kind: URL, Value: "https://a.example\nTEL:2"}}}},
		"bytes that are no text":      {nil, []Change{{New: &Item{Kind: Note, Value: "\xff"}}}},
		"a birthday that is no date":  {nil, []Change{{New: &Item{Kind: Birthday, Value: "1990-02-30"}}}},
		"a label on a note":           {nil, []Change{{New: &Item{Kind: Note, Label: "home", Value: "x"}}}},
		"another kind":                {nil, []Change{{Old: tel, New: to(tel, func(i *Item) { i.Kind = Email })}}},
		"twice the same":              {nil, []Change{{Old: tel}, {Old: tel}}},
		"something that is not there": {nil, []Change{{Old: to(tel, func(i *Item) { i.Value = "2" })}}},
		"more than a card can hold":   {nil, []Change{{New: &Item{Kind: Note, Value: strings.Repeat("x", MaxBytes)}}}},
	} {
		if out, err := c.Edit(tc.name, tc.changes, editedAt); !errors.Is(err, ErrInvalid) || out != nil {
			t.Errorf("%s: %q, %v", what, out, err)
		}
	}
	sam := "Sam"
	if _, err := parse(t, card("2.1", "FN:Pat")).Edit(&sam, nil, editedAt); !errors.Is(err, ErrReadOnly) {
		t.Errorf("a 2.1 card: %v", err)
	}
}

// awkward is a card of every shape that a decode and encode round trip damaged
// (ADR-066, the probe table), and more that only has to survive.
func awkward(version string) string {
	return card(version, "PRODID:-//Example//EN", "N:Example;Pat;;;", "FN:Pat Example", "CATEGORIES:Family,Team",
		`item1.ADR;type=HOME;type=pref:;;1 Main St\; Rear;Town\, North;;12345;Wales`, "item1.X-ABADR:gb", "item1.X-ABLabel:_$!<Home>!$_",
		"PHOTO;ENCODING=b;TYPE=JPEG:AAAA\r\n BBBB\r\n CCCC==", "PHOTO:data:image/png;base64,AAAA", "NOTE;ENCODING=QUOTED-PRINTABLE:caf=C3=A9=\r\nmore",
		"item2.TEL;type=CELL;type=VOICE:+1 555 0100", "item2.X-ABLabel:Boat", "tel;TYPE=WORK:2", "EMAIL;TYPE=INTERNET:pat@exam\r\n ple.com", "email:b@example.com",
		"URL:https://example.com/a;b", "ORG:Example Ltd;Shipping;", "TITLE:Clerk", `NICKNAME:Patty,P\,Q`, "BDAY:1990-04-15", "X-UNKNOWN;X=\"a:b;c\":  odd \\x ", "",
		"KEY:data:application/pgp-keys;base64,AAAA", "J\xc3\r\n \xbcrgen.X-A:1", "UID:urn:uuid:1")
}

// EVERY LINE THE USER DID NOT EDIT IS SENT AS IT CAME: one item at a time is
// changed, relabeled, removed and added, and all other lines are compared.
func TestEditLeavesTheRest(t *testing.T) {
	for _, eol := range []string{"\r\n", "\n"} {
		raw := strings.ReplaceAll(strings.ReplaceAll(awkward("3.0"), "J\xc3\r\n \xbcrgen.X-A:1", "X-B:J\xc3\r\n \xbcrgen"), "\r\n", eol)
		c := parse(t, raw)
		if c.NotUnderstood != "" {
			t.Fatal(c.NotUnderstood)
		}
		lines := func(c *Card) (out []string) {
			for _, p := range c.props {
				out = append(out, string(p.raw))
			}
			return out
		}
		before := lines(c)
		n := 0
		// changed says how many lines of the original may be missing after an edit.
		changed := func(what string, may int, name *string, ch ...Change) {
			t.Helper()
			n++
			out, err := c.Edit(name, ch, editedAt)
			if err != nil {
				t.Errorf("%s: %v", what, err)
				return
			}
			if eol == "\n" && bytes.Contains(out, []byte("\r")) {
				t.Errorf("%s: mixed line ends", what)
			}
			after, at, lost := lines(parse(t, string(out))), 0, []string{}
			for _, l := range before {
				if i := slices.Index(after[at:], l); i >= 0 {
					at += i + 1
				} else {
					lost = append(lost, l)
				}
			}
			if len(lost) > may {
				t.Errorf("%s: %d lines lost or moved, want at most %d: %q", what, len(lost), may, lost)
			}
		}
		other := "Sam Bei"
		changed("name", 2, &other)
		for _, i := range c.Items() {
			new := to(&i, func(i *Item) {
				if i.Kind == Address {
					i.Parts[3] = "Elsewhere"
				} else if i.Value = "9" + i.Value; i.Kind == Birthday {
					i.Value = "2001-02-03"
				}
			})
			changed("change "+i.Value, 1, nil, Change{&i, new})
			companions := 1
			if i.Kind == Address {
				companions = 3
			} else if i.Label == "Boat" {
				companions = 2
			}
			changed("remove "+i.Value, companions, nil, Change{&i, nil})
			if i.Kind != Birthday {
				new.Label = ""
				changed("add "+i.Value, 0, nil, Change{nil, new})
			}
			if i.hasLabel() {
				changed("label "+i.Value, 2, nil, Change{&i, to(&i, func(i *Item) { i.Label = "Fresh" })})
			}
		}
		if n < 40 {
			t.Errorf("only %d edits tried", n)
		}
	}
}

// Whatever the card and the values, an edit that is returned reads back as asked
// for, and keeps every line of a kind it did not touch.
func FuzzEdit(f *testing.F) {
	f.Add([]byte(awkward("4.0")), "Sam", "Boat", "1;2\n3")
	f.Add([]byte(card("3.0", "item1.TEL;TYPE=\"a,home\":1")), "a:b", "home", "x=")
	f.Fuzz(func(t *testing.T, raw []byte, name, label, value string) {
		c, err := Parse(raw)
		if err != nil {
			return
		}
		changes := []Change{{New: &Item{Kind: Phone, Label: label, Value: value}}}
		for _, i := range c.Items() {
			if i.Kind == Phone {
				changes = append(changes, Change{&i, to(&i, func(i *Item) { i.Label = label })})
			}
		}
		out, err := c.Edit(&name, changes, editedAt)
		if err != nil {
			if out != nil {
				t.Fatal("bytes with an error")
			}
			return
		}
		got, err := Parse(out)
		if err != nil || got.Person().Name != name {
			t.Fatalf("%v: %q", err, out)
		}
		kept := func(c *Card) (out []string) {
			for _, p := range c.props {
				if !slices.Contains([]string{"FN", "N", "TEL", "REV", "X-ABLABEL"}, p.Name) {
					out = append(out, string(p.raw))
				}
			}
			return out
		}
		if a, b := kept(c), kept(got); !slices.Equal(a, b) {
			t.Fatalf("other lines changed:\n%q\n%q", a, b)
		}
	})
}
