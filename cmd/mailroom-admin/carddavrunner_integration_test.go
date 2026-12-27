// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// The address book runner, on a clock the test moves.
func TestCarddavRunner(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	b.put("a.vcf", `"1"`, "FN:A", "EMAIL:a1@example.com")
	now := time.Now()
	runs := 0
	var fail error
	r := &addressbook.Runner{Store: b.f.h.store, Log: slog.New(slog.DiscardHandler),
		Open: func(context.Context, ulid.ULID, store.AddressBookAccount) (addressbook.Book, error) {
			return b.f.server, nil
		},
		Sync: func(ctx context.Context, u ulid.ULID, s addressbook.Book, book store.AddressBook) (addressbook.Report, error) {
			runs++
			if book.ID != b.book.ID {
				t.Errorf("synced %s, which is switched off", book.Href)
			}
			if fail != nil {
				return addressbook.Report{}, fail
			}
			return b.conn.Sync(ctx, b.f.h.store, u, s, book, book.MayRemove)
		}}
	accountRows := func() string {
		return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'AddressBookAccount'`)
	}
	// step moves the clock, passes once, and compares runs and what is recorded.
	step := func(name string, later time.Duration, wantRuns int, account, book string) {
		t.Helper()
		now = now.Add(later)
		runs = 0
		if err := r.Pass(ctx, b.f.uid, now); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		gotA := b.text(`SELECT concat_ws(' ', state, NULLIF(state_detail, '')) FROM app.address_book_accounts WHERE user_id = $1`)
		gotB := b.text(`SELECT concat_ws(' ', state, NULLIF(state_detail, '')) FROM app.address_books WHERE user_id = $1 AND id = $2`, b.book.ID.String())
		if runs != wantRuns || gotA != account || gotB != book {
			t.Errorf("%s: %d runs, account %q, address book %q\nwant %d, %q, %q", name, runs, gotA, gotB, wantRuns, account, book)
		}
	}
	const unreachable = "error the server could not be reached, or its answer could not be read"
	step("just switched on", 0, 1, "ok", "ok")
	step("not due", 14*time.Minute, 0, "ok", "ok")
	rows := accountRows()
	step("due", time.Minute, 1, "ok", "ok")
	if accountRows() != rows {
		t.Error("a quiet run logged a change to the account")
	}

	fail = errors.New("dial tcp 10.0.0.7:443: refused")
	step("one failure", 15*time.Minute, 1, "ok", "ok")
	step("waits", 14*time.Minute, 0, "ok", "ok")
	step("two failures", time.Minute, 1, "ok", "ok")
	step("waits longer", 29*time.Minute, 0, "ok", "ok")
	step("three: the user is told, without what the network said", time.Minute, 1, unreachable, "ok")
	for range 10 {
		now = now.Add(6 * time.Hour)
		_ = r.Pass(ctx, b.f.uid, now)
	}
	step("never longer than six hours", 6*time.Hour, 1, unreachable, "ok")
	fail = nil
	step("back", 6*time.Hour, 1, "ok", "ok")
	step("on schedule again", 15*time.Minute, 1, "ok", "ok")

	// Each of these waits for the user, and the server is left in peace.
	signIn := func() {
		t.Helper()
		if _, err := b.f.h.super.Exec(ctx, `UPDATE app.address_book_accounts SET state = 'ok', state_detail = '' WHERE user_id = $1`, b.f.uid.String()); err != nil {
			t.Fatal(err)
		}
	}
	fail = fmt.Errorf("sync: %w", carddav.ErrPassword)
	step("password refused", 15*time.Minute, 1, "needs_password", "ok")
	step("not tried again", 24*time.Hour, 0, "needs_password", "ok")
	signIn()
	fail = &carddav.HostError{Host: "books.example.net"}
	step("another host", 0, 1, "needs_host books.example.net", "ok")
	// The answer comes soon, and is acted on at once.
	step("not tried again", 5*time.Minute, 0, "needs_host books.example.net", "ok")
	signIn()

	// The address book's own trouble is not the account's.
	fail = carddav.ErrTooManyCards
	step("too many cards", 0, 1, "ok", "error "+addressbook.DetailTooMany)
	step("a long wait", 5*time.Hour, 0, "ok", "error "+addressbook.DetailTooMany)
	fail = nil
	step("fits again", time.Hour, 1, "ok", "ok")

	// Paused: nothing runs until the user answers.
	for i := range 30 {
		b.put(fmt.Sprintf("m%02d.vcf", i), `"1"`, fmt.Sprintf("FN:M%d", i))
	}
	step("more cards", 15*time.Minute, 1, "ok", "ok")
	for i := range 30 {
		b.del(fmt.Sprintf("m%02d.vcf", i))
	}
	step("many gone", 15*time.Minute, 1, "ok", "paused 30 of 31")
	step("still paused", 24*time.Hour, 0, "ok", "paused 30 of 31")

	// Looking again removes nothing.
	if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
		ok, err := tx.AllowAddressBookRemovals(ctx, b.book.ID, 0)
		if !ok {
			t.Error("not allowed to look again")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	step("looked again", 0, 1, "ok", "paused 30 of 31")

	// A yes counts for the number that was shown, and only once.
	allow := func(n int) (ok bool) {
		t.Helper()
		if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) (err error) {
			ok, err = tx.AllowAddressBookRemovals(ctx, b.book.ID, n)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if allow(3) || allow(29) {
		t.Error("agreed to a number that was not the one shown")
	}
	b.del("a.vcf")
	if !allow(30) || allow(30) {
		t.Error("the yes was refused, or counted twice")
	}
	step("one more is gone since", 0, 1, "ok", "paused 31 of 31")
	if !allow(31) {
		t.Error("the second yes was refused")
	}
	step("all removed", 0, 1, "ok", "ok")
	if got := b.text(`SELECT count(*)::text FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2 AND state <> 'removed'`, b.book.ID.String()); got != "0" {
		t.Errorf("%s cards left", got)
	}
}

// A failure with the old password says nothing about the one the user has just
// given.
func TestAddressBookAccountStateStale(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	was := b.text(`SELECT state FROM app.address_book_accounts WHERE user_id = $1`)
	for _, step := range []struct{ used, want string }{{"old", was}, {"x", store.AddressBookAccountNeedsPassword}} {
		if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
			return tx.SetAddressBookAccountState(ctx, b.f.acct.ID, []byte(step.used), store.AddressBookAccountNeedsPassword, "")
		}); err != nil {
			t.Fatal(err)
		}
		if got := b.text(`SELECT state FROM app.address_book_accounts WHERE user_id = $1`); got != step.want {
			t.Errorf("a failure with the password %q: %s, want %s", step.used, got, step.want)
		}
	}
}

func TestCarddavDisconnect(t *testing.T) {
	for _, remove := range []bool{false, true} {
		b := newCarddavBook(t)
		ctx := context.Background()
		b.put("a.vcf", `"1"`, "FN:Ada L.", "EMAIL:ada@example.com", "TEL:1") // saved by the user
		b.put("d.vcf", `"1"`, "FN:Dee D.", "EMAIL:dee@example.com", "TEL:2") // known from mail, not saved
		b.put("n.vcf", `"1"`, "FN:Nan", "EMAIL:nan@example.com")             // made by the import
		b.want("first", "same 0 changed 0 moved 0 removed 0 rows 3")
		if _, err := b.f.h.super.Exec(ctx, `INSERT INTO app.contact_details (id, user_id, contact_id, kind, value, position)
			SELECT $2, user_id, contact_id, 'phone', '999', 9 FROM app.contact_addresses WHERE user_id = $1 AND address = 'dee@example.com'`,
			b.f.uid.String(), store.NewULID().String()); err != nil {
			t.Fatal(err)
		}
		// Nan has a card in another account too, which keeps her saved.
		other, book := store.NewULID(), ""
		if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
			return tx.CreateAddressBookAccount(ctx, store.AddressBookAccount{ID: other, ServerURL: "https://two.example.com/", Username: "ada",
				CredentialsCT: []byte("x"), CredentialsDEK: store.NewULID()}, "two", []store.FoundAddressBook{{Href: "https://two.example.com/b/"}})
		}); err != nil {
			t.Fatal(err)
		}
		book = b.text(`SELECT id FROM app.address_books WHERE user_id = $1 AND account_id = $2`, other.String())
		if _, err := b.f.h.super.Exec(ctx, `INSERT INTO app.address_book_cards (id, user_id, book_id, contact_id, href, raw_ct, raw_dek, state, contact_was_saved)
			SELECT $2, user_id, $3, contact_id, 'x', 'x', $2, 'linked', true FROM app.contact_addresses WHERE user_id = $1 AND address = 'nan@example.com'`,
			b.f.uid.String(), store.NewULID().String(), book); err != nil {
			t.Fatal(err)
		}
		const rows = `SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact'`
		before := b.text(rows)
		linked := b.text(`SELECT count(DISTINCT c.contact_id)::text FROM app.address_book_cards c JOIN app.address_books k ON k.id = c.book_id
			WHERE c.user_id = $1 AND k.account_id = $2 AND c.contact_id IS NOT NULL`, b.f.acct.ID.String())
		if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
			found, err := tx.DeleteAddressBookAccount(ctx, b.f.acct.ID, remove)
			if !found {
				t.Error("no such account")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"ada@example.com": "Ada|saved|ada@example.com ada@work.example|1",
			"dee@example.com": "Dee D.|saved|dee@example.com|2 999", "nan@example.com": "Nan|saved|nan@example.com"}
		wantRows := linked // each one loses an address book
		if linked < "3" {
			t.Errorf("%s linked contacts, want Ada, Dee and Nan at least", linked)
		}
		if remove {
			want["ada@example.com"] = "Ada|saved|ada@example.com ada@work.example"
			want["dee@example.com"] = "Dee D.|unsaved|dee@example.com|999"
			wantRows = "2"
		}
		for address, w := range want {
			if got := b.person(address); got != w {
				t.Errorf("remove %v, %s: %q, want %q", remove, address, got, w)
			}
		}
		if got := b.text(`SELECT (count(*) - $2::int)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact'`, before); got != wantRows {
			t.Errorf("remove %v: %s Contact change rows, want %s", remove, got, wantRows)
		}
		if got := b.text(`SELECT concat_ws(' ', (SELECT count(*) FROM app.address_book_cards WHERE user_id = $1), (SELECT contact_was_saved FROM app.address_book_cards WHERE user_id = $1 AND href = 'x'))`); got != map[bool]string{false: "1 t", true: "1 f"}[remove] {
			t.Errorf("remove %v: cards %s", remove, got)
		}
	}
}

