// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// A CHECK THE PERSON ASKS FOR (#251): a pass now, through the account's gate,
// at most once per ManualSyncGap, with the next allowed time reported instead
// of an error.

func TestSyncNowStartsAPassForEveryAccount(t *testing.T) {
	accts := accounts("one", "two")
	syncer := &fakeSyncer{}
	r := New(&fakeLister{accts: accts}, syncer, idPrepare, WithLogger(discardLogger()))
	out, err := r.SyncNow(context.Background(), ulid.Make(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || !out[0].Started || !out[1].Started {
		t.Fatalf("outcomes = %+v, want two started", out)
	}
	waitFor(t, 5*time.Second, func() bool { return syncer.callCount() == 2 })
}

func TestSyncNowKeepsTheGapAndSaysWhen(t *testing.T) {
	acct := store.Account{ID: ulid.Make(), Name: "acct"}
	syncer := &fakeSyncer{}
	clock := newFakeClock()
	r := New(&fakeLister{accts: []store.Account{acct}}, syncer, idPrepare, WithLogger(discardLogger()))
	r.now = clock.Now
	user := ulid.Make()
	start := clock.Now()
	if out, _ := r.SyncNow(context.Background(), user, nil); !out[0].Started {
		t.Fatalf("first: %+v", out)
	}
	waitFor(t, 5*time.Second, func() bool { return syncer.callCount() == 1 })
	clock.Advance(20 * time.Second)
	out, _ := r.SyncNow(context.Background(), user, nil)
	if out[0].Started || !out[0].NotBefore.Equal(start.Add(ManualSyncGap)) {
		t.Fatalf("inside the gap: %+v, want not started, not before %s", out[0], start.Add(ManualSyncGap))
	}
	clock.Advance(ManualSyncGap)
	if out, _ := r.SyncNow(context.Background(), user, nil); !out[0].Started {
		t.Fatalf("after the gap: %+v", out)
	}
	waitFor(t, 5*time.Second, func() bool { return syncer.callCount() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := syncer.callCount(); n != 2 {
		t.Errorf("passes = %d, want 2 (the request inside the gap ran nothing)", n)
	}
}

func TestSyncNowOneAccountOnlyAndUnknownAccounts(t *testing.T) {
	accts := accounts("one", "two")
	syncer := &fakeSyncer{}
	r := New(&fakeLister{accts: accts}, syncer, idPrepare, WithLogger(discardLogger()))
	user := ulid.Make()
	out, _ := r.SyncNow(context.Background(), user, &accts[1].ID)
	if len(out) != 1 || out[0].AccountID != accts[1].ID || !out[0].Started {
		t.Fatalf("one account: %+v", out)
	}
	waitFor(t, 5*time.Second, func() bool { return syncer.callCount() == 1 })
	other := ulid.Make()
	out, _ = r.SyncNow(context.Background(), user, &other)
	if len(out) != 1 || !out[0].NotSyncable || out[0].Started {
		t.Fatalf("unknown account: %+v", out)
	}
}

// TestSyncNowNeverOverlapsAScheduledPass: requested checks and scheduled passes
// hammering one account never run SyncAccount concurrently.
func TestSyncNowNeverOverlapsAScheduledPass(t *testing.T) {
	acct := store.Account{ID: ulid.Make(), Name: "acct"}
	syncer := &concurrencySyncer{}
	clock := newFakeClock()
	r := New(&fakeLister{accts: []store.Account{acct}}, syncer, idPrepare, WithLogger(discardLogger()))
	r.now = clock.Now
	user := ulid.Make()
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); _, _ = r.SyncOnce(ctx, user) }()
		go func() { defer wg.Done(); clock.Advance(ManualSyncGap); _, _ = r.SyncNow(ctx, user, nil) }()
	}
	wg.Wait()
	time.Sleep(100 * time.Millisecond)
	if peak := syncer.peak(); peak > 1 {
		t.Fatalf("SyncAccount ran %d-way concurrent for one account", peak)
	}
}
