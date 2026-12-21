// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// This file records parsed RFC 8098 MDNs (read receipts) into app.mdn_events and
// reads them back for the sent message (migration 00115).
//
// IT IS THE SIBLING OF dsn.go and keeps its three promises:
//
//   - CRASH ISOLATION. RecordMDN runs inside the INGEST transaction, so every
//     write sits under ONE outer savepoint; any failure rolls back only the MDN
//     work and the carrying message still ingests (SQLSTATE 25P02 otherwise).
//   - LINK, THEN VERIFY. A row is written only for an MDN that names a message
//     this user sent through Mailroom; one that names nothing we sent is
//     ordinary mail and owes no row and no change_log row.
//
//     A row is VERIFIED only when the MDN's From address was authenticated by
//     the verdicts ingest already holds (the caller passes that fact in as
//     Authenticated; nothing is re-checked here) AND that address is one the
//     sent message went to AND the report's own Final-Recipient and
//     Original-Recipient, when present, agree with it. The report fields are
//     written by whoever sent the MDN and are NEVER proof: anyone who knows a
//     Message-ID can write one. A claim that fails any of that is still
//     recorded, marked unverified, and a client must show it as a claim ("not
//     verified"), never as "read on ...".
//   - CHANGE ROWS. A recorded MDN changes two JMAP-visible things: the
//     submission (its mdnBlobIds and deliveryStatus.displayed) and the sent
//     Email (its `receipts` property). Each gets exactly one `updated` row, in
//     the same transaction, and a replayed or unmatched MDN gets none.

// MDNRecord is one parsed MDN, as ingest hands it to RecordMDN.
type MDNRecord struct {
	// OriginalMessageID is the Message-ID the MDN answers.
	OriginalMessageID string
	// FinalRecipient and OriginalRecipient are what the answering program named;
	// FromAddress is the MDN message's own From. Any of them may match the
	// address the sent message went to (an alias, a forward).
	FinalRecipient    string
	OriginalRecipient string
	FromAddress       string
	// Authenticated is whether FromAddress is authenticated for its domain by
	// the stored auth verdicts (DMARC pass under a trusted Authentication-Results,
	// or Mailroom's own aligned DKIM pass). The caller decides it from what ingest
	// already recorded; RecordMDN does not verify anything itself.
	Authenticated bool
	// Disposition is the RFC 8098 type; ActionMode and SendingMode are kept as
	// written, for display only.
	Disposition string
	ActionMode  string
	SendingMode string
	// ReportedAt is the MDN's own Date, clamped to now by RecordMDN.
	ReportedAt time.Time
	// AccountID and ArrivingMailboxID say where the MDN message arrived. When
	// both are set and the receipt is VERIFIED, RecordMDN files the MDN message
	// out of the Inbox (see fileMatchedMDN). Zero values file nothing.
	AccountID         ulid.ULID
	ArrivingMailboxID ulid.ULID
}

var mdnDispositions = map[string]bool{
	"displayed": true, "dispatched": true, "processed": true,
	"deleted": true, "denied": true, "failed": true,
}

// MDNEvent is a stored receipt (the read projection).
type MDNEvent struct {
	ID                 ulid.ULID
	OriginMessageID    *ulid.ULID
	OriginSubmissionID *ulid.ULID
	MDNMessageID       *ulid.ULID
	// MDNContentHash is the stored bytes of the MDN message, which is its JMAP
	// blob id; nil once that message has been deleted for good.
	MDNContentHash []byte
	Recipient      string
	// Verified is true only for an MDN from an authenticated address that the
	// message was sent to (see the file header). Unverified is a claim.
	Verified    bool
	Disposition string
	ActionMode  string
	SendingMode string
	ReportedAt  time.Time
}

// RecordMDN persists a parsed MDN best-effort and reports whether it recorded a
// row. mdnMessageID is the ingested MDN message itself. It never fails the
// caller over receipt bookkeeping (see the file header on crash isolation): a
// problem returns (false, nil).
func (tx *UserTx) RecordMDN(ctx context.Context, mdnMessageID ulid.ULID, rec MDNRecord) (bool, error) {
	if !mdnDispositions[rec.Disposition] || strings.TrimSpace(rec.OriginalMessageID) == "" {
		return false, nil
	}
	outer, err := tx.tx.Begin(ctx) // SAVEPOINT around ALL MDN work
	if err != nil {
		return false, nil
	}
	recorded, verified, err := recordMDNUnder(ctx, outer, tx.userID, mdnMessageID, rec)
	if err != nil || !recorded {
		_ = outer.Rollback(ctx) // ROLLBACK TO SAVEPOINT — ingest tx stays usable
		return false, nil
	}
	// FILE A MATCHED RECEIPT OUT OF THE INBOX, under the same savepoint, so a
	// failure here rolls the whole record back rather than half of it.
	//
	// ONLY A VERIFIED RECEIPT IS FILED. An unverified one is a claim anyone could
	// forge by knowing a Message-ID, and hiding it would let a forger bury mail
	// of their choosing; it stays in the Inbox as ordinary mail, where the user
	// can see it. An unmatched or malformed MDN never reaches this point.
	if mdnFilesOutOfInbox(verified, rec.AccountID) {
		if err := tx.fileMatchedMDN(ctx, mdnMessageID, rec.AccountID, rec.ArrivingMailboxID); err != nil {
			_ = outer.Rollback(ctx)
			return false, nil
		}
	}
	if err := outer.Commit(ctx); err != nil { // RELEASE SAVEPOINT
		return false, nil
	}
	return true, nil
}

