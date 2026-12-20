// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	"errors"
	stdsync "sync"
	"sync/atomic"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/ingest"
	"mailroom/internal/store"
)

// A scanner outage is a condition of the SCANNER, not of any account (#403).
//
// Ingest fails closed when the malware scanner does not answer PING
// (ingest.ErrScannerUnavailable): mail is left on the provider, unscanned and
// not deleted, and the pass stops. That part is unchanged and absolute. What
// this file changes is what the RUNNER does with the pause:
//
//   - it is not counted as an account failure and does not grow the account's
//     backoff (a several-minute outage must not push a Gmail account out to the
//     backoff ceiling);
//   - account health records the scanner as the reason without incrementing
//     consecutive_failures (PauseRecorder);
//   - a small watcher PINGs the scanner on its own short, capped backoff while
//     it is down, and on the first answer marks every account paused for it as
//     due now, so the next scheduler tick syncs them;
//   - at start-up, the first pass waits (bounded, logged) for the scanner to
//     answer, so a stack that restarts together does not begin with a pass that
//     is certain to be refused.

// ScannerProbe is the one scanner method the runner needs. *clamd.Client
// satisfies it; it is the same PING the ingest path uses to conclude "outage".
type ScannerProbe interface {
	Ping(ctx context.Context) error
}

// PauseRecorder is an optional HealthRecorder extension: record that a pass was
// paused by a condition outside the account (an unreachable scanner). It names
// the reason in health and leaves consecutive_failures alone. A recorder
// without it simply records nothing for a pause. StoreHealthRecorder has it.
type PauseRecorder interface {
	RecordSyncPaused(ctx context.Context, userID, accountID ulid.ULID, reason string, at time.Time) error
}

const (
	// DefaultScannerStartupWait bounds how long the first pass waits for the
	// scanner to answer PING before it goes ahead anyway (ingest then pauses
	// the pass itself, fail closed).
	DefaultScannerStartupWait = 60 * time.Second
	// scannerRetryMin and scannerRetryMax are the watcher's own backoff while
	// the scanner is down: short, because a PING over a local socket costs
	// nothing and the point is to notice recovery within seconds.
	scannerRetryMin = time.Second
	scannerRetryMax = 15 * time.Second
)

// scannerWatch is the runner's view of the scanner.
type scannerWatch struct {
	probe       ScannerProbe
	startupWait time.Duration
	retryMin    time.Duration
	retryMax    time.Duration

	// epoch counts recoveries. A pass samples it before it starts; if it has
	// moved by the time the pass reports a pause, the scanner came back while
	// the pass was running and the account must not wait for a wake-up that
	// already happened.
	epoch atomic.Uint64

	mu       stdsync.Mutex
	watching bool // a watcher goroutine is running
	up       bool // the scanner has answered since it was last seen down
}

// scannerPaused wraps the ingest pause error with the recovery epoch sampled
// before the pass, so the schedule can tell a pause from a recovery that
// happened mid-pass.
type scannerPaused struct {
	err   error
	epoch uint64
}

func (e *scannerPaused) Error() string { return e.err.Error() }
func (e *scannerPaused) Unwrap() error { return e.err }

// WithScanner installs the scanner probe. With it the runner waits for the
// scanner before its first pass (up to startupWait; <= 0 means
// DefaultScannerStartupWait) and watches for its recovery after a pause. A nil
// probe leaves scanner handling at "paused accounts retry one interval later".
func WithScanner(p ScannerProbe, startupWait time.Duration) Option {
	return func(r *Runner) {
		if p == nil {
			return
		}
		if startupWait <= 0 {
			startupWait = DefaultScannerStartupWait
		}
		r.scanner = &scannerWatch{
			probe: p, startupWait: startupWait,
			retryMin: scannerRetryMin, retryMax: scannerRetryMax,
		}
	}
}

// isScannerPause reports whether err is ingest's fail-closed scanner pause.
func isScannerPause(err error) bool { return errors.Is(err, ingest.ErrScannerUnavailable) }

// scannerEpoch samples the recovery epoch (0 with no scanner configured).
func (r *Runner) scannerEpoch() uint64 {
	if r.scanner == nil {
		return 0
	}
	return r.scanner.epoch.Load()
}

// waitForScanner blocks until the scanner answers PING or its startup wait
// expires, whichever is first. Expiry is logged and is NOT an error: the pass
// then runs and ingest fails closed on its own if the scanner is still down.
func (r *Runner) waitForScanner(ctx context.Context) {
	w := r.scanner
	if w == nil {
		return
	}
	w.mu.Lock()
	known := w.up
	w.mu.Unlock()
	if known {
		return
	}
	deadline := time.Now().Add(w.startupWait)
	delay := w.retryMin
	start := time.Now()
	logged := false
	for {
		if err := w.probe.Ping(ctx); err == nil {
			w.mu.Lock()
			w.up = true
			w.mu.Unlock()
			if logged {
				r.log.Info("malware scanner answered; starting sync", "waited", time.Since(start).Round(time.Millisecond).String())
			}
			return
		} else if ctx.Err() != nil {
			return
		} else if !logged {
			logged = true
			r.log.Info("waiting for the malware scanner before the first sync pass",
				"max_wait", w.startupWait.String(), "err", err)
		}
		if !time.Now().Add(delay).Before(deadline) {
			r.log.Warn("malware scanner still not answering; starting sync anyway (ingest stays paused, mail is left on the provider)",
				"waited", time.Since(start).Round(time.Millisecond).String())
			return
		}
		if !sleepCtx(ctx, delay) {
			return
		}
		delay = min(delay*2, w.retryMax)
	}
}

