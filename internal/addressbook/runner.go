// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

const (
	// syncEvery is ADR-066 section 6's interval.
	syncEvery = 15 * time.Minute
	// maxBackoff is the longest wait after repeated failures.
	maxBackoff = 6 * time.Hour
	// lookEvery is how soon an address book that was just switched on is seen.
	lookEvery = time.Minute
	// tellAfter is how many failures in a row the user is told of. Fewer are the
	// ordinary trouble of a network.
	tellAfter = 3
	// syncTimeout bounds one address book, so that a slow server can't hold up the
	// user's others for good. The next run goes on from where it stopped.
	syncTimeout = time.Hour
	// keepRemoved is how long a card deleted on the server is kept, so that it can
	// be put back (ADR-066 section 4).
	keepRemoved = 30 * 24 * time.Hour
	forgetEvery = time.Hour
)

// Why an address book is in the state "error" (address_books.state_detail).
const (
	DetailNotListed = store.AddressBookNotListed
	DetailTooMany   = "the address book has more than 10,000 cards"
	DetailTooLarge  = "the address book is larger than Mailroom can keep"
)

// Why a Google account is in the state "error" (address_book_accounts.state_detail).
const (
	DetailNotAllowed = "Google does not let Mailroom read the contacts"
	DetailGoogleOff  = "Google contacts are off on this server"
)

// Runner syncs one user's address books on a schedule. It is not for concurrent
// use: each user has their own.
type Runner struct {
	Store *store.Store
	Sync  func(ctx context.Context, userID ulid.ULID, server Book, book store.AddressBook) (Report, error)
	Open  func(ctx context.Context, userID ulid.ULID, a store.AddressBookAccount) (Book, error)
	Log   *slog.Logger

	next     map[ulid.ULID]time.Time // by address book
	failures map[ulid.ULID]int       // in a row, by account
	forget   time.Time               // when to look for old deleted cards again
}

// NewRunner is a runner on the real servers.
func (c *Connector) NewRunner(st *store.Store, log *slog.Logger) *Runner {
	return &Runner{Store: st, Log: log,
		Sync: func(ctx context.Context, userID ulid.ULID, server Book, book store.AddressBook) (Report, error) {
			return c.Sync(ctx, st, userID, server, book, book.MayRemove)
		},
		Open: func(ctx context.Context, userID ulid.ULID, a store.AddressBookAccount) (Book, error) {
			return c.Open(ctx, userID, a)
		}}
}

