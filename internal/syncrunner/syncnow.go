// SPDX-License-Identifier: AGPL-3.0-only

package syncrunner

import (
	"context"
	stdsync "sync"
	"time"

	"github.com/oklog/ulid/v2"
)

// ManualSyncGap is the minimum spacing between two checks a person asks for on
// one account (#251). A check runs a normal pass through the account's gate, so
// it never overlaps a scheduled or IDLE-triggered pass and never opens a second
// connection beside one; the gap only stops repeated presses from turning into
// a poll loop. It is deliberately independent of the provider's poll floor
// (Gmail's 5 minutes), which paces the UNATTENDED schedule: a check here is
// human-paced and bounded to one a minute.
const ManualSyncGap = time.Minute

// manualTriggerPass is the sentinel "pass number" on a requested pass's logs.
const manualTriggerPass = -2

// SyncNowOutcome is what SyncNow did for one account.
type SyncNowOutcome struct {
	AccountID ulid.ULID
	// Started: a pass was started, or queued behind the one already running.
	Started bool
	// NotBefore, when Started is false and the account exists: the earliest
	// time a requested check is allowed again.
	NotBefore time.Time
	// NotSyncable: the account is not one this user syncs now (disabled,
	// sync turned off, or not theirs).
	NotSyncable bool
}

// SyncNow checks the user's accounts with the provider now, instead of at the
// next scheduled pass (#251): every syncable account, or only the one named.
// It returns at once with what it did per account; each pass runs on its own
// goroutine under the account's gate.
//
// ⚠ ctx MUST OUTLIVE THE REQUEST (as for NudgeWriteback): pass the process
// context, not the handler's.
func (r *Runner) SyncNow(ctx context.Context, userID ulid.ULID, only *ulid.ULID) ([]SyncNowOutcome, error) {
	accts, err := r.lister.ListSyncableAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []SyncNowOutcome
	found := false
	now := r.now()
	for i := range accts {
		acct := accts[i]
		if only != nil && acct.ID != *only {
			continue
		}
		found = true
		g := r.gateFor(userID, acct.ID)
		g.mu.Lock()
		if !g.lastManual.IsZero() && now.Sub(g.lastManual) < ManualSyncGap {
			next := g.lastManual.Add(ManualSyncGap)
			g.mu.Unlock()
			out = append(out, SyncNowOutcome{AccountID: acct.ID, NotBefore: next})
			continue
		}
		g.lastManual = now
		g.mu.Unlock()
		out = append(out, SyncNowOutcome{AccountID: acct.ID, Started: true})
		r.log.Info("sync: check requested; triggering sync",
			"user_id", userID.String(), "account_id", acct.ID.String(), "name", acct.Name)
		go r.runGated(userID, acct.ID, func() {
			var (
				sum PassSummary
				mu  stdsync.Mutex
			)
			syncErr := r.syncAccount(ctx, userID, acct, manualTriggerPass, &sum, &mu)
			if ctx.Err() != nil {
				return // cancelled mid-pass: leave the schedule untouched
			}
			r.advanceSchedule(userID, acct, r.now(), syncErr != nil)
		})
	}
	if only != nil && !found {
		out = append(out, SyncNowOutcome{AccountID: *only, NotSyncable: true})
	}
	return out, nil
}
