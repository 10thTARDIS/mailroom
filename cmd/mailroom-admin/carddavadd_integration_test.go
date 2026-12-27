// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

func (b *carddavBook) contact(address string) (c store.Contact) {
	b.t.Helper()
	ctx := context.Background()
	id, err := ulid.Parse(b.text(`SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = $2::citext`, address))
	if err != nil {
		b.t.Fatal(err)
	}
	if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
		cs, err := tx.GetContacts(ctx, []ulid.ULID{id})
		if err == nil && len(cs) == 1 {
			c = cs[0]
		}
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
	return c
}

func (b *carddavBook) make(name string, addresses ...string) {
	b.t.Helper()
	patch := store.ContactMarkersPatch{UserNameSet: name != "", UserName: &name}
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		_, err := tx.CreateContact(context.Background(), addresses, patch)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *carddavBook) add(contact ulid.ULID, addresses ...string) error {
	return b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		return tx.AddToAddressBook(context.Background(), b.book.ID, contact, addresses)
	})
}

// cards is every card in the book, without what is the same in each.
func (b *carddavBook) cards() string {
	var out []string
	for u, c := range b.f.server[base+"empty/"].cards {
		name := strings.TrimSuffix(strings.TrimPrefix(u, base+"empty/"), ".vcf")
		s := strings.ReplaceAll(string(c.Raw), "UID:"+name, "UID:file")
		s = strings.TrimSuffix(strings.TrimPrefix(s, "BEGIN:VCARD\r\nVERSION:3.0\r\nPRODID:-//Mailroom//Mailroom//EN\r\n"), "\r\nEND:VCARD\r\n")
		out = append(out, strings.ReplaceAll(s, "\r\n", "|"))
	}
	return strings.Join(out, " & ")
}

