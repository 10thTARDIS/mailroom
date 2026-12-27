// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

func (b *carddavBook) deleted() []addressbook.DeletedCard {
	b.t.Helper()
	out, total, err := b.conn.DeletedCards(context.Background(), b.f.h.store, b.f.uid, 50)
	if err != nil || total != len(out) {
		b.t.Fatalf("%d of %d deleted cards, %v", len(out), total, err)
	}
	return out
}

func (b *carddavBook) deletedNamed(name string) addressbook.DeletedCard {
	b.t.Helper()
	all := b.deleted()
	i := slices.IndexFunc(all, func(c addressbook.DeletedCard) bool { return c.Name == name })
	if i < 0 {
		b.t.Fatalf("no deleted card %q in %+v", name, all)
	}
	return all[i]
}

func (b *carddavBook) putBack(id ulid.ULID) error {
	return b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		return tx.PutBackCard(context.Background(), id)
	})
}

func TestCarddavPutBack(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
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
	is := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", step, got, want)
		}
	}
	contacts := func() string { return b.text(`SELECT count(*)::text FROM app.contacts WHERE user_id = $1`) }
	// all of the server's cards as they are, whatever their file.
	raw := func() (out []string) {
		for _, c := range b.f.server[base+"empty/"].cards {
			out = append(out, string(c.Raw))
		}
		slices.Sort(out)
		return out
	}
	b.put("ann.vcf", `"1"`, "UID:ann", "FN:Ann", "EMAIL:ann@example.com", "TEL:1", "X-ODD;A=b:kept")
	b.put("plain.vcf", `"1"`, "UID:plain", "FN:Plain", "TEL:5")
	b.put("moved.vcf", `"1"`, "UID:moved", "FN:Moved", "EMAIL:moved@example.com", "EMAIL:shared@example.com")
	b.put("gone.vcf", `"1"`, "UID:gone", "FN:Gone", "EMAIL:gone@example.com")
	b.put("kept.vcf", `"1"`, "UID:kept", "FN:Kept", "EMAIL:kept@example.com")
	b.put("kept2.vcf", `"1"`, "UID:kept2", "FN:Kept2", "EMAIL:kept2@example.com")
	b.put("kept3.vcf", `"1"`, "UID:kept3", "FN:Kept3", "EMAIL:kept3@example.com")
	sync()
	server, people := raw(), contacts()
	plain := b.text(`SELECT contact_id FROM app.address_book_cards WHERE user_id = $1 AND href LIKE '%/plain.vcf'`)

	// Deleted on the phone, one without an address too: both go back as they were,
	// to the contacts they were of.
	b.del("ann.vcf")
	b.del("plain.vcf")
	sync()
	is("deleted there", b.person("ann@example.com"), "Ann|unsaved|ann@example.com")
	ann := b.deletedNamed("Ann")
	if !ann.CanPutBack || ann.OnItsWay || ann.Book != b.book.ID || strings.Join(ann.Addresses, " ") != "ann@example.com" || ann.At.IsZero() {
		t.Errorf("listed: %+v", ann)
	}
	must(b.putBack(ann.ID))
	must(b.putBack(b.deletedNamed("Plain").ID))
	if err := b.putBack(ann.ID); !errors.Is(err, store.ErrCantPutBack) {
		t.Errorf("twice: %v", err)
	}
	if c := b.deletedNamed("Ann"); c.CanPutBack || !c.OnItsWay {
		t.Errorf("on its way: %+v", c)
	}
	if c := b.contact("ann@example.com").Cards; len(c) != 1 || c[0].ID != (ulid.ULID{}) {
		t.Errorf("the contact shows it on its way: %+v", c)
	}
	// The 30 days end while it waits.
	must(b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
		n, err := tx.ForgetRemovedCards(ctx, ann.At.AddDate(1, 0, 0))
		if n != 0 {
			t.Errorf("forgot %d cards that were on their way back", n)
		}
		return err
	}))
	sync()
	if !slices.Equal(raw(), server) {
		t.Errorf("the server has\n%q\nwant\n%q", raw(), server)
	}
	is("back", b.person("ann@example.com"), "Ann|saved|ann@example.com|1")
	is("the same contact", b.text(`SELECT contact_id FROM app.address_book_cards WHERE user_id = $1 AND state = 'linked' AND contact_id = $2`, plain), plain)
	is("no other contact", contacts(), people)
	if left := b.deleted(); len(left) != 0 {
		t.Errorf("still listed: %+v", left)
	}
	b.want("quiet", "same 7 changed 0 moved 0 removed 0 rows 0")

	// Deleted from Mailroom, where the contact kept its details: they are not doubled,
	// and are the card's again.
	must(b.remove("ann@example.com"))
	sync()
	must(b.putBack(b.deletedNamed("Ann").ID))
	sync()
	is("details once", b.person("ann@example.com"), "Ann|saved|ann@example.com|1")
	is("the card's", b.text(`SELECT count(*)::text FROM app.contact_details WHERE user_id = $1 AND card_id IS NOT NULL AND value = '1'`), "1")

	// An address that someone else has by now stays with them.
	b.del("moved.vcf")
	sync()
	b.text(`WITH d AS (DELETE FROM app.contact_addresses WHERE user_id = $1 AND address = 'shared@example.com' RETURNING 1) SELECT count(*)::text FROM d`)
	b.make("Other", "shared@example.com")
	must(b.putBack(b.deletedNamed("Moved").ID))
	sync()
	is("another's address", b.person("shared@example.com"), "Other|saved|shared@example.com")
	is("without it", b.person("moved@example.com"), "Moved|saved|moved@example.com")

	// All of them: then the card is that contact's.
	b.del("kept2.vcf")
	sync()
	b.text(`WITH d AS (DELETE FROM app.contact_addresses WHERE user_id = $1 AND address = 'kept2@example.com' RETURNING 1) SELECT count(*)::text FROM d`)
	b.make("Heir", "kept2@example.com")
	must(b.putBack(b.deletedNamed("Kept2").ID))
	sync()
	if c := b.contact("kept2@example.com"); c.DisplayedName() != "Heir" || len(c.Cards) != 1 {
		t.Errorf("all of its addresses are another's: %+v", c)
	}

	// Its contact is gone: a new one, as for any new card.
	b.del("gone.vcf")
	sync()
	b.text(`WITH d AS (DELETE FROM app.contacts WHERE user_id = $1 AND id = $2 RETURNING 1) SELECT count(*)::text FROM d`, b.contact("gone@example.com").ID.String())
	must(b.putBack(b.deletedNamed("Gone").ID))
	sync()
	is("a new contact", b.person("gone@example.com"), "Gone|saved|gone@example.com")

	// Another user's, and where nothing can be written.
	b.del("kept.vcf")
	sync()
	kept := b.deletedNamed("Kept").ID
	if err := b.f.h.store.UserTx(ctx, b.f.other, func(tx *store.UserTx) error { return tx.PutBackCard(ctx, kept) }); !errors.Is(err, store.ErrCantPutBack) {
		t.Errorf("another user's: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(true)
	if err := b.putBack(kept); !errors.Is(err, store.ErrCantPutBack) || b.deletedNamed("Kept").CanPutBack {
		t.Errorf("ingest-only: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(false)
	for _, col := range []string{"read_only = true", "read_only = false, sync_enabled = false"} {
		b.text(`WITH u AS (UPDATE app.address_books SET ` + col + ` WHERE user_id = $1 RETURNING 1) SELECT count(*)::text FROM u`)
		if err := b.putBack(kept); !errors.Is(err, store.ErrCantPutBack) || b.deletedNamed("Kept").CanPutBack {
			t.Errorf("%s: %v", col, err)
		}
	}
}

func TestCarddavPutBackTrouble(t *testing.T) {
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
	b.put("a.vcf", `"1"`, "UID:a", "FN:Ann", "EMAIL:ann@example.com", "TEL:1")
	b.put("no.vcf", `"1"`, "UID:no", "FN:Refused", "EMAIL:no@example.com")
	must(sync())
	b.del("a.vcf")
	b.del("no.vcf")
	must(sync())

	// The answer is lost: the second try finds the card and makes no other.
	must(b.putBack(b.deletedNamed("Ann").ID))
	l.lose = true
	if err := sync(); err == nil {
		t.Fatal("the lost answer was no error")
	}
	must(sync())
	if n := len(b.f.server[base+"empty/"].cards); n != 1 || l.tries != 2 {
		t.Errorf("%d cards after %d tries", n, l.tries)
	}
	if got := b.person("ann@example.com"); got != "Ann|saved|ann@example.com|1" || len(b.contact("ann@example.com").Cards) != 1 {
		t.Errorf("after a lost answer: %s", got)
	}

	// Refused: it stays in the list, and both ways to try again leave one request.
	no := b.deletedNamed("Refused").ID
	for _, again := range []func() error{
		func() error { return b.putBack(no) },
		func() error { return b.putBack(no) },
		func() error { return b.apply(b.lost()[0]) },
	} {
		must(again())
		if len(b.lost()) != 0 {
			t.Errorf("listed as failed while it is on its way: %+v", b.lost())
		}
		must(sync())
		lost := b.lost()
		if len(lost) != 1 || !lost[0].Add || lost[0].Card != no || !lost[0].CanApply || lost[0].Reason != store.EditRefused {
			t.Fatalf("refused: %+v", lost)
		}
		if c := b.deletedNamed("Refused"); !c.CanPutBack || c.OnItsWay || len(b.contact("no@example.com").Cards) != 0 {
			t.Errorf("refused: %+v", c)
		}
	}

	// Merged meanwhile: it goes to the contact that is left, which only the card's own
	// record can say when it has no address.
	b.put("mute.vcf", `"1"`, "UID:mute", "FN:Mute", "TEL:3")
	must(sync())
	from, err := ulid.Parse(b.text(`SELECT contact_id FROM app.address_book_cards WHERE user_id = $1 AND href LIKE '%/mute.vcf'`))
	must(err)
	b.del("mute.vcf")
	must(sync())
	b.make("Bo", "bo@example.com")
	into := b.contact("bo@example.com").ID
	must(b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		_, err := tx.MergeContacts(context.Background(), into, from)
		return err
	}))
	must(b.putBack(b.deletedNamed("Mute").ID))
	must(sync())
	if c := b.contact("bo@example.com").Cards; len(c) != 1 || c[0].ID == (ulid.ULID{}) {
		t.Errorf("after a merge: %+v", c)
	}
}
