// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
)

// BundleReportRow is one message as `mailroom-admin bundle-report` reads it:
// the sender key the clean-up assistant would rank it under, the header facts
// the kind and ESP classifiers read, and the user's own behavior toward it.
type BundleReportRow struct {
	ID ulid.ULID
	// Key is the clean-up assistant's key: the normalized List-Id when the
	// message has one (the "list" grouping), else the lower-cased From address.
	Key string
	// Facts is the classifier input, built from the stored columns exactly as
	// MessageTabFactsAfter builds it. HasCorresponded stays false.
	Facts kind.Facts
	// Seen, Answered and Flagged are the merged \Seen, \Answered and \Flagged.
	Seen, Answered, Flagged bool
	// Written is true when the user has written to this message's From address
	// (contact_addresses.outbound_count > 0).
	Written bool
}

// BundleReportRowsAfter walks the messages the clean-up assistant would count
// (not trashed, not junk, not a draft, has a From address, not from the user),
// received at or after since when since is non-nil, in ascending id order.
// Keyset paging, RLS-scoped to the caller. READ-ONLY.
//
// The key and the exclusions are the clean-up assistant's own (senderKeySQL,
// senderStatsExclusions, myAddressesAndDomains), so a sender here is the row
// the ranking shows for it.
func (tx *UserTx) BundleReportRowsAfter(ctx context.Context, since *time.Time, after ulid.ULID, limit int) ([]BundleReportRow, error) {
	if limit <= 0 {
		limit = 500
	}
	listKey, err := senderKeySQL(SenderByList)
	if err != nil {
		return nil, err
	}
	mine, wild, err := tx.myAddressesAndDomains(ctx)
	if err != nil {
		return nil, err
	}
	excl, err := tx.senderStatsExclusions(ctx)
	if err != nil {
		return nil, err
	}
	var sinceArg any
	if since != nil {
		sinceArg = since.UTC()
	}
	args := []any{tx.userID.String(), sinceArg, limit, after.String(), mine, wild}
	args = append(args, excl.args...)
	rows, err := tx.tx.Query(ctx, `
		SELECT m.id::text,
		       COALESCE(`+listKey+`, lower(m.from_address::text)),
		       lower(m.from_address::text), COALESCE(m.subject, ''),
		       COALESCE(m.list_id, ''), COALESCE(m.list_unsubscribe, ''),
		       COALESCE(m.list_unsubscribe_post, ''), COALESCE(m.auto_submitted, ''),
		       COALESCE(m.precedence, ''), COALESCE(m.feedback_id, ''),
		       COALESCE(m.dkim_domains, '{}'::text[]), COALESCE(m.return_path, ''),
		       COALESCE(m.recipient_count, 0),
		       (m.in_reply_to IS NOT NULL AND m.in_reply_to <> ''),
		       m.is_seen, m.is_answered, m.is_flagged,
		       COALESCE(ca.outbound_count, 0) > 0
		  FROM app.messages m
		  LEFT JOIN app.contact_addresses ca
		         ON ca.user_id = m.user_id AND ca.address = lower(m.from_address::text)::citext
		 WHERE m.user_id = $1 AND m.id > $4
		   AND `+excl.sql+` AND NOT m.is_draft
		   AND m.from_address IS NOT NULL
		   AND ($2::timestamptz IS NULL OR m.received_at >= $2::timestamptz)
		   AND NOT (lower(m.from_address::text) = ANY($5::text[]))
		   AND NOT (lower(split_part(m.from_address::text, '@', 2)) = ANY($6::text[]))
		 ORDER BY m.id
		 LIMIT $3`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: bundle report rows: %w", err)
	}
	defer rows.Close()
	var out []BundleReportRow
	for rows.Next() {
		var (
			id string
			r  BundleReportRow
		)
		if err := rows.Scan(&id, &r.Key, &r.Facts.FromAddress, &r.Facts.Subject,
			&r.Facts.ListID, &r.Facts.ListUnsubscribe,
			&r.Facts.ListUnsubscribePost, &r.Facts.AutoSubmitted,
			&r.Facts.Precedence, &r.Facts.FeedbackID,
			&r.Facts.DKIMDomains, &r.Facts.ReturnPath,
			&r.Facts.RecipientCount, &r.Facts.IsReply,
			&r.Seen, &r.Answered, &r.Flagged, &r.Written); err != nil {
			return nil, fmt.Errorf("store: scan bundle report row: %w", err)
		}
		if r.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse message id %q: %w", id, err)
		}
		r.Facts.FromDomain = addressDomain(r.Facts.FromAddress)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: bundle report rows: %w", err)
	}
	return out, nil
}
