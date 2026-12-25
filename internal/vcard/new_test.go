// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNew(t *testing.T) {
	items := []Item{
		{Kind: Email, Value: "ada@example.com"},
		{Kind: Phone, Label: "mobile", Value: "+44 1"},
		{Kind: Phone, Label: "boat", Value: "+44 2"},
		{Kind: Address, Label: "home", Parts: [7]string{2: "1 Road; Rear", 3: "Town"}},
		{Kind: Birthday, Value: "--12-10"},
		{Kind: Birthday, Value: "1815-12-10"},
		{Kind: Note, Value: "one\ntwo, three"},
	}
	raw, left, err := New("01U", "Ada Lovelace", items, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"BEGIN:VCARD", "VERSION:3.0", "PRODID:-//Mailroom//Mailroom//EN", "UID:01U", "FN:Ada Lovelace", "N:Lovelace;Ada;;;",
		"EMAIL:ada@example.com", "TEL;TYPE=CELL:+44 1", "item1.TEL:+44 2", "item1.X-ABLabel:boat", `ADR;TYPE=HOME:;;1 Road\; Rear;Town;;;`,
		"BDAY;X-APPLE-OMIT-YEAR=1604:1604-12-10", `NOTE:one\ntwo\, three`, "END:VCARD", ""}, "\r\n")
	if string(raw) != want {
		t.Errorf("got\n%s\nwant\n%s", raw, want)
	}
	if !reflect.DeepEqual(left, items[5:6]) {
		t.Errorf("left out: %+v", left)
	}
	c, err := Parse(raw)
	if err != nil || c.NotUnderstood != "" || c.Person().UID != "01U" {
		t.Errorf("read back: %v, %+v", err, c)
	}
	for what, f := range map[string]func() error{
		"no name":         func() error { _, _, err := New("u", " ", nil, time.Now()); return err },
		"no UID":          func() error { _, _, err := New("", "Ada", nil, time.Now()); return err },
		"a line in a UID": func() error { _, _, err := New("u\r\nX:1", "Ada", nil, time.Now()); return err },
	} {
		if err := f(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", what, err)
		}
	}
}
