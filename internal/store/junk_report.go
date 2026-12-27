// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
)

// THE JUNK REPORT'S DATA (#312, mailroom-admin junk-report): what the user's own
// junk decisions look like, read from app.junk_evidence and the stored message
// state. ADR-064 section 6 gates junk learning on measured precision; this is
// the measurement taken first, before anything learns.
//
// IT WRITES NOTHING. Every statement here is a SELECT. app.junk_evidence holds
// only the user's own Mark as junk, Not junk and moves into or out of Junk
// (RecordJunkEvidence is opt-in; rules, agents, blocks, ingest and Mailroom's
// own placements never record), so the report cannot count a machine move.
//
// The rows are returned raw. Counting, windows and the bound live in the admin
// command, where a test can drive them with a synthetic fixture.

// JunkReportAccount names one account of the user.
type JunkReportAccount struct {
	ID   ulid.ULID
	Name string
}

// JunkReportSignals is what the stored state of one corrected message shows. Every
// field is read from a column or a join, never computed from the message bytes:
// a signal Mailroom does not store is not here.
type JunkReportSignals struct {
	AuthFail        bool // the stored verdict over the Authentication-Results hops
	DKIMSigned      bool // at least one DKIM-Signature header
	ListID          bool // List-Id present
	ListUnsubscribe bool // List-Unsubscribe present
	BulkPrecedence  bool // Precedence: bulk, list or junk
	AutoSubmitted   bool // Auto-Submitted present and not "no"
	MultiRecipient  bool // more than one recipient
	FirstTimeSender bool // no earlier message from the same address
	SavedContact    bool // the address belongs to a saved contact (as of now)
}

// JunkReportCorrection is one app.junk_evidence row with the signals of its message.
type JunkReportCorrection struct {
	AccountID ulid.ULID
	Direction string // JunkEvidenceJunk or JunkEvidenceNotJunk
	Source    string
	CreatedAt time.Time
	Sender    string // lowercased From address; "" when the message had none
	Signals   JunkReportSignals
	// Facts is the stored header state the category tabs classify from, built the
	// way MessageTabFactsAfter builds it (HasCorresponded is never set). The
	// report derives the kind and ESP class from it; neither is a stored column.
	Facts kind.Facts
}

// JunkReportArrival is one message from a corrected sender, with where it sits now.
// A message in several mailboxes of one account is one arrival for that account.
type JunkReportArrival struct {
	AccountID  ulid.ULID
	Sender     string
	ReceivedAt time.Time
	InJunk     bool // in the account's Junk mailbox, or carrying the provider's junk verdict
}

// JunkReportData is everything the report reads for one user.
type JunkReportData struct {
	Accounts    []JunkReportAccount
	Corrections []JunkReportCorrection
	Arrivals    []JunkReportArrival
}

