// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// UnsubRef is one message as the unsubscribe report reads it: the blob
// reference plus the two sender columns the clean-up ranking keys on.
type UnsubRef struct {
	ID          ulid.ULID
	ContentHash []byte
	// ListKey is the clean-up ranking's list key (senderKeySQL(SenderByList)):
	// "" when the message has no usable List-Id.
	ListKey string
	// FromAddress is lower(from_address), "" when the message has none.
	FromAddress string
	ReceivedAt  time.Time
	// LocallyAuthored: Mailroom wrote it (a Sent copy). Never received, so it
	// carries no unsubscribe header worth measuring.
	LocallyAuthored bool
	Draft           bool
	// FromUser: From is one of the user's own fixed addresses, or under one of
	// their wildcard domains: the same "me" the clean-up ranking excludes
	// (myAddressesAndDomains). A copy of the user's own mail is not a sender.
	FromUser bool
}

// UnsubRefsAfter walks the caller's messages in ascending id order (a keyset
// walk, RLS-scoped) for `mailroom-admin unsubscribe-report`. READ-ONLY. The
// list key is computed by the SAME SQL expression the clean-up ranking groups
// by, so the report's senders are the ranking's senders.
func (tx *UserTx) UnsubRefsAfter(ctx context.Context, after ulid.ULID, limit int) ([]UnsubRef, error) {
	if limit <= 0 {
		limit = 500
	}
	key, err := senderKeySQL(SenderByList)
	if err != nil {
		return nil, err
	}
	myAddrs, myDomains, err := tx.myAddressesAndDomains(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT m.id, m.content_hash, COALESCE(`+key+`, ''), COALESCE(lower(m.from_address::text), ''),
		       m.received_at, m.local_mailbox_id IS NOT NULL, m.is_draft,
		       COALESCE(lower(m.from_address::text) = ANY($4::text[])
		             OR lower(split_part(m.from_address::text, '@', 2)) = ANY($5::text[]), false)
		  FROM app.messages m
		 WHERE m.user_id = $1 AND m.id > $2
		 ORDER BY m.id
		 LIMIT $3`,
		tx.userID.String(), after.String(), limit, myAddrs, myDomains)
	if err != nil {
		return nil, fmt.Errorf("store: walk unsubscribe refs: %w", err)
	}
	defer rows.Close()
	var out []UnsubRef
	for rows.Next() {
		var (
			r     UnsubRef
			idStr string
		)
		if err := rows.Scan(&idStr, &r.ContentHash, &r.ListKey, &r.FromAddress, &r.ReceivedAt, &r.LocallyAuthored, &r.Draft, &r.FromUser); err != nil {
			return nil, fmt.Errorf("store: scan unsubscribe ref: %w", err)
		}
		if r.ID, err = ulid.Parse(idStr); err != nil {
			return nil, fmt.Errorf("store: parse message id %q: %w", idStr, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: walk unsubscribe refs rows: %w", err)
	}
	return out, nil
}
