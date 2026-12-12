// SPDX-License-Identifier: AGPL-3.0-only

package api

// MESSAGES THAT COULD NOT BE IMPORTED (#228): Retry and Dismiss for the
// account health panel's list, beside stuck changes (stuck_changes.go).
//
// A message sync could not ingest is stepped over and retried by the gap check;
// after the third failure it is set aside (store/ingest_failures.go). Retry puts
// set-aside messages back so the next pass fetches them again; Dismiss stops
// one being shown or retried. Neither touches the mail server, and neither
// changes a JMAP object, so no change_log row is owed.
//
//	Account/retryImportFailures   { accountId, mailAccountId, ids?: [id], all?: true }
//	Account/dismissImportFailures { accountId, mailAccountId, ids?: [id], all?: true }
//	→ { accountId, changed }
//
// An id is the one the health panel lists (importFailureID): the copy's
// mailbox, generation and UID.

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// healthMaxImportFailures bounds the failures listed individually.
const healthMaxImportFailures = 50

// healthImportFailures is the account's messages that could not be imported.
// SetAside is how many are set aside (they need a person: Retry or Dismiss);
// Retrying is how many are still being retried by sync. Items lists them,
// set-aside first, bounded at healthMaxImportFailures.
type healthImportFailures struct {
	SetAside int                       `json:"setAside"`
	Retrying int                       `json:"retrying"`
	Items    []healthImportFailureItem `json:"items"`
}

// healthImportFailureItem is one message that could not be imported. Error is
// why, as the ingest reported it (never the message's content).
type healthImportFailureItem struct {
	ID            string `json:"id"`
	Mailbox       string `json:"mailbox"`
	State         string `json:"state"`
	Attempts      int    `json:"attempts"`
	Error         string `json:"error"`
	FirstFailedAt string `json:"firstFailedAt"`
	LastFailedAt  string `json:"lastFailedAt"`
}

func importFailureID(f store.IngestFailure) string {
	return fmt.Sprintf("%s.%d.%d", f.MailboxID, f.UIDValidity, f.UID)
}

func parseImportFailureID(s string) (store.IngestFailureRef, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return store.IngestFailureRef{}, false
	}
	mb, err := ulid.Parse(parts[0])
	if err != nil {
		return store.IngestFailureRef{}, false
	}
	gen, err1 := strconv.ParseInt(parts[1], 10, 64)
	uid, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || gen <= 0 || uid <= 0 {
		return store.IngestFailureRef{}, false
	}
	return store.IngestFailureRef{MailboxID: mb, UIDValidity: gen, UID: uid}, true
}

// importFailuresOf reads the health section for one account.
func importFailuresOf(ctx context.Context, tx *store.UserTx, accountID ulid.ULID) (healthImportFailures, error) {
	out := healthImportFailures{Items: []healthImportFailureItem{}}
	var err error
	if out.Retrying, out.SetAside, err = tx.IngestFailureCounts(ctx, accountID); err != nil {
		return out, err
	}
	if out.Retrying+out.SetAside == 0 {
		return out, nil
	}
	list, err := tx.IngestFailuresForAccount(ctx, accountID, healthMaxImportFailures)
	if err != nil {
		return out, err
	}
	for _, f := range list {
		out.Items = append(out.Items, healthImportFailureItem{
			ID: importFailureID(f), Mailbox: f.MailboxName, State: f.State, Attempts: f.Attempts,
			Error: f.LastError, FirstFailedAt: jmapDate(f.FirstFailedAt), LastFailedAt: jmapDate(f.LastFailedAt),
		})
	}
	return out, nil
}

func (a *API) accountRetryImportFailures(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.importFailures(ctx, userID, rawArgs, "Account/retryImportFailures", (*store.UserTx).RetryIngestFailures)
}

func (a *API) accountDismissImportFailures(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.importFailures(ctx, userID, rawArgs, "Account/dismissImportFailures", (*store.UserTx).DismissIngestFailures)
}

func (a *API) importFailures(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, method string,
	act func(*store.UserTx, context.Context, ulid.ULID, []store.IngestFailureRef) (int64, error)) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, method); mErr != nil {
		return nil, mErr
	}
	var args stuckArgs // the same shape as stuck changes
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
	var refs []store.IngestFailureRef // nil = all of the account's
	if args.IDs != nil {
		refs = []store.IngestFailureRef{}
		for _, raw := range *args.IDs {
			r, ok := parseImportFailureID(raw)
			if !ok {
				return nil, &MethodError{Type: errInvalidArguments, Description: fmt.Sprintf("%q is not a message-not-imported id", raw)}
			}
			refs = append(refs, r)
		}
	}
	var changed int64
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if changed, err = act(tx, ctx, mailAccount, refs); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "changed": changed}), nil
}
