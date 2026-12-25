// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

func (b *carddavBook) in(fn func(tx *store.UserTx) error) {
	b.t.Helper()
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, fn); err != nil {
		b.t.Fatal(err)
	}
}

// groups is every group with its members' names, where it is kept, and how many in
// it are unknown.
func (b *carddavBook) groups() string {
	b.t.Helper()
	var all []string
	b.in(func(tx *store.UserTx) error {
		gs, err := tx.ContactGroups(context.Background())
		for _, g := range gs {
			var who []string
			for _, m := range g.Members {
				who = append(who, b.text(`SELECT COALESCE(user_display_name, display_name) FROM app.contacts WHERE user_id = $1 AND id = $2`, m.String()))
			}
			slices.Sort(who)
			s := g.Name + ": " + strings.Join(who, " ")
			for _, p := range g.Places {
				s += map[bool]string{true: " [category", false: " [card"}[p.ByCategory]
				if p.Unknown > 0 {
					s += fmt.Sprintf(" +%d", p.Unknown)
				}
				s += "]"
			}
			all = append(all, s)
		}
		return err
	})
	return strings.Join(all, "; ")
}

// told is what clients were told of groups since seq, by op.
func (b *carddavBook) told(seq *string) string {
	b.t.Helper()
	got := b.text(`SELECT string_agg(op::text, ' ' ORDER BY seq) FROM app.change_log WHERE user_id = $1 AND object_type = 'ContactGroup' AND seq > $2::bigint`, cmp.Or(*seq, "0"))
	*seq = b.text(`SELECT max(seq)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'ContactGroup'`)
	return got
}

const groupKind = "X-ADDRESSBOOKSERVER-KIND:group"

func member(uid string) string { return "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:" + uid }

func TestCarddavGroups(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	seq := ""
	step := func(name, groups, told string) {
		t.Helper()
		if _, err := b.sync(0); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := b.groups(); got != groups {
			t.Errorf("%s: %s\nwant %s", name, got, groups)
		}
		if got := b.told(&seq); got != told {
			t.Errorf("%s: clients were told %q, want %q", name, got, told)
		}
	}
	// The group's card comes first, and one it lists is nowhere.
	b.put("0.vcf", `"1"`, "FN:Family", "UID:g1", groupKind, member("ANN-1"), member("bo-1"), member("nobody"))
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:urn:uuid:ann-1", "EMAIL:ann@example.com", `CATEGORIES:Team\, West,family`)
	b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo-1", "EMAIL:bo@example.com")
	step("both forms are one group", "Family: Ann Bo [card +1] [category]; Team, West: Ann [category]", "created created")
	step("nothing new", "Family: Ann Bo [card +1] [category]; Team, West: Ann [category]", "")

	b.put("a.vcf", `"2"`, "FN:Ann", "UID:urn:uuid:ann-1", "EMAIL:ann@example.com", "TEL:1", `CATEGORIES:Team\, West,family`)
	step("an edit that is not about groups", "Family: Ann Bo [card +1] [category]; Team, West: Ann [category]", "")

	b.put("n.vcf", `"1"`, "FN:Nan", "UID:nobody")
	step("the unknown one arrives", "Family: Ann Bo Nan [card] [category]; Team, West: Ann [category]", "updated")

	family := b.text(`SELECT id FROM app.contact_groups WHERE user_id = $1 AND name_key = 'family'`)
	b.put("a.vcf", `"3"`, "FN:Ann", "UID:urn:uuid:ann-1", "EMAIL:ann@example.com")
	step("out of both categories, and still in the card", "Family: Ann Bo Nan [card]", "destroyed updated")
	b.put("0.vcf", `"2"`, "FN:The Family", "UID:g1", groupKind, member("bo-1"), member("nobody"))
	step("renamed there, and Ann left", "The Family: Bo Nan [card]", "updated")
	if got := b.text(`SELECT id FROM app.contact_groups WHERE user_id = $1`); got != family {
		t.Error("a renamed group is another group")
	}
	b.put("0.vcf", `"3"`, "FN:the family", "UID:g1", groupKind, member("bo-1"), member("nobody"))
	step("only its capitals", "the family: Bo Nan [card]", "updated")

	b.put("0.vcf", `"4"`, "X-ODD:1")
	step("unreadable takes nothing away, and can't be changed", "the family: Bo Nan [card]", "updated")
	b.put("0.vcf", `"5"`, "FN:Home", "UID:g1", groupKind, member("bo-1"), member("nobody"))
	step("readable again", "Home: Bo Nan [card]", "updated")

	b.del("n.vcf")
	step("a member's card is deleted", "Home: Bo [card +1]", "updated")

	// Merging, separating.
	b.put("c.vcf", `"1"`, "FN:Cleo", "UID:cleo", "EMAIL:cleo@example.com", "CATEGORIES:Work")
	step("another", "Home: Bo [card +1]; Work: Cleo [category]", "created")
	bo, cleo := b.contact("bo@example.com").ID, b.contact("cleo@example.com").ID
	merge := func() {
		t.Helper()
		b.in(func(tx *store.UserTx) error { _, err := tx.MergeContacts(ctx, bo, cleo); return err })
	}
	separate := func() {
		t.Helper()
		c := b.contact("cleo@example.com")
		i := slices.IndexFunc(c.Addresses, func(a store.ContactAddress) bool { return a.Address == "cleo@example.com" })
		b.in(func(tx *store.UserTx) error {
			_, err := tx.SeparateContact(ctx, bo, []ulid.ULID{c.Addresses[i].ID}, nil)
			return err
		})
		cleo = b.contact("cleo@example.com").ID
	}
	merge()
	step("merged", "Home: Bo [card +1]; Work: Bo [category]", "updated")
	separate()
	step("separated", "Home: Bo [card +1]; Work: Cleo [category]", "updated")

	// The user deletes a card. Its contact stays in Mailroom, as it was.
	if err := b.remove("cleo@example.com"); err != nil {
		t.Fatal(err)
	}
	step("Cleo's card deleted here", "Home: Bo [card +1]; Work: Cleo", "updated")
	if err := b.remove("bo@example.com"); err != nil {
		t.Fatal(err)
	}
	step("Bo's card deleted here", "Home: Bo [card +2]; Work: Cleo", "updated")

	// Now that is Mailroom's own to follow the contact with.
	merge()
	step("merged again", "Home: Bo [card +2]; Work: Bo", "updated")
	separate()
	step("separated again", "Home: Bo [card +2]; Work: Cleo", "updated")

	b.del("0.vcf")
	step("the group is deleted there", "Work: Cleo", "destroyed")
	if n := b.text(`SELECT ((SELECT count(*) FROM app.contact_group_places WHERE user_id = $1) + (SELECT count(*) FROM app.contact_group_uids WHERE user_id = $1))::text`); n != "0" {
		t.Errorf("%s rows of deleted cards are left", n)
	}
}

