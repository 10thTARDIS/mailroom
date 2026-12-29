// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/oklog/ulid/v2"
)

// The size is measured once and then built upon (#598), and near the limit it is
// measured every time.
func TestStorageRoom(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	s := h.appStore()
	ua, ub := seedTwoUsers(t, h.super)
	a, b := mustULID(t, ua.ID), mustULID(t, ub.ID)
	start := map[ulid.ULID]int64{a: quotaUsed(t, ctx, s, a), b: quotaUsed(t, ctx, s, b)}
	const gib = int64(1) << 30
	n := 0
	// Behind the gauge's back, as another process would.
	seed := func(user ulid.ULID, size int64) {
		t.Helper()
		n++
		sum := sha256.Sum256([]byte(fmt.Sprint(user, n)))
		if _, err := h.super.Exec(ctx, `INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id)
			VALUES ($1, $2, $3, $3, $4)`, user.String(), sum[:], size, NewULID().String()); err != nil {
			t.Fatal(err)
		}
	}
	room := func(what string, user ulid.ULID, delta, wantUsed int64, want bool) {
		t.Helper()
		if err := s.UserTx(ctx, user, func(tx *UserTx) error {
			lim, used, fits, err := tx.StorageRoom(ctx, delta)
			if lim > 0 {
				used -= start[user]
			}
			if err == nil && (used != wantUsed || fits != want) {
				t.Errorf("%s: used %d, fits %v; want %d, %v", what, used, fits, wantUsed, want)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	limit := func(user ulid.ULID, to int64) {
		t.Helper()
		if _, err := h.super.Exec(ctx, `UPDATE app.users SET quota_storage_bytes = $2 WHERE id = $1`, user.String(), to); err != nil {
			t.Fatal(err)
		}
	}
	limit(a, start[a]+10*gib)
	limit(b, start[b]+10*gib)
	seed(a, 100)
	room("measured", a, 5, 100, true)
	seed(a, 1000)
	room("not measured again", a, 5, 105, true)
	room("somebody else has a size of their own", b, 5, 0, true)
	room("near the limit it is measured", a, 9*gib, 1100, true)
	seed(a, 9*gib)
	room("and refused when it does not fit", a, gib, 9*gib+1100, false)
	limit(a, start[a]+9*gib+1200)
	room("a lower limit counts at once", a, 101, 9*gib+1100, false)
	room("the last byte", a, 100, 9*gib+1100, true)
	limit(a, 0)
	room("no limit", a, 100*gib, 0, true)
}
