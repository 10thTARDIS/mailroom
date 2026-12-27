// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Contact details (#338, ADR-066) against a real Postgres as mailroom_app:
// the round trip, the one change row, merge and separate, and isolation.

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"
)

func (f *savedFixture) details(id ulid.ULID) []ContactDetail {
	f.t.Helper()
	var out []ContactDetail
	if err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) error {
		cs, err := tx.GetContacts(context.Background(), []ulid.ULID{id})
		if err == nil && len(cs) == 1 {
			out = cs[0].Details
		} else if err == nil {
			f.t.Fatalf("contact %s not found", id)
		}
		return err
	}); err != nil {
		f.t.Fatalf("read details: %v", err)
	}
	return out
}

func values(ds []ContactDetail) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Kind + "=" + d.Value
	}
	return out
}

func wantValues(t *testing.T, what string, got []ContactDetail, want ...string) {
	t.Helper()
	g := values(got)
	if len(g) != len(want) {
		t.Fatalf("%s: details = %q, want %q", what, g, want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Fatalf("%s: details = %q, want %q", what, g, want)
		}
	}
}

func TestContactDetailsRoundTripWithOneChangeRow(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("card")
	f.received(addr, "Card Person")
	id := f.idOf(addr)
	if got := f.details(id); len(got) != 0 {
		t.Fatalf("a contact from mail starts with details: %v", got)
	}

	// Every kind, beside another field: one change row for the lot.
	before := f.rows(id, "updated")
	in := []ContactDetail{
		{Kind: DetailPhone, Label: "work", Value: " +1 555 0100 "},
		{Kind: DetailAddress, Label: "home", Parts: &PostalAddress{Street: "1 Main St\nFlat 2", Locality: "Springfield", PostalCode: "00000", Country: "Example"}},
		{Kind: DetailURL, Value: "https://example.com/card"},
		{Kind: DetailOrganization, Value: "Example Co"},
		{Kind: DetailTitle, Value: "Engineer"},
		{Kind: DetailBirthday, Value: "--02-29"},
		{Kind: DetailNickname, Value: "Cardy"},
		{Kind: DetailNote, Value: "line one\r\nline two"},
	}
	f.mustSet(id, ContactMarkersPatch{Details: &in, Notes: strp("n")})
	got := f.details(id)
	wantValues(t, "after set", got, "phone=+1 555 0100", "address=1 Main St Flat 2, Springfield, 00000, Example",
		"url=https://example.com/card", "organization=Example Co", "title=Engineer", "birthday=--02-29",
		"nickname=Cardy", "note=line one\nline two")
	if got[0].Label != "work" || got[1].Parts == nil || *got[1].Parts != *in[1].Parts || got[2].Parts != nil {
		t.Errorf("label or parts lost: %+v", got)
	}
	if n := f.rows(id, "updated") - before; n != 1 {
		t.Errorf("setting details and notes wrote %d change rows, want 1", n)
	}

	// Sending back what was read changes nothing and says nothing.
	before = f.rows(id, "updated")
	f.mustSet(id, ContactMarkersPatch{Details: &got})
	if n := f.rows(id, "updated") - before; n != 0 {
		t.Errorf("an unchanged list wrote %d change rows, want 0", n)
	}

	// Edit one, drop some, reorder: ids survive, and details alone are a change.
	next := []ContactDetail{got[6], got[0]}
	next[1].Value = "+1 555 0199"
	f.mustSet(id, ContactMarkersPatch{Details: &next})
	after := f.details(id)
	wantValues(t, "after edit", after, "nickname=Cardy", "phone=+1 555 0199")
	if after[0].ID != got[6].ID || after[1].ID != got[0].ID {
		t.Errorf("an edited detail lost its id: %v, was %v and %v", after, got[6].ID, got[0].ID)
	}
	if n := f.rows(id, "updated") - before; n != 1 {
		t.Errorf("a details-only edit wrote %d change rows, want 1", n)
	}

	// A patch without details leaves them; an id that is gone is refused whole.
	f.mustSet(id, ContactMarkersPatch{Notes: strp("other")})
	before = f.rows(id, "updated")
	stale := []ContactDetail{after[0], got[2]}
	if _, err := f.set(id, ContactMarkersPatch{Details: &stale, Notes: strp("lost")}); !errors.Is(err, ErrContactDetailInvalid) {
		t.Errorf("a removed detail's id: err = %v, want ErrContactDetailInvalid", err)
	}
	wantValues(t, "after refusal", f.details(id), "nickname=Cardy", "phone=+1 555 0199")
	if r := f.row(id); r.notes != "other" || f.rows(id, "updated") != before {
		t.Errorf("a refused patch was partly written: notes %q", r.notes)
	}

	f.mustSet(id, ContactMarkersPatch{Details: &[]ContactDetail{}})
	wantValues(t, "after clearing", f.details(id))
}