// Renaming a group to one there is joins the two, and only when nothing else keeps
// the old one.
func TestCarddavGroupRenamedOntoAnother(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", "CATEGORIES:Kept")
	b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com")
	b.put("1.vcf", `"1"`, "FN:One", groupKind, member("ann"))
	b.put("2.vcf", `"1"`, "FN:Two", groupKind, member("bo"))
	b.put("3.vcf", `"1"`, "FN:Kept", groupKind, member("bo"))
	b.put("4.vcf", `"1"`, groupKind, member("bo")) // no name: no group
	is := func(step, want string) {
		t.Helper()
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
		if got := b.groups(); got != want {
			t.Errorf("%s: %s\nwant %s", step, got, want)
		}
	}
	is("first", "Kept: Ann Bo [card] [category]; One: Ann [card]; Two: Bo [card]")
	// Someone who is in it in Mailroom only.
	b.make("Mia", "mia@example.com")
	if _, err := b.f.h.super.Exec(context.Background(), `INSERT INTO app.contact_group_members (user_id, group_id, contact_id)
		SELECT user_id, id, $2 FROM app.contact_groups WHERE user_id = $1 AND name IN ('One', 'Kept')`, b.f.uid.String(), b.contact("mia@example.com").ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.f.h.super.Exec(context.Background(), `UPDATE app.contact_groups SET made_here = true WHERE user_id = $1 AND name = 'One'`, b.f.uid.String()); err != nil {
		t.Fatal(err)
	}
	b.put("1.vcf", `"2"`, "FN:TWO", groupKind, member("ann"))
	is("onto another", "Kept: Ann Bo Mia [card] [category]; Two: Ann Bo Mia [card]")
	b.put("3.vcf", `"2"`, "FN:Three", groupKind, member("bo"))
	is("a category keeps the old one", "Kept: Ann Mia [category]; Three: Bo [card]; Two: Ann Bo Mia [card]")
	// One was made in Mailroom, so what became of it stays.
	b.del("1.vcf")
	b.del("2.vcf")
	is("both cards deleted", "Kept: Ann Mia [category]; Three: Bo [card]; Two: Mia")
}

// What the card says goes along when it is taken to a new contact, and a card that
// asked brings its groups with the answer.
func TestCarddavGroupsRelink(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	b.put("d.vcf", `"1"`, "FN:Dee D.", "UID:dee", "EMAIL:dee@example.com", "CATEGORIES:Club")
	b.put("q.vcf", `"1"`, "FN:Q", "UID:q", "EMAIL:ada@example.com", "EMAIL:bea@example.com", "CATEGORIES:Asked")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if got := b.groups(); got != "Club: Dee D. [category]" {
		t.Errorf("a card that asks: %s", got)
	}
	_, qs, _ := b.asks(10)
	if _, err := b.answer(qs["Q"]); err != nil {
		t.Fatal(err)
	}
	if got := b.groups(); got != "Asked: Q [category]; Club: Dee D. [category]" {
		t.Errorf("answered: %s", got)
	}
	seq := ""
	b.told(&seq)
	card, err := ulid.Parse(b.text(`SELECT id FROM app.address_book_cards WHERE user_id = $1 AND uid = 'dee'`))
	if err != nil {
		t.Fatal(err)
	}
	was := b.contact("dee@example.com").ID
	to, err := b.conn.Detach(ctx, b.f.h.store, b.f.uid, card)
	if err != nil {
		t.Fatal(err)
	}
	b.in(func(tx *store.UserTx) error {
		gs, err := tx.ContactGroups(ctx)
		if err == nil && (len(gs) != 2 || !slices.Equal(gs[1].Members, []ulid.ULID{to})) {
			t.Errorf("detached: %+v, want %s and not %s", gs, to, was)
		}
		return err
	})
	if got := b.told(&seq); got != "updated" {
		t.Errorf("detached: clients were told %q", got)
	}
}

// Disconnecting keeps the groups with the contacts, or drops them with what was
// imported.
func TestCarddavGroupsDisconnect(t *testing.T) {
	for _, remove := range []bool{false, true} {
		b := newCarddavBook(t)
		b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", "CATEGORIES:Club")
		b.put("1.vcf", `"1"`, "FN:Team", groupKind, member("ann"), member("nobody"))
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
		seq := ""
		b.told(&seq)
		b.in(func(tx *store.UserTx) error {
			_, err := tx.DeleteAddressBookAccount(context.Background(), b.f.acct.ID, remove)
			return err
		})
		want, told := "Club: Ann; Team: Ann", "updated updated"
		if remove {
			want, told = "", "destroyed destroyed"
		}
		if got := b.groups(); got != want {
			t.Errorf("remove %v: %q, want %q", remove, got, want)
		}
		if got := b.told(&seq); got != told {
			t.Errorf("remove %v: clients were told %q", remove, got)
		}
	}
}

// What a server can send that does not fit is left out and counted, and the rest
// comes in.
func TestCarddavGroupsLimits(t *testing.T) {
	b := newCarddavBook(t)
	long := strings.Repeat("x", 201)
	var many []string
	for i := range store.MaxCardGroups + 5 {
		many = append(many, fmt.Sprintf("c%03d", i))
	}
	b.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "CATEGORIES:"+long+",ok,OK,\u200b")
	b.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "CATEGORIES:"+strings.Join(many, ","))
	b.put("1.vcf", `"1"`, "FN:Team", groupKind, member("ann"), member(strings.Repeat("y", 600)), member("zero\x00"))
	r, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, b.f.server, b.book, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := b.text(`SELECT count(*)::text FROM app.contact_groups WHERE user_id = $1`); n != fmt.Sprint(store.MaxCardGroups+2) {
		t.Errorf("%s groups", n)
	}
	if got := b.groups(); !strings.Contains(got, "ok: Ann [category]") || !strings.Contains(got, "Team: Ann [card") {
		t.Errorf("groups: %s", got)
	}
	if r.LeftOut < 2+5 {
		t.Errorf("%d left out", r.LeftOut)
	}
	// No more than so many groups in all.
	b.in(func(tx *store.UserTx) error {
		for i := range 11 {
			var names []string
			for j := range store.MaxCardGroups {
				names = append(names, fmt.Sprintf("n%d-%d", i, j))
			}
			id := store.NewULID()
			if err := tx.ImportCard(context.Background(), store.NewCard{ID: id, BookID: b.book.ID, URL: id.String(), RawCT: []byte("x"), RawDEK: addressbook.CardSchemeV1,
				State: store.CardLinked, Contact: store.NewULID(), Make: true, Name: "P", Groups: store.CardGroups{Names: names}}); err != nil {
				return err
			}
		}
		return nil
	})
	if n := b.text(`SELECT count(*)::text FROM app.contact_groups WHERE user_id = $1`); n != fmt.Sprint(store.MaxContactGroups) {
		t.Errorf("%s groups after a flood", n)
	}
}
