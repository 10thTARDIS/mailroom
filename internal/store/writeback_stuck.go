// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// Stuck changes: the writeback intents that gave up ('dead'), which the account
// health panel lists and a person can now Retry or Dismiss (#216).
//
// These are operational telemetry, not JMAP-synced objects, so neither action
// appends a change_log row: nothing a client syncs through /changes moves.
// Retry only re-queues the intent (the engine's own write then changes mail the
// way any queued intent does, with its own bookkeeping); Dismiss only records a
// decision. Both run in the caller's RLS-scoped UserTx, so a user can only ever
// reach their own rows, and a row that is not theirs reads exactly like one that
// does not exist.

// Outcomes of a retry or dismiss, per intent.
const (
	// StuckRequeued: a retry put the intent back to pending with its attempts
	// reset; the next writeback pass applies it.
	StuckRequeued = "requeued"
	// StuckResolved: a retry found the change already in place (a move whose
	// target already holds the message), so it was closed rather than re-queued.
	StuckResolved = "resolved"
	// StuckRefused: not retried; Reason says why.
	StuckRefused = "refused"
	// StuckDismissed: a dismiss recorded the decision.
	StuckDismissed = "dismissed"
	// StuckNotFound: no such stuck change for this user and account (never
	// existed, not theirs, or no longer stuck).
	StuckNotFound = "notFound"
)

// DiscardedBy values (migration 00108).
const (
	DiscardedByUser       = "user"
	DiscardedByRetryCheck = "retry_check"
)

// StuckResult is what one intent of a retry or dismiss came to.
type StuckResult struct {
	ID      ulid.ULID
	Outcome string
	Reason  string
}

// stuckRow is a dead intent as the retry decision reads it.
type stuckRow struct {
	id        ulid.ULID
	messageID *ulid.ULID
	op        IntentOp
	payload   []byte
	createdAt time.Time
}

// listStuckForUpdate locks and reads an account's dead intents, optionally
// narrowed to ids, oldest first. ids == nil means every stuck change of the
// account.
func (tx *UserTx) listStuckForUpdate(ctx context.Context, accountID ulid.ULID, ids []ulid.ULID) ([]stuckRow, error) {
	var idStrs []string
	if ids != nil {
		idStrs = make([]string, len(ids))
		for i, id := range ids {
			idStrs[i] = id.String()
		}
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, message_id, op, payload, created_at
		  FROM app.writeback_intents
		 WHERE user_id = $1 AND account_id = $2 AND state = 'dead'
		   AND ($3::text[] IS NULL OR id = ANY($3::text[]))
		 ORDER BY created_at, id COLLATE "C"
		   FOR UPDATE`,
		tx.userID.String(), accountID.String(), idStrs)
	if err != nil {
		return nil, fmt.Errorf("writeback: list stuck intents: %w", err)
	}
	defer rows.Close()
	var out []stuckRow
	for rows.Next() {
		var (
			r      stuckRow
			id     string
			msg    *string
			opText string
		)
		if err := rows.Scan(&id, &msg, &opText, &r.payload, &r.createdAt); err != nil {
			return nil, fmt.Errorf("writeback: scan stuck intent: %w", err)
		}
		if r.id, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("writeback: stuck intent id %q: %w", id, err)
		}
		if msg != nil {
			m, err := ulid.Parse(*msg)
			if err != nil {
				return nil, fmt.Errorf("writeback: stuck intent message id %q: %w", *msg, err)
			}
			r.messageID = &m
		}
		r.op = IntentOp(opText)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("writeback: list stuck intents: %w", err)
	}
	return out, nil
}

// DismissStuckIntents records the owner's decision to stop caring about stuck
// changes: each moves 'dead' -> 'discarded' (terminal, never claimed) with who
// and when. dead_reason is kept as the record of what went wrong. ids == nil
// dismisses every stuck change of the account. Every id asked for gets a result:
// an id that is not a stuck change of this user's account is StuckNotFound.
func (tx *UserTx) DismissStuckIntents(ctx context.Context, accountID ulid.ULID, ids []ulid.ULID) ([]StuckResult, error) {
	rows, err := tx.listStuckForUpdate(ctx, accountID, ids)
	if err != nil {
		return nil, err
	}
	results := make([]StuckResult, 0, len(rows))
	found := make(map[ulid.ULID]bool, len(rows))
	for _, r := range rows {
		found[r.id] = true
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.writeback_intents
			   SET state = 'discarded', claimed_at = NULL,
			       discarded_at = now(), discarded_by = $3
			 WHERE user_id = $1 AND id = $2 AND state = 'dead'`,
			tx.userID.String(), r.id.String(), DiscardedByUser); err != nil {
			return nil, fmt.Errorf("writeback: dismiss stuck intent: %w", err)
		}
		results = append(results, StuckResult{ID: r.id, Outcome: StuckDismissed})
	}
	return append(results, missingStuck(ids, found)...), nil
}

