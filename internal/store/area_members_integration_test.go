// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Integration coverage for bundle membership (#331, migration 00116, ADR-065):
// one Area change row per real change and none for a no-op, a key in at most one
// bundle, RLS isolation of area_members, and that the Go list-key normalizer
// agrees with the SQL the clean-up assistant groups by.

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"
)

func bundleMembers(kind AreaMemberKind, keys ...string) []AreaMember {
	out := make([]AreaMember, 0, len(keys))
	for _, k := range keys {
		out = append(out, AreaMember{Kind: kind, Key: k})
	}
	return out
}

func areaState(t *testing.T, ctx context.Context, tx *UserTx) int64 {
	t.Helper()
	n, err := tx.ChangeState(ctx, ObjectArea)
	if err != nil {
		t.Fatalf("change state: %v", err)
	}
	return n
}

// TestAreaMembersChangeRows: adding or removing members, and changing
// presentation or notify, each append exactly ONE Area change row; sending the
// state an area already has appends none. The no-op cases are the half that a
// "ran without erroring while doing nothing" bug would hide in.
func TestAreaMembersChangeRows(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "amc-"+NewULID().String())
	userID := mustULID(t, u.ID)

	bundle := AreaPresentationBundle
	var areaID ulid.ULID
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		before := areaState(t, ctx, tx)
		var e error
		areaID, e = tx.CreateArea(ctx, AreaRow{Name: "Newsletters", Presentation: bundle,
			Members: append(bundleMembers(AreaMemberAddress, "News@Example.com"), bundleMembers(AreaMemberList, "<List.Example.com>")...)})
		if e != nil {
			return e
		}
		if got := areaState(t, ctx, tx) - before; got != 1 { // the minted label's row is a Label row
			t.Errorf("create with members appended %d Area change rows, want 1", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	step := func(name string, patch AreaPatch, wantRows int64, wantMembers []AreaMember) {
		t.Helper()
		if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
			before := areaState(t, ctx, tx)
			found, e := tx.UpdateArea(ctx, areaID, patch)
			if e != nil {
				return e
			}
			if !found {
				t.Fatalf("%s: area not found", name)
			}
			if got := areaState(t, ctx, tx) - before; got != wantRows {
				t.Errorf("%s: appended %d Area change rows, want %d", name, got, wantRows)
			}
			views, e := tx.GetAreas(ctx, []ulid.ULID{areaID})
			if e != nil {
				return e
			}
			if got := views[0].Members; len(got) != len(wantMembers) {
				t.Errorf("%s: members = %v, want %v", name, got, wantMembers)
			} else {
				for i := range got {
					if got[i] != wantMembers[i] {
						t.Errorf("%s: members = %v, want %v", name, got, wantMembers)
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	both := []AreaMember{{AreaMemberAddress, "news@example.com"}, {AreaMemberList, "list.example.com"}}
	// The same set, spelled differently: normalization makes it a no-op.
	step("same set, other spelling", AreaPatch{SetMembers: true, Members: []AreaMember{
		{AreaMemberList, "List.Example.com"}, {AreaMemberAddress, " NEWS@example.com "}}}, 0, both)
	// Adding one real member and removing none: exactly one row for the whole set change.
	added := append([]AreaMember{{AreaMemberAddress, "deals@example.com"}}, both...)
	step("add one", AreaPatch{SetMembers: true, Members: added}, 1, []AreaMember{
		{AreaMemberAddress, "deals@example.com"}, {AreaMemberAddress, "news@example.com"}, {AreaMemberList, "list.example.com"}})
	// Several adds and removes in one patch are still ONE row.
	step("swap several", AreaPatch{SetMembers: true, Members: bundleMembers(AreaMemberAddress, "a@example.com", "b@example.com")},
		1, bundleMembers(AreaMemberAddress, "a@example.com", "b@example.com"))
	step("remove all", AreaPatch{SetMembers: true, Members: []AreaMember{}}, 1, nil)
	step("remove all again", AreaPatch{SetMembers: true, Members: []AreaMember{}}, 0, nil)
	notify := true
	step("notify on", AreaPatch{Notify: &notify}, 1, nil)
	step("notify on again", AreaPatch{Notify: &notify}, 0, nil)
	// Scalar and members changed together: still one row.
	name := "Newsletters 2"
	off := false
	step("rename and add", AreaPatch{Name: &name, Notify: &off, SetMembers: true, Members: bundleMembers(AreaMemberAddress, "c@example.com")},
		1, bundleMembers(AreaMemberAddress, "c@example.com"))
	list := AreaPresentationList
	step("presentation unchanged", AreaPatch{Presentation: &bundle}, 0, bundleMembers(AreaMemberAddress, "c@example.com"))

	// A bundle holding members cannot become a list; the refusal writes nothing.
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		before := areaState(t, ctx, tx)
		_, e := tx.UpdateArea(ctx, areaID, AreaPatch{Presentation: &list})
		if !errors.Is(e, ErrAreaBundleHasMembers) {
			t.Errorf("bundle with members -> list: err = %v, want ErrAreaBundleHasMembers", e)
		}
		if areaState(t, ctx, tx) != before {
			t.Errorf("a refused patch appended a change row")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Emptying the set in the same patch is allowed.
	step("to list, emptied", AreaPatch{Presentation: &list, SetMembers: true, Members: []AreaMember{}}, 1, nil)
	// Members on a list area are refused.
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		_, e := tx.UpdateArea(ctx, areaID, AreaPatch{SetMembers: true, Members: bundleMembers(AreaMemberAddress, "d@example.com")})
		if !errors.Is(e, ErrAreaMembersNeedBundle) {
			t.Errorf("members on a list area: err = %v, want ErrAreaMembersNeedBundle", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestAreaMembersOneBundlePerKey: a key in another bundle is refused, and the
// refusal leaves nothing behind (no partial members, no change row, no other
// edit from the same patch).
func TestAreaMembersOneBundlePerKey(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "amo-"+NewULID().String())
	userID := mustULID(t, u.ID)

	var one, two ulid.ULID
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		if one, e = tx.CreateArea(ctx, AreaRow{Name: "One", Presentation: AreaPresentationBundle,
			Members: bundleMembers(AreaMemberAddress, "shared@example.com")}); e != nil {
			return e
		}
		two, e = tx.CreateArea(ctx, AreaRow{Name: "Two", Presentation: AreaPresentationBundle})
		return e
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		before := areaState(t, ctx, tx)
		rename := "Two renamed"
		_, e := tx.UpdateArea(ctx, two, AreaPatch{Name: &rename, SetMembers: true,
			Members: bundleMembers(AreaMemberAddress, "fresh@example.com", "SHARED@example.com")})
		if !errors.Is(e, ErrAreaMemberTaken) {
			t.Fatalf("err = %v, want ErrAreaMemberTaken", e)
		}
		if areaState(t, ctx, tx) != before {
			t.Errorf("a refused patch appended a change row")
		}
		views, e := tx.GetAreas(ctx, []ulid.ULID{one, two})
		if e != nil {
			return e
		}
		for _, v := range views {
			switch v.ID {
			case two:
				if len(v.Members) != 0 || v.Name != "Two" {
					t.Errorf("refused patch left a partial edit on Two: name=%q members=%v", v.Name, v.Members)
				}
			case one:
				if len(v.Members) != 1 {
					t.Errorf("One lost its member: %v", v.Members)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// The database refuses it too, whatever the store does (a second writer).
	if _, err := h.super.Exec(ctx, `INSERT INTO app.area_members (user_id, area_id, key_kind, key) VALUES ($1,$2,'address','shared@example.com')`,
		u.ID, two.String()); err == nil {
		t.Errorf("area_members_once did not refuse a second bundle holding the same key")
	}
}

// TestAreaMembersGoWithTheArea: destroying a bundle removes its members.
func TestAreaMembersGoWithTheArea(t *testing.T) {
	h := newHarness(t)
	s := h.appStore()
	ctx := context.Background()
	u := seedUser(t, h.super, "amd-"+NewULID().String())
	userID := mustULID(t, u.ID)
	var id ulid.ULID
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var e error
		id, e = tx.CreateArea(ctx, AreaRow{Name: "Gone", Presentation: AreaPresentationBundle,
			Members: bundleMembers(AreaMemberAddress, "x@example.com")})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.area_members WHERE area_id = $1`, id.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count() != 1 {
		t.Fatalf("control: the bundle has %d members, want 1", count())
	}
	if err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		_, e := tx.DeleteArea(ctx, id)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if count() != 0 {
		t.Errorf("destroying the area left %d members behind", count())
	}
}

// TestRLSAreaMembers: another user's members are invisible, a write naming
// them lands nowhere, and with NO identity set nothing is visible or writable.
// Positive controls first, so an empty result cannot pass for isolation.
func TestRLSAreaMembers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := seedTwoUsers(t, h.super)
	s := h.appStore()

	keyOf := func(u fixtureUser) string { return u.Tag + "-member@example.net" }
	if err := s.UserTx(ctx, mustULID(t, a.ID), func(tx *UserTx) error {
		var own, theirs int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.area_members WHERE key = $1`, keyOf(a)).Scan(&own); err != nil {
			return err
		}
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.area_members WHERE key = $1`, keyOf(b)).Scan(&theirs); err != nil {
			return err
		}
		if own != 1 {
			t.Errorf("control: A sees %d of A's own members, want 1", own)
		}
		if theirs != 0 {
			t.Errorf("A sees %d of B's members", theirs)
		}
		// A deletion naming B's member removes nothing.
		tag, err := tx.tx.Exec(ctx, `DELETE FROM app.area_members WHERE key = $1`, keyOf(b))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			t.Errorf("A deleted %d of B's members", tag.RowsAffected())
		}
		// An insert claiming to be B's is refused by the policy's WITH CHECK.
		var bArea string
		if err := h.super.QueryRow(ctx, `SELECT area_id FROM app.area_members WHERE key = $1`, keyOf(b)).Scan(&bArea); err != nil {
			return err
		}
		if _, err := tx.tx.Exec(ctx, `SAVEPOINT forged`); err != nil {
			return err
		}
		_, ierr := tx.tx.Exec(ctx, `INSERT INTO app.area_members (user_id, area_id, key_kind, key) VALUES ($1,$2,'address','forged@example.net')`, b.ID, bArea)
		if ierr == nil {
			t.Errorf("A inserted a member as B")
		}
		_, _ = tx.tx.Exec(ctx, `ROLLBACK TO SAVEPOINT forged`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Through the API-facing reader too: B's area is not in A's list.
	if err := s.UserTx(ctx, mustULID(t, a.ID), func(tx *UserTx) error {
		views, err := tx.ListAreas(ctx)
		if err != nil {
			return err
		}
		var sawOwn bool
		for _, v := range views {
			for _, m := range v.Members {
				if m.Key == keyOf(b) {
					t.Errorf("A's Area view carries B's member")
				}
				if m.Key == keyOf(a) {
					sawOwn = true
				}
			}
		}
		if !sawOwn {
			t.Errorf("control: A's Area view does not carry A's member")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// No identity: no rows, and no writes.
	if err := s.SystemTx(ctx, func(tx *SystemTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.area_members`).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("with no identity set, %d members are visible", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The same count as the superuser proves the rows exist at all.
	var total int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.area_members WHERE key IN ($1, $2)`, keyOf(a), keyOf(b)).Scan(&total); err != nil || total != 2 {
		t.Errorf("control: the fixture has %d members (err %v), want 2", total, err)
	}
}

// TestNormalizeListKeyMatchesSQL: the Go normalizer and senderKeySQL's SQL give
// the same key for the same List-Id, so "bundle this list" from a client and the
// clean-up assistant's grouping mean the same list.
func TestNormalizeListKeyMatchesSQL(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	expr, err := senderKeySQL(SenderByList)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"<news.example.com>",
		"Weekly News <News.Example.COM>",
		"<announce@lists.example.org>",
		"plain.example.com",
		"  <*.lists.example.com>  ",
		"Name <a.example.com> trailing",
		"<a.example.com><b.example.com>",
		"",
		"<>",
		"..dots..",
	} {
		var sqlKey *string
		if err := h.super.QueryRow(ctx, `SELECT `+expr+` FROM (SELECT $1::text AS list_id) m`, raw).Scan(&sqlKey); err != nil {
			t.Fatalf("sql %q: %v", raw, err)
		}
		want := ""
		if sqlKey != nil {
			want = *sqlKey
		}
		if got := NormalizeListKey(raw); got != want {
			t.Errorf("NormalizeListKey(%q) = %q, SQL says %q", raw, got, want)
		}
	}
}
