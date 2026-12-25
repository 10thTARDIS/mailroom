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

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

func (b *carddavBook) group(name string) (id ulid.ULID) {
	b.t.Helper()
	b.in(func(tx *store.UserTx) error {
		gs, err := tx.ContactGroups(context.Background())
		i := slices.IndexFunc(gs, func(g store.ContactGroup) bool { return g.Name == name })
		if i < 0 {
			b.t.Fatalf("no group %q: %+v", name, gs)
		}
		id = gs[i].ID
		return err
	})
	return id
}

func (b *carddavBook) patch(name string, p store.ContactGroupPatch) error {
	b.t.Helper()
	id := b.group(name)
	return b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		return tx.UpdateContactGroup(context.Background(), id, p)
	})
}

func (b *carddavBook) makeGroup(name string, who ...ulid.ULID) error {
	return b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		_, err := tx.CreateContactGroup(context.Background(), name, who)
		return err
	})
}

// said is what the cards on the server say of groups.
func (b *carddavBook) said() string {
	var out []string
	for _, c := range b.f.server[base+"empty/"].cards {
		name, says := "", ""
		for _, l := range strings.Split(string(c.Raw), "\r\n") {
			switch k, v, _ := strings.Cut(l, ":"); k {
			case "FN":
				name = v
			case "CATEGORIES":
				says += " " + v
			case "X-ADDRESSBOOKSERVER-MEMBER":
				says += " +" + strings.TrimPrefix(v, "urn:uuid:")
			}
		}
		if says != "" || strings.Contains(string(c.Raw), groupKind) {
			out = append(out, name+":"+says)
		}
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}

type groupSteps struct {
	*carddavBook
	seq string
}

// is compares the groups in Mailroom, and what the server has.
func (g *groupSteps) is(step, here, there string) {
	g.t.Helper()
	if got := g.groups(); got != here {
		g.t.Errorf("%s, in Mailroom: %s\nwant %s", step, got, here)
	}
	if got := g.said(); got != there {
		g.t.Errorf("%s, on the server: %s\nwant %s", step, got, there)
	}
}

// synced sends, and expects nothing to change in Mailroom by it.
func (g *groupSteps) synced(step, there string) {
	g.t.Helper()
	here := g.groups()
	g.told(&g.seq)
	for range 2 {
		if _, err := g.sync(0); err != nil {
			g.t.Fatalf("%s: %v", step, err)
		}
	}
	g.is(step, here, there)
	if told := g.told(&g.seq); told != "" {
		g.t.Errorf("%s: sending told clients %q", step, told)
	}
	if q := g.text(`SELECT string_agg(op || ' ' || payload::text, ', ') FROM app.contact_intents WHERE user_id = $1 AND state IN ('pending', 'inflight')`); q != "" {
		g.t.Errorf("%s: the queue has %s", step, q)
	}
}

func (g *groupSteps) must(err error) {
	g.t.Helper()
	if err != nil {
		g.t.Fatal(err)
	}
}

func TestCarddavSendGroups(t *testing.T) {
	g := &groupSteps{carddavBook: newCarddavBook(t)}
	g.put("0.vcf", `"1"`, "FN:Family", "UID:g1", groupKind, member("ann"), "X-ODD:kept", member("nobody"))
	g.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", `CATEGORIES:Team\, West,Old`)
	g.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com")
	_, err := g.sync(0)
	g.must(err)
	g.make("Mia", "mia@example.com") // has no card
	ann, bo, mia := g.contact("ann@example.com").ID, g.contact("bo@example.com").ID, g.contact("mia@example.com").ID

	g.must(g.patch("Family", store.ContactGroupPatch{Add: []ulid.ULID{bo, mia}, Remove: []ulid.ULID{ann}}))
	g.is("at once", "Family: Bo Mia [card +1]; Old: Ann [category]; Team, West: Ann [category]", `Ann: Team\, West,Old; Family: +ann +nobody`)
	g.synced("members of a card", `Ann: Team\, West,Old; Family: +nobody +bo`)
	if !strings.Contains(g.there("0.vcf"), "X-ODD:kept") {
		t.Error("a line of the group's card is gone")
	}

	g.must(g.patch("Team, West", store.ContactGroupPatch{Add: []ulid.ULID{bo}, Remove: []ulid.ULID{ann}}))
	g.synced("members of a category", `Ann: Old; Bo: Team\, West; Family: +nobody +bo`)

	kin, east := "Kin", "East"
	g.must(g.patch("Family", store.ContactGroupPatch{Name: &kin}))
	g.must(g.patch("Team, West", store.ContactGroupPatch{Name: &east}))
	g.is("renamed at once", "East: Bo [category]; Kin: Bo Mia [card +1]; Old: Ann [category]", `Ann: Old; Bo: Team\, West; Family: +nobody +bo`)
	g.synced("renamed", "Ann: Old; Bo: East; Kin: +nobody +bo")

	// Edits made on both sides stay, and one that undoes another sends neither.
	g.must(g.patch("Kin", store.ContactGroupPatch{Add: []ulid.ULID{ann}}))
	g.must(g.patch("East", store.ContactGroupPatch{Add: []ulid.ULID{ann}}))
	g.must(g.patch("East", store.ContactGroupPatch{Remove: []ulid.ULID{ann}}))
	g.put("0.vcf", `"phone"`, "FN:Kin", "UID:g1", groupKind, member("nobody"), member("bo"), member("phone"))
	_, err = g.sync(0)
	g.must(err)
	g.is("both sides", "East: Bo [category]; Kin: Ann Bo Mia [card +2]; Old: Ann [category]", "Ann: Old; Bo: East; Kin: +nobody +bo +phone +ann")

	for name, p := range map[string]store.ContactGroupPatch{
		"taken": {Name: &east}, "empty": {Name: new(string)}, "gone": {Add: []ulid.ULID{store.NewULID()}},
	} {
		want := map[string]error{"taken": store.ErrContactGroupNameTaken, "empty": store.ErrContactGroupName, "gone": store.ErrContactNotFound}[name]
		if err := g.patch("Kin", p); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	g.must(g.patch("Old", store.ContactGroupPatch{Remove: []ulid.ULID{ann}}))
	g.synced("emptied and not deleted", "Bo: East; Kin: +nobody +bo +phone +ann")
	if got := g.groups(); !strings.Contains(got, "Old: ") {
		t.Errorf("emptied: %s", got)
	}

	del := func(name string) {
		t.Helper()
		id := g.group(name)
		g.in(func(tx *store.UserTx) error { return tx.DeleteContactGroup(context.Background(), id) })
	}
	del("Kin")
	del("East")
	g.is("deleted at once", "Old: ", "Bo: East; Kin: +nobody +bo +phone +ann")
	g.synced("deleted", "")
	if d := g.deletedNamed("Kin"); !d.CanPutBack {
		t.Errorf("the group's card: %+v", d)
	} else {
		g.must(g.putBack(d.ID))
	}
	_, err = g.sync(0)
	g.must(err)
	g.is("put back", "Kin: Ann Bo [card +2]; Old: ", "Kin: +nobody +bo +phone +ann")
}

func TestCarddavAddGroup(t *testing.T) {
	g := &groupSteps{carddavBook: newCarddavBook(t)}
	ctx := context.Background()
	g.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com")
	g.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com")
	_, err := g.sync(0)
	g.must(err)
	g.make("Mia", "mia@example.com")
	ann, bo, mia := g.contact("ann@example.com").ID, g.contact("bo@example.com").ID, g.contact("mia@example.com").ID
	g.must(g.makeGroup("Club", ann, mia))
	g.synced("made here, and nowhere else", "")
	if err := g.makeGroup(" CLUB "); !errors.Is(err, store.ErrContactGroupNameTaken) {
		t.Errorf("the same name: %v", err)
	}

	to := store.ContactGroupPatch{AddTo: &g.book.ID}
	g.must(g.patch("Club", to))
	if err := g.patch("Club", to); !errors.Is(err, store.ErrContactGroupInBook) {
		t.Errorf("twice: %v", err)
	}
	// Changed while it is being written.
	name := "The Club"
	l := &meddling{fakeBook: g.f.server, then: func() {
		g.must(g.patch("Club", store.ContactGroupPatch{Name: &name, Add: []ulid.ULID{bo}, Remove: []ulid.ULID{ann}}))
	}}
	if _, err := g.conn.Sync(ctx, g.f.h.store, g.f.uid, l, g.book, 0); err != nil {
		t.Fatal(err)
	}
	g.is("written", "The Club: Bo Mia [card]", "Club: +ann")
	g.synced("caught up", "The Club: +bo")

	// Mia gets a card, and with it her place in the group there.
	g.must(g.add(mia, "mia@example.com"))
	_, err = g.sync(0)
	g.must(err)
	_, err = g.sync(0)
	g.must(err)
	if got := g.groups(); got != "The Club: Bo Mia [card]" || strings.Count(g.said(), "+") != 2 {
		t.Errorf("Mia's card: %s; %s", got, g.said())
	}
	for u, c := range g.f.server[base+"empty/"].cards {
		if strings.Contains(string(c.Raw), groupKind) {
			delete(g.f.server[base+"empty/"].cards, u)
		}
	}
	_, err = g.sync(0)
	g.must(err)
	g.is("deleted there", "", "")

	// A book that uses categories gets one.
	g.put("a.vcf", `"9"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", "CATEGORIES:Have")
	_, err = g.sync(0)
	g.must(err)
	g.must(g.makeGroup("New", ann, bo))
	g.must(g.patch("New", to))
	g.synced("as a category", "Ann: Have,New; Bo: New")
	g.must(g.makeGroup("Empty"))
	g.must(g.patch("Empty", to))
	_, err = g.sync(0)
	g.must(err)
	g.is("nobody in it has a card", "Empty:  [card]; Have: Ann [category]; New: Ann Bo [category]", "Ann: Have,New; Bo: New; Empty:")
}

// meddling runs then once, after a card was made and before Mailroom knows.
type meddling struct {
	fakeBook
	then func()
}

func (m *meddling) Create(ctx context.Context, book, name string, raw []byte) (carddav.Card, error) {
	c, err := m.fakeBook.Create(ctx, book, name, raw)
	if m.then != nil {
		m.then()
		m.then = nil
	}
	return c, err
}

// What can't be written says so, and can be tried again.
func TestCarddavSendGroupTrouble(t *testing.T) {
	g := &groupSteps{carddavBook: newCarddavBook(t)}
	ctx := context.Background()
	g.put("refused.vcf", `"1"`, "FN:Team", "UID:g1", groupKind, member("ann"))
	g.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com")
	g.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com")
	_, err := g.sync(0)
	g.must(err)
	bo := g.contact("bo@example.com").ID
	g.must(g.patch("Team", store.ContactGroupPatch{Add: []ulid.ULID{bo}}))
	_, err = g.sync(0)
	g.must(err)
	lost := g.lost()
	if len(lost) != 1 || lost[0].Reason != store.EditRefused || lost[0].Group == nil || lost[0].Group.Name != "Team" || !lost[0].CanApply ||
		lost[0].Contact == nil || *lost[0].Contact != bo {
		t.Fatalf("lost: %+v", lost)
	}
	move := func(from, to string) {
		cards := g.f.server[base+"empty/"].cards
		cards[base+"empty/"+to] = cards[base+"empty/"+from]
		delete(cards, base+"empty/"+from)
	}
	move("refused.vcf", "fine.vcf")
	_, err = g.sync(0) // reads the card again, without Bo
	g.must(err)
	g.is("the server's version", "Team: Ann [card]", "Team: +ann")
	g.must(g.apply(lost[0]))
	g.is("again, at once", "Team: Ann Bo [card]", "Team: +ann")
	g.synced("again", "Team: +ann +bo")

	// A deletion that is refused brings the group back.
	move("fine.vcf", "refused.vcf")
	_, err = g.sync(0)
	g.must(err)
	id := g.group("Team")
	g.in(func(tx *store.UserTx) error { return tx.DeleteContactGroup(ctx, id) })
	if got := g.groups(); got != "" {
		t.Errorf("deleted: %s", got)
	}
	_, err = g.sync(0)
	g.must(err)
	g.is("deletion refused", "Team: Ann Bo [card]", "Team: +ann +bo")
	if lost = g.lost(); len(lost) != 1 || !lost[0].Delete || lost[0].Group == nil || lost[0].Group.Name != "Team" {
		t.Fatalf("lost: %+v", lost)
	}
	move("refused.vcf", "fine.vcf")
	_, err = g.sync(0)
	g.must(err)
	g.must(g.apply(lost[0]))
	g.synced("deleted again", "")

	// Read-only: nothing that would have to be written there.
	g.put("r.vcf", `"1"`, "FN:Fixed", "UID:g2", groupKind, member("ann"))
	_, err = g.sync(0)
	g.must(err)
	if _, err := g.f.h.super.Exec(ctx, `UPDATE app.address_books SET read_only = true WHERE id = $1`, g.book.ID.String()); err != nil {
		t.Fatal(err)
	}
	ann, name := g.contact("ann@example.com").ID, "Other"
	id = g.group("Fixed")
	for what, err := range map[string]error{
		"rename": g.patch("Fixed", store.ContactGroupPatch{Name: &name}),
		"remove": g.patch("Fixed", store.ContactGroupPatch{Remove: []ulid.ULID{ann}}),
		"delete": g.f.h.store.UserTx(ctx, g.f.uid, func(tx *store.UserTx) error { return tx.DeleteContactGroup(ctx, id) }),
	} {
		if !errors.Is(err, store.ErrContactGroupReadOnly) {
			t.Errorf("%s in a read-only book: %v", what, err)
		}
	}
	g.must(g.patch("Fixed", store.ContactGroupPatch{Add: []ulid.ULID{bo}}))
	g.synced("added in Mailroom only", "Fixed: +ann")
	g.must(g.patch("Fixed", store.ContactGroupPatch{Remove: []ulid.ULID{bo}}))
	g.is("and out again", "Fixed: Ann [card]", "Fixed: +ann")
}

// Groups and contacts are edited at once while their address book syncs. Nothing
// deadlocks, and in the end both sides say the last thing the user did.
func TestCarddavGroupEditsDuringSync(t *testing.T) {
	g := &groupSteps{carddavBook: newCarddavBook(t)}
	ctx := context.Background()
	g.put("0.vcf", `"1"`, "FN:Team", "UID:g1", groupKind, member("ann"))
	g.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", "CATEGORIES:Club")
	g.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com", "CATEGORIES:Club")
	_, err := g.sync(0)
	g.must(err)
	ann, bo := g.contact("ann@example.com").ID, g.contact("bo@example.com").ID
	team, club := g.group("Team"), g.group("Club")
	const rounds = 30
	stop := make(chan struct{})
	synced, edited := make(chan error, 1), make(chan error, 3)
	go func() {
		for {
			select {
			case <-stop:
				synced <- nil
				return
			default:
			}
			if _, err := g.conn.Sync(ctx, g.f.h.store, g.f.uid, g.f.server, g.book, 0); err != nil {
				synced <- err
				return
			}
		}
	}()
	loop := func(do func(tx *store.UserTx, i int) error) {
		go func() {
			var err error
			for i := 0; i < rounds && err == nil; i++ {
				err = g.f.h.store.UserTx(ctx, g.f.uid, func(tx *store.UserTx) error { return do(tx, i) })
			}
			edited <- err
		}()
	}
	inOut := func(i int, who ulid.ULID) store.ContactGroupPatch {
		if i%2 == 0 {
			return store.ContactGroupPatch{Remove: []ulid.ULID{who}}
		}
		return store.ContactGroupPatch{Add: []ulid.ULID{who}}
	}
	loop(func(tx *store.UserTx, i int) error { return tx.UpdateContactGroup(ctx, club, inOut(i, bo)) })
	loop(func(tx *store.UserTx, i int) error {
		p := inOut(i+1, bo)
		name := "Team" + strings.Repeat("x", i)
		p.Name = &name
		return tx.UpdateContactGroup(ctx, team, p)
	})
	loop(func(tx *store.UserTx, i int) error {
		name := "Ann " + strings.Repeat("x", i)
		_, err := tx.SetContactMarkers(ctx, ann, store.ContactMarkersPatch{UserNameSet: true, UserName: &name})
		return err
	})
	for range 3 {
		if err := <-edited; err != nil {
			t.Error(err)
		}
	}
	close(stop)
	g.must(<-synced)
	x := strings.Repeat("x", rounds-1)
	// The last round takes Bo out of the team, and puts them back in the club.
	g.synced("in the end", "Ann "+x+": Club; Bo: Club; Team"+x+": +ann")
	if got := g.groups(); got != "Club: Ann "+x+" Bo [category]; Team"+x+": Ann "+x+" [card]" {
		t.Errorf("in Mailroom: %s", got)
	}
}

// Two address books, or the two forms, can write one group's name in two ways. A new
// name goes to both.
func TestCarddavSendGroupNamedTwoWays(t *testing.T) {
	g := &groupSteps{carddavBook: newCarddavBook(t)}
	g.put("a.vcf", `"1"`, "FN:Ann", "UID:ann", "EMAIL:ann@example.com", "CATEGORIES:Family")
	_, err := g.sync(0)
	g.must(err)
	g.put("0.vcf", `"1"`, "FN:FAMILY", "UID:g1", groupKind)
	g.put("b.vcf", `"1"`, "FN:Bo", "UID:bo", "EMAIL:bo@example.com", "CATEGORIES:family")
	_, err = g.sync(0)
	g.must(err)
	name := "Kin"
	g.must(g.patch("Family", store.ContactGroupPatch{Name: &name}))
	g.synced("renamed", "Ann: Kin; Bo: Kin; Kin:")
}