// missingStuck is a StuckNotFound result for each asked-for id that was not found.
func missingStuck(ids []ulid.ULID, found map[ulid.ULID]bool) []StuckResult {
	var out []StuckResult
	for _, id := range ids {
		if !found[id] {
			out = append(out, StuckResult{ID: id, Outcome: StuckNotFound,
				Reason: "That change is no longer listed as stuck."})
		}
	}
	return out
}

// RetryStuckIntents re-checks each stuck change and re-queues it as pending with
// its attempts reset, or says why it did not. ids == nil retries every stuck
// change of the account. The re-check, in order:
//
//  1. THE WRITEBACK SWITCHES STILL APPLY. If writing back is off for the account
//     (its own switch, the instance-wide switch, or the Gmail hold: the same
//     three SQL enqueue consults), nothing is re-queued: a held account stays
//     held, and re-queueing would either bypass the hold or silently move the
//     change into the ingest-only ledger.
//  2. THE MESSAGE STILL EXISTS where the change applies: an op addressed at a
//     message needs a live copy in this account. No copy (moved or expunged on
//     the server) or only stale ones (mailbox recreated) is refused, because
//     the engine would only dead-letter it again.
//  3. THE CHANGE STILL MAKES SENSE: a move whose every live copy is already in
//     the target is resolved (closed, 'retry_check'); and a flag, keyword or
//     move that a NEWER change to the same message has since superseded is
//     refused, because replaying an old delta over a newer one would undo it.
//
// The intent keeps its created_at, so retried changes apply in their original
// order.
func (tx *UserTx) RetryStuckIntents(ctx context.Context, accountID ulid.ULID, ids []ulid.ULID) ([]StuckResult, error) {
	rows, err := tx.listStuckForUpdate(ctx, accountID, ids)
	if err != nil {
		return nil, err
	}
	results := make([]StuckResult, 0, len(rows))
	if len(rows) > 0 {
		// A locking read, like the enqueue's, so a switch flipped concurrently
		// is seen at its new value.
		var live bool
		err := tx.tx.QueryRow(ctx, `
			SELECT COALESCE((SELECT a.writeback_enabled AND NOT `+gmailWritebackHeldSQL+`
			                   FROM app.accounts a
			                  WHERE a.id = $2 AND a.user_id = $1
			                    FOR KEY SHARE OF a), false)
			       AND NOT $3::boolean`,
			tx.userID.String(), accountID.String(), tx.writebackDisabled).Scan(&live)
		if err != nil {
			return nil, fmt.Errorf("writeback: read writeback switches: %w", err)
		}
		if !live {
			for _, r := range rows {
				results = append(results, StuckResult{ID: r.id, Outcome: StuckRefused,
					Reason: "Writing changes back to the mail server is switched off for this account, so nothing was retried."})
			}
			found := make(map[ulid.ULID]bool, len(rows))
			for _, r := range rows {
				found[r.id] = true
			}
			return append(results, missingStuck(ids, found)...), nil
		}
	}
	found := make(map[ulid.ULID]bool, len(rows))
	for _, r := range rows {
		found[r.id] = true
		outcome, reason, err := tx.retryOne(ctx, accountID, r)
		if err != nil {
			return nil, err
		}
		results = append(results, StuckResult{ID: r.id, Outcome: outcome, Reason: reason})
	}
	return append(results, missingStuck(ids, found)...), nil
}

