// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

func TestCarddavDetachCard(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	is := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", step, got, want)
		}
	}
	card := func(name string) ulid.ULID {
		t.Helper()
		id, err := ulid.Parse(b.text(`SELECT id FROM app.address_book_cards WHERE user_id = $1 AND href LIKE '%/' || $2`, name))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	detach := func(name string) (ulid.ULID, error) {
		return b.conn.Detach(ctx, b.f.h.store, b.f.uid, card(name))
	}
	// what a contact shows, by its id: a new one may have no address.
	shows := func(id ulid.ULID) string {
		return b.text(`SELECT concat_ws('|', COALESCE(c.user_display_name, c.display_name), CASE WHEN c.saved_at IS NULL THEN 'unsaved' ELSE 'saved' END,
			(SELECT string_agg(a.address::text, ' ' ORDER BY a.address) FROM app.contact_addresses a WHERE a.contact_id = c.id),
			(SELECT string_agg(d.value, ' ' ORDER BY d.position) FROM app.contact_details d WHERE d.contact_id = c.id))
			FROM app.contacts c WHERE c.user_id = $1 AND c.id = $2`, id.String())
	}
	rows := func(id ulid.ULID) string {
		return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact' AND object_id = $2`, id.String())
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := b.f.h.super.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// Bo and Ann share an address that Bo has mail with, so Ann's card went to Bo,
	// who has no name of his own.
	b.make("", "home@example.com")
	bo := b.contact("home@example.com").ID
	exec(`UPDATE app.contact_addresses SET seen_count = 3 WHERE contact_id = $1`, bo.String())
	exec(`UPDATE app.contacts SET saved_at = NULL WHERE id = $1`, bo.String())
	b.edit("home@example.com", "", "phone 7")
	b.put("ann.vcf", `"1"`, "UID:ann", "FN:Ann", "EMAIL:home@example.com", "EMAIL:ann@example.com", "TEL:1")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	is("the wrong match", shows(bo), "Ann|saved|ann@example.com home@example.com|7 1")

	// Not while an edit for the other person is on its way.
	b.edit("home@example.com", "", "phone 7", "phone 2")
	if _, err := detach("ann.vcf"); !errors.Is(err, store.ErrCantDetachCard) {
		t.Errorf("with an edit on its way: %v", err)
	}
	b.edit("home@example.com", "", "phone 7", "phone 1")
	exec(`DELETE FROM app.contact_intents WHERE user_id = $1`, b.f.uid.String())
	exec(`UPDATE app.contact_details SET card_id = $2 WHERE contact_id = $1 AND value = '1'`, bo.String(), card("ann.vcf").String())
	exec(`UPDATE app.address_book_cards SET read_only = true WHERE id = $1`, card("ann.vcf").String())
	exec(`UPDATE app.contacts SET saved_at = now() WHERE id = $1`, bo.String())

	id, before := card("ann.vcf"), rows(bo)
	ann, err := detach("ann.vcf")
	if err != nil {
		t.Fatal(err)
	}
	is("the first contact", shows(bo), "|unsaved|home@example.com|7")
	is("the card's own", shows(ann), "Ann|saved|ann@example.com|1")
	if rows(bo) == before || rows(ann) != "1" {
		t.Errorf("change rows: %s before, %s after; %s for the new one", before, rows(bo), rows(ann))
	}
	is("the same card", b.text(`SELECT concat_ws(' ', id, state, etag, contact_id, read_only) FROM app.address_book_cards WHERE user_id = $1 AND href LIKE '%/ann.vcf'`), id.String()+` linked "1" `+ann.String()+" t")
	b.want("quiet", "same 1 changed 0 moved 0 removed 0 rows 0")

	// A later change on the phone goes to the new contact, and the address stays.
	b.put("ann.vcf", `"2"`, "UID:ann", "FN:Ann", "EMAIL:home@example.com", "EMAIL:ann@example.com", "TEL:9")
	b.want("changed there", "same 0 changed 1 moved 0 removed 0 rows 1")
	is("follows the card", shows(ann)+" & "+shows(bo), "Ann|saved|ann@example.com|9 & |unsaved|home@example.com|7")

	// Nothing would be left of the contact: nothing is done.
	if _, err := detach("ann.vcf"); !errors.Is(err, store.ErrCantDetachCard) {
		t.Errorf("all it has: %v", err)
	}
	is("all it has", shows(ann), "Ann|saved|ann@example.com|9")

	// A name the user typed stays. So does what another card brought.
	b.make("Kay", "kay@example.com")
	b.put("one.vcf", `"1"`, "UID:one", "FN:One", "EMAIL:kay@example.com", "EMAIL:one@example.com")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	b.put("two.vcf", `"1"`, "UID:two", "FN:Two", "EMAIL:one@example.com", "TEL:4")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	_, q, _ := b.asks(20)
	cy := b.contact("kay@example.com").ID
	if _, err := b.answer(q["Two"], cy); err != nil {
		t.Fatal(err)
	}
	two, err := detach("two.vcf")
	if err != nil {
		t.Fatal(err)
	}
	is("the other card's", shows(cy)+" & "+shows(two), "Kay|saved|kay@example.com one@example.com & Two|saved|4")

	// Another user's, and a book that is off.
	if _, err := b.conn.Detach(ctx, b.f.h.store, b.f.other, card("one.vcf")); !errors.Is(err, store.ErrCantDetachCard) {
		t.Errorf("another user's: %v", err)
	}
	exec(`UPDATE app.address_books SET sync_enabled = false WHERE user_id = $1`, b.f.uid.String())
	if _, err := detach("one.vcf"); !errors.Is(err, store.ErrCantDetachCard) {
		t.Errorf("not syncing: %v", err)
	}
	is("untouched", shows(cy), "Kay|saved|kay@example.com one@example.com")
}
