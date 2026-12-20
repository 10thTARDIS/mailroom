// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/ingest"
	"mailroom/internal/mailsync"
	"mailroom/internal/store"
	mrsync "mailroom/internal/sync"
)

// fakeScanner answers PING only while up. It is the real scanner's observable
// surface: reachable or not.
type fakeScanner struct{ up atomic.Bool }

func (f *fakeScanner) Ping(context.Context) error {
	if f.up.Load() {
		return nil
	}
	return errors.New("connection refused")
}

// scannerSyncer behaves like the engine in front of a scanner: when the scanner
// does not answer it ingests NOTHING and returns ingest's fail-closed pause;
// when it does, one message is "ingested" per pass.
type scannerSyncer struct {
	sc       *fakeScanner
	mu       sync.Mutex
	ingested int
	calls    int
	upAtCall []bool
}

func (s *scannerSyncer) SyncAccount(ctx context.Context, req mailsync.AccountSync) (mailsync.Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	up := s.sc.Ping(ctx) == nil
	s.upAtCall = append(s.upAtCall, up)
	if !up {
		return mailsync.Summary{}, fmt.Errorf("mailsync: pass: %w",
			&ingest.ScannerUnavailableError{Cause: errors.New("connection refused")})
	}
	s.ingested++
	return mailsync.Summary{MessagesIngested: 1}, nil
}

func (s *scannerSyncer) SyncAccountWith(ctx context.Context, req mailsync.AccountSync, _ mrsync.ReadSession) (mailsync.Summary, error) {
	return s.SyncAccount(ctx, req)
}

func (s *scannerSyncer) snapshot() (ingested, calls int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ingested, s.calls
}

// countingHealth models account_sync_status: failures and successes are counted
// exactly as the store does, and a pause records the reason only.
type countingHealth struct {
	mu        sync.Mutex
	failures  int
	successes int
	pauses    int
	lastErr   string
}

func (h *countingHealth) RecordSyncSuccess(context.Context, ulid.ULID, ulid.ULID, time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.successes++
	h.failures = 0
	h.lastErr = ""
	return nil
}

func (h *countingHealth) RecordSyncFailure(_ context.Context, _, _ ulid.ULID, msg string, _ time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failures++
	h.lastErr = msg
	return nil
}

func (h *countingHealth) RecordSyncPaused(_ context.Context, _, _ ulid.ULID, reason string, _ time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pauses++
	h.lastErr = reason
	return nil
}

func (h *countingHealth) state() (failures, successes, pauses int, lastErr string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.failures, h.successes, h.pauses, h.lastErr
}

type scannerRig struct {
	r      *Runner
	sc     *fakeScanner
	syncer *scannerSyncer
	health *countingHealth
	clock  *fakeClock
	acct   store.Account
	uid    ulid.ULID
}

func newScannerRig(t *testing.T, withWatcher bool) *scannerRig {
	t.Helper()
	sc := &fakeScanner{}
	syncer := &scannerSyncer{sc: sc}
	health := &countingHealth{}
	acct := store.Account{ID: ulid.Make(), Name: "gmail"}
	clock := newFakeClock()
	opts := []Option{WithInterval(5 * time.Minute), WithMaxBackoff(30 * time.Minute),
		WithLogger(discardLogger()), WithHealthRecorder(health)}
	if withWatcher {
		opts = append(opts, WithScanner(sc, time.Minute))
	}
	r := New(&fakeLister{accts: []store.Account{acct}}, syncer, idPrepare, opts...)
	if withWatcher {
		r.scanner.retryMin, r.scanner.retryMax = 2*time.Millisecond, 5*time.Millisecond
	}
	r.now = clock.Now
	return &scannerRig{r: r, sc: sc, syncer: syncer, health: health, clock: clock, acct: acct, uid: ulid.Make()}
}