func (tx *UserTx) retryOne(ctx context.Context, accountID ulid.ULID, r stuckRow) (outcome, reason string, err error) {
	// An APPEND creates the message's copy and a header-addressed EXPUNGE names
	// no message row, so neither has a provenance to look for.
	if r.messageID != nil && r.op != IntentAppend {
		targets, err := tx.MessageProvenanceTargetsForAccount(ctx, *r.messageID, accountID)
		if err != nil {
			return "", "", err
		}
		if len(targets) == 0 {
			return StuckRefused, "The message is no longer in this mail account (it was moved or deleted on the server), so there is nothing to apply the change to.", nil
		}
		if targets[0].State != ProvenanceLive {
			return StuckRefused, "The folder holding this message was recreated on the server, so the change no longer applies. Dismiss it.", nil
		}
		var p struct {
			Mailbox string `json:"mailbox"`
			Flag    string `json:"flag"`
			Keyword string `json:"keyword"`
		}
		if len(r.payload) > 0 {
			if err := json.Unmarshal(r.payload, &p); err != nil {
				return StuckRefused, "The change is malformed and can never be applied. Dismiss it.", nil
			}
		}
		if r.op == IntentMove && p.Mailbox != "" {
			already := true
			for _, t := range targets {
				if t.IMAPName != p.Mailbox {
					already = false
					break
				}
			}
			if already {
				if _, err := tx.tx.Exec(ctx, `
					UPDATE app.writeback_intents
					   SET state = 'discarded', claimed_at = NULL,
					       discarded_at = now(), discarded_by = $3
					 WHERE user_id = $1 AND id = $2 AND state = 'dead'`,
					tx.userID.String(), r.id.String(), DiscardedByRetryCheck); err != nil {
					return "", "", fmt.Errorf("writeback: resolve stuck intent: %w", err)
				}
				return StuckResolved, "The message is already in the folder this change moves it to.", nil
			}
		}
		superseded, err := tx.stuckSuperseded(ctx, accountID, r, p.Flag, p.Keyword)
		if err != nil {
			return "", "", err
		}
		if superseded {
			return StuckRefused, "A newer change to the same message has been made since, so replaying this one would undo it. Dismiss it.", nil
		}
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.writeback_intents
		   SET state = 'pending', attempts = 0, claimed_at = NULL,
		       dead_reason = NULL, failed_at = NULL
		 WHERE user_id = $1 AND id = $2 AND state = 'dead'`,
		tx.userID.String(), r.id.String())
	if err != nil {
		return "", "", fmt.Errorf("writeback: requeue stuck intent: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return StuckNotFound, "That change is no longer listed as stuck.", nil
	}
	return StuckRequeued, "", nil
}

// stuckSuperseded reports a later change, still live or already applied, that
// addresses the same thing on the same message: the same flag (either sign), the
// same keyword (either sign) or another move.
func (tx *UserTx) stuckSuperseded(ctx context.Context, accountID ulid.ULID, r stuckRow, flag, keyword string) (bool, error) {
	var q string
	var arg string
	switch r.op {
	case IntentAddFlag, IntentRemoveFlag:
		q, arg = `op IN ('+flag', '-flag') AND payload->>'flag' = $5`, flag
	case IntentAddKeyword, IntentRemoveKeyword:
		q, arg = `op IN ('+kw', '-kw') AND payload->>'keyword' = $5`, keyword
	case IntentMove:
		q, arg = `op = 'move' AND $5::text = $5::text`, ""
	default:
		return false, nil
	}
	var newer bool
	err := tx.tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM app.writeback_intents
			 WHERE user_id = $1 AND account_id = $2 AND message_id = $3
			   AND (created_at, id COLLATE "C") > ($6::timestamptz, $4::text COLLATE "C")
			   AND state IN ('pending', 'inflight', 'applied', 'suppressed')
			   AND `+q+`)`,
		tx.userID.String(), accountID.String(), r.messageID.String(), r.id.String(),
		arg, r.createdAt).Scan(&newer)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("writeback: check stuck intent superseded: %w", err)
	}
	return newer, nil
}
