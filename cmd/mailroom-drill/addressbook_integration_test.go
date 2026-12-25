// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"mailroom/internal/store"
)

// What seed stores, verify opens, and each way it can fail to is noticed.
func TestDrillAddressBook(t *testing.T) {
	superURL, appURL := os.Getenv("MAILROOM_TEST_SUPER_URL"), os.Getenv("MAILROOM_TEST_APP_URL")
	if superURL == "" || appURL == "" {
		t.Skip("integration database not configured: run via scripts/integration-test.sh")
	}
	ctx := context.Background()
	pool := func(url string) *pgxpool.Pool {
		p, err := pgxpool.New(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	super := pool(superURL)
	d := &deps{store: store.NewFromPool(pool(appURL)), master: bytes.Repeat([]byte{7}, 32)}
	subject := "drill-" + store.NewULID().String()
	user, err := d.store.ProvisionUser(ctx, subject, strings.ToLower(subject)+"@example.com")
	if err != nil {
		t.Fatal(err)
	}
	check := func(step string, d *deps, expected bool, want string) {
		t.Helper()
		err := openAddressBooks(ctx, d, user, expected)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", step, err, want)
		}
	}
	damage := func(sql string) {
		t.Helper()
		if tag, err := super.Exec(ctx, sql, user.String()); err != nil || tag.RowsAffected() != 1 {
			t.Fatalf("%d rows, %v", tag.RowsAffected(), err)
		}
	}

	check("a user without address books", d, false, "")
	check("the same, in the fixture", d, true, "0 account(s), a card: false")
	if err := seedAddressBook(ctx, d, user); err != nil {
		t.Fatal(err)
	}
	check("seeded", d, true, "")
	check("another master key", &deps{store: d.store, master: bytes.Repeat([]byte{8}, 32)}, true, "the password of account")
	damage(`UPDATE app.address_book_cards SET raw_ct = set_byte(raw_ct, 40, get_byte(raw_ct, 40) # 1) WHERE user_id = $1`)
	check("a damaged card", d, true, "restored but will not open")
	damage(`DELETE FROM app.address_book_cards WHERE user_id = $1`)
	check("the card is missing", d, true, "a card: false")
	check("an address book that has no cards yet", d, false, "")
}
