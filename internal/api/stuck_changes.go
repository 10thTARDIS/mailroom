// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// Account/retryStuckChanges and Account/dismissStuckChanges act on the
// writeback intents that gave up, which Account/getHealth lists under
// deadLetters.items (#216).
//
//	args: { accountId, mailAccountId, ids: [intentId, ...] | all: true }
//	result: { accountId, results: [{ id, outcome, reason? }], <outcome counts> }
//
// ids names the changes to act on; all:true names every stuck change of the mail
// account. One of the two is required, so a client that forgets ids can never
// act on everything by accident.
//
// outcome is one of requeued, resolved, refused (reason says why), dismissed,
// notFound. A refusal is a normal result, not a method error: the method
// succeeded and the answer for that change is "no".
//
// Both are session-only (agent_scopes.go): an API key must not be able to clear
// the warnings a person is meant to read. Both run in the caller's RLS-scoped
// UserTx, so another user's intents read as notFound. Neither appends a
// change_log row: stuck changes are operational telemetry, not a JMAP-synced
// object (store/writeback.go), and nothing a client syncs moves. Retry still
// honours the writeback switches (store.RetryStuckIntents).

type stuckArgs struct {
	AccountID     string    `json:"accountId"`
	MailAccountID string    `json:"mailAccountId"`
	IDs           *[]string `json:"ids"`
	All           bool      `json:"all"`
}

type stuckResultJSON struct {
	ID      string `json:"id"`
	Outcome string `json:"outcome"`
	Reason  string `json:"reason,omitempty"`
}

func (a *API) accountRetryStuckChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.stuckChanges(ctx, userID, rawArgs, "Account/retryStuckChanges", (*store.UserTx).RetryStuckIntents)
}

func (a *API) accountDismissStuckChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.stuckChanges(ctx, userID, rawArgs, "Account/dismissStuckChanges", (*store.UserTx).DismissStuckIntents)
}

func (a *API) stuckChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, method string,
	act func(*store.UserTx, context.Context, ulid.ULID, []ulid.ULID) ([]store.StuckResult, error)) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, method); mErr != nil {
		return nil, mErr
	}
	var args stuckArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	mailAccount, err := ulid.Parse(args.MailAccountID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "mailAccountId must be a mail account id"}
	}
	if (args.IDs == nil) == !args.All || (args.IDs != nil && args.All) {
		return nil, &MethodError{Type: errInvalidArguments, Description: "give either ids or all:true"}
	}

	var ids []ulid.ULID // nil = every stuck change of the account
	var unparsable []stuckResultJSON
	if args.IDs != nil {
		ids = []ulid.ULID{}
		valid, notFound, _ := parseIDs(*args.IDs)
		ids = append(ids, valid...)
		for _, raw := range notFound {
			unparsable = append(unparsable, stuckResultJSON{ID: raw, Outcome: store.StuckNotFound,
				Reason: "That change is no longer listed as stuck."})
		}
	}

	var results []store.StuckResult
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		results, err = act(tx, ctx, mailAccount, ids)
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}

	out := make([]stuckResultJSON, 0, len(results)+len(unparsable))
	counts := map[string]int{
		store.StuckRequeued: 0, store.StuckResolved: 0, store.StuckRefused: 0,
		store.StuckDismissed: 0, store.StuckNotFound: 0,
	}
	for _, r := range results {
		out = append(out, stuckResultJSON{ID: r.ID.String(), Outcome: r.Outcome, Reason: r.Reason})
		counts[r.Outcome]++
	}
	for _, r := range unparsable {
		out = append(out, r)
		counts[r.Outcome]++
	}
	body := map[string]any{"accountId": userID.String(), "results": out}
	for k, v := range counts {
		body[k] = v
	}
	return mustMarshal(body), nil
}