func TestContactDetailsLimitAllowsShrinkingAnOverfullList(t *testing.T) {
	f := newSavedFixture(t)
	into, from, _, _ := f.pair("In", "From")
	list := func(n int) *[]ContactDetail {
		out := make([]ContactDetail, n)
		for i := range out {
			out[i] = ContactDetail{Kind: DetailPhone, Value: "+1 555 0100"}
		}
		return &out
	}
	if _, err := f.set(into, ContactMarkersPatch{Details: list(MaxContactDetails + 1)}); !errors.Is(err, ErrContactDetailInvalid) {
		t.Fatalf("over the limit: err = %v", err)
	}
	f.mustSet(into, ContactMarkersPatch{Details: list(MaxContactDetails)})
	f.mustSet(from, ContactMarkersPatch{Details: list(2)})
	f.mustMerge(into, from)
	got := f.details(into)
	if len(got) != MaxContactDetails+2 {
		t.Fatalf("merged list has %d, want %d", len(got), MaxContactDetails+2)
	}
	shorter := got[1:]
	f.mustSet(into, ContactMarkersPatch{Details: &shorter})
	longer := append(append([]ContactDetail{}, shorter...), *list(1)...)
	if _, err := f.set(into, ContactMarkersPatch{Details: &longer}); !errors.Is(err, ErrContactDetailInvalid) {
		t.Errorf("growing an overfull list: err = %v", err)
	}
}

func TestMergeMovesDetailsAndSeparateReturnsThem(t *testing.T) {
	f := newSavedFixture(t)
	into, from, _, fromAddr := f.pair("Into", "From")
	f.mustSet(into, ContactMarkersPatch{Details: &[]ContactDetail{{Kind: DetailPhone, Value: "111"}, {Kind: DetailTitle, Value: "Boss"}}})
	f.mustSet(from, ContactMarkersPatch{Details: &[]ContactDetail{{Kind: DetailPhone, Value: "111"}, {Kind: DetailNickname, Value: "Fro"}}})
	res, err := f.merge(into, from)
	if err != nil {
		t.Fatal(err)
	}
	if res.Details != 2 {
		t.Errorf("merge moved %d details, want 2", res.Details)
	}
	merged := f.details(into)
	wantValues(t, "merged", merged, "phone=111", "title=Boss", "phone=111", "nickname=Fro")

	// Edited and reordered while merged: a detail still goes home.
	edited := []ContactDetail{merged[3], merged[0], merged[1], merged[2], {Kind: DetailURL, Value: "https://example.org/"}}
	edited[0].Value = "Frodo"
	f.mustSet(into, ContactMarkersPatch{Details: &edited})

	sep := f.separate(into, fromAddr)
	if sep.Details != 2 {
		t.Errorf("separate moved %d details, want 2", sep.Details)
	}
	wantValues(t, "into after separate", f.details(into), "phone=111", "title=Boss", "url=https://example.org/")
	wantValues(t, "from after separate", f.details(f.idOf(fromAddr)), "nickname=Frodo", "phone=111")

	// Home again: a second merge and separate does the same.
	back := f.idOf(fromAddr)
	f.mustMerge(into, back)
	f.separate(into, fromAddr)
	wantValues(t, "from after a second round", f.details(f.idOf(fromAddr)), "nickname=Frodo", "phone=111")
}

