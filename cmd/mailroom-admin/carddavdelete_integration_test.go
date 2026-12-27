// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

func (b *carddavBook) remove(address string) error {
	b.t.Helper()
	cards := b.contact(address).Cards
	if len(cards) != 1 {
		b.t.Fatalf("%s has the cards %+v", address, cards)
	}
	return b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		return tx.DeleteFromAddressBook(context.Background(), cards[0].ID)
	})
}

func TestCarddavDeleteCard(t *testing.T) {
	b := newCarddavBook(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sync := func() {
		t.Helper()
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
	}
	there := func(name string) bool { _, ok := b.f.server[base+"empty/"].cards[base+"empty/"+name]; return ok }
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1")
	b.put("eve.vcf", `"1"`, "FN:Eve", "EMAIL:eve@example.com", "TEL:1")
	b.put("refused.vcf", `"1"`, "FN:No", "EMAIL:no@example.com")
	b.put("gone.vcf", `"1"`, "FN:Gone", "EMAIL:gone@example.com", "TEL:9")
	b.put("odd.vcf", `"1"`, "FN:Odd", "EMAIL:odd@example.com", "a line with no colon")
	sync()

	// The contact stays as it is, an edit that was on its way included.
	b.edit("ann@example.com", "Ann B", "phone 2")
	must(b.remove("ann@example.com"))
	if c := b.contact("ann@example.com").Cards; len(c) != 1 || !c[0].Deleting {
		t.Errorf("on its way out: %+v", c)
	}
	if err := b.remove("ann@example.com"); !errors.Is(err, store.ErrCantDeleteCard) {
		t.Errorf("twice: %v", err)
	}
	if !there("a.vcf") {
		t.Error("deleted before the sync")
	}
	sync()
	if there("a.vcf") || len(b.contact("ann@example.com").Cards) != 0 {
		t.Error("not deleted")
	}
	if got := b.person("ann@example.com"); got != "Ann B|saved|ann@example.com|2" {
		t.Errorf("the contact: %s", got)
	}
	if got := b.text(`SELECT state FROM app.address_book_cards WHERE user_id = $1 AND href = $2`, base+"empty/a.vcf"); got != "removed" {
		t.Errorf("the card is kept for a while: %q", got)
	}
	if got := b.queue(); got != "applied 1" {
		t.Errorf("queue: %s", got)
	}
	b.want("quiet", "same 4 changed 0 moved 0 removed 0 rows 0")

	// One Mailroom can't edit can be deleted. One that is gone already is no error,
	// and the details stay then too.
	must(b.remove("odd@example.com"))
	must(b.remove("gone@example.com"))
	b.del("gone.vcf")
	sync()
	if got := b.person("gone@example.com"); there("odd.vcf") || got != "Gone|saved|gone@example.com|9" || len(b.lost()) != 0 {
		t.Errorf("not understood: there %v; gone: %s; lost: %+v", there("odd.vcf"), got, b.lost())
	}

	// Changed there since the user saw it: it stays, and so does a waiting edit's way
	// to it. The user is asked again, and then the new version goes.
	b.edit("eve@example.com", "", "phone 5")
	must(b.remove("eve@example.com"))
	b.put("eve.vcf", `"2"`, "FN:Eve", "EMAIL:eve@example.com", "TEL:1", "TITLE:Boss")
	sync()
	lost := b.lost()
	if !there("eve.vcf") || len(lost) != 1 || !lost[0].Delete || lost[0].Reason != store.EditChangedThere || !lost[0].CanApply {
		t.Fatalf("changed there: there %v, %+v", there("eve.vcf"), lost)
	}
	if got := b.there("eve.vcf"); got != "FN:Eve|EMAIL:eve@example.com|TEL:5|TITLE:Boss" {
		t.Errorf("the edit that waited: %s", got)
	}
	must(b.apply(lost[0]))
	sync()
	if there("eve.vcf") || len(b.lost()) != 0 {
		t.Errorf("asked again: there %v, %+v", there("eve.vcf"), b.lost())
	}

	// Refused.
	must(b.remove("no@example.com"))
	sync()
	if lost := b.lost(); !there("refused.vcf") || len(lost) != 1 || lost[0].Reason != store.EditRefused || b.contact("no@example.com").Cards[0].Deleting {
		t.Errorf("refused: %+v", lost)
	}

	// Another user's, and what this server may not do.
	if err := b.f.h.store.UserTx(context.Background(), b.f.other, func(tx *store.UserTx) error {
		return tx.DeleteFromAddressBook(context.Background(), b.contact("no@example.com").Cards[0].ID)
	}); !errors.Is(err, store.ErrCantDeleteCard) {
		t.Errorf("another user's card: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(true)
	if err := b.remove("no@example.com"); !errors.Is(err, store.ErrCantDeleteCard) {
		t.Errorf("ingest-only: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(false)
	b.text(`WITH u AS (UPDATE app.address_books SET read_only = true WHERE user_id = $1 RETURNING 1) SELECT count(*)::text FROM u`)
	if err := b.remove("no@example.com"); !errors.Is(err, store.ErrCantDeleteCard) {
		t.Errorf("read-only: %v", err)
	}
}

// A new version that a sync brought in after the user asked was not seen by them.
func TestCarddavDeleteCardPulled(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	// The user asks while a sync is past its deletions and reads a new version.
	r := &pulling{fakeBook: b.f.server, during: func() {
		if err := b.remove("ann@example.com"); err != nil {
			t.Error(err)
		}
	}}
	b.put("a.vcf", `"2"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:7")
	for range 2 {
		if _, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, r, b.book, 0); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.queue(); got != "dead changedThere 1" || !strings.Contains(b.there("a.vcf"), "TEL:7") {
		t.Errorf("deleted a version the user had not seen: %s", got)
	}
}

type pulling struct {
	fakeBook
	during func()
}

func (p *pulling) Changes(ctx context.Context, book, token string) (carddav.Changes, error) {
	if f := p.during; f != nil {
		p.during = nil
		f()
	}
	return p.fakeBook.Changes(ctx, book, token)
}

// failing is a server that breaks once when a card is deleted.
type failing struct {
	fakeBook
	broken bool
}

func (f *failing) Delete(ctx context.Context, was carddav.Card) error {
	if f.broken {
		f.broken = false
		return &carddav.StatusError{Method: "DELETE", Status: 500}
	}
	return f.fakeBook.Delete(ctx, was)
}

func TestCarddavDeleteCardAgain(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1")
	b.put("odd.vcf", `"1"`, "FN:Odd", "EMAIL:odd@example.com", "a line with no colon")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 2")
	f := &failing{fakeBook: b.f.server, broken: true}
	sync := func() {
		t.Helper()
		if _, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, f, b.book, 0); err != nil {
			t.Fatal(err)
		}
	}
	// An edit that waits must not go out between the tries: the card would no longer
	// be the version the user wanted deleted.
	b.edit("ann@example.com", "", "phone 2")
	if err := b.remove("ann@example.com"); err != nil {
		t.Fatal(err)
	}
	sync()
	if got := b.there("a.vcf"); got != "FN:Ann|EMAIL:ann@example.com|TEL:1" || !b.contact("ann@example.com").Cards[0].Deleting {
		t.Errorf("after the first try: %s", got)
	}
	sync()
	if n := len(b.f.server[base+"empty/"].cards); n != 1 || len(b.lost()) != 0 {
		t.Errorf("after the second: %d cards, lost %+v", n, b.lost())
	}

	// A card Mailroom can't edit, changed there: deleting can be tried again.
	if err := b.remove("odd@example.com"); err != nil {
		t.Fatal(err)
	}
	b.put("odd.vcf", `"2"`, "FN:Odd", "EMAIL:odd@example.com", "another line with no colon")
	sync()
	lost := b.lost()
	if len(lost) != 1 || !lost[0].CanApply {
		t.Fatalf("changed there: %+v", lost)
	}
	if err := b.apply(lost[0]); err != nil {
		t.Fatal(err)
	}
	sync()
	if n := len(b.f.server[base+"empty/"].cards); n != 0 {
		t.Errorf("%d cards are left", n)
	}
}
