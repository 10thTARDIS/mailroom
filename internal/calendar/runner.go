// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"context"
	"errors"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

const (
	serverEvery = 15 * time.Minute
	// A link gives the whole calendar each time, and many servers make it anew only now and then.
	linkEvery  = time.Hour
	maxBackoff = 6 * time.Hour
	// lookEvery is how soon a calendar that was just switched on is seen.
	lookEvery = time.Minute
	// tellAfter is how many failures in a row the person is told of. Fewer are the ordinary
	// trouble of a network.
	tellAfter = 3
	// syncTimeout bounds one calendar, so a slow server can't hold up the person's others.
	syncTimeout = 30 * time.Minute
)

// Why a calendar or its account is in the state "error".
const (
	DetailTooMany     = "the calendar has more than 20,000 events"
	DetailTooLarge    = "the calendar is larger than Mailroom can keep"
	DetailLinkRefused = "the link no longer works"
	DetailNotCalendar = "the link does not lead to a calendar"
	DetailBroken      = "Mailroom could not read the calendar"
)

var errPanic = errors.New("calendar: the sync panicked")

// Runner syncs one user's calendars on a schedule. It is not for concurrent use: each user has
// their own.
type Runner struct {
	Store *store.Store
	Sync  func(ctx context.Context, user ulid.ULID, a store.CalendarAccount, c store.Calendar) (Report, error)
	Log   *slog.Logger

	next     map[ulid.ULID]time.Time // by calendar
	failures map[ulid.ULID]int       // in a row, by account
}

// NewRunner is a runner on the real servers.
func (c *Connector) NewRunner(st *store.Store, log *slog.Logger) *Runner {
	return &Runner{Store: st, Log: log,
		Sync: func(ctx context.Context, user ulid.ULID, a store.CalendarAccount, calendar store.Calendar) (Report, error) {
			return c.Sync(ctx, st, user, a, calendar)
		}}
}

