// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/serverfilter"
)

func sampleFilters(mailbox ulid.ULID) []serverfilter.Filter {
	return []serverfilter.Filter{
		{
			ID: NewULID(), Name: "News", Enabled: true, Match: serverfilter.MatchAll,
			Conditions: []serverfilter.Condition{
				{Field: serverfilter.FieldFrom, Op: serverfilter.OpEndsWith, Value: "@news.example.com"},
				{Field: serverfilter.FieldHeader, Header: "X-Mailer", Op: serverfilter.OpContains, Value: "bulk"},
			},
			Actions: []serverfilter.Action{
				{Kind: serverfilter.ActionMove, MailboxID: mailbox, FolderName: "News"},
				{Kind: serverfilter.ActionMarkRead},
				{Kind: serverfilter.ActionStop},
			},
		},
		{
			ID: NewULID(), Name: "", Enabled: false, Match: serverfilter.MatchAny,
			Conditions: []serverfilter.Condition{{Field: serverfilter.FieldSubject, Op: serverfilter.OpIs, Value: "hello"}},
			Actions:    []serverfilter.Action{{Kind: serverfilter.ActionFlag}},
		},
	}
}

func seedSFMailbox(t *testing.T, h *harness, u fixtureUser, name string) ulid.ULID {
	t.Helper()
	id := NewULID()
	if _, err := h.super.Exec(context.Background(),
		`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name) VALUES ($1, $2, $3, $4, $4)`,
		id.String(), u.ID, u.AccountID, name); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestServerFiltersRoundTripAndChangeRows: the list comes back exactly as
// saved and in order; the first save is one `created`, a change one `updated`,
// an identical save appends nothing; the whole save is atomic with its change
// row.
func TestServerFiltersRoundTripAndChangeRows(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := seedUser(t, h.super, "sf-a-"+NewULID().String())
	st := NewFromPool(h.app)
	uid, acct := ulid.MustParse(u.ID), ulid.MustParse(u.AccountID)
	// The fixture seeds one of each; start from a clean slate.
	for _, q := range []string{`DELETE FROM app.server_filters WHERE user_id = $1`, `DELETE FROM app.server_script WHERE user_id = $1`} {
		if _, err := h.super.Exec(ctx, q, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	mb := seedSFMailbox(t, h, u, "News")
	want := sampleFilters(mb)

	save := func(fs *[]serverfilter.Filter, sc *ServerScript) bool {
		var changed bool
		if err := st.UserTx(ctx, uid, func(tx *UserTx) error {
			var e error
			changed, e = tx.SaveServerFilters(ctx, acct, fs, sc)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	ops := func() []string {
		rows, err := h.super.Query(ctx, `SELECT op::text FROM app.change_log WHERE user_id = $1 AND object_type = 'ServerFilters' ORDER BY seq`, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			out = append(out, s)
		}
		return out
	}
	read := func() []serverfilter.Filter {
		var got []serverfilter.Filter
		if err := st.UserTx(ctx, uid, func(tx *UserTx) error {
			var e error
			got, e = tx.ListServerFilters(ctx, acct)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// A default state of a never-stored script is not worth a row or a change.
	def := DefaultServerScript(acct)
	if save(nil, &def) || len(ops()) != 0 {
		t.Fatal("saving the default script state wrote something")
	}

	if !save(&want, nil) {
		t.Fatal("first save reported no change")
	}
	if got := read(); !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
	if save(&want, nil) {
		t.Fatal("identical save reported a change")
	}
	// Reordering is a change, and the order is what comes back.
	rev := []serverfilter.Filter{want[1], want[0]}
	if !save(&rev, nil) {
		t.Fatal("reorder reported no change")
	}
	if got := read(); !reflect.DeepEqual(got, rev) {
		t.Fatalf("order not kept:\n got %+v\nwant %+v", got, rev)
	}
	// The script's state alone is a change of the same object.
	sc := DefaultServerScript(acct)
	sc.ServerState, sc.InstalledSHA256 = "active", make([]byte, 32)
	if !save(nil, &sc) {
		t.Fatal("script state reported no change")
	}
	if got := ops(); !reflect.DeepEqual(got, []string{"created", "updated", "updated"}) {
		t.Fatalf("change rows = %v", got)
	}
	// Emptying the list removes every row of it, children included.
	empty := []serverfilter.Filter{}
	if !save(&empty, nil) {
		t.Fatal("emptying reported no change")
	}
	for _, tbl := range []string{"server_filters", "server_filter_conditions", "server_filter_actions"} {
		var n int
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.`+tbl+` WHERE user_id = $1`, u.ID).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still has %d rows (%v)", tbl, n, err)
		}
	}
}

// TestServerFiltersAreIsolated is the negative test: user B can neither read
// nor write user A's filters or script state, and the attempt appends nothing.
func TestServerFiltersAreIsolated(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := seedUser(t, h.super, "sf-iso-a-"+NewULID().String())
	b := seedUser(t, h.super, "sf-iso-b-"+NewULID().String())
	st := NewFromPool(h.app)
	aID, bID := ulid.MustParse(a.ID), ulid.MustParse(b.ID)
	aAcct, bAcct := ulid.MustParse(a.AccountID), ulid.MustParse(b.AccountID)

	// Positive control: A sees the row the fixture seeded for A, so "B sees
	// nothing" below cannot be vacuous.
	var own []serverfilter.Filter
	if err := st.UserTx(ctx, aID, func(tx *UserTx) error {
		var e error
		own, e = tx.ListServerFilters(ctx, aAcct)
		return e
	}); err != nil || len(own) != 1 {
		t.Fatalf("A's own filters: %d, %v", len(own), err)
	}

	err := st.UserTx(ctx, bID, func(tx *UserTx) error {
		_, e := tx.ListServerFilters(ctx, aAcct)
		return e
	})
	if !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("B listing A's account: %v", err)
	}
	var all map[ulid.ULID][]serverfilter.Filter
	if err := st.UserTx(ctx, bID, func(tx *UserTx) error {
		var e error
		all, e = tx.ListAllServerFilters(ctx)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if _, leaked := all[aAcct]; leaked || len(all[bAcct]) != 1 {
		t.Fatalf("B's list-all: %v", all)
	}
	hijack := []serverfilter.Filter{sampleFilters(NewULID())[1]}
	err = st.UserTx(ctx, bID, func(tx *UserTx) error {
		_, e := tx.SaveServerFilters(ctx, aAcct, &hijack, nil)
		return e
	})
	if !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("B writing A's account: %v", err)
	}
	var n, changes int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.server_filters WHERE account_id = $1`, a.AccountID).Scan(&n)
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_type = 'ServerFilters'`, b.ID).Scan(&changes)
	if n != 1 || changes != 0 {
		t.Fatalf("A's filter rows %d (want 1), B's change rows %d (want 0)", n, changes)
	}
	// And the fail-closed floor: no identity, no rows (the generic suite covers
	// this too; here for the script table specifically).
	var seen int
	if err := h.app.QueryRow(ctx, `SELECT count(*) FROM app.server_script`).Scan(&seen); err != nil || seen != 0 {
		t.Fatalf("no identity saw %d server_script rows (%v)", seen, err)
	}
}

// TestServerFilterConstraints: the database refuses what the model never
// produces, so a store bug cannot write a discard, a headerless header test or a
// move with no folder.
func TestServerFilterConstraints(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := seedUser(t, h.super, "sf-c-"+NewULID().String())
	fid := NewULID().String()
	if _, err := h.super.Exec(ctx, `INSERT INTO app.server_filters (user_id, id, account_id, position) VALUES ($1, $2, $3, 5)`, u.ID, fid, u.AccountID); err != nil {
		t.Fatal(err)
	}
	for name, q := range map[string]string{
		"discard action":          `INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind) VALUES ($1, $2, 1, 'discard')`,
		"redirect action":         `INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind) VALUES ($1, $2, 1, 'redirect')`,
		"move without folder":     `INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind) VALUES ($1, $2, 1, 'move')`,
		"flag with a folder":      `INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind, mailbox_id) VALUES ($1, $2, 1, 'flag', '` + NewULID().String() + `')`,
		"header test, no name":    `INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, op, value) VALUES ($1, $2, 1, 'header', 'is', 'x')`,
		"named, not a header":     `INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, header_name, op, value) VALUES ($1, $2, 1, 'from', 'X-A', 'is', 'x')`,
		"unknown comparison":      `INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, op, value) VALUES ($1, $2, 1, 'from', 'regex', 'x')`,
		"empty value":             `INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, op, value) VALUES ($1, $2, 1, 'from', 'is', '')`,
		"eleventh condition":      `INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, op, value) VALUES ($1, $2, 10, 'from', 'is', 'x')`,
		"orphan (no such filter)": `INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind) VALUES ($1, '` + NewULID().String() + `', 0, 'stop')`,
	} {
		if _, err := h.super.Exec(ctx, q, u.ID, fid); err == nil {
			t.Errorf("%s: the database accepted it", name)
		}
	}
}
