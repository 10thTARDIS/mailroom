// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// SyncNowOutcome is the runner's answer for one account, as the API needs it
// (syncrunner.SyncNowOutcome, kept out of this package's imports).
type SyncNowOutcome struct {
	AccountID   ulid.ULID
	Started     bool
	NotBefore   time.Time
	NotSyncable bool
}

// SetSyncNow installs the "check the provider now" request (#251). Wired in
// cmd/mailroom to syncrunner.Runner.SyncNow with the process context; nil
// leaves Account/syncNow answering serverUnavailable.
func (a *API) SetSyncNow(f func(userID ulid.ULID, only *ulid.ULID) ([]SyncNowOutcome, error)) {
	a.syncNow = f
}

// accountSyncNow is Account/syncNow (#251): check the user's mail accounts with
// their providers now, rather than at the next scheduled pass. Arguments:
// accountId, and an optional mailAccountId (one account; absent = all). The
// answer lists started ids, notBefore (id -> UTC time a check is allowed again,
// for an account checked less than a minute ago), notSyncable (an account of
// theirs whose sync is off or disabled) and notFound.
//
// A person's request, never a key's: a check is a pass against the provider.
func (a *API) accountSyncNow(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, "Account/syncNow"); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID     string  `json:"accountId"`
		MailAccountID *string `json:"mailAccountId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	out := struct {
		AccountID   string            `json:"accountId"`
		Started     []string          `json:"started"`
		NotBefore   map[string]string `json:"notBefore"`
		NotSyncable []string          `json:"notSyncable"`
		NotFound    []string          `json:"notFound"`
	}{AccountID: args.AccountID, Started: []string{}, NotBefore: map[string]string{}, NotSyncable: []string{}, NotFound: []string{}}

	var only *ulid.ULID
	if args.MailAccountID != nil {
		id, err := ulid.Parse(*args.MailAccountID)
		if err != nil {
			out.NotFound = append(out.NotFound, *args.MailAccountID)
			return mustMarshal(out), nil
		}
		// Ownership is the database's answer (RLS), not the runner's listing.
		missing := false
		mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
			if _, err := tx.GetAccount(ctx, id); err != nil {
				if errors.Is(err, store.ErrAccountNotFound) {
					missing = true
					return nil
				}
				return &MethodError{Type: errServerFail, Description: err.Error()}
			}
			return nil
		})
		if mErr != nil {
			return nil, mErr
		}
		if missing {
			out.NotFound = append(out.NotFound, id.String())
			return mustMarshal(out), nil
		}
		only = &id
	}
	if a.syncNow == nil {
		return nil, &MethodError{Type: errServerFail, Description: "checking now is not available on this server"}
	}
	res, err := a.syncNow(userID, only)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	for _, r := range res {
		id := r.AccountID.String()
		switch {
		case r.Started:
			out.Started = append(out.Started, id)
		case r.NotSyncable:
			out.NotSyncable = append(out.NotSyncable, id)
		default:
			out.NotBefore[id] = r.NotBefore.UTC().Format(time.RFC3339)
		}
	}
	return mustMarshal(out), nil
}