// Run syncs until ctx ends.
func (r *Runner) Run(ctx context.Context, user ulid.ULID) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		if err := r.Pass(ctx, user, time.Now()); err != nil && ctx.Err() == nil {
			r.Log.WarnContext(ctx, "calendars: could not look for work", "user_id", user.String(), "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass syncs the calendars that are due at now. An account that waits for the person is left
// alone: trying a refused password again and again locks people out of their provider.
func (r *Runner) Pass(ctx context.Context, user ulid.ULID, now time.Time) error {
	if r.next == nil {
		r.next, r.failures = map[ulid.ULID]time.Time{}, map[ulid.ULID]int{}
	}
	var accounts []store.CalendarAccount
	var calendars []store.Calendar
	if err := r.Store.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
		if accounts, err = tx.ListCalendarAccounts(ctx); err == nil && len(accounts) > 0 {
			calendars, err = tx.ListCalendars(ctx)
		}
		return err
	}); err != nil {
		return err
	}
	for _, a := range accounts {
		waits := a.State == store.CalendarAccountNeedsPassword || a.State == store.CalendarAccountNeedsHost
		// They were told, and have signed in again since: there is nothing to wait out.
		again := a.State == store.CalendarAccountOK && r.failures[a.ID] >= tellAfter
		if waits || again {
			delete(r.failures, a.ID)
		}
		var due []store.Calendar
		for _, c := range calendars {
			if c.AccountID != a.ID {
				continue
			}
			if waits || !c.SyncEnabled || again && c.State != store.CalendarError {
				delete(r.next, c.ID)
			}
			if waits || !c.SyncEnabled {
				continue
			}
			at, seen := r.next[c.ID]
			if !seen && c.LastSyncedAt != nil && c.State == store.CalendarOK && !again {
				at = c.LastSyncedAt.Add(every(a)) // after a restart
			}
			if !now.Before(at) {
				due = append(due, c)
			}
		}
		if len(due) > 0 {
			if err := r.account(ctx, user, a, due, now); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func every(a store.CalendarAccount) time.Duration {
	if a.Kind == store.CalendarLink {
		return linkEvery
	}
	return serverEvery
}

// account syncs the due calendars of one account. The error is about our own database; trouble
// with the server is recorded and waited out.
func (r *Runner) account(ctx context.Context, user ulid.ULID, a store.CalendarAccount, due []store.Calendar, now time.Time) error {
	log := r.Log.With("user_id", user.String(), "calendar_account", a.ID.String())
	var trouble error
	for _, c := range due {
		r.next[c.ID] = now.Add(every(a))
		if trouble != nil {
			continue
		}
		rep, err := r.one(ctx, user, a, c)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			if rep.Saved+rep.Removed+rep.NotFetched > 0 {
				log.InfoContext(ctx, "calendar synced", "calendar", c.ID.String(), "listed", rep.Listed, "saved", rep.Saved,
					"removed", rep.Removed, "not_fetched", rep.NotFetched, "unreadable", rep.Unreadable)
			}
			continue
		}
		if errors.Is(err, store.ErrCalendarNotSyncing) {
			continue // switched off meanwhile
		}
		detail := ""
		switch {
		case errors.Is(err, carddav.ErrNotFound):
			detail = store.CalendarNotListed
		case errors.Is(err, carddav.ErrTooManyCards), errors.Is(err, ErrTooManyEvents):
			detail = DetailTooMany
		case errors.Is(err, ErrTooLarge), errors.Is(err, carddav.ErrFeedTooLarge):
			detail = DetailTooLarge
		case errors.Is(err, ErrNotACalendar):
			detail = DetailNotCalendar
		case errors.Is(err, errPanic):
			detail = DetailBroken
		}
		if detail == "" {
			trouble = err
			continue
		}
		// The calendar's own trouble. The account's others go on.
		log.WarnContext(ctx, "calendar not synced", "calendar", c.ID.String(), "error", err)
		if err := r.Store.UserTx(ctx, user, func(tx *store.UserTx) error {
			return tx.FinishCalendarSync(ctx, c.ID, c.Generation, nil, store.CalendarError, detail)
		}); err != nil && !errors.Is(err, store.ErrCalendarNotSyncing) {
			return err
		}
		r.next[c.ID] = now.Add(maxBackoff)
	}
	state, detail := store.CalendarAccountOK, ""
	if trouble == nil {
		delete(r.failures, a.ID)
	} else {
		r.failures[a.ID]++
		wait := min(every(a)<<min(r.failures[a.ID]-1, 10), maxBackoff)
		for _, c := range due {
			r.next[c.ID] = now.Add(wait)
		}
		log.WarnContext(ctx, "calendar account not synced", "failures", r.failures[a.ID], "next_in", wait.String(), "error", trouble)
		if state, detail = accountState(trouble); state == store.CalendarAccountError && r.failures[a.ID] < tellAfter {
			return nil
		}
	}
	return r.Store.UserTx(ctx, user, func(tx *store.UserTx) error {
		return tx.SetCalendarAccountState(ctx, a.ID, a.SecretCT, state, detail)
	})
}

// one syncs one calendar. Anybody can write what is in it, so a panic over that is this
// calendar's trouble, and not the end of the server.
func (r *Runner) one(ctx context.Context, user ulid.ULID, a store.CalendarAccount, c store.Calendar) (rep Report, err error) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			r.Log.ErrorContext(ctx, "calendar: sync panicked", "calendar", c.ID.String(), "panic", p, "stack", string(debug.Stack()))
			err = errPanic
		}
	}()
	return r.Sync(ctx, user, a, c)
}

// accountState is what the person is told. What the network said stays in the log: they could
// otherwise learn from it what the server can reach.
func accountState(err error) (state, detail string) {
	var host *carddav.HostError
	switch {
	case errors.As(err, &host):
		return store.CalendarAccountNeedsHost, host.Host
	case errors.Is(err, carddav.ErrPassword):
		return store.CalendarAccountNeedsPassword, ""
	case errors.Is(err, carddav.ErrLinkRefused):
		return store.CalendarAccountError, DetailLinkRefused
	case errors.Is(err, carddav.ErrAuthMethod):
		return store.CalendarAccountError, "the server does not accept a password sign-in"
	case errors.Is(err, carddav.ErrPrivateAddress):
		return store.CalendarAccountError, "the server has a private network address; an administrator can allow its name"
	}
	return store.CalendarAccountError, "the server could not be reached, or its answer could not be read"
}
