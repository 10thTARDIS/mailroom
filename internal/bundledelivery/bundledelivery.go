// SPDX-License-Identifier: AGPL-3.0-only

// Package bundledelivery brings the mail of scheduled bundles into the Inbox at their time
// (ADR-083).
//
// It keeps nothing in the job: which bundles are due is worked out from each one's last
// delivery (store.NextBundleTimes). So a job that runs twice delivers once, a job left over
// from an earlier setting does nothing, and a time that passed while the server was down is
// made up for at the start, once and not once for each day.
package bundledelivery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// Notifier tells the user's devices about mail that came in together.
type Notifier interface {
	NotifyBundle(ctx context.Context, userID, areaID ulid.ULID, name string, ids []ulid.ULID) error
}

// Worker handles bundle_deliver jobs.
type Worker struct {
	st     *store.Store
	notify Notifier // nil when the server has no push keys
	log    *slog.Logger
	now    func() time.Time
}

// NewWorker builds the worker. A nil notifier delivers without telling anyone.
func NewWorker(st *store.Store, n Notifier, log *slog.Logger) *Worker {
	if log == nil {
		log = slog.Default()
	}
	return &Worker{st: st, notify: n, log: log, now: time.Now}
}

// WithClock replaces the clock (tests).
func (w *Worker) WithClock(now func() time.Time) *Worker {
	w.now = now
	return w
}

// Handle delivers every bundle of the job's user that is due, then queues the next time.
func (w *Worker) Handle(ctx context.Context, job store.Job) error {
	if job.UserID == nil {
		return errors.New("bundledelivery: job has no user id")
	}
	userID := *job.UserID
	now := w.now().UTC()
	var due []store.BundleDelivery
	if err := w.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		due = nil
		times, broken, err := tx.NextBundleTimes(ctx)
		if err != nil {
			return err
		}
		for _, id := range broken {
			// Its mail would wait for ever. Waiting must never lose mail, so it comes in.
			w.log.Warn("a bundle's schedule names a time zone this server doesn't know; its mail comes in now",
				"user_id", userID.String(), "area_id", id.String())
			times = append(times, store.BundleTime{AreaID: id, At: now})
		}
		for _, t := range times {
			if t.At.After(now) {
				continue
			}
			d, found, err := tx.DeliverBundle(ctx, t.AreaID, now)
			if errors.Is(err, store.ErrAreaNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if found {
				due = append(due, d)
			}
		}
		_, err = tx.EnsureBundleDeliverJob(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("bundledelivery: user %s: %w", userID, err)
	}
	for _, d := range due {
		w.log.Info("bundle delivered", "user_id", userID.String(), "area_id", d.AreaID.String(), "messages", d.Messages)
		if w.notify == nil || !d.Notify || len(d.NotifyIDs) == 0 {
			continue
		}
		// The mail is in. A push that fails is not worth delivering twice for.
		if err := w.notify.NotifyBundle(ctx, userID, d.AreaID, d.Name, d.NotifyIDs); err != nil {
			w.log.Warn("bundle delivered, but its notification failed",
				"user_id", userID.String(), "area_id", d.AreaID.String(), "err", err)
		}
	}
	return nil
}

// EnsureScheduled queues the next delivery at boot, for a queue that lost it (a restore from
// a backup). Without a schedule it does nothing.
func EnsureScheduled(ctx context.Context, st *store.Store, userID ulid.ULID) (scheduled bool, err error) {
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		scheduled, e = tx.EnsureBundleDeliverJob(ctx)
		return e
	})
	return scheduled, err
}
