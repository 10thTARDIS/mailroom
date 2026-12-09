// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// MESSAGES A SYNC COULD NOT INGEST (#228), against PostgreSQL: attempts count
// up and set a message aside at the limit, the gap check stops asking for a
// set-aside or dismissed message but keeps asking for a retrying one, Retry and
// Dismiss move only the account's own rows, and a successful ingest clears.

import (
	"context"
	"reflect"
	"testing"

	"github.com/oklog/ulid/v2"
)

func TestIngestFailuresLedger(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	u := seedUser(t, h.super, "ingfail-"+NewULID().String())
	st := h.appStore()
	user, acct, mbox := ulid.MustParse(u.ID), ulid.MustParse(u.AccountID), ulid.MustParse(u.MailboxID)
	const gen = int64(42)
	tx := func(fn func(tx *UserTx) error) {
		t.Helper()
		if err := st.UserTx(ctx, user, fn); err != nil {
			t.Fatal(err)
		}
	}
	record := func(uids ...int64) (aside []int64) {
		t.Helper()
		var failed []FailedUID
		for _, u := range uids {
			failed = append(failed, FailedUID{UID: u, Err: "store: create thread: refused\x00 by the database"})
		}
		tx(func(tx *UserTx) error {
			var err error
			aside, err = tx.RecordIngestFailures(ctx, acct, mbox, gen, failed)
			return err
		})
		return aside
	}
	gaps := func() []int64 {
		t.Helper()
		var out []int64
		tx(func(tx *UserTx) error {
			var err error
			out, err = tx.MissingUIDs(ctx, GapObservation{MailboxID: mbox, UIDValidity: gen,
				ObservedUIDs: []int64{10, 11, 12}, UIDBound: 100, Limit: 50})
			return err
		})
		return out
	}

	// Attempts 1 and 2: retrying, and still gaps (the gap check retries them).
	if a := record(10, 11); len(a) != 0 {
		t.Errorf("first attempt set aside %v", a)
	}
	if a := record(10); len(a) != 0 {
		t.Errorf("second attempt set aside %v", a)
	}
	if g := gaps(); !reflect.DeepEqual(g, []int64{10, 11, 12}) {
		t.Errorf("gaps while retrying = %v, want all three", g)
	}
	// Attempt 3: set aside, and no longer a gap.
	if a := record(10); !reflect.DeepEqual(a, []int64{10}) {
		t.Errorf("third attempt set aside %v, want [10]", a)
	}
	if g := gaps(); !reflect.DeepEqual(g, []int64{11, 12}) {
		t.Errorf("gaps after set aside = %v, want [11 12]", g)
	}
	// The stored error is clean text (no NUL: Postgres would refuse it).
	var stored string
	if err := h.super.QueryRow(ctx, `SELECT last_error FROM app.ingest_failures WHERE user_id = $1 AND uid = 10`,
		u.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "store: create thread: refused by the database" {
		t.Errorf("stored error = %q", stored)
	}

	// Health: counts and the list (current generation only).
	if _, err := h.super.Exec(ctx, `UPDATE app.mailboxes SET uidvalidity = $2 WHERE id = $1`, u.MailboxID, gen); err != nil {
		t.Fatal(err)
	}
	tx(func(tx *UserTx) error {
		retrying, aside, err := tx.IngestFailureCounts(ctx, acct)
		if err != nil {
			return err
		}
		if retrying != 1 || aside != 1 {
			t.Errorf("counts = %d retrying, %d set aside; want 1, 1", retrying, aside)
		}
		list, err := tx.IngestFailuresForAccount(ctx, acct, 10)
		if err != nil {
			return err
		}
		if len(list) != 2 || list[0].UID != 10 || list[0].State != IngestFailureSetAside || list[0].Attempts != 3 {
			t.Errorf("list = %+v, want uid 10 set aside first", list)
		}
		return nil
	})

	// Retry: back to retrying with no attempts, and a gap again.
	tx(func(tx *UserTx) error {
		n, err := tx.RetryIngestFailures(ctx, acct, []IngestFailureRef{{MailboxID: mbox, UIDValidity: gen, UID: 10}})
		if err == nil && n != 1 {
			t.Errorf("retry changed %d, want 1", n)
		}
		return err
	})
	if g := gaps(); !reflect.DeepEqual(g, []int64{10, 11, 12}) {
		t.Errorf("gaps after retry = %v", g)
	}
	// Dismiss all: nothing is a gap any more except the one never recorded.
	tx(func(tx *UserTx) error {
		n, err := tx.DismissIngestFailures(ctx, acct, nil)
		if err == nil && n != 3 { // 10, 11 and the fixture's own row
			t.Errorf("dismiss all changed %d, want 3", n)
		}
		return err
	})
	if g := gaps(); !reflect.DeepEqual(g, []int64{12}) {
		t.Errorf("gaps after dismiss = %v, want [12]", g)
	}
	// A dismissed message that fails again stays dismissed.
	for i := 0; i < 3; i++ {
		if a := record(11); len(a) != 0 {
			t.Errorf("a dismissed message was set aside again: %v", a)
		}
	}
	// A successful ingest clears the row.
	tx(func(tx *UserTx) error { return tx.ClearIngestFailures(ctx, mbox, gen, []int64{10, 11}) })
	tx(func(tx *UserTx) error {
		states, err := tx.IngestFailureStates(ctx, mbox, gen, 1, 100)
		if err == nil && len(states) != 0 {
			t.Errorf("after clear: %v", states)
		}
		return err
	})
}

// RLS: another user sees, counts and moves none of the rows.
func TestIngestFailuresIsolated(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := seedUser(t, h.super, "ingfail-a-"+NewULID().String())
	b := seedUser(t, h.super, "ingfail-b-"+NewULID().String())
	st := h.appStore()
	// The fixture gave B one set-aside row; A names B's account.
	if err := st.UserTx(ctx, ulid.MustParse(a.ID), func(tx *UserTx) error {
		bAcct := ulid.MustParse(b.AccountID)
		if r, s, err := tx.IngestFailureCounts(ctx, bAcct); err != nil || r+s != 0 {
			t.Errorf("A counted B's failures: %d %d %v", r, s, err)
		}
		if list, err := tx.IngestFailuresForAccount(ctx, bAcct, 10); err != nil || len(list) != 0 {
			t.Errorf("A listed B's failures: %v %v", list, err)
		}
		if n, err := tx.RetryIngestFailures(ctx, bAcct, nil); err != nil || n != 0 {
			t.Errorf("A retried %d of B's failures (%v)", n, err)
		}
		if n, err := tx.DismissIngestFailures(ctx, bAcct, nil); err != nil || n != 0 {
			t.Errorf("A dismissed %d of B's failures (%v)", n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := h.super.QueryRow(ctx, `SELECT state FROM app.ingest_failures WHERE user_id = $1`, b.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != IngestFailureSetAside {
		t.Errorf("B's row is now %q", state)
	}
}
