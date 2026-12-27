// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// MOVING EXISTING MAIL INTO A BUNDLE (ADR-065 section 3): the report first and
// writing nothing, then the apply with the count the report gave, one Email
// change row per message that really changed and none for a no-op, and mail the
// user filed elsewhere left alone.
//
// PROBES: delete the `step.Outcome != AreaFilingMove` guard in ApplyBundleMove
// and the user-filed message is moved (TestBundleMoveReportsThenApplies fails on
// the contested message); delete the `plan.Move != expectMove` check and the
// stale-count case stops being refused.

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"
)

func bundleMoveArea(t *testing.T, ctx context.Context, st *Store, user ulid.ULID, row AreaRow) AreaView {
	t.Helper()
	var out AreaView
	if err := st.UserTx(ctx, user, func(tx *UserTx) error {
		id, err := tx.CreateArea(ctx, row)
		if err != nil {
			return err
		}
		vs, err := tx.GetAreas(ctx, []ulid.ULID{id})
		if err != nil {
			return err
		}
		out = vs[0]
		return nil
	}); err != nil {
		t.Fatalf("create area %s: %v", row.Name, err)
	}
	return out
}

func TestBundleMoveReportsThenApplies(t *testing.T) {
	h := newHarness(t)
	st := h.appStore()
	ctx := context.Background()
	user := seedStatUser(t, h)

	shop := bundleMoveArea(t, ctx, st, user, AreaRow{Name: "Shopping", Position: 10, Presentation: AreaPresentationBundle})
	other := bundleMoveArea(t, ctx, st, user, AreaRow{Name: "Elsewhere", Position: 11})
	ids := seedStatMsgs(t, h, user, []statMsg{
		{from: "shop@example.com", daysOld: 1},                // 0: moves
		{from: "shop@example.com", daysOld: 2},                // 1: moves
		{from: "shop@example.com", daysOld: 3},                // 2: the user filed it in Elsewhere
		{from: "shop@example.com", daysOld: 4},                // 3: the desk filed it in Elsewhere: swapped
		{from: "friend@example.com", daysOld: 1},              // 4: not the member
		{from: "shop@example.com", daysOld: 5, trashed: true}, // 5: in Trash, not counted
	})
	label := func(msg ulid.ULID, a AreaView, by string) {
		t.Helper()
		if _, err := h.super.Exec(ctx, `INSERT INTO app.message_labels (user_id, message_id, label_id, applied_by)
			VALUES ($1,$2,$3,$4)`, user.String(), msg.String(), a.LabelID.String(), by); err != nil {
			t.Fatal(err)
		}
	}
	label(ids[2], other, LabelByUser)
	label(ids[3], other, LabelByDesk)

	member := AreaMember{Kind: AreaMemberAddress, Key: "shop@example.com"}
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	emailRows := func() int {
		return count(`SELECT count(*) FROM app.change_log WHERE user_id=$1 AND object_type='Email'`, user.String())
	}
	labelRows := func() int {
		return count(`SELECT count(*) FROM app.message_labels WHERE user_id=$1`, user.String())
	}

	// 1. THE REPORT, before the key is even a member, and it writes nothing.
	emailBefore, labelsBefore := emailRows(), labelRows()
	var plan BundleMovePlan
	if err := st.UserTx(ctx, user, func(tx *UserTx) (e error) {
		plan, e = tx.PlanBundleMove(ctx, shop.ID, member)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if plan.Total != 4 || plan.Considered != 4 || plan.Capped {
		t.Errorf("total/considered/capped = %d/%d/%v, want 4/4/false (the trashed message is not counted)", plan.Total, plan.Considered, plan.Capped)
	}
	if plan.Move != 3 || plan.ContestedByUser != 1 || plan.AlreadyThere != 0 || plan.ContestedByRule != 0 || plan.ContestedOther != 0 {
		t.Errorf("plan = move %d, alreadyThere %d, byUser %d, byRule %d, other %d; want 3, 0, 1, 0, 0",
			plan.Move, plan.AlreadyThere, plan.ContestedByUser, plan.ContestedByRule, plan.ContestedOther)
	}
	if emailRows() != emailBefore || labelRows() != labelsBefore {
		t.Fatalf("the report wrote: Email rows %d -> %d, labels %d -> %d", emailBefore, emailRows(), labelsBefore, labelRows())
	}

	// 2. Apply is refused for a key that is not a member yet, and writes nothing.
	err := st.UserTx(ctx, user, func(tx *UserTx) error {
		_, e := tx.ApplyBundleMove(ctx, shop.ID, member, 3)
		return e
	})
	if !errors.Is(err, ErrBundleMemberMissing) {
		t.Fatalf("apply for a non-member: err = %v, want ErrBundleMemberMissing", err)
	}
	// Add the member (the user's choice), then ask again.
	if err := st.UserTx(ctx, user, func(tx *UserTx) error {
		_, e := tx.UpdateArea(ctx, shop.ID, AreaPatch{SetMembers: true, Members: []AreaMember{member}})
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// 3. A stale count is refused and nothing moves.
	emailBefore, labelsBefore = emailRows(), labelRows()
	err = st.UserTx(ctx, user, func(tx *UserTx) error {
		_, e := tx.ApplyBundleMove(ctx, shop.ID, member, 4)
		return e
	})
	if !errors.Is(err, ErrBundleMoveCountChanged) {
		t.Fatalf("apply with a stale count: err = %v, want ErrBundleMoveCountChanged", err)
	}
	if emailRows() != emailBefore || labelRows() != labelsBefore {
		t.Fatalf("a refused apply wrote something")
	}

	// 4. The apply with the reported count: one Email change per message that changed.
	emailBefore = emailRows()
	var res BundleMoveResult
	if err := st.UserTx(ctx, user, func(tx *UserTx) (e error) {
		res, e = tx.ApplyBundleMove(ctx, shop.ID, member, 3)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if res.Moved != 3 || res.AlreadyDone != 0 {
		t.Errorf("moved/alreadyDone = %d/%d, want 3/0", res.Moved, res.AlreadyDone)
	}
	if got := emailRows() - emailBefore; got != 3 {
		t.Errorf("Email change rows = %d, want 3 (one per message that changed)", got)
	}
	areaOf := func(msg ulid.ULID) (stored string, resolved *ulid.ULID) {
		t.Helper()
		if err := h.super.QueryRow(ctx, `SELECT COALESCE(area_id::text,'') FROM app.messages WHERE id=$1`, msg.String()).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if err := st.UserTx(ctx, user, func(tx *UserTx) error {
			r, e := tx.ResolveAreas(ctx, []ulid.ULID{msg})
			resolved = r[msg].AreaID
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return stored, resolved
	}
	for _, i := range []int{0, 1, 3} {
		stored, resolved := areaOf(ids[i])
		if resolved == nil || *resolved != shop.ID || stored != shop.ID.String() {
			t.Errorf("message %d: resolved %v, stored %q, want the bundle %s", i, resolved, stored, shop.ID)
		}
	}
	for _, i := range []int{0, 1, 3} {
		if n := count(`SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2 AND applied_by='bundle'`, ids[i].String(), shop.LabelID.String()); n != 1 {
			t.Errorf("message %d: bundle label applied_by 'bundle' rows = %d, want 1", i, n)
		}
	}
	// The desk's old label on message 3 was swapped out, not stacked.
	if n := count(`SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2`, ids[3].String(), other.LabelID.String()); n != 0 {
		t.Errorf("message 3 still carries the old area's label (%d)", n)
	}
	// The user's own filing stays where they put it, and gets no bundle label.
	if n := count(`SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2 AND applied_by='user'`, ids[2].String(), other.LabelID.String()); n != 1 {
		t.Errorf("the user-filed message lost its label (%d)", n)
	}
	if n := count(`SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2`, ids[2].String(), shop.LabelID.String()); n != 0 {
		t.Errorf("the user-filed message got the bundle label (%d)", n)
	}
	// Mail that is not the member's, and the trashed one, are untouched.
	for _, i := range []int{4, 5} {
		if n := count(`SELECT count(*) FROM app.message_labels WHERE message_id=$1 AND label_id=$2`, ids[i].String(), shop.LabelID.String()); n != 0 {
			t.Errorf("message %d carries the bundle label (%d), want 0", i, n)
		}
	}

	// 5. A second apply is a no-op: nothing moves and NO change row is appended.
	emailBefore = emailRows()
	if err := st.UserTx(ctx, user, func(tx *UserTx) (e error) {
		res, e = tx.ApplyBundleMove(ctx, shop.ID, member, 0)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if res.Moved != 0 || res.Plan.AlreadyThere != 3 {
		t.Errorf("second apply: moved %d, alreadyThere %d, want 0 and 3", res.Moved, res.Plan.AlreadyThere)
	}
	if got := emailRows() - emailBefore; got != 0 {
		t.Errorf("a no-op apply appended %d Email change rows, want 0", got)
	}
}

// An address does not take mail whose LIST belongs to another bundle: at ingest
// the list key wins, and the move must not undo that precedence. The control is
// the same address's mail without that list, which is counted.
func TestBundleMoveAddressLeavesAnotherBundlesListAlone(t *testing.T) {
	h := newHarness(t)
	st := h.appStore()
	ctx := context.Background()
	user := seedStatUser(t, h)

	byAddr := bundleMoveArea(t, ctx, st, user, AreaRow{Name: "By address", Position: 10, Presentation: AreaPresentationBundle})
	bundleMoveArea(t, ctx, st, user, AreaRow{Name: "By list", Position: 11, Presentation: AreaPresentationBundle,
		Members: []AreaMember{{Kind: AreaMemberList, Key: "news.example.com"}}})
	seedStatMsgs(t, h, user, []statMsg{
		{from: "shop@example.com", daysOld: 1, listID: "Store <news.example.com>"},
		{from: "shop@example.com", daysOld: 2},
	})

	var plan BundleMovePlan
	if err := st.UserTx(ctx, user, func(tx *UserTx) (e error) {
		plan, e = tx.PlanBundleMove(ctx, byAddr.ID, AreaMember{Kind: AreaMemberAddress, Key: "shop@example.com"})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if plan.Total != 1 || plan.Move != 1 {
		t.Errorf("address plan total/move = %d/%d, want 1/1 (the list-keyed message belongs to the list's bundle)", plan.Total, plan.Move)
	}
	// And the list member sees exactly the list's mail.
	list := bundleMoveArea(t, ctx, st, user, AreaRow{Name: "Another list bundle", Position: 12, Presentation: AreaPresentationBundle})
	if err := st.UserTx(ctx, user, func(tx *UserTx) (e error) {
		plan, e = tx.PlanBundleMove(ctx, list.ID, AreaMember{Kind: AreaMemberList, Key: "<News.Example.com>"})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if plan.Total != 1 {
		t.Errorf("list plan total = %d, want 1", plan.Total)
	}
}

// A plan is refused for an area that is not a bundle and for one that is not the caller's.
func TestBundleMoveRefusals(t *testing.T) {
	h := newHarness(t)
	st := h.appStore()
	ctx := context.Background()
	a, b := seedStatUser(t, h), seedStatUser(t, h)
	plain := bundleMoveArea(t, ctx, st, a, AreaRow{Name: "Plain", Position: 10})
	bundleB := bundleMoveArea(t, ctx, st, b, AreaRow{Name: "B's bundle", Position: 10, Presentation: AreaPresentationBundle})
	m := AreaMember{Kind: AreaMemberAddress, Key: "shop@example.com"}
	plan := func(area ulid.ULID) error {
		return st.UserTx(ctx, a, func(tx *UserTx) error { _, e := tx.PlanBundleMove(ctx, area, m); return e })
	}
	if err := plan(plain.ID); !errors.Is(err, ErrAreaNotBundle) {
		t.Errorf("a list area: err = %v, want ErrAreaNotBundle", err)
	}
	if err := plan(bundleB.ID); !errors.Is(err, ErrAreaNotFound) {
		t.Errorf("another user's bundle: err = %v, want ErrAreaNotFound", err)
	}
}
