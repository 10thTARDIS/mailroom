// SPDX-License-Identifier: AGPL-3.0-only

package store

// MESSAGES A SYNC COULD NOT INGEST (#228, migration 00110).
//
// A message that fails ingest is recorded here and stepped over, so the rest of
// its fetch is ingested and the mailbox cursor moves on. The gap check
// (MissingUIDs) finds it again and retries it on its own; each failure is one
// attempt, and after IngestFailureMaxAttempts the row is set aside and the gap
// check stops asking for it. Account health lists set-aside messages with
// Retry and Dismiss. A row is deleted when the message is finally ingested.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/oklog/ulid/v2"
)

// IngestFailureMaxAttempts is how many failed attempts set a message aside.
const IngestFailureMaxAttempts = 3

// IngestFailureRetrySpacing is the least time between two attempts at one
// message (#228 review): the gap check leaves a retrying message alone until
// then, so three attempts span hours, not three five-minute passes.
const IngestFailureRetrySpacing = time.Hour

// ingestFailureErrMax clips the stored error text.
const ingestFailureErrMax = 500

// Ingest failure states (app.ingest_failures.state).
const (
	IngestFailureRetrying  = "retrying"
	IngestFailureSetAside  = "set_aside"
	IngestFailureDismissed = "dismissed"
)

// FailedUID is one message a fetch could not ingest.
type FailedUID struct {
	UID int64
	Err string
}

// IngestFailure is one recorded failure, for account health.
type IngestFailure struct {
	MailboxID     ulid.ULID
	MailboxName   string
	UIDValidity   int64
	UID           int64
	State         string
	Attempts      int
	LastError     string
	FirstFailedAt time.Time
	LastFailedAt  time.Time
}

func clipIngestError(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "�")
	if len(s) <= ingestFailureErrMax {
		return s
	}
	cut := ingestFailureErrMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// RecordIngestFailures records one failed attempt for each message, creating
// the row on the first. A row that reaches IngestFailureMaxAttempts while
// retrying is set aside. A set-aside or dismissed row keeps its state (the
// person decides those) but its error and time are refreshed. It returns the
// UIDs that are set aside after this call.
func (tx *UserTx) RecordIngestFailures(ctx context.Context, accountID, mailboxID ulid.ULID, uidValidity int64, failed []FailedUID) ([]int64, error) {
	if len(failed) == 0 {
		return nil, nil
	}
	// One row per UID: ON CONFLICT DO UPDATE cannot touch a row twice in one
	// statement, so a UID named twice would fail the whole record.
	seen := make(map[int64]bool, len(failed))
	uids := make([]int64, 0, len(failed))
	errs := make([]string, 0, len(failed))
	for _, f := range failed {
		if seen[f.UID] {
			continue
		}
		seen[f.UID] = true
		uids, errs = append(uids, f.UID), append(errs, clipIngestError(f.Err))
	}
	// A previous generation's rows name UIDs that no longer mean anything.
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.ingest_failures
		 WHERE user_id = $1 AND mailbox_id = $2 AND uidvalidity <> $3`,
		tx.userID.String(), mailboxID.String(), uidValidity); err != nil {
		return nil, fmt.Errorf("store: record ingest failures (old generations): %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		INSERT INTO app.ingest_failures AS f (user_id, account_id, mailbox_id, uidvalidity, uid, last_error, state)
		SELECT $1, $2, $3, $4, u.uid, u.err,
		       CASE WHEN 1 >= $7 THEN 'set_aside' ELSE 'retrying' END
		  FROM unnest($5::bigint[], $6::text[]) AS u(uid, err)
		ON CONFLICT (user_id, mailbox_id, uidvalidity, uid) DO UPDATE
		   SET attempts = f.attempts + 1,
		       last_error = EXCLUDED.last_error,
		       last_failed_at = now(),
		       state = CASE WHEN f.state = 'retrying' AND f.attempts + 1 >= $7 THEN 'set_aside'
		                    ELSE f.state END
		RETURNING uid, state`,
		tx.userID.String(), accountID.String(), mailboxID.String(), uidValidity, uids, errs, IngestFailureMaxAttempts)
	if err != nil {
		return nil, fmt.Errorf("store: record ingest failures: %w", err)
	}
	defer rows.Close()
	var aside []int64
	for rows.Next() {
		var uid int64
		var state string
		if err := rows.Scan(&uid, &state); err != nil {
			return nil, fmt.Errorf("store: record ingest failures (scan): %w", err)
		}
		if state == IngestFailureSetAside {
			aside = append(aside, uid)
		}
	}
	return aside, rows.Err()
}

