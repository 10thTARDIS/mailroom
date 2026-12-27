// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"bytes"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
)

func TestSealedValuesOpenOnlyWhereTheyBelong(t *testing.T) {
	master, err := crypto.GenerateKEK()
	if err != nil {
		t.Fatal(err)
	}
	user, row, other := ulid.Make(), ulid.Make(), ulid.Make()
	raw := []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Card\\, Person\r\nX-ODD;a=b:\xff\r\n folded\r\nEND:VCARD\r\n")
	card, err := SealCard(master, user, row, raw)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenCard(master, user, row, card); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("card came back as %q, %v", got, err)
	}
	pw, err := SealPassword(master, user, row, "app-password")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenPassword(master, user, row, pw); err != nil || got != "app-password" {
		t.Fatalf("password came back as %q, %v", got, err)
	}
	if bytes.Contains(card, []byte("Person")) || bytes.Contains(pw, []byte("app-password")) {
		t.Error("a sealed value holds its plaintext")
	}
	for what, open := range map[string]func() error{
		"another card's row":      func() error { _, e := OpenCard(master, user, other, card); return e },
		"another user":            func() error { _, e := OpenCard(master, other, row, card); return e },
		"a card as a password":    func() error { _, e := OpenPassword(master, user, row, card); return e },
		"a password as a card":    func() error { _, e := OpenCard(master, user, row, pw); return e },
		"another account's row":   func() error { _, e := OpenPassword(master, user, other, pw); return e },
		"another user's password": func() error { _, e := OpenPassword(master, other, row, pw); return e },
	} {
		if open() == nil {
			t.Errorf("%s: opened", what)
		}
	}
}
