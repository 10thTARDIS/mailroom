// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// AddressBook/preview (#340, ADR-066 section 2): what importing an address book
// would do, before the user says yes. Reading every card can take minutes, so it
// runs apart from the call: the first call starts it, and later ones ask for the
// answer. The answer lives in memory; losing it to a restart costs a second look.

const (
	previewTimeout = 15 * time.Minute
	// previewKeep is how long an answer is given again without a new look.
	previewKeep = 15 * time.Minute
	// Reading an address book costs memory and a connection, so few run at once.
	maxPreviews        = 8
	maxPreviewsPerUser = 1
)

type previewKey struct{ user, book ulid.ULID }

type addressBookPreview struct {
	done   bool
	at     time.Time // when it was done
	report addressbook.Report
	reason string // why it failed, or ""
}

type addressBookPreviews struct {
	mu  sync.Mutex
	all map[previewKey]*addressBookPreview
}

// start returns the preview for k, and whether the caller must run it. ok is
// false when too many run already.
func (p *addressBookPreviews) start(k previewKey, refresh bool, now time.Time) (found addressBookPreview, run, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	running, mine := 0, 0
	for key, v := range p.all {
		switch {
		case v.done && now.Sub(v.at) > previewKeep:
			delete(p.all, key)
		case !v.done:
			running++
			if key.user == k.user {
				mine++
			}
		}
	}
	if v := p.all[k]; v != nil && (!v.done || !refresh) {
		return *v, false, true
	}
	if running >= maxPreviews || mine >= maxPreviewsPerUser {
		return addressBookPreview{}, false, false
	}
	if p.all == nil {
		p.all = map[previewKey]*addressBookPreview{}
	}
	p.all[k] = &addressBookPreview{}
	return addressBookPreview{}, true, true
}

func (p *addressBookPreviews) finish(k previewKey, r addressbook.Report, reason string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.all[k] = &addressBookPreview{done: true, at: now, report: r, reason: reason}
}

func (a *API) addressBookPreview(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID     string `json:"accountId"`
		AddressBookID string `json:"addressBookId"`
		Refresh       bool   `json:"refresh"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	var book *store.AddressBook
	var acct store.AddressBookAccount
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		books, err := tx.ListAddressBooks(ctx)
		if err != nil {
			return err
		}
		for _, b := range books {
			if b.ID.String() == args.AddressBookID {
				book = &b
				acct, _, err = tx.GetAddressBookAccount(ctx, b.AccountID)
			}
		}
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	if book == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "addressBookId is not one of your address books"}
	}
	answer := func(p addressBookPreview) (json.RawMessage, *MethodError) {
		res := map[string]any{"accountId": userID.String(), "addressBookId": args.AddressBookID, "status": "running", "reason": nil, "report": nil}
		switch {
		case p.done && p.reason != "":
			res["status"], res["reason"] = "failed", p.reason
		case p.done:
			res["status"], res["report"] = "done", previewObject(p.report)
		}
		return mustMarshal(res), nil
	}
	failed := func(reason string) (json.RawMessage, *MethodError) {
		return answer(addressBookPreview{done: true, reason: reason})
	}
	// The user has something to answer first, and a refused password is not tried
	// again.
	switch {
	case a.addressBooks == nil:
		return failed("unavailable")
	case acct.State == store.AddressBookAccountNeedsPassword:
		return failed("password")
	case acct.State == store.AddressBookAccountNeedsHost:
		return failed("host")
	}
	k := previewKey{userID, book.ID}
	p, run, ok := a.previews.start(k, args.Refresh, time.Now())
	if !ok {
		return failed("busy")
	}
	if run {
		b := *book
		go func() {
			reason := "unreachable"
			var r addressbook.Report
			// Whatever happens, the entry must not stay "running".
			defer func() {
				if p := recover(); p != nil { // what a server sent must not end the process
					slog.Error("address book: preview panicked", "panic", p, "stack", string(debug.Stack()))
					r, reason = addressbook.Report{}, "unreachable"
				}
				a.previews.finish(k, r, reason, time.Now())
			}()
			// Not the call's context: it ends with the call.
			ctx, cancel := context.WithTimeout(a.baseCtx, previewTimeout)
			defer cancel()
			var err error
			r, err = a.addressBooks.Preview(ctx, a.store, userID, acct, b)
			reason = previewFailure(ctx, err)
		}()
	}
	return answer(p)
}

// previewFailure is why a preview failed, or "".
func previewFailure(ctx context.Context, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, carddav.ErrTooManyCards):
		return "tooManyCards"
	}
	return addressBookSignInError(ctx, err).Reason
}

func previewObject(r addressbook.Report) map[string]any {
	return map[string]any{
		"cards":             r.Listed,
		"newContacts":       r.Count(addressbook.CaseNew),
		"newWithoutAddress": r.Count(addressbook.CaseNoAddress),
		"linked":            r.Count(addressbook.CaseLink),
		"askSeveral":        r.Count(addressbook.CaseSeveral),
		"askSecond":         r.Count(addressbook.CaseSecond),
		"groups":            r.Count(addressbook.CaseGroup),
		"unreadable":        r.Count(addressbook.CaseUnreadable),
		"alreadyHere":       r.AlreadyHere,
		"notFetched":        r.NotFetched,
		"saved":             r.Saves,
		"keepsName":         r.KeepsName,
		"readOnly":          r.ReadOnly,
		"ownAddresses":      r.OwnAddresses,
		"badAddresses":      r.BadAddresses,
		"leftOut":           r.LeftOut,
	}
}