// JunkReport reads the user's junk evidence and the later mail from the same
// senders. The sender key is the one app.junk_evidence stores:
// lower(btrim(from_address)).
func (tx *UserTx) JunkReport(ctx context.Context) (JunkReportData, error) {
	var out JunkReportData
	uid := tx.userID.String()

	rows, err := tx.tx.Query(ctx, `SELECT id, name FROM app.accounts WHERE user_id = $1 ORDER BY name, id`, uid)
	if err != nil {
		return out, fmt.Errorf("store: junk report (accounts): %w", err)
	}
	for rows.Next() {
		var a JunkReportAccount
		var id string
		if err := rows.Scan(&id, &a.Name); err != nil {
			rows.Close()
			return out, fmt.Errorf("store: junk report (scan account): %w", err)
		}
		if a.ID, err = ulid.Parse(id); err != nil {
			rows.Close()
			return out, fmt.Errorf("store: junk report (account id): %w", err)
		}
		out.Accounts = append(out.Accounts, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}

	rows, err = tx.tx.Query(ctx, `
		SELECT e.account_id, e.direction, e.source, e.created_at, e.sender,
		       COALESCE(m.auth_fail, false),
		       COALESCE(cardinality(m.dkim_domains), 0) > 0,
		       COALESCE(m.list_id, '') <> '',
		       COALESCE(m.list_unsubscribe, '') <> '',
		       lower(btrim(COALESCE(m.precedence, ''))) IN ('bulk', 'list', 'junk'),
		       COALESCE(btrim(m.auto_submitted), '') NOT IN ('', 'no'),
		       COALESCE(m.recipient_count, 0) > 1,
		       e.sender <> '' AND NOT EXISTS (
		         SELECT 1 FROM app.messages o
		          WHERE o.user_id = e.user_id AND o.id <> m.id
		            AND o.received_at < m.received_at
		            AND lower(btrim(COALESCE(o.from_address::text, ''))) = e.sender),
		       COALESCE(m.from_address::text, ''), COALESCE(m.subject, ''),
		       COALESCE(m.list_id, ''), COALESCE(m.list_unsubscribe, ''),
		       COALESCE(m.list_unsubscribe_post, ''), COALESCE(m.auto_submitted, ''),
		       COALESCE(m.precedence, ''), COALESCE(m.feedback_id, ''),
		       COALESCE(m.dkim_domains, '{}'::text[]), COALESCE(m.return_path, ''),
		       COALESCE(m.recipient_count, 0),
		       (m.in_reply_to IS NOT NULL AND m.in_reply_to <> ''),
		       e.sender <> '' AND EXISTS (
		         SELECT 1 FROM app.contact_addresses ca
		           JOIN app.contacts c ON c.user_id = ca.user_id AND c.id = ca.contact_id
		          WHERE ca.user_id = e.user_id AND lower(ca.address::text) = e.sender
		            AND c.saved_at IS NOT NULL AND c.merged_into IS NULL)
		  FROM app.junk_evidence e
		  JOIN app.messages m ON m.user_id = e.user_id AND m.id = e.message_id
		 WHERE e.user_id = $1
		 ORDER BY e.created_at, e.id`, uid)
	if err != nil {
		return out, fmt.Errorf("store: junk report (evidence): %w", err)
	}
	for rows.Next() {
		var c JunkReportCorrection
		var acct string
		s := &c.Signals
		if err := rows.Scan(&acct, &c.Direction, &c.Source, &c.CreatedAt, &c.Sender,
			&s.AuthFail, &s.DKIMSigned, &s.ListID, &s.ListUnsubscribe, &s.BulkPrecedence,
			&s.AutoSubmitted, &s.MultiRecipient, &s.FirstTimeSender,
			&c.Facts.FromAddress, &c.Facts.Subject, &c.Facts.ListID, &c.Facts.ListUnsubscribe,
			&c.Facts.ListUnsubscribePost, &c.Facts.AutoSubmitted, &c.Facts.Precedence,
			&c.Facts.FeedbackID, &c.Facts.DKIMDomains, &c.Facts.ReturnPath,
			&c.Facts.RecipientCount, &c.Facts.IsReply, &s.SavedContact); err != nil {
			rows.Close()
			return out, fmt.Errorf("store: junk report (scan evidence): %w", err)
		}
		if c.AccountID, err = ulid.Parse(acct); err != nil {
			rows.Close()
			return out, fmt.Errorf("store: junk report (evidence account id): %w", err)
		}
		c.Facts.FromDomain = addressDomain(c.Facts.FromAddress)
		out.Corrections = append(out.Corrections, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Corrections) == 0 {
		return out, nil
	}

	// Where each later message from a corrected sender sits now: the canonical
	// placement when there is one, otherwise its live provenance (the precedence
	// GetEmails reads). Mail the user trashed or that is a draft is not an arrival.
	rows, err = tx.tx.Query(ctx, `
		WITH senders AS (
		  SELECT DISTINCT sender FROM app.junk_evidence WHERE user_id = $1 AND sender <> ''
		), earliest AS (
		  SELECT min(created_at) AS min_at FROM app.junk_evidence WHERE user_id = $1
		)
		SELECT mb.account_id, lower(btrim(m.from_address::text)), m.received_at,
		       bool_or(m.is_junk OR (lower(ltrim(COALESCE(mb.special_use, ''), '\')) = 'junk'))
		  FROM app.messages m
		  JOIN senders s ON s.sender = lower(btrim(COALESCE(m.from_address::text, '')))
		  JOIN earliest f ON m.received_at >= f.min_at
		  LEFT JOIN app.message_provenance p
		         ON p.user_id = m.user_id AND p.message_id = m.id AND p.state = 'live'
		        AND m.moved_mailbox_id IS NULL
		  JOIN app.mailboxes mb
		         ON mb.user_id = m.user_id AND mb.id = COALESCE(m.moved_mailbox_id, p.mailbox_id)
		 WHERE m.user_id = $1 AND NOT m.is_draft AND m.trashed_at IS NULL AND m.vanished_at IS NULL
		 GROUP BY m.id, mb.account_id, m.from_address, m.received_at`, uid)
	if err != nil {
		return out, fmt.Errorf("store: junk report (arrivals): %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a JunkReportArrival
		var acct string
		if err := rows.Scan(&acct, &a.Sender, &a.ReceivedAt, &a.InJunk); err != nil {
			return out, fmt.Errorf("store: junk report (scan arrival): %w", err)
		}
		if a.AccountID, err = ulid.Parse(acct); err != nil {
			return out, fmt.Errorf("store: junk report (arrival account id): %w", err)
		}
		out.Arrivals = append(out.Arrivals, a)
	}
	return out, rows.Err()
}
