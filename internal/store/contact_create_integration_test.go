// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// A contact the user writes, and separating one that has no address (#338),
// against a real Postgres as mailroom_app.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func (f *savedFixture) create(p ContactMarkersPatch, addrs ...string) (ulid.ULID, error) {
	var id ulid.ULID
	err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) error {
		var e error
		id, e = tx.CreateContact(context.Background(), addrs, p)
		return e
	})
	return id, err
}

func (f *savedFixture) mustCreate(p ContactMarkersPatch, addrs ...string) ulid.ULID {
	f.t.Helper()
	id, err := f.create(p, addrs...)
	if err != nil {
		f.t.Fatalf("create contact: %v", err)
	}
	return id
}

func (f *savedFixture) mustGet(id ulid.ULID) Contact {
	f.t.Helper()
	c, ok := f.get(id)
	if !ok {
		f.t.Fatalf("contact %s not found", id)
	}
	return c
}

// separateMerged separates merged contacts by id, and addrs.
func (f *savedFixture) separateMerged(id ulid.ULID, merged []ulid.ULID, addrs ...string) (SeparateResult, error) {
	f.t.Helper()
	ids := make([]ulid.ULID, 0, len(addrs))
	for _, a := range addrs {
		ids = append(ids, f.addrID(a))
	}
	var res SeparateResult
	err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) error {
		var e error
		res, e = tx.SeparateContact(context.Background(), id, ids, merged)
		return e
	})
	return res, err
}

func named(name string) ContactMarkersPatch {
	return ContactMarkersPatch{UserNameSet: true, UserName: &name}
}