func TestPartialSeparateLeavesDetailsUntilTheLastAddress(t *testing.T) {
	f := newSavedFixture(t)
	a1, a2, a3 := f.addr("one"), f.addr("two"), f.addr("three")
	for _, a := range []string{a1, a2, a3} {
		f.received(a, "")
	}
	one, two, three := f.idOf(a1), f.idOf(a2), f.idOf(a3)
	f.mustMerge(two, three) // two holds two addresses
	f.mustSet(two, ContactMarkersPatch{Details: &[]ContactDetail{{Kind: DetailPhone, Value: "222"}}})
	f.mustMerge(one, two)
	f.separate(one, a3)
	wantValues(t, "another home's address left", f.details(one), "phone=222")
	f.separate(one, a2)
	wantValues(t, "the home's last address left", f.details(one))
	wantValues(t, "new contact", f.details(f.idOf(a2)), "phone=222")
}

func TestAContactWithNoAddressIsListedAndRead(t *testing.T) {
	f := newSavedFixture(t)
	f.received(f.addr("mail"), "Mail "+f.run)
	withMail := f.idOf(f.addr("mail"))
	card := NewULID()
	if _, err := f.h.super.Exec(context.Background(),
		`INSERT INTO app.contacts (id, user_id, display_name, saved_at) VALUES ($1, $2, $3, now())`,
		card.String(), f.a.ID, "Card "+f.run); err != nil {
		t.Fatal(err)
	}
	f.mustSet(card, ContactMarkersPatch{Details: &[]ContactDetail{{Kind: DetailPhone, Value: "333"}}})
	wantValues(t, "address-less", f.details(card), "phone=333")

	query := func(q ContactQueryFilter, p ContactPage) ([]ulid.ULID, int) {
		t.Helper()
		var ids []ulid.ULID
		var total int
		q.Text = f.run
		if err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) (err error) {
			ids, total, _, err = tx.QueryContactsPage(context.Background(), q, p)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ids, total
	}
	for _, p := range []ContactPage{{}, {Sort: ContactSortLastMailAt}, {Sort: ContactSortLastMailAt, Ascending: true}} {
		p.Limit = 10
		ids, total := query(ContactQueryFilter{}, p)
		if total != 2 || len(ids) != 2 || ids[0] != withMail || ids[1] != card {
			t.Errorf("sort %q ascending %v: %v (total %d), want the mail contact then the card", p.Sort, p.Ascending, ids, total)
		}
	}
	if ids, _ := query(ContactQueryFilter{}, ContactPage{Limit: 10, Sort: ContactSortName, Ascending: true}); len(ids) != 2 || ids[0] != card {
		t.Errorf("by name: %v, want the card first", ids)
	}
	yes := true
	if ids, total := query(ContactQueryFilter{OnlyCoRecipient: &yes}, ContactPage{Limit: 10}); total != 0 && len(ids) > 0 {
		for _, id := range ids {
			if id == card {
				t.Error("a card with no address is listed as only a co-recipient")
			}
		}
	}
	// A merged-away contact has no address either, and stays hidden.
	f.mustMerge(withMail, card)
	if ids, total := query(ContactQueryFilter{}, ContactPage{Limit: 10}); total != 1 || len(ids) != 1 || ids[0] != withMail {
		t.Errorf("after merging the card: %v (total %d), want only the surviving contact", ids, total)
	}
	wantValues(t, "merged card", f.details(withMail), "phone=333")
}

func TestContactDetailsAreIsolated(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("mine")
	f.received(addr, "Mine")
	id := f.idOf(addr)
	f.mustSet(id, ContactMarkersPatch{Details: &[]ContactDetail{{Kind: DetailPhone, Value: "444"}}})
	mine := f.details(id)
	ctx := context.Background()
	if err := f.s.UserTx(ctx, f.bID, func(tx *UserTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.contact_details WHERE id = $1`, mine[0].ID.String()).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Error("another user reads the detail")
		}
		tag, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_details WHERE id = $1`, mine[0].ID.String())
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			t.Error("another user deleted the detail")
		}
		got, err := tx.contactDetails(ctx, []ulid.ULID{id})
		if err == nil && len(got) != 0 {
			t.Errorf("another user reads %v", got)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	wantValues(t, "the owner's (positive control)", f.details(id), "phone=444")
}
