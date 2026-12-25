// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oklog/ulid/v2"
)

func TestUnsubscribeRequestRepeats(t *testing.T) {
	h := newHarness(t)
	st := NewFromPool(h.app)
	ctx := context.Background()
	u := seedUser(t, h.super, "unsub-"+NewULID().String())
	uid, mid := ulid.MustParse(u.ID), ulid.MustParse(u.MessageID)

	begin := func(sender, host string, known *ulid.ULID) (*UnsubscribeRequest, bool) {
		t.Helper()
		var r *UnsubscribeRequest
		repeat := false
		if err := st.UserTx(ctx, uid, func(tx *UserTx) error {
			var err error
			if r, err = tx.BeginUnsubscribeRequest(ctx, mid, sender, host, known); errors.Is(err, ErrUnsubscribeRepeat) {
				repeat = true
				return nil
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return r, repeat
	}

	first, repeat := begin("News@Example.net", "u.example.net", nil)
	if repeat || first.Outcome != UnsubscribePending || first.Sender != "news@example.net" {
		t.Fatalf("first = %+v, repeat %v", first, repeat)
	}
	if err := st.UserTx(ctx, uid, func(tx *UserTx) error {
		return tx.FinishUnsubscribeRequest(ctx, first.ID, "refused", 404)
	}); err != nil {
		t.Fatal(err)
	}
	// Pressed again: the earlier one, with its answer, and nothing new.
	if r, repeat := begin("news@example.net", "u.example.net", nil); !repeat || r.ID != first.ID || r.Outcome != "refused" {
		t.Errorf("second press = %+v, repeat %v", r, repeat)
	}
	// Another sender, or another host, is another subscription.
	if _, repeat := begin("other@example.net", "u.example.net", nil); repeat {
		t.Error("another sender counted as already sent")
	}
	if _, repeat := begin("news@example.net", "v.example.net", nil); repeat {
		t.Error("another host counted as already sent")
	}
	// Told about the first and asked again: sent. The same answer again is not.
	second, repeat := begin("news@example.net", "u.example.net", &first.ID)
	if repeat || second.ID == first.ID {
		t.Fatalf("send again = %+v, repeat %v", second, repeat)
	}
	if r, repeat := begin("news@example.net", "u.example.net", &first.ID); !repeat || r.ID != second.ID {
		t.Errorf("send again, pressed twice = %+v, repeat %v", r, repeat)
	}
	// A day later it is a new question.
	if _, err := h.super.Exec(ctx, `UPDATE app.unsubscribe_requests SET created_at = now() - interval '25 hours' WHERE user_id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, repeat := begin("news@example.net", "u.example.net", nil); repeat {
		t.Error("a request from yesterday still counts as already sent")
	}
}

// Many presses at once send one.
func TestUnsubscribeRequestDoublePress(t *testing.T) {
	h := newHarness(t)
	st := NewFromPool(h.app)
	ctx := context.Background()
	u := seedUser(t, h.super, "unsubd-"+NewULID().String())
	uid, mid := ulid.MustParse(u.ID), ulid.MustParse(u.MessageID)
	const n = 6
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		began   int
		repeats int
	)
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := st.UserTx(ctx, uid, func(tx *UserTx) error {
				_, err := tx.BeginUnsubscribeRequest(ctx, mid, "news@example.net", "u.example.net", nil)
				return err
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				began++
			case errors.Is(err, ErrUnsubscribeRepeat):
				repeats++
			default:
				t.Errorf("begin: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if began != 1 || repeats != n-1 {
		t.Errorf("%d began and %d repeats, want 1 and %d", began, repeats, n-1)
	}
}

// The record can't be erased or rewritten by the application: only the answer
// is filled in, once.
func TestUnsubscribeRequestIsARecord(t *testing.T) {
	h := newHarness(t)
	st := NewFromPool(h.app)
	ctx := context.Background()
	u := seedUser(t, h.super, "unsubr-"+NewULID().String())
	uid := ulid.MustParse(u.ID)
	var id ulid.ULID
	if err := st.UserTx(ctx, uid, func(tx *UserTx) error {
		r, err := tx.BeginUnsubscribeRequest(ctx, ulid.MustParse(u.MessageID), "news@example.net", "u.example.net", nil)
		if err == nil {
			id = r.ID
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`DELETE FROM app.unsubscribe_requests WHERE user_id = $1`,
		`UPDATE app.unsubscribe_requests SET host = 'x.example' WHERE user_id = $1`,
	} {
		err := st.UserTx(ctx, uid, func(tx *UserTx) error {
			_, e := tx.tx.Exec(ctx, sql, u.ID)
			return e
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Errorf("%s: %v, want permission denied", sql, err)
		}
	}
	finish := func(as ulid.ULID, outcome string, status int) error {
		return st.UserTx(ctx, as, func(tx *UserTx) error { return tx.FinishUnsubscribeRequest(ctx, id, outcome, status) })
	}
	other := seedUser(t, h.super, "unsubo-"+NewULID().String())
	if finish(ulid.MustParse(other.ID), "accepted", 200) == nil {
		t.Error("another user recorded an answer")
	}
	if err := finish(uid, "unreachable", 0); err != nil {
		t.Fatal(err)
	}
	if finish(uid, "accepted", 200) == nil {
		t.Error("an answer was recorded twice")
	}
}