func (f *savedFixture) countContacts() int {
	f.t.Helper()
	var n int
	if err := f.h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.contacts WHERE user_id = $1`, f.a.ID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestCreateContactIsSavedWithOneChangeRow(t *testing.T) {
	f := newSavedFixture(t)
	one, two := f.addr("one"), f.addr("two")
	notes, yes := "met\r\nonce", true
	p := named("  Pat\u202e  ")
	p.Notes, p.VIP = &notes, &yes
	p.Details = &[]ContactDetail{{Kind: DetailPhone, Value: "111"}, {Kind: DetailTitle, Value: "Boss"}}
	id := f.mustCreate(p, " "+one+" ", two)
	c := f.mustGet(id)
	if c.SavedAt == nil || !c.VIP || c.Blocked || c.DisplayedName() != "Pat" || c.Notes != "met\nonce" || c.DisplayName != "" {
		t.Errorf("created = %+v", c)
	}
	if len(c.Addresses) != 2 {
		t.Errorf("addresses = %+v", c.Addresses)
	}
	wantValues(t, "created", c.Details, "phone=111", "title=Boss")
	if f.rows(id, "created") != 1 || f.changeRows(id) != 1 {
		t.Errorf("change rows: %d created, %d in all, want one", f.rows(id, "created"), f.changeRows(id))
	}
}

func TestCreateContactRefusals(t *testing.T) {
	f := newSavedFixture(t)
	held := f.addr("held")
	f.received(held, "Held")
	fresh := f.addr("fresh")
	no := false
	before := f.countContacts()
	unsaved := named("X")
	unsaved.Saved = &no
	badDetail := named("X")
	badDetail.Details = &[]ContactDetail{{Kind: DetailURL, Value: "javascript:alert(1)"}}
	for why, tc := range map[string]struct {
		p     ContactMarkersPatch
		addrs []string
		want  error
	}{
		"nothing":       {ContactMarkersPatch{}, nil, ErrContactEmpty},
		"a blank name":  {named(" \u202e "), nil, ErrContactEmpty},
		"malformed":     {named("X"), []string{"nobody"}, ErrContactAddressInvalid},
		"a header form": {named("X"), []string{"Jane <jane@corp.test>"}, ErrContactAddressInvalid},
		"twice":         {named("X"), []string{fresh, "  " + fresh}, ErrContactAddressInvalid},
		"my own":        {named("X"), []string{fresh, f.me}, ErrContactAddressOwn},
		"unsaved":       {unsaved, []string{fresh}, ErrContactCreateUnsaved},
		"a bad detail":  {badDetail, []string{fresh}, ErrContactDetailInvalid},
	} {
		if _, err := f.create(tc.p, tc.addrs...); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", why, err, tc.want)
		}
	}
	var taken *ContactAddressTakenError
	if _, err := f.create(named("X"), fresh, held); !errors.As(err, &taken) || taken.Contact != f.idOf(held) || taken.Address != held {
		t.Errorf("an address in use: %v, want the contact holding it", err)
	}
	if n := f.countContacts(); n != before {
		t.Errorf("refused creates left %d contacts behind", n-before)
	}
	// Refused inside a transaction that goes on to commit, nothing stays either.
	if err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) error {
		_, _ = tx.CreateContact(context.Background(), []string{fresh, held}, named("X"))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := f.countContacts(); n != before {
		t.Errorf("a recovered refusal left %d contacts behind", n-before)
	}
}

// A typed address is not a sighting: no counts, no dates, not a co-recipient.
// The first mail sets the dates, even when it is older than the contact.
func TestATypedAddressHasNoMailUntilMailArrives(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("typed")
	id := f.mustCreate(named("Typed "+f.run), addr)
	in, out := f.mustGet(id).MailCounts()
	first, last := f.mustGet(id).MailSpan()
	if in != 0 || out != 0 || !first.IsZero() || !last.IsZero() {
		t.Errorf("before any mail: in %d out %d first %v last %v", in, out, first, last)
	}
	yes := true
	if err := f.s.UserTx(context.Background(), f.aID, func(tx *UserTx) error {
		_, total, _, err := tx.QueryContactsPage(context.Background(), ContactQueryFilter{Text: f.run, OnlyCoRecipient: &yes}, ContactPage{})
		if total != 0 {
			t.Errorf("a typed contact is listed as only a co-recipient")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-400 * 24 * time.Hour).Truncate(time.Second)
	mustUpsert(t, f.s, f.aID, ContactSourceMessage{FromName: "Their Name", FromAddress: addr, AddressedAddress: f.me, ReceivedAt: old})
	c := f.mustGet(id)
	first, last = c.MailSpan()
	if in, _ := c.MailCounts(); in != 1 || !first.Equal(old) || !last.Equal(old) {
		t.Errorf("after old mail: in %d first %v last %v, want 1 and %v", in, first, last, old)
	}
	if c.DisplayedName() != "Typed "+f.run || c.DisplayName != "Their Name" {
		t.Errorf("names = %q / %q", c.DisplayedName(), c.DisplayName)
	}
}

func TestCreateContactIsIsolated(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("shared")
	mine := f.mustCreate(named("Mine"), addr)
	bID := ulid.MustParse(f.b.ID)
	var theirs ulid.ULID
	if err := f.s.UserTx(context.Background(), bID, func(tx *UserTx) error {
		cs, err := tx.GetContacts(context.Background(), []ulid.ULID{mine})
		if err != nil {
			return err
		}
		if len(cs) != 0 {
			t.Error("another user reads the created contact")
		}
		theirs, err = tx.CreateContact(context.Background(), []string{addr}, named("Theirs"))
		return err
	}); err != nil {
		t.Fatalf("the same address for another user: %v", err)
	}
	if _, ok := f.get(theirs); ok {
		t.Error("the first user reads the second's contact")
	}
}

func TestSeparateAContactThatBroughtNoAddress(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("into")
	f.received(addr, "Into")
	into := f.idOf(addr)
	p := named("Card")
	notes := "card notes"
	p.Notes, p.Details = &notes, &[]ContactDetail{{Kind: DetailPhone, Value: "333"}}
	card := f.mustCreate(p)
	f.mustMerge(into, card)
	m := f.mustGet(into)
	if m.DisplayedName() != "Card" || len(m.MergedNoAddress) != 1 || m.MergedNoAddress[0] != (MergedContact{ID: card, Name: "Card"}) {
		t.Fatalf("merged = %q %+v", m.DisplayedName(), m.MergedNoAddress)
	}

	updated := f.rows(into, "updated")
	res, err := f.separateMerged(into, []ulid.ULID{card, card})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 1 || res.MergedContact[card] != res.Created[0] || !res.Restored || res.Details != 1 {
		t.Fatalf("separate = %+v", res)
	}
	back := f.mustGet(res.Created[0])
	if back.DisplayedName() != "Card" || back.Notes != notes || back.SavedAt == nil || len(back.Addresses) != 0 {
		t.Errorf("separated card = %+v", back)
	}
	wantValues(t, "separated card", back.Details, "phone=333")
	left := f.mustGet(into)
	if left.DisplayedName() != "Into" || left.Notes != "" || left.SavedAt != nil || len(left.Details) != 0 || len(left.MergedNoAddress) != 0 {
		t.Errorf("the contact it left = %+v", left)
	}
	if f.rows(into, "updated") != updated+1 || f.changeRows(res.Created[0]) != 1 {
		t.Error("want one change row for each contact")
	}
	// Once out it cannot be taken out again.
	if _, err := f.separateMerged(into, []ulid.ULID{card}); !errors.Is(err, ErrMergedContactNotFound) {
		t.Errorf("a second separate: %v", err)
	}
}

// A contact with only a name leaves nothing but its merge record behind.
func TestSeparateAMergedContactWithOnlyAName(t *testing.T) {
	f := newSavedFixture(t)
	addr := f.addr("into")
	f.received(addr, "Into")
	into, name := f.idOf(addr), f.mustCreate(named("Only a name"))
	f.mustMerge(into, name)
	res, err := f.separateMerged(into, []ulid.ULID{name})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.mustGet(res.Created[0]).DisplayedName(); got != "Only a name" {
		t.Errorf("name = %q", got)
	}
}

// The other direction: a contact with no address that had one merged in may
// give it back, and is what it was. One that had its own may not lose it.
func TestSeparateEveryAddressOnlyFromAContactOfItsOwn(t *testing.T) {
	f := newSavedFixture(t)
	addr, own := f.addr("from"), f.addr("own")
	f.received(addr, "From")
	card := f.mustCreate(named("Card"))
	f.mustMerge(card, f.idOf(addr))
	res, err := f.separateMerged(card, nil, addr)
	if err != nil {
		t.Fatalf("giving back the only address: %v", err)
	}
	if c := f.mustGet(card); len(c.Addresses) != 0 || c.DisplayedName() != "Card" || c.DisplayName != "" || !res.Restored {
		t.Errorf("the card after = %+v, restored %v", c, res.Restored)
	}

	typed := f.mustCreate(named("Typed"), own)
	if _, err := f.separateMerged(typed, nil, own); !errors.Is(err, ErrSeparateAll) {
		t.Errorf("its own only address: %v, want ErrSeparateAll", err)
	}

	// A contact whose own address went first would be left with nothing.
	f.mustMerge(f.idOf(own), f.idOf(addr))
	f.separate(typed, own)
	empty := ""
	f.mustSet(typed, ContactMarkersPatch{UserNameSet: true, UserName: &empty})
	if _, err := f.separateMerged(typed, nil, addr); !errors.Is(err, ErrSeparateAll) {
		t.Errorf("nothing of its own left: %v, want ErrSeparateAll", err)
	}
	if got := f.idOf(addr); got != typed {
		t.Error("a refused separate moved the address")
	}
}

// Merged into a contact that was itself merged: the card is separated from the
// one that holds it now, and an address and a card can go in one call.
func TestSeparateNoAddressThroughAMergeOfMerges(t *testing.T) {
	f := newSavedFixture(t)
	mid, top := f.addr("mid"), f.addr("top")
	f.received(mid, "Mid")
	f.received(top, "Top")
	p := named("Card")
	p.Details = &[]ContactDetail{{Kind: DetailPhone, Value: "444"}}
	card := f.mustCreate(p)
	f.mustMerge(f.idOf(mid), card)
	topID := f.idOf(top)
	f.mustMerge(topID, f.idOf(mid))
	if m := f.mustGet(topID).MergedNoAddress; len(m) != 1 || m[0].ID != card {
		t.Fatalf("merged without an address = %+v", m)
	}
	res, err := f.separateMerged(topID, []ulid.ULID{card}, mid)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created) != 2 {
		t.Fatalf("separate = %+v", res)
	}
	if c := f.mustGet(res.MergedContact[card]); c.DisplayedName() != "Card" || len(c.Details) != 1 {
		t.Errorf("card = %+v", c)
	}
	if c := f.mustGet(f.idOf(mid)); c.DisplayedName() != "Mid" || len(c.Details) != 0 {
		t.Errorf("mid = %q %+v, want its own name back", c.DisplayedName(), c.Details)
	}
	if c := f.mustGet(topID); c.DisplayedName() != "Top" || len(c.MergedNoAddress) != 0 {
		t.Errorf("top = %q %+v", c.DisplayedName(), c.MergedNoAddress)
	}
}