// Run syncs until ctx ends.
func (r *Runner) Run(ctx context.Context, userID ulid.ULID) {
	t := time.NewTicker(lookEvery)
	defer t.Stop()
	for {
		if err := r.Pass(ctx, userID, time.Now()); err != nil && ctx.Err() == nil {
			r.Log.WarnContext(ctx, "address books: could not look for work", "user_id", userID.String(), "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass syncs the address books that are due at now. An account that waits for
// the user, for a password or a yes to another host, is left alone: trying a
// refused password again and again locks people out of their provider.
func (r *Runner) Pass(ctx context.Context, userID ulid.ULID, now time.Time) error {
	if r.next == nil {
		r.next, r.failures = map[ulid.ULID]time.Time{}, map[ulid.ULID]int{}
	}
	// Whatever state the accounts are in: the 30 days are a promise of their own.
	if !now.Before(r.forget) {
		var n int64
		if err := r.Store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
			if n, err = tx.ForgetRemovedCards(ctx, now.Add(-keepRemoved)); err != nil {
				return err
			}
			return tx.ForgetCardEdits(ctx, now.Add(-keepRemoved))
		}); err != nil {
			return err
		}
		r.forget = now.Add(forgetEvery)
		if n > 0 {
			r.Log.InfoContext(ctx, "address books: cleared cards deleted more than 30 days ago", "user_id", userID.String(), "cards", n)
		}
	}
	var accounts []store.AddressBookAccount
	var books []store.AddressBook
	var edited map[ulid.ULID]bool
	if err := r.Store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		if accounts, err = tx.ListAddressBookAccounts(ctx); err != nil {
			return err
		}
		if books, err = tx.ListAddressBooks(ctx); err != nil {
			return err
		}
		edited, err = tx.BooksWithNewEdits(ctx)
		return err
	}); err != nil {
		return err
	}
	for _, a := range accounts {
		if a.State == store.AddressBookAccountNeedsPassword || a.State == store.AddressBookAccountNeedsHost {
			// Once the user has answered, there is nothing to wait out.
			delete(r.failures, a.ID)
			for _, b := range books {
				if b.AccountID == a.ID {
					delete(r.next, b.ID)
				}
			}
			continue
		}
		if a.State == store.AddressBookAccountOK && r.failures[a.ID] >= tellAfter {
			// The user was told, and has signed in again since: nothing to wait out.
			delete(r.failures, a.ID)
			for _, b := range books {
				if b.AccountID == a.ID && b.State != store.AddressBookError {
					delete(r.next, b.ID)
				}
			}
		}
		var due []store.AddressBook
		for _, b := range books {
			if b.AccountID != a.ID {
				continue
			}
			if !b.SyncEnabled || b.State == store.AddressBookPaused {
				delete(r.next, b.ID)
				continue
			}
			at, seen := r.next[b.ID]
			if !seen && b.LastSyncedAt != nil && b.State == store.AddressBookOK {
				at = b.LastSyncedAt.Add(syncEvery) // after a restart
			}
			// An edit goes out at once, unless the server is in trouble.
			if !now.Before(at) || edited[b.ID] && !r.Store.WritebackDisabled() && r.failures[a.ID] == 0 && b.State != store.AddressBookError {
				due = append(due, b)
			}
		}
		if len(due) > 0 {
			if err := r.account(ctx, userID, a, due, now); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// account syncs the due books of one account. The error is about our own
// database; trouble with the server is recorded and waited out.
func (r *Runner) account(ctx context.Context, userID ulid.ULID, a store.AddressBookAccount, due []store.AddressBook, now time.Time) error {
	log := r.Log.With("user_id", userID.String(), "address_book_account", a.ID.String())
	server, err := r.Open(ctx, userID, a)
	for _, b := range due {
		r.next[b.ID] = now.Add(syncEvery)
		var rep Report
		if err == nil {
			rep, err = r.one(ctx, userID, server, b)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := ""
		switch {
		case err == nil:
			if rep.Sent+rep.Saves+rep.Changed+rep.Moved+rep.Removed+rep.NotFetched > 0 {
				log.InfoContext(ctx, "address book synced", "address_book", b.ID.String(), "listed", rep.Listed, "sent", rep.Sent, "saved", rep.Saves,
					"changed", rep.Changed, "moved", rep.Moved, "removed", rep.Removed, "not_fetched", rep.NotFetched)
			}
			continue
		case errors.Is(err, ErrManyGone):
			log.WarnContext(ctx, "address book paused: many cards disappeared at once", "address_book", b.ID.String())
			delete(r.next, b.ID) // the user's answer is acted on at once
			err = nil
			continue
		case errors.Is(err, store.ErrAddressBookNotSyncing):
			err = nil // switched off meanwhile
			continue
		case errors.Is(err, carddav.ErrNotFound):
			detail = DetailNotListed
		case errors.Is(err, carddav.ErrTooManyCards):
			detail = DetailTooMany
		case errors.Is(err, ErrBookTooLarge):
			detail = DetailTooLarge
		}
		if detail == "" {
			break
		}
		// The address book's own trouble. The account's others go on.
		log.WarnContext(ctx, "address book not synced", "address_book", b.ID.String(), "error", err)
		if err = r.Store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			return tx.FinishAddressBookSync(ctx, b.ID, nil, store.AddressBookError, detail)
		}); err != nil && !errors.Is(err, store.ErrAddressBookNotSyncing) {
			return err
		}
		err = nil
		r.next[b.ID] = now.Add(maxBackoff)
	}
	state, detail := store.AddressBookAccountOK, ""
	if err == nil {
		delete(r.failures, a.ID)
	} else {
		r.failures[a.ID]++
		wait := min(syncEvery<<min(r.failures[a.ID]-1, 10), maxBackoff)
		for _, b := range due {
			r.next[b.ID] = now.Add(wait)
		}
		log.WarnContext(ctx, "address book account not synced", "failures", r.failures[a.ID], "next_in", wait.String(), "error", err)
		if state, detail = accountState(err); state == store.AddressBookAccountError && r.failures[a.ID] < tellAfter {
			return nil
		}
	}
	return r.Store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		return tx.SetAddressBookAccountState(ctx, a.ID, a.CredentialsCT, state, detail)
	})
}

func (r *Runner) one(ctx context.Context, userID ulid.ULID, server Book, b store.AddressBook) (Report, error) {
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	return r.Sync(ctx, userID, server, b)
}

// accountState is what the user is told. What the network said stays in the log:
// a user could otherwise learn from it what the server can reach.
func accountState(err error) (state, detail string) {
	var host *carddav.HostError
	switch {
	case errors.As(err, &host):
		return store.AddressBookAccountNeedsHost, host.Host
	case errors.Is(err, carddav.ErrPassword):
		return store.AddressBookAccountNeedsPassword, ""
	case errors.Is(err, carddav.ErrNotAllowed):
		return store.AddressBookAccountError, DetailNotAllowed
	case errors.Is(err, ErrGoogleOff):
		return store.AddressBookAccountError, DetailGoogleOff
	case errors.Is(err, carddav.ErrAuthMethod):
		return store.AddressBookAccountError, "the server does not accept a password sign-in"
	case errors.Is(err, carddav.ErrPrivateAddress):
		return store.AddressBookAccountError, "the server has a private network address; an administrator can allow its name"
	}
	return store.AddressBookAccountError, "the server could not be reached, or its answer could not be read"
}