// A card deleted on the server is kept for 30 days and no longer, also while the
// account waits for a password. Cards that are not deleted stay.
func TestCarddavForgetsDeletedCards(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	for _, n := range []string{"kept", "old", "recent"} {
		b.put(n+".vcf", `"1"`, "FN:"+n, "EMAIL:"+n+"@example.com")
	}
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 3")
	b.del("old.vcf")
	b.del("recent.vcf")
	b.want("deleted", "same 1 changed 0 moved 0 removed 2 rows 2")

	now := time.Now()
	const day = 24 * time.Hour
	exec := func(sql string, args ...any) {
		t.Helper()
		tag, err := b.f.h.super.Exec(ctx, sql, args...)
		if err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("%d rows, %v", tag.RowsAffected(), err)
		}
	}
	for name, at := range map[string]time.Time{"old": now.Add(-30*day - time.Minute), "recent": now.Add(-30*day + 90*time.Minute)} {
		exec(`UPDATE app.address_book_cards SET removed_at = $3 WHERE user_id = $1 AND href LIKE '%/' || $2 || '.vcf'`, b.f.uid.String(), name, at)
	}
	exec(`UPDATE app.address_book_accounts SET state = 'needs_password' WHERE user_id = $1`, b.f.uid.String())

	// Another user's old card is not this runner's to clear.
	other := newCarddavBook(t)
	other.put("theirs.vcf", `"1"`, "FN:T", "EMAIL:theirs@example.com")
	other.want("theirs", "same 0 changed 0 moved 0 removed 0 rows 1")
	other.del("theirs.vcf")
	other.want("theirs deleted", "same 0 changed 0 moved 0 removed 1 rows 1")
	exec(`UPDATE app.address_book_cards SET removed_at = $2 WHERE user_id = $1 AND state = 'removed'`, other.f.uid.String(), now.Add(-90*day))

	const cards = `SELECT COALESCE(string_agg(substring(href from '[^/]+$'), ' ' ORDER BY href), '') FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2`
	const rows = `SELECT count(*)::text FROM app.change_log WHERE user_id = $1`
	logged := b.text(rows)
	r := &addressbook.Runner{Store: b.f.h.store, Log: slog.New(slog.DiscardHandler)}
	for _, step := range []struct {
		later time.Duration
		want  string
	}{
		{0, "kept.vcf recent.vcf"},
		{time.Hour, "kept.vcf recent.vcf"},
		{2 * time.Hour, "kept.vcf"},
		{90 * day, "kept.vcf"},
	} {
		if err := r.Pass(ctx, b.f.uid, now.Add(step.later)); err != nil {
			t.Fatal(err)
		}
		if got := b.text(cards, b.book.ID.String()); got != step.want {
			t.Errorf("after %s: %q, want %q", step.later, got, step.want)
		}
	}
	if got := b.text(rows); got != logged {
		t.Errorf("clearing logged changes: %s, was %s", got, logged)
	}
	if got := other.text(cards, other.book.ID.String()); got != "theirs.vcf" {
		t.Errorf("another user's cards: %q", got)
	}
}