func TestCarddavAddContact(t *testing.T) {
	b := newCarddavBook(t)
	is := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", step, got, want)
		}
	}
	sync := func() {
		t.Helper()
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(id ulid.ULID) string {
		return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact' AND object_id = $2`, id.String())
	}
	b.make("Zed Ox", "zed@example.com", "learned@example.com")
	b.edit("zed@example.com", "", "phone 1", "note mine")
	zed := b.contact("zed@example.com")
	sync()
	is("nothing goes by itself", b.cards(), "")

	before := rows(zed.ID)
	if err := b.add(zed.ID, "ZED@example.com"); err != nil {
		t.Fatal(err)
	}
	if c := b.contact("zed@example.com"); len(c.Cards) != 1 || c.Cards[0].ID != (ulid.ULID{}) || c.Cards[0].Book != b.book.ID || rows(zed.ID) == before {
		t.Errorf("on its way: %+v", c.Cards)
	}
	if err := b.add(zed.ID); !errors.Is(err, store.ErrInBook) {
		t.Errorf("twice: %v", err)
	}
	b.edit("zed@example.com", "", "phone 2", "note mine")
	sync()
	is("there", b.cards(), "UID:file|FN:Zed Ox|N:Ox;Zed;;;|EMAIL:zed@example.com|TEL:2|NOTE:mine")
	is("sent", b.queue(), "applied 1")
	if c := b.contact("zed@example.com"); len(c.Cards) != 1 || c.Cards[0].ID == (ulid.ULID{}) {
		t.Errorf("linked: %+v", c.Cards)
	}
	if err := b.add(zed.ID); !errors.Is(err, store.ErrInBook) {
		t.Errorf("once there: %v", err)
	}
	b.want("quiet", "same 1 changed 0 moved 0 removed 0 rows 0")

	// From now on it is a card like any other.
	b.edit("zed@example.com", "Zed Bull", "phone 3", "note mine")
	sync()
	is("an edit", b.cards(), "UID:file|FN:Zed Bull|N:Bull;Zed;;;|EMAIL:zed@example.com|TEL:3|NOTE:mine")

	// And what the phone removes goes here too, details from before it had the card.
	for u, c := range b.f.server[base+"empty/"].cards {
		c.ETag, c.Raw = `"phone"`, []byte(strings.Replace(string(c.Raw), "NOTE:mine\r\n", "", 1))
		b.f.server[base+"empty/"].cards[u] = c
	}
	sync()
	is("removed on the phone", b.person("zed@example.com"), "Zed Bull|saved|learned@example.com zed@example.com|3")

	// What can't be added.
	b.make("", "bare@example.com")
	bare := b.contact("bare@example.com")
	for what, c := range map[string]struct {
		err  error
		want error
	}{
		"another's address": {b.add(bare.ID, "zed@example.com"), store.ErrContactAddressNotFound},
		"nothing to say":    {b.add(bare.ID), store.ErrNothingToAdd},
		"no such contact":   {b.add(store.NewULID(), "bare@example.com"), store.ErrContactNotFound},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, want %v", what, c.err, c.want)
		}
	}
	b.f.h.store.SetWritebackDisabled(true)
	if err := b.add(bare.ID, "bare@example.com"); !errors.Is(err, store.ErrCantAddToBook) {
		t.Errorf("ingest-only: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(false)
	b.text(`WITH u AS (UPDATE app.address_books SET read_only = true WHERE user_id = $1 RETURNING 1) SELECT count(*)::text FROM u`)
	if err := b.add(bare.ID, "bare@example.com"); !errors.Is(err, store.ErrCantAddToBook) {
		t.Errorf("read-only: %v", err)
	}
}

// lossy is a server whose answer to a new card is lost, and that lets the user do
// something meanwhile.
type lossy struct {
	fakeBook
	lose   bool
	during func()
	tries  int
}

func (l *lossy) Create(ctx context.Context, book, name string, raw []byte) (carddav.Card, error) {
	l.tries++
	c, err := l.fakeBook.Create(ctx, book, name, raw)
	if f := l.during; f != nil {
		l.during = nil
		f()
	}
	if l.lose {
		l.lose = false
		return carddav.Card{}, errors.New("connection reset")
	}
	return c, err
}

func TestCarddavAddContactRaces(t *testing.T) {
	b := newCarddavBook(t)
	l := &lossy{fakeBook: b.f.server}
	sync := func() error {
		_, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, l, b.book, 0)
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	b.make("Zed", "zed@example.com")
	b.edit("zed@example.com", "", "phone 1", "title Clerk")
	must(b.add(b.contact("zed@example.com").ID, "zed@example.com"))

	// The answer is lost: the second try finds the card and makes no other.
	l.lose = true
	if err := sync(); err == nil {
		t.Fatal("the lost answer was no error")
	}
	// Edits between the tries, which the card doesn't have yet.
	l.during = func() { b.edit("zed@example.com", "Zed B", "phone 2") }
	must(sync())
	if n := len(b.f.server[base+"empty/"].cards); n != 1 || l.tries != 2 {
		t.Errorf("%d cards after %d tries", n, l.tries)
	}
	must(sync())
	if got := b.cards(); got != "UID:file|FN:Zed B|N:B;Zed;;;|EMAIL:zed@example.com|TEL:2" {
		t.Errorf("edited while it was sent: %s", got)
	}
	if got := b.person("zed@example.com"); got != "Zed B|saved|zed@example.com|2" {
		t.Errorf("here: %s", got)
	}

	// Refused: listed with the others, and it can be tried again.
	b.make("Refused", "refused@example.com")
	who := b.contact("refused@example.com").ID
	must(b.add(who, "refused@example.com"))
	must(sync())
	lost := b.lost()
	if len(lost) != 1 || !lost[0].Add || !lost[0].CanApply || lost[0].Reason != store.EditRefused || len(b.contact("refused@example.com").Cards) != 0 {
		t.Fatalf("refused: %+v", lost)
	}
	b.edit("refused@example.com", "Fine")
	must(b.apply(lost[0]))
	must(sync())
	if c := b.contact("refused@example.com"); len(c.Cards) != 1 || c.Cards[0].ID == (ulid.ULID{}) || len(b.lost()) != 0 {
		t.Errorf("tried again: %+v, lost %+v", c.Cards, b.lost())
	}
	if got := b.cards(); !strings.Contains(got, "FN:Fine|N:;Fine;;;|EMAIL:refused@example.com") {
		t.Errorf("tried again: %s", got)
	}

	// Deleted while it was being added: the request ends, and the card stays.
	b.make("Gone", "gone@example.com")
	gone := b.contact("gone@example.com").ID
	must(b.add(gone, "gone@example.com"))
	b.text(`WITH d AS (DELETE FROM app.contacts WHERE user_id = $1 AND id = $2 RETURNING 1) SELECT count(*)::text FROM d`, gone.String())
	must(sync())
	if n := len(b.f.server[base+"empty/"].cards); n != 2 || strings.Contains(b.queue(), "pending") {
		t.Errorf("deleted meanwhile: %d cards, queue %s", n, b.queue())
	}
}