// IngestFailureStates returns the recorded state of every failure in the
// mailbox generation with a UID in [lo, hi].
func (tx *UserTx) IngestFailureStates(ctx context.Context, mailboxID ulid.ULID, uidValidity, lo, hi int64) (map[int64]string, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT uid, state FROM app.ingest_failures
		 WHERE user_id = $1 AND mailbox_id = $2 AND uidvalidity = $3 AND uid BETWEEN $4 AND $5`,
		tx.userID.String(), mailboxID.String(), uidValidity, lo, hi)
	if err != nil {
		return nil, fmt.Errorf("store: ingest failure states: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var uid int64
		var state string
		if err := rows.Scan(&uid, &state); err != nil {
			return nil, fmt.Errorf("store: ingest failure states (scan): %w", err)
		}
		out[uid] = state
	}
	return out, rows.Err()
}

// ClearIngestFailures deletes the rows of messages that have now been ingested.
func (tx *UserTx) ClearIngestFailures(ctx context.Context, mailboxID ulid.ULID, uidValidity int64, uids []int64) error {
	if len(uids) == 0 {
		return nil
	}
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.ingest_failures
		 WHERE user_id = $1 AND mailbox_id = $2 AND uidvalidity = $3 AND uid = ANY($4)`,
		tx.userID.String(), mailboxID.String(), uidValidity, uids); err != nil {
		return fmt.Errorf("store: clear ingest failures: %w", err)
	}
	return nil
}

// IngestFailuresForAccount lists the account's failures that are not
// dismissed, set-aside first, newest first, up to limit. Only the current
// generation of each mailbox is listed: an old generation's UIDs name nothing.
func (tx *UserTx) IngestFailuresForAccount(ctx context.Context, accountID ulid.ULID, limit int) ([]IngestFailure, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT f.mailbox_id, m.imap_name, f.uidvalidity, f.uid, f.state, f.attempts, f.last_error,
		       f.first_failed_at, f.last_failed_at
		  FROM app.ingest_failures f
		  JOIN app.mailboxes m ON m.id = f.mailbox_id AND m.user_id = f.user_id
		 WHERE f.user_id = $1 AND f.account_id = $2 AND f.state <> 'dismissed'
		   AND f.uidvalidity = m.uidvalidity
		 ORDER BY (f.state = 'set_aside') DESC, f.last_failed_at DESC, f.uid DESC
		 LIMIT $3`,
		tx.userID.String(), accountID.String(), limit)
	if err != nil {
		return nil, fmt.Errorf("store: ingest failures for account: %w", err)
	}
	defer rows.Close()
	var out []IngestFailure
	for rows.Next() {
		var f IngestFailure
		var mbox string
		if err := rows.Scan(&mbox, &f.MailboxName, &f.UIDValidity, &f.UID, &f.State, &f.Attempts,
			&f.LastError, &f.FirstFailedAt, &f.LastFailedAt); err != nil {
			return nil, fmt.Errorf("store: ingest failures for account (scan): %w", err)
		}
		if f.MailboxID, err = ulid.Parse(mbox); err != nil {
			return nil, fmt.Errorf("store: parse mailbox id %q: %w", mbox, err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// IngestFailureCounts counts the account's retrying and set-aside failures in
// each mailbox's current generation.
func (tx *UserTx) IngestFailureCounts(ctx context.Context, accountID ulid.ULID) (retrying, setAside int, err error) {
	if err := tx.tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE f.state = 'retrying'),
		       count(*) FILTER (WHERE f.state = 'set_aside')
		  FROM app.ingest_failures f
		  JOIN app.mailboxes m ON m.id = f.mailbox_id AND m.user_id = f.user_id
		 WHERE f.user_id = $1 AND f.account_id = $2 AND f.uidvalidity = m.uidvalidity`,
		tx.userID.String(), accountID.String()).Scan(&retrying, &setAside); err != nil {
		return 0, 0, fmt.Errorf("store: ingest failure counts: %w", err)
	}
	return retrying, setAside, nil
}