func untilTrue(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Done-when 1: an account paused for the scanner syncs on the first scheduler
// tick after the scanner answers, with its consecutive failures unchanged.
func TestScannerRecoveryWakesPausedAccountWithinOneTick(t *testing.T) {
	g := newScannerRig(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sum, err := g.r.runScheduledPass(ctx, g.uid, 0)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Failed != 0 || len(sum.Errors) != 0 || sum.PausedForScanner != 1 {
		t.Fatalf("pass 0: failed=%d errors=%d paused=%d, want a pause and no failure", sum.Failed, len(sum.Errors), sum.PausedForScanner)
	}
	if ing, _ := g.syncer.snapshot(); ing != 0 {
		t.Fatalf("ingested %d with the scanner down, want 0 (fail closed)", ing)
	}
	f, _, p, msg := g.health.state()
	if f != 0 || p != 1 || msg == "" {
		t.Fatalf("health after pause: failures=%d pauses=%d err=%q, want 0, 1 and the scanner text", f, p, msg)
	}
	if _, bo, _ := g.r.scheduleState(g.uid, g.acct.ID); bo != 0 {
		t.Fatalf("backoff = %v after a scanner pause, want 0", bo)
	}

	// The scanner appears seconds later. NO clock advance: the account must be
	// due purely because the watcher saw the scanner answer.
	g.sc.up.Store(true)
	untilTrue(t, "the watcher to mark the account due", func() bool {
		due, _, _ := g.r.scheduleState(g.uid, g.acct.ID)
		return !due.After(g.clock.Now())
	})

	if _, err := g.r.runScheduledPass(ctx, g.uid, 1); err != nil {
		t.Fatal(err)
	}
	if ing, _ := g.syncer.snapshot(); ing != 1 {
		t.Fatalf("ingested = %d on the first tick after recovery, want 1", ing)
	}
	f, s, _, msg := g.health.state()
	if f != 0 || s != 1 || msg != "" {
		t.Fatalf("health after recovery: failures=%d successes=%d err=%q, want 0, 1, cleared", f, s, msg)
	}
}

// Negative control + Done-when 3: with the scanner kept down for a long outage
// nothing is ingested, the account stays paused, and neither its backoff nor
// its failure count moves, however many passes the outage spans.
func TestScannerOutageIngestsNothingAndNeverEscalates(t *testing.T) {
	g := newScannerRig(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 20 minutes of outage at the 5-minute poll: the old path would have taken
	// the account to 5m, 10m, 20m of backoff and counted three failures.
	for i := 0; i < 5; i++ {
		if _, err := g.r.runScheduledPass(ctx, g.uid, i); err != nil {
			t.Fatal(err)
		}
		g.clock.Advance(5 * time.Minute)
	}
	ing, calls := g.syncer.snapshot()
	if calls == 0 {
		t.Fatal("the account was never attempted, so the negative control proves nothing")
	}
	if ing != 0 {
		t.Fatalf("ingested %d unscanned messages during the outage, want 0", ing)
	}
	f, s, p, _ := g.health.state()
	if f != 0 || s != 0 || p != calls {
		t.Fatalf("health: failures=%d successes=%d pauses=%d (calls=%d), want 0 failures, 0 successes, one pause per attempt", f, s, p, calls)
	}
	if _, bo, _ := g.r.scheduleState(g.uid, g.acct.ID); bo != 0 {
		t.Fatalf("backoff = %v after a multi-minute outage, want 0", bo)
	}
	g.r.scanner.mu.Lock()
	up := g.r.scanner.up
	g.r.scanner.mu.Unlock()
	if up {
		t.Fatal("watcher believes the scanner is up while it is down")
	}
}

// Without a watcher configured (no probe) a pause still must not back off or
// count: the account simply retries one interval later.
func TestScannerPauseWithoutWatcherRetriesOneIntervalLater(t *testing.T) {
	g := newScannerRig(t, false)
	ctx := context.Background()
	if _, err := g.r.runScheduledPass(ctx, g.uid, 0); err != nil {
		t.Fatal(err)
	}
	due, bo, _ := g.r.scheduleState(g.uid, g.acct.ID)
	if bo != 0 {
		t.Fatalf("backoff = %v, want 0", bo)
	}
	if want := g.clock.Now().Add(5 * time.Minute); !due.Equal(want) {
		t.Fatalf("next due = %v, want one interval out (%v)", due, want)
	}
	if f, _, _, _ := g.health.state(); f != 0 {
		t.Fatalf("failures = %d, want 0", f)
	}
}

// The scanner coming back DURING a pass must not strand the account: the
// wake-up has already happened by the time the pause is recorded.
func TestScannerRecoveryDuringPassMakesAccountDue(t *testing.T) {
	g := newScannerRig(t, true)
	startEpoch := g.r.scannerEpoch()
	// Prime the schedule entry as a pass would.
	g.r.dueAccounts(g.uid, []store.Account{g.acct}, g.clock.Now())
	g.r.scanner.epoch.Add(1) // recovery lands while the pass was running
	g.r.pauseSchedule(g.uid, g.acct, g.clock.Now(), startEpoch)
	due, _, _ := g.r.scheduleState(g.uid, g.acct.ID)
	if due.After(g.clock.Now()) {
		t.Fatalf("next due = %v, want now: the wake-up it missed already happened", due)
	}
}

// A real account failure is still a failure: the scanner path must not swallow
// ordinary errors.
func TestOrdinaryFailureStillBacksOffWithScannerWatcher(t *testing.T) {
	g := newScannerRig(t, true)
	g.r.syncer = &fakeSyncer{failFor: map[string]error{g.acct.ID.String(): errors.New("imap unreachable")}}
	if _, err := g.r.runScheduledPass(context.Background(), g.uid, 0); err != nil {
		t.Fatal(err)
	}
	if _, bo, _ := g.r.scheduleState(g.uid, g.acct.ID); bo != 5*time.Minute {
		t.Fatalf("backoff = %v, want 5m for an ordinary failure", bo)
	}
	if f, _, p, _ := g.health.state(); f != 1 || p != 0 {
		t.Fatalf("failures=%d pauses=%d, want 1 and 0", f, p)
	}
}

// Start-up: the first pass waits for the scanner (bounded) instead of opening
// with a pass that is certain to be refused.
func TestRunWaitsForScannerBeforeFirstPass(t *testing.T) {
	g := newScannerRig(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = g.r.Run(ctx, g.uid)
	}()
	time.Sleep(40 * time.Millisecond)
	if _, calls := g.syncer.snapshot(); calls != 0 {
		t.Fatalf("a pass started (%d calls) before the scanner answered", calls)
	}
	g.sc.up.Store(true)
	untilTrue(t, "the first pass", func() bool { _, c := g.syncer.snapshot(); return c > 0 })
	cancel()
	<-done
	g.syncer.mu.Lock()
	defer g.syncer.mu.Unlock()
	if !g.syncer.upAtCall[0] || g.syncer.ingested < 1 {
		t.Fatalf("first pass saw scanner up=%v ingested=%d, want it to run against a live scanner", g.syncer.upAtCall[0], g.syncer.ingested)
	}
}

// The start-up wait is bounded: a scanner that never answers delays the first
// pass by startupWait and no more, and the pass then fails closed on its own.
func TestRunStartupWaitIsBounded(t *testing.T) {
	g := newScannerRig(t, true)
	g.r.scanner.startupWait = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = g.r.Run(ctx, g.uid)
	}()
	untilTrue(t, "the first pass after the bounded wait", func() bool { _, c := g.syncer.snapshot(); return c > 0 })
	cancel()
	<-done
	if ing, _ := g.syncer.snapshot(); ing != 0 {
		t.Fatalf("ingested %d with the scanner never answering, want 0", ing)
	}
}
