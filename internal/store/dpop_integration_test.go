// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// The DPoP replay cache and the device's key at the store (migration 00112,
// ADR-062): a jti is new once per user and key, it is atomic, another user cannot
// see or burn it, and the sweep deletes only expired rows.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDPoPProofRecordIsOncePerUserAndKey(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := seedTwoUsers(t, h.super)
	s := h.appStore()
	au, bu := mustULID(t, a.ID), mustULID(t, b.ID)
	jkt1, jkt2 := strings.Repeat("a", 43), strings.Repeat("b", 43)
	exp := time.Now().Add(5 * time.Minute)

	if fresh, err := s.RecordDPoPProof(ctx, au, jkt1, "jti-1", exp); err != nil || !fresh {
		t.Fatalf("first use: %v %v", fresh, err)
	}
	if fresh, _ := s.RecordDPoPProof(ctx, au, jkt1, "jti-1", exp); fresh {
		t.Error("the same jti for the same key was new twice")
	}
	if fresh, _ := s.RecordDPoPProof(ctx, au, jkt2, "jti-1", exp); !fresh {
		t.Error("the same jti under another key was refused")
	}
	// Another user presenting the same (key, jti) neither sees nor burns A's row.
	if fresh, _ := s.RecordDPoPProof(ctx, bu, jkt1, "jti-1", exp); !fresh {
		t.Error("user B's identical (key, jti) was refused because of user A's row")
	}
	// Two concurrent first uses: exactly one wins.
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if fresh, err := s.RecordDPoPProof(ctx, au, jkt1, "jti-race", exp); err == nil && fresh {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Errorf("concurrent first uses of one jti: %d won, want exactly 1", wins.Load())
	}
	// The rows are there (read as the superuser, which RLS does not bind).
	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.dpop_proofs`).Scan(&n); err != nil || n < 4 {
		t.Fatalf("rows = %d (%v)", n, err)
	}
	if _, err := s.RecordDPoPProof(ctx, au, "short", "x", exp); err == nil {
		t.Error("a malformed key thumbprint was stored")
	}
}

func TestDPoPSweepDeletesOnlyExpiredRows(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	jkt := strings.Repeat("c", 43)
	if _, err := s.RecordDPoPProof(ctx, au, jkt, "live", time.Now().Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `INSERT INTO app.dpop_proofs (user_id, jkt, jti, expires_at) VALUES ($1, $2, 'dead', now() - interval '1 minute')`, a.ID, jkt); err != nil {
		t.Fatal(err)
	}
	// A p_now far in the future must not delete a row that is live by the wall clock.
	counts, err := s.SweepOAuth(ctx, time.Now().Add(24*time.Hour), OAuthSweepGrace)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := counts["dpop_proofs"]; !ok {
		t.Fatalf("the sweep does not report dpop_proofs: %v", counts)
	}
	var live, dead int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.dpop_proofs WHERE user_id=$1 AND jti='live'`, a.ID).Scan(&live)
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.dpop_proofs WHERE user_id=$1 AND jti='dead'`, a.ID).Scan(&dead)
	if live != 1 || dead != 0 {
		t.Errorf("after the sweep: live rows %d (want 1), expired rows %d (want 0)", live, dead)
	}
}

func TestDevicesKeyIsStoredAndResolved(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	jkt := strings.Repeat("d", 43)
	sid := NewULID()
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		if err := tx.CreateDeviceSession(ctx, NewDevice{ID: sid, ClientID: "https://apps.example.com/k.json", ClientName: "Test app",
			ClientHost: "apps.example.com", DeviceName: "Phone", Platform: "ios", DPoPJKT: jkt}); err != nil {
			return err
		}
		return tx.InsertDeviceTokens(ctx, sid,
			NewDeviceToken{Kind: DeviceTokenAccess, Hash: oaSum("mrd_key"), ExpiresAt: time.Now().Add(time.Hour)},
			NewDeviceToken{Kind: DeviceTokenRefresh, Hash: oaSum("mrdr_key"), ExpiresAt: time.Now().Add(time.Hour)})
	}); err != nil {
		t.Fatal(err)
	}
	ref, ok, err := s.ResolveDeviceAccessToken(ctx, oaSum("mrd_key"))
	if err != nil || !ok || ref.DPoPJKT != jkt {
		t.Fatalf("resolve: %+v %v %v, want the device's key %s", ref, ok, err, jkt)
	}
	var got string
	_ = s.UserTx(ctx, au, func(tx *UserTx) error { var e error; got, e = tx.DeviceDPoPJKT(ctx, sid); return e })
	if got != jkt {
		t.Errorf("DeviceDPoPJKT = %q", got)
	}
	// A session that is not one of the caller's app sessions is an error, never
	// "unbound": an absent row must not waive the proof.
	if err := s.UserTx(ctx, au, func(tx *UserTx) error { _, e := tx.DeviceDPoPJKT(ctx, NewULID()); return e }); !errors.Is(err, ErrDeviceNotFound) {
		t.Errorf("DeviceDPoPJKT of an unknown session: err = %v, want ErrDeviceNotFound", err)
	}
	// A browser session cannot be bound: the CHECK refuses it.
	if _, err := h.super.Exec(ctx, `UPDATE app.sessions SET dpop_jkt = $2 WHERE user_id = $1 AND kind = 'browser'`, a.ID, jkt); err == nil {
		t.Error("a browser session was given a DPoP key")
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.sessions SET dpop_jkt = 'short' WHERE id = $1`, sid.String()); err == nil {
		t.Error("a malformed key thumbprint was stored on a device")
	}
}