// IngestFailureRef names one recorded failure.
type IngestFailureRef struct {
	MailboxID   ulid.ULID
	UIDValidity int64
	UID         int64
}

// RetryIngestFailures puts set-aside failures of the account back to retrying
// with no attempts counted, so the next gap check fetches them again. refs nil
// means every set-aside failure of the account. It returns how many changed.
//
// The mailboxes involved are made due for observation at once (their reap
// stamp and observation baseline cleared), so the gap check runs on the next
// pass instead of up to a day later (#228 review). That is sync bookkeeping,
// not a JMAP-visible change.
func (tx *UserTx) RetryIngestFailures(ctx context.Context, accountID ulid.ULID, refs []IngestFailureRef) (int64, error) {
	n, err := tx.moveIngestFailures(ctx, accountID, refs, "state = 'retrying', attempts = 0", "f.state = 'set_aside'")
	if err != nil || n == 0 {
		return n, err
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.mailboxes m SET last_reaped_at = NULL, last_observed_full_at = NULL
		 WHERE m.user_id = $1 AND m.account_id = $2
		   AND EXISTS (SELECT 1 FROM app.ingest_failures f
		                WHERE f.user_id = m.user_id AND f.mailbox_id = m.id
		                  AND f.state = 'retrying' AND f.attempts = 0)`,
		tx.userID.String(), accountID.String()); err != nil {
		return 0, fmt.Errorf("store: retry ingest failures (make due): %w", err)
	}
	return n, nil
}

// DismissIngestFailures stops set-aside or retrying failures of the account
// being shown or retried. refs nil means all of them. It returns how many
// changed.
func (tx *UserTx) DismissIngestFailures(ctx context.Context, accountID ulid.ULID, refs []IngestFailureRef) (int64, error) {
	return tx.moveIngestFailures(ctx, accountID, refs, "state = 'dismissed'", "f.state <> 'dismissed'")
}

func (tx *UserTx) moveIngestFailures(ctx context.Context, accountID ulid.ULID, refs []IngestFailureRef, set, from string) (int64, error) {
	args := []any{tx.userID.String(), accountID.String()}
	where := ""
	if refs != nil {
		if len(refs) == 0 {
			return 0, nil
		}
		mbs := make([]string, len(refs))
		gens := make([]int64, len(refs))
		uids := make([]int64, len(refs))
		for i, r := range refs {
			mbs[i], gens[i], uids[i] = r.MailboxID.String(), r.UIDValidity, r.UID
		}
		args = append(args, mbs, gens, uids)
		where = ` AND (f.mailbox_id, f.uidvalidity, f.uid) IN
		          (SELECT * FROM unnest($3::text[], $4::bigint[], $5::bigint[]))`
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.ingest_failures f SET `+set+`
		 WHERE f.user_id = $1 AND f.account_id = $2 AND `+from+where, args...)
	if err != nil {
		return 0, fmt.Errorf("store: update ingest failures: %w", err)
	}
	return tag.RowsAffected(), nil
}

// IsPerMessageIngestError reports whether an ingest error is about the one
// message being stored, so stepping over it and retrying it later is right
// (#228). Fail closed: only PostgreSQL refusing the row's DATA counts — class
// 22 (data exception, such as an invalid byte sequence), 23 (integrity
// constraint) and 54 (program limit exceeded, such as an index row too
// large). Everything else — a connection, a timeout, the quota or scanner
// pausing the account, the blob store — is an outage and fails the fetch.
func IsPerMessageIngestError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch {
	case strings.HasPrefix(pgErr.Code, "22"), strings.HasPrefix(pgErr.Code, "23"), strings.HasPrefix(pgErr.Code, "54"):
		return true
	}
	return false
}
