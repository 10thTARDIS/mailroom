// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// FromVerifiedCandidate is a message from before messages.from_verified (#343).
type FromVerifiedCandidate struct {
	ID          ulid.ULID
	ContentHash []byte
	FromAddress string
	// TrustTime is when a trusted server is judged at; zero for a date that is not
	// a provider's.
	TrustTime time.Time
}

// MessagesMissingFromVerified lists up to limit messages after the cursor, in id
// order, that the column is not filled for.
func (tx *UserTx) MessagesMissingFromVerified(ctx context.Context, after ulid.ULID, limit int) ([]FromVerifiedCandidate, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, content_hash, COALESCE(from_address::text, ''), received_at, `+providerDatedExpr("app.messages")+`
		  FROM app.messages
		 WHERE user_id = $1 AND from_verified IS NULL AND id > $2
		 ORDER BY id LIMIT $3`, tx.userID.String(), after.String(), limit)
	if err != nil {
		return nil, fmt.Errorf("store: messages missing from_verified: %w", err)
	}
	defer rows.Close()
	var out []FromVerifiedCandidate
	for rows.Next() {
		var id string
		var c FromVerifiedCandidate
		var dated bool
		if err := rows.Scan(&id, &c.ContentHash, &c.FromAddress, &c.TrustTime, &dated); err != nil {
			return nil, fmt.Errorf("store: scan from_verified row: %w", err)
		}
		if !dated {
			c.TrustTime = time.Time{}
		}
		if c.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse message id %q: %w", id, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FillFromVerified records the answer for messages that have none yet, and returns
// how many it changed. Email.fromVerified reads NULL as false, so only a true one is
// news to a client.
func (tx *UserTx) FillFromVerified(ctx context.Context, ids []ulid.ULID, verified bool) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	rows, err := tx.tx.Query(ctx, `
		UPDATE app.messages SET from_verified = $3
		 WHERE user_id = $1 AND id = ANY($2) AND from_verified IS NULL
		RETURNING id`, tx.userID.String(), ulidStrings(ids), verified)
	if err != nil {
		return 0, fmt.Errorf("store: fill from_verified: %w", err)
	}
	done, err := collectULIDs(rows)
	if err != nil {
		return 0, fmt.Errorf("store: fill from_verified: %w", err)
	}
	if verified {
		err = tx.AppendChanges(ctx, ObjectEmail, done, OpUpdated)
	}
	return len(done), err
}
