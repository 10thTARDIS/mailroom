// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/officetext"
)

// SEARCH INSIDE OFFICE AND OPENDOCUMENT ATTACHMENTS (ADR-058 §9, #21).
//
// This file is the store half: the per-attachment extraction RECORD
// (app.attachments.text_*), the sealed text (app.attachment_text), the queue the
// backfill walks, and the census the report and Settings read. The extraction
// itself is internal/attachtext; this package never parses a document and never
// holds a key. It stores ciphertext it is handed and says what it holds.
//
// THE LOAD-BEARING INVARIANT, here. A stored text is part of the searchable
// content of an Email, and the indexer follows the Email change stream, so every
// write that adds or removes indexed text (RecordTextOutcomes, and
// purgeAttachmentText on switching off) appends an Email `updated` change row in
// THE SAME TRANSACTION. A refusal changes nothing the index holds and appends
// none. TestRecordTextOutcomesAppendsOneChangeRow is the guard, and it has been
// probed by deleting the append.

// Job kinds. Both are in jobPayloadKeys.
const (
	// AttachmentExtractJobKind extracts ONE message's pending Office/ODF parts.
	// It is what ingest enqueues for new mail.
	AttachmentExtractJobKind = "attachment_extract"
	// AttachmentBackfillJobKind is the low-priority, rate-limited stream over
	// mail that was stored before the feature (or while it was off).
	AttachmentBackfillJobKind = "attachment_backfill"
)

// The extraction states of app.attachments.text_state. NULL is "not yet visited".
const (
	TextExtracted = "extracted"
	TextRefused   = "refused"
	TextFailed    = "failed"
)

// IndexClipBytes is the most text of ONE attachment the search index takes
// (search.MaxAttachmentTextBytes is defined as this). A stored text longer than
// this is indexed in part, and the report counts those.
const IndexClipBytes = 1 << 20

// MaxTextAttempts is how many transient faults one attachment is given before it
// is recorded as failed and left alone.
const MaxTextAttempts = 3

// textCandidateSQL is the cheap SQL pre-filter for "could be an Office or
// OpenDocument file". It over-includes on purpose (the extractor's own reading of
// the declared type and name, officetext.Candidate, has the last word) and it is
// the SAME predicate, character for character, as the partial index
// attachments_user_text_pending in migration 00106, because the planner uses the
// index only when it can see the query's predicate implies the index's.
const textCandidateSQL = `text_state IS NULL
		   AND (filename ~* '\.(docx|xlsx|pptx|odt|ods|odp|docm|dotm|xlsm|xltm|xlam|pptm|potm|ppsm|ppam|sldm|doc|dot|xls|xlt|xla|ppt|pps|pot|xlsb)$'
		        OR content_type ~* 'opendocument|openxmlformats|macroenabled|msword|ms-excel|ms-powerpoint')`

// AttachmentSearchEnabled reports the user's "Search inside attachments" switch.
// A user who has never opened Settings has no desk_preferences row, and the
// default is ON, so absence reads as true: the feature is on for everyone until
// they turn it off (operator decision, ADR-058 §9).
func (tx *UserTx) AttachmentSearchEnabled(ctx context.Context) (bool, error) {
	var on bool
	if err := tx.tx.QueryRow(ctx, `
		SELECT COALESCE((SELECT attachment_search_enabled FROM app.desk_preferences
		                  WHERE user_id = $1), true)`,
		tx.userID.String()).Scan(&on); err != nil {
		return false, fmt.Errorf("store: attachment search enabled: %w", err)
	}
	return on, nil
}

// attachmentSearchEnabledForShare is AttachmentSearchEnabled with a share lock on
// the preferences row, so a concurrent switch-off (an UPDATE of that row) waits
// for this transaction instead of interleaving with it: either the write below
// commits first and the purge deletes it, or the switch commits first and this
// transaction sees it off and writes nothing.
//
// THE ROW IS MATERIALISED FIRST (GetDeskPreferences, which also appends the
// DeskPreferences created change row, as every first read does). FOR SHARE on a
// row that does not exist locks nothing, so a user who had never opened Settings
// had no lock for a switch-off to wait on, and an extraction could commit text
// after the purge had run. With the row there, the two serialise.
func (tx *UserTx) attachmentSearchEnabledForShare(ctx context.Context) (bool, error) {
	if _, err := tx.GetDeskPreferences(ctx); err != nil {
		return false, err
	}
	var on bool
	err := tx.tx.QueryRow(ctx, `
		SELECT attachment_search_enabled FROM app.desk_preferences
		 WHERE user_id = $1 FOR SHARE`,
		tx.userID.String()).Scan(&on)
	if err != nil {
		return false, fmt.Errorf("store: attachment search enabled (share): %w", err)
	}
	return on, nil
}