// mdnFilesOutOfInbox is the one rule for which recorded receipts leave the
// Inbox: a verified one, with an account to file it in. It is pure so the rule
// is tested without a database, and so a test can show that an unverified or
// unplaced receipt is never hidden.
func mdnFilesOutOfInbox(verified bool, accountID ulid.ULID) bool {
	return verified && accountID != (ulid.ULID{})
}

// fileMatchedMDN keeps a recorded receipt out of the Inbox: the local placement
// a skipInbox rule makes (skipInboxPlace), never a provider delete or move, so
// the server copy stays where it is. The create row ingest already wrote reports
// the arrival, so a real move owes exactly one update row; a no-op owes none.
func (tx *UserTx) fileMatchedMDN(ctx context.Context, mdnMessageID, accountID, arrivingMailboxID ulid.ULID) error {
	_, moved, err := tx.skipInboxPlace(ctx, mdnMessageID, accountID, arrivingMailboxID)
	if err != nil || !moved {
		return err
	}
	return tx.AppendChanges(ctx, ObjectEmail, []ulid.ULID{mdnMessageID}, OpUpdated)
}

func recordMDNUnder(ctx context.Context, q pgx.Tx, userID, mdnMessageID ulid.ULID, rec MDNRecord) (recorded, verified bool, err error) {
	originMsgID, err := resolveOriginMessage(ctx, q, userID, rec.OriginalMessageID)
	if err != nil || originMsgID == nil {
		return false, false, err
	}
	// The message must have been SENT through Mailroom: the newest submission for
	// it, and the addresses it went to.
	var (
		subIDStr string
		rcpts    []string
	)
	err = q.QueryRow(ctx, `
		SELECT id, envelope_to::text[] FROM app.submissions
		 WHERE user_id = $1 AND message_id = $2
		 ORDER BY created_at DESC
		 LIMIT 1`,
		userID.String(), originMsgID.String()).Scan(&subIDStr, &rcpts)
	if isNoRows(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("store: mdn resolve submission: %w", err)
	}
	subID, err := ulid.Parse(subIDStr)
	if err != nil {
		return false, false, fmt.Errorf("store: parse submission id %q: %w", subIDStr, err)
	}

	recipient, verified := mdnVerdict(rec, rcpts)
	if recipient == "" {
		return false, false, nil
	}

	at := rec.ReportedAt.UTC()
	if at.IsZero() || at.After(time.Now()) {
		at = time.Now().UTC()
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO app.mdn_events
			(id, user_id, origin_message_id, origin_submission_id, mdn_message_id,
			 recipient, disposition, action_mode, sending_mode, reported_at, verified)
		VALUES ($1, $2, $3::app.ulid, $4::app.ulid, $5::app.ulid, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (user_id, mdn_message_id) DO NOTHING`,
		NewULID().String(), userID.String(), originMsgID.String(), subID.String(), mdnMessageID.String(),
		recipient, rec.Disposition, nullStr(boundStr(rec.ActionMode, 64)), nullStr(boundStr(rec.SendingMode, 64)), at, verified)
	if err != nil {
		return false, false, nil // contained: a constraint refusal is "nothing recorded"
	}
	if tag.RowsAffected() == 0 {
		return false, false, nil // a replay: already recorded, nothing changed
	}
	if err := appendChangeVia(ctx, q, userID, ObjectEmailSubmission, subID, OpUpdated); err != nil {
		return false, false, err
	}
	if err := appendChangeVia(ctx, q, userID, ObjectEmail, *originMsgID, OpUpdated); err != nil {
		return false, false, err
	}
	return true, verified, nil
}

func boundStr(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

const mdnSelect = `
	SELECT e.id, e.origin_message_id, e.origin_submission_id, e.mdn_message_id, m.content_hash,
	       e.recipient, e.verified, e.disposition, COALESCE(e.action_mode, ''), COALESCE(e.sending_mode, ''),
	       e.reported_at
	  FROM app.mdn_events e
	  LEFT JOIN app.messages m ON m.id = e.mdn_message_id AND m.user_id = e.user_id`

// MDNEventsForMessages returns the receipts recorded against the given sent
// messages, newest first within each, keyed by message. One query for the batch.
func (tx *UserTx) MDNEventsForMessages(ctx context.Context, messageIDs []ulid.ULID) (map[ulid.ULID][]MDNEvent, error) {
	out := map[ulid.ULID][]MDNEvent{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	ids := make([]string, len(messageIDs))
	for i, id := range messageIDs {
		ids[i] = id.String()
	}
	rows, err := tx.tx.Query(ctx, mdnSelect+`
		 WHERE e.user_id = $1 AND e.origin_message_id = ANY($2::app.ulid[])
		 ORDER BY e.reported_at DESC, e.id DESC`,
		tx.userID.String(), ids)
	if err != nil {
		return nil, fmt.Errorf("store: mdn events for messages: %w", err)
	}
	defer rows.Close()
	evs, err := scanMDNEvents(rows)
	if err != nil {
		return nil, err
	}
	for _, e := range evs {
		if e.OriginMessageID != nil {
			out[*e.OriginMessageID] = append(out[*e.OriginMessageID], e)
		}
	}
	return out, nil
}

// MDNEventsForSubmissions is MDNEventsForMessages keyed by submission, for
// EmailSubmission.mdnBlobIds.
func (tx *UserTx) MDNEventsForSubmissions(ctx context.Context, submissionIDs []ulid.ULID) (map[ulid.ULID][]MDNEvent, error) {
	out := map[ulid.ULID][]MDNEvent{}
	if len(submissionIDs) == 0 {
		return out, nil
	}
	ids := make([]string, len(submissionIDs))
	for i, id := range submissionIDs {
		ids[i] = id.String()
	}
	rows, err := tx.tx.Query(ctx, mdnSelect+`
		 WHERE e.user_id = $1 AND e.origin_submission_id = ANY($2::app.ulid[])
		 ORDER BY e.reported_at DESC, e.id DESC`,
		tx.userID.String(), ids)
	if err != nil {
		return nil, fmt.Errorf("store: mdn events for submissions: %w", err)
	}
	defer rows.Close()
	evs, err := scanMDNEvents(rows)
	if err != nil {
		return nil, err
	}
	for _, e := range evs {
		if e.OriginSubmissionID != nil {
			out[*e.OriginSubmissionID] = append(out[*e.OriginSubmissionID], e)
		}
	}
	return out, nil
}

func scanMDNEvents(rows pgx.Rows) ([]MDNEvent, error) {
	var out []MDNEvent
	for rows.Next() {
		var (
			e                    MDNEvent
			id                   string
			originMsg, originSub *string
			mdnMsg               *string
		)
		if err := rows.Scan(&id, &originMsg, &originSub, &mdnMsg, &e.MDNContentHash,
			&e.Recipient, &e.Verified, &e.Disposition, &e.ActionMode, &e.SendingMode, &e.ReportedAt); err != nil {
			return nil, fmt.Errorf("store: scan mdn event: %w", err)
		}
		var err error
		if e.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse mdn event id %q: %w", id, err)
		}
		if e.OriginMessageID, err = parseULIDPtr(originMsg); err != nil {
			return nil, err
		}
		if e.OriginSubmissionID, err = parseULIDPtr(originSub); err != nil {
			return nil, err
		}
		if e.MDNMessageID, err = parseULIDPtr(mdnMsg); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: scan mdn events: %w", err)
	}
	return out, nil
}

// MessageByMessageID finds the caller's message whose Message-ID header is id
// (with or without angle brackets): the newest, or nil when there is none. It is
// how MDN/parse answers "which message does this receipt answer".
func (tx *UserTx) MessageByMessageID(ctx context.Context, id string) (*ulid.ULID, error) {
	return resolveOriginMessage(ctx, tx.tx, tx.userID, id)
}

// mdnVerdict decides who an MDN says answered and whether Mailroom may state
// that as fact. It is pure so the rule is tested without a database.
//
// WHO ANSWERED, AND WHETHER WE MAY SAY SO. Proof is the authenticated From
// address being one the message went to (rcpts: the sent message's To, Cc and
// Bcc as submitted). Final-Recipient and Original-Recipient are claims by
// whoever sent the MDN: they are only a consistency check (present and different
// from the From = unverified) and never make a receipt verified.
func mdnVerdict(rec MDNRecord, rcpts []string) (recipient string, verified bool) {
	from := NormalizeAddress(rec.FromAddress)
	if rec.Authenticated && from != "" {
		for _, r := range rcpts {
			if NormalizeAddress(r) == from {
				recipient, verified = r, true
				break
			}
		}
	}
	if verified {
		for _, claim := range []string{rec.FinalRecipient, rec.OriginalRecipient} {
			if c := NormalizeAddress(claim); c != "" && c != from {
				verified = false
			}
		}
	}
	if recipient == "" {
		// A claim: name who it says it is from, as written.
		for _, cand := range []string{rec.FinalRecipient, rec.FromAddress, rec.OriginalRecipient} {
			if c := NormalizeAddress(cand); c != "" {
				recipient = c
				break
			}
		}
	}
	return recipient, verified
}