// noteScannerDown records that a pass was paused by the scanner and makes sure
// a watcher is polling for its recovery. The watcher lives on ctx (the pass's
// context): if that user's loop ends first, accounts still fall back to their
// ordinary interval, and the next pause starts a new watcher.
func (r *Runner) noteScannerDown(ctx context.Context) {
	w := r.scanner
	if w == nil {
		return
	}
	w.mu.Lock()
	w.up = false
	if w.watching {
		w.mu.Unlock()
		return
	}
	w.watching = true
	w.mu.Unlock()
	go r.watchScanner(ctx)
}

// watchScanner PINGs on a short capped backoff until the scanner answers, then
// wakes every account paused for it.
func (r *Runner) watchScanner(ctx context.Context) {
	w := r.scanner
	defer func() {
		w.mu.Lock()
		w.watching = false
		w.mu.Unlock()
	}()
	delay := w.retryMin
	for {
		if !sleepCtx(ctx, delay) {
			return
		}
		if err := w.probe.Ping(ctx); err == nil {
			break
		}
		delay = min(delay*2, w.retryMax)
	}
	w.mu.Lock()
	w.up = true
	w.mu.Unlock()
	// Epoch BEFORE the wake takes scheduleMu: a pause that samples the epoch
	// under scheduleMu either sees this bump (and schedules itself due) or has
	// already set its flag, which the wake below then sees.
	w.epoch.Add(1)
	n := r.wakeScannerPaused()
	r.log.Info("malware scanner is answering again; accounts paused for it are due now",
		"accounts_woken", n)
}

// wakeScannerPaused marks every account paused for the scanner as due now.
// It takes only scheduleMu.
func (r *Runner) wakeScannerPaused() int {
	now := r.now()
	r.scheduleMu.Lock()
	defer r.scheduleMu.Unlock()
	n := 0
	for _, byAcct := range r.schedules {
		for _, s := range byAcct {
			if s.scannerPaused {
				s.scannerPaused = false
				s.nextDue = now
				n++
			}
		}
	}
	return n
}

// advanceAfter advances one account's schedule from its pass outcome: a scanner
// pause leaves the backoff alone; any other error is a failure.
func (r *Runner) advanceAfter(userID ulid.ULID, acct store.Account, now time.Time, err error) {
	var sp *scannerPaused
	if errors.As(err, &sp) {
		r.pauseSchedule(userID, acct, now, sp.epoch)
		return
	}
	r.advanceSchedule(userID, acct, now, err != nil)
}

// pauseSchedule is advanceSchedule for a scanner pause. The backoff is NOT
// touched. The account is held for the scanner watcher's wake-up, with one
// ordinary interval as the fallback if no watcher is there to deliver it; if
// the scanner already recovered since the pass began, it is due immediately.
func (r *Runner) pauseSchedule(userID ulid.ULID, acct store.Account, now time.Time, epoch uint64) {
	eff := r.effectiveInterval(acct)
	r.scheduleMu.Lock()
	defer r.scheduleMu.Unlock()
	s := r.schedules[userID][acct.ID]
	if s == nil {
		return
	}
	if r.scanner != nil && r.scanner.epoch.Load() != epoch {
		s.scannerPaused = false
		s.nextDue = now
		return
	}
	s.scannerPaused = r.scanner != nil
	s.nextDue = now.Add(eff)
}

// recordScannerPause is the account-failure path's counterpart for a scanner
// pause: it is logged and counted as a pause, never as a failure, and health
// names the scanner without incrementing consecutive_failures.
func (r *Runner) recordScannerPause(ctx context.Context, mu *stdsync.Mutex, sum *PassSummary, userID ulid.ULID, acct store.Account, pass int, err error) {
	mu.Lock()
	sum.PausedForScanner++
	mu.Unlock()
	r.log.Warn("account sync paused: the malware scanner is unreachable; mail stays on the provider and the account retries when the scanner answers",
		"pass", pass, "account_id", acct.ID.String(), "name", acct.Name, "err", err)
	if pr, ok := r.health.(PauseRecorder); ok && ctx.Err() == nil {
		if herr := pr.RecordSyncPaused(ctx, userID, acct.ID, err.Error(), time.Now()); herr != nil && ctx.Err() == nil {
			r.log.Warn("recording account scanner pause failed; telemetry only",
				"pass", pass, "account_id", acct.ID.String(), "err", herr)
		}
	}
	r.emit(ProgressEvent{
		Pass: pass, UserID: userID, AccountID: acct.ID, AccountName: acct.Name, Err: err,
	})
}

// sleepCtx waits d or until ctx ends; it reports whether the full wait elapsed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