// AttachmentExtractPayload is the whole payload of an attachment_extract job:
// the message id and nothing else (jobPayloadKeys).
type AttachmentExtractPayload struct {
	MessageID string `json:"message_id"`
}

// EnqueueAttachmentExtract queues one extraction job for a message that has just
// been stored, IF the user's switch is on and at least one of its parts could be
// an Office or OpenDocument file by its declared type or name. It is in the
// caller's transaction (ingest's), under a savepoint, and FAILS SOFT: a failure
// to queue must never cost a message its arrival, and the backfill finds the
// message anyway because its parts are stored pending.
func (tx *UserTx) EnqueueAttachmentExtract(ctx context.Context, messageID ulid.ULID, parts []AttachmentRow) (queued bool, err error) {
	candidate := false
	for _, p := range parts {
		if _, _, ok := officetext.Candidate(p.ContentType, p.Filename); ok {
			candidate = true
			break
		}
	}
	if !candidate {
		return false, nil
	}
	on, err := tx.AttachmentSearchEnabled(ctx)
	if err != nil || !on {
		return false, err
	}
	payload, err := json.Marshal(AttachmentExtractPayload{MessageID: messageID.String()})
	if err != nil {
		return false, fmt.Errorf("store: attachment extract payload: %w", err)
	}
	sp, err := tx.tx.Begin(ctx) // SAVEPOINT
	if err != nil {
		return false, nil
	}
	tag, err := sp.Exec(ctx, `
		INSERT INTO app.jobs (id, user_id, kind, fire_at, payload, idempotency_key)
		VALUES ($1, $2, $3, now(), $4, $5)
		ON CONFLICT (idempotency_key) WHERE state IN ('pending', 'running')
		DO NOTHING`,
		NewULID().String(), tx.userID.String(), AttachmentExtractJobKind, payload,
		AttachmentExtractJobKind+":"+messageID.String())
	if err != nil {
		_ = sp.Rollback(ctx)
		slog.WarnContext(ctx, "store: could not queue attachment text extraction; the backfill will find it",
			"message_id", messageID.String(), "err", err)
		return false, nil
	}
	if err := sp.Commit(ctx); err != nil {
		return false, nil
	}
	return tag.RowsAffected() == 1, nil
}

// EnsureAttachmentBackfill schedules the user's backfill tick at fireAt, unless
// one is already pending or running (excludeJobID is the running tick itself, so
// a reschedule from inside its own handler does not see itself). It reports
// whether a job was queued.
func (tx *UserTx) EnsureAttachmentBackfill(ctx context.Context, fireAt time.Time, excludeJobID ulid.ULID) (bool, error) {
	return tx.EnsureRecurringUserJob(ctx, AttachmentBackfillJobKind, fireAt, excludeJobID)
}

// TextPart is one attachment awaiting extraction.
type TextPart struct {
	AttachmentID ulid.ULID
	PartPath     string
	Filename     string
	ContentType  string
}

// PendingTextParts lists a message's attachments that have not been visited (and
// have not exhausted their attempts), in part order. It is what one extraction
// job works on, so a part recorded refused or extracted is never read twice.
func (tx *UserTx) PendingTextParts(ctx context.Context, messageID ulid.ULID) ([]TextPart, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, part_path, COALESCE(filename, ''), content_type
		  FROM app.attachments
		 WHERE user_id = $1 AND message_id = $2
		   AND text_attempts < $3
		   AND `+textCandidateSQL+`
		 ORDER BY part_path`,
		tx.userID.String(), messageID.String(), MaxTextAttempts)
	if err != nil {
		return nil, fmt.Errorf("store: pending text parts: %w", err)
	}
	defer rows.Close()
	var out []TextPart
	for rows.Next() {
		var p TextPart
		var id string
		if err := rows.Scan(&id, &p.PartPath, &p.Filename, &p.ContentType); err != nil {
			return nil, fmt.Errorf("store: scan text part: %w", err)
		}
		if p.AttachmentID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse attachment id %q: %w", id, err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PendingTextMessages is the backfill's next batch: up to limit messages that
// still have a candidate part to visit, NEWEST FIRST by the time they were
// received (then by id, so the order is total). The partial index
// attachments_user_text_pending holds only unvisited candidates, so the work is
// the work left, not the size of the mailbox, and no cursor has to be kept:
// every part that is visited leaves the set.
func (tx *UserTx) PendingTextMessages(ctx context.Context, limit int) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT m.id
		  FROM app.messages m
		  JOIN (SELECT DISTINCT message_id FROM app.attachments
		         WHERE user_id = $1 AND text_attempts < $3
		           AND `+textCandidateSQL+`) p
		    ON p.message_id = m.id
		 WHERE m.user_id = $1
		 ORDER BY m.received_at DESC, m.id DESC
		 LIMIT $2`,
		tx.userID.String(), limit, MaxTextAttempts)
	if err != nil {
		return nil, fmt.Errorf("store: pending text messages: %w", err)
	}
	defer rows.Close()
	var out []ulid.ULID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: scan pending message: %w", err)
		}
		u, err := ulid.Parse(id)
		if err != nil {
			return nil, fmt.Errorf("store: parse message id %q: %w", id, err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// TextOutcome is what became of one attachment.
type TextOutcome struct {
	AttachmentID ulid.ULID
	// State is TextExtracted or TextRefused. Empty with Transient set records a
	// transient fault (attempts+1; failed once MaxTextAttempts is reached).
	State  string
	Reason string
	// Transient marks a fault that says nothing about the file.
	Transient bool
	// Extracted only: the sealed text, its length in characters, and the SHA-256
	// of the text (the value of extracted_text_hash).
	Sealed   []byte
	Chars    int
	Bytes    int
	TextHash []byte
}

// RecordTextOutcomes writes what became of a message's attachments, all in this
// one transaction, and appends ONE Email `updated` change row when any text was
// stored (the indexer's cue to re-read the message). Refusals and transient
// faults change nothing the index holds and append none.
//
// It writes nothing when the user's switch is off: the check takes a share lock
// on the preferences row, so a switch-off racing this write either commits first
// (and this writes nothing) or waits for this transaction (and its purge then
// deletes what was written). Only parts still pending are touched: a part that
// already has a state keeps it.
func (tx *UserTx) RecordTextOutcomes(ctx context.Context, messageID ulid.ULID, outcomes []TextOutcome) (stored bool, err error) {
	if len(outcomes) == 0 {
		return false, nil
	}
	on, err := tx.attachmentSearchEnabledForShare(ctx)
	if err != nil || !on {
		return false, err
	}
	for _, o := range outcomes {
		switch {
		case o.State == TextExtracted:
			// THE HELD STATE IS ENFORCED WHERE THE TEXT IS WRITTEN. The worker's gate
			// read the verdict seconds ago, before the extraction; a re-scan that
			// flagged the part (or a revoked release) since then has already run its
			// drop, which only sees rows that are already 'extracted'. So the row is
			// locked here (FOR UPDATE, serialising with writeVerdicts and the revoke)
			// and the verdict re-read: a part that is held now is recorded refused,
			// with no text and no change row.
			var status string
			var released bool
			err := tx.tx.QueryRow(ctx, `
				SELECT a.scan_status,
				       EXISTS (SELECT 1 FROM app.attachment_releases r
				                WHERE r.user_id = a.user_id AND r.part_hash = a.part_hash)
				  FROM app.attachments a
				 WHERE a.user_id = $1 AND a.message_id = $2 AND a.id = $3 AND a.text_state IS NULL
				   FOR UPDATE OF a`,
				tx.userID.String(), messageID.String(), o.AttachmentID.String()).Scan(&status, &released)
			if isNoRows(err) {
				continue // already has a state, or is not this message's
			}
			if err != nil {
				return false, fmt.Errorf("store: lock attachment for text: %w", err)
			}
			if (status == ScanFlagged || status == "unknown") && !released {
				if _, err := tx.tx.Exec(ctx, `
					UPDATE app.attachments
					   SET text_state = 'refused', text_reason = 'quarantined', text_at = now()
					 WHERE user_id = $1 AND id = $2`,
					tx.userID.String(), o.AttachmentID.String()); err != nil {
					return false, fmt.Errorf("store: record held at write: %w", err)
				}
				continue
			}
			tag, err := tx.tx.Exec(ctx, `
				UPDATE app.attachments
				   SET text_state = 'extracted', text_reason = NULL, text_at = now(),
				       extracted_text_hash = $4
				 WHERE user_id = $1 AND message_id = $2 AND id = $3 AND text_state IS NULL`,
				tx.userID.String(), messageID.String(), o.AttachmentID.String(), o.TextHash)
			if err != nil {
				return false, fmt.Errorf("store: record extracted text: %w", err)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			if _, err := tx.tx.Exec(ctx, `
				INSERT INTO app.attachment_text (attachment_id, user_id, message_id, sealed, chars, bytes)
				VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (attachment_id) DO UPDATE
				   SET sealed = EXCLUDED.sealed, chars = EXCLUDED.chars, bytes = EXCLUDED.bytes, created_at = now()`,
				o.AttachmentID.String(), tx.userID.String(), messageID.String(), o.Sealed, o.Chars, o.Bytes); err != nil {
				return false, fmt.Errorf("store: write attachment text: %w", err)
			}
			stored = true
		case o.State == TextRefused:
			if _, err := tx.tx.Exec(ctx, `
				UPDATE app.attachments
				   SET text_state = 'refused', text_reason = $4, text_at = now()
				 WHERE user_id = $1 AND message_id = $2 AND id = $3 AND text_state IS NULL`,
				tx.userID.String(), messageID.String(), o.AttachmentID.String(), o.Reason); err != nil {
				return false, fmt.Errorf("store: record refusal: %w", err)
			}
		case o.Transient:
			if _, err := tx.tx.Exec(ctx, `
				UPDATE app.attachments
				   SET text_attempts = text_attempts + 1, text_at = now(),
				       text_state  = CASE WHEN text_attempts + 1 >= $4 THEN 'failed' ELSE NULL END,
				       text_reason = CASE WHEN text_attempts + 1 >= $4 THEN $5 ELSE NULL END
				 WHERE user_id = $1 AND message_id = $2 AND id = $3 AND text_state IS NULL`,
				tx.userID.String(), messageID.String(), o.AttachmentID.String(),
				MaxTextAttempts, o.Reason); err != nil {
				return false, fmt.Errorf("store: record transient fault: %w", err)
			}
		}
	}
	if stored {
		if _, err := tx.AppendChange(ctx, ObjectEmail, messageID, OpUpdated); err != nil {
			return false, err
		}
	}
	return stored, nil
}

// SealedText is one stored, still-sealed attachment text.
type SealedText struct {
	AttachmentID ulid.ULID
	MessageID    ulid.ULID
	Sealed       []byte
}

// AttachmentTexts reads the sealed texts of the given messages (the indexer's
// read), in attachment order. Opening them is the caller's: this package holds
// no key.
func (tx *UserTx) AttachmentTexts(ctx context.Context, messageIDs []ulid.ULID) ([]SealedText, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT t.attachment_id, t.message_id, t.sealed
		  FROM app.attachment_text t
		  JOIN app.attachments a ON a.id = t.attachment_id AND a.user_id = t.user_id
		 WHERE t.user_id = $1 AND t.message_id = ANY($2::text[])
		   -- defence in depth: a part that is held and not released is never handed
		   -- to the indexer, whatever its text row says.
		   AND (a.scan_status NOT IN ('flagged', 'unknown')
		        OR EXISTS (SELECT 1 FROM app.attachment_releases r
		                    WHERE r.user_id = a.user_id AND r.part_hash = a.part_hash))
		 ORDER BY t.message_id, a.part_path`,
		tx.userID.String(), ulidStrings(messageIDs))
	if err != nil {
		return nil, fmt.Errorf("store: attachment texts: %w", err)
	}
	defer rows.Close()
	var out []SealedText
	for rows.Next() {
		var t SealedText
		var aid, mid string
		if err := rows.Scan(&aid, &mid, &t.Sealed); err != nil {
			return nil, fmt.Errorf("store: scan attachment text: %w", err)
		}
		if t.AttachmentID, err = ulid.Parse(aid); err != nil {
			return nil, err
		}
		if t.MessageID, err = ulid.Parse(mid); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// purgeAttachmentText removes every stored attachment text of the user and puts
// every attachment back to "not yet visited", in the caller's transaction. It is
// what switching "Search inside attachments" OFF does: nothing is kept (not the
// text, not the hash, not the record of what was refused), so switching it back
// on starts a clean backfill. One Email change row per message that HAD text, so
// the indexer drops it from the index.
func (tx *UserTx) purgeAttachmentText(ctx context.Context) error {
	rows, err := tx.tx.Query(ctx, `
		DELETE FROM app.attachment_text WHERE user_id = $1 RETURNING message_id`,
		tx.userID.String())
	if err != nil {
		return fmt.Errorf("store: delete attachment text: %w", err)
	}
	seen := map[ulid.ULID]bool{}
	var msgs []ulid.ULID
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return fmt.Errorf("store: scan purged message: %w", err)
		}
		u, err := ulid.Parse(s)
		if err != nil {
			rows.Close()
			return err
		}
		if !seen[u] {
			seen[u] = true
			msgs = append(msgs, u)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: delete attachment text: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.attachments
		   SET text_state = NULL, text_reason = NULL, text_attempts = 0, text_at = NULL,
		       extracted_text_hash = NULL
		 WHERE user_id = $1
		   AND (text_state IS NOT NULL OR text_attempts <> 0 OR extracted_text_hash IS NOT NULL)`,
		tx.userID.String()); err != nil {
		return fmt.Errorf("store: reset attachment text state: %w", err)
	}
	return tx.AppendChanges(ctx, ObjectEmail, msgs, OpUpdated)
}

// TextCensusRow is one group of attachments: what they claim to be, and what has
// become of them. Counts only; no file names.
type TextCensusRow struct {
	ContentType string
	Ext         string
	State       string // "" = pending
	Reason      string
	N           int64
}

// TextCensus is the read-only measurement behind `mailroom-admin
// attachment-text-report` and Settings' progress line. Groups are classified by
// the caller with officetext.Candidate (the same function the job uses).
type TextCensus struct {
	Rows []TextCensusRow
	// PendingMessages is how many messages still have a candidate part to visit.
	PendingMessages int64
	// NewestPending is when the newest such message was received: the position
	// the newest-first backfill has reached ("nil" when nothing is pending).
	NewestPending *time.Time
	// ClippedByIndex is how many extracted attachments have more text than the
	// index takes per attachment (IndexClipBytes): indexed in part. The per-message
	// total cap can clip further and is not counted here.
	ClippedByIndex int64
	// Enabled is the user's switch.
	Enabled bool
	// BackfillQueued reports whether a backfill job is outstanding.
	BackfillQueued bool
}

// TextCensus counts the user's candidate attachments by declared type, extension,
// state and reason. It reads app.attachments only, never a document.
func (tx *UserTx) TextCensus(ctx context.Context) (TextCensus, error) {
	var c TextCensus
	on, err := tx.AttachmentSearchEnabled(ctx)
	if err != nil {
		return c, err
	}
	c.Enabled = on
	rows, err := tx.tx.Query(ctx, `
		SELECT lower(split_part(content_type, ';', 1)),
		       COALESCE(lower(substring(filename from '\.([^.]+)$')), ''),
		       COALESCE(text_state, ''), COALESCE(text_reason, ''), count(*)
		  FROM app.attachments
		 WHERE user_id = $1
		   AND (filename ~* '\.(docx|xlsx|pptx|odt|ods|odp|docm|dotm|xlsm|xltm|xlam|pptm|potm|ppsm|ppam|sldm|doc|dot|xls|xlt|xla|ppt|pps|pot|xlsb)$'
		        OR content_type ~* 'opendocument|openxmlformats|macroenabled|msword|ms-excel|ms-powerpoint')
		 GROUP BY 1, 2, 3, 4`,
		tx.userID.String())
	if err != nil {
		return c, fmt.Errorf("store: text census: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r TextCensusRow
		if err := rows.Scan(&r.ContentType, &r.Ext, &r.State, &r.Reason, &r.N); err != nil {
			return c, fmt.Errorf("store: scan text census: %w", err)
		}
		c.Rows = append(c.Rows, r)
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	rows.Close()
	if err := tx.tx.QueryRow(ctx, `
		SELECT count(*), max(m.received_at)
		  FROM app.messages m
		 WHERE m.user_id = $1
		   AND m.id IN (SELECT message_id FROM app.attachments
		                 WHERE user_id = $1 AND text_attempts < $2
		                   AND `+textCandidateSQL+`)`,
		tx.userID.String(), MaxTextAttempts).Scan(&c.PendingMessages, &c.NewestPending); err != nil {
		return c, fmt.Errorf("store: text census position: %w", err)
	}
	if err := tx.tx.QueryRow(ctx, `
		SELECT count(*) FROM app.attachment_text WHERE user_id = $1 AND bytes > $2`,
		tx.userID.String(), IndexClipBytes).Scan(&c.ClippedByIndex); err != nil {
		return c, fmt.Errorf("store: text census clipped: %w", err)
	}
	if err := tx.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM app.jobs
		                WHERE user_id = $1 AND kind = $2 AND state IN ('pending', 'running'))`,
		tx.userID.String(), AttachmentBackfillJobKind).Scan(&c.BackfillQueued); err != nil {
		return c, fmt.Errorf("store: text census job: %w", err)
	}
	return c, nil
}

// requeueReleasedText puts back to "not yet visited" every attachment carrying
// the released content whose text was refused BECAUSE IT WAS HELD, and queues one
// extraction job per message, in the release's own transaction, but only when the
// user's switch is on (off leaves nothing recorded to reset). A release is the
// user saying the bytes are fine: the words inside should then be searchable.
// The job still runs the whole gate sequence, so a release of other content, or
// a re-flag, changes nothing about what it may read.
func (tx *UserTx) requeueReleasedText(ctx context.Context, partHash []byte) error {
	on, err := tx.AttachmentSearchEnabled(ctx)
	if err != nil || !on {
		return err
	}
	rows, err := tx.tx.Query(ctx, `
		UPDATE app.attachments
		   SET text_state = NULL, text_reason = NULL, text_attempts = 0, text_at = NULL
		 WHERE user_id = $1 AND part_hash = $2
		   AND text_state = 'refused' AND text_reason = 'quarantined'
		RETURNING message_id`, tx.userID.String(), partHash)
	if err != nil {
		return fmt.Errorf("store: requeue released text: %w", err)
	}
	seen := map[string]bool{}
	var msgs []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return fmt.Errorf("store: scan released message: %w", err)
		}
		if !seen[m] {
			seen[m] = true
			msgs = append(msgs, m)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store: requeue released text: %w", err)
	}
	for _, m := range msgs {
		payload, err := json.Marshal(AttachmentExtractPayload{MessageID: m})
		if err != nil {
			return err
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.jobs (id, user_id, kind, fire_at, payload, idempotency_key)
			VALUES ($1, $2, $3, now(), $4, $5)
			ON CONFLICT (idempotency_key) WHERE state IN ('pending', 'running')
			DO NOTHING`,
			NewULID().String(), tx.userID.String(), AttachmentExtractJobKind, payload,
			AttachmentExtractJobKind+":"+m); err != nil {
			return fmt.Errorf("store: enqueue released text: %w", err)
		}
	}
	return nil
}

// dropBlockedText takes the extracted text away from attachments that are NOW held
// (a verdict moved to flagged or unknown, or a release was revoked) and are not
// released: the text is deleted, the part is recorded as refused because held, and
// an Email change row per message makes the indexer drop the words. A held file is
// never searchable, including one that was clean when it was read. In the caller's
// transaction, restricted to the messages whose parts just changed.
func (tx *UserTx) dropBlockedText(ctx context.Context, messageIDs []ulid.ULID) error {
	if len(messageIDs) == 0 {
		return nil
	}
	rows, err := tx.tx.Query(ctx, `
		UPDATE app.attachments a
		   SET text_state = 'refused', text_reason = 'quarantined', text_at = now(),
		       extracted_text_hash = NULL
		 WHERE a.user_id = $1 AND a.message_id = ANY($2::text[])
		   AND a.text_state = 'extracted'
		   AND a.scan_status IN ('flagged', 'unknown')
		   AND NOT EXISTS (SELECT 1 FROM app.attachment_releases r
		                    WHERE r.user_id = a.user_id AND r.part_hash = a.part_hash)
		RETURNING a.id, a.message_id`,
		tx.userID.String(), ulidStrings(messageIDs))
	if err != nil {
		return fmt.Errorf("store: drop text of held attachments: %w", err)
	}
	var ids []string
	seen := map[ulid.ULID]bool{}
	var msgs []ulid.ULID
	for rows.Next() {
		var id, m string
		if err := rows.Scan(&id, &m); err != nil {
			rows.Close()
			return fmt.Errorf("store: scan dropped text: %w", err)
		}
		ids = append(ids, id)
		u, perr := ulid.Parse(m)
		if perr != nil {
			rows.Close()
			return perr
		}
		if !seen[u] {
			seen[u] = true
			msgs = append(msgs, u)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.attachment_text WHERE user_id = $1 AND attachment_id = ANY($2::text[])`,
		tx.userID.String(), ids); err != nil {
		return fmt.Errorf("store: delete text of held attachments: %w", err)
	}
	return tx.AppendChanges(ctx, ObjectEmail, msgs, OpUpdated)
}
