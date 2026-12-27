// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// One-click unsubscribe requests (#390, ADR-070, migration 00121). A private
// activity record, not a JMAP-visible object: no change_log row.

// UnsubscribePending is a request whose answer is not recorded (yet).
const UnsubscribePending = "pending"

// UnsubscribeRepeatWindow is how long a request to the same sender and host
// counts as "already sent".
const UnsubscribeRepeatWindow = 24 * time.Hour

// UnsubscribeRequest is one recorded request.
type UnsubscribeRequest struct {
	ID        ulid.ULID
	MessageID ulid.ULID
	Sender    string
	Host      string
	Outcome   string
	CreatedAt time.Time
}

// ErrUnsubscribeRepeat: a request to this sender and host was already recorded
// within the window, and it is not the one the caller said it knew about.
var ErrUnsubscribeRepeat = errors.New("store: unsubscribe request already sent")

// RecentUnsubscribeRequest is the newest request to sender at host within the
// window, or nil.
func (tx *UserTx) RecentUnsubscribeRequest(ctx context.Context, sender, host string) (*UnsubscribeRequest, error) {
	var (
		r         UnsubscribeRequest
		id, msgID string
	)
	err := tx.tx.QueryRow(ctx, `
		SELECT id, message_id, sender, host, outcome, created_at
		  FROM app.unsubscribe_requests
		 WHERE user_id = $1 AND sender = $2 AND host = $3
		   AND created_at > now() - make_interval(secs => $4)
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		tx.userID.String(), NormalizeAddress(sender), host, UnsubscribeRepeatWindow.Seconds()).
		Scan(&id, &msgID, &r.Sender, &r.Host, &r.Outcome, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: recent unsubscribe request: %w", err)
	}
	if r.ID, err = ulid.Parse(id); err != nil {
		return nil, fmt.Errorf("store: unsubscribe request id: %w", err)
	}
	if r.MessageID, err = ulid.Parse(msgID); err != nil {
		return nil, fmt.Errorf("store: unsubscribe request message id: %w", err)
	}
	return &r, nil
}

// BeginUnsubscribeRequest records a request as pending, before it is sent. When
// one was recorded within the window it returns that one with
// ErrUnsubscribeRepeat, unless known names it: the person was told about that
// one and asked again. Naming it, rather than saying "again", is what makes a
// second press of "send it again" the same press.
func (tx *UserTx) BeginUnsubscribeRequest(ctx context.Context, messageID ulid.ULID, sender, host string, known *ulid.ULID) (*UnsubscribeRequest, error) {
	sender = NormalizeAddress(sender)
	// Two presses at once: the second waits here, then sees the first's row.
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"unsubscribe:"+tx.userID.String()+":"+host+":"+sender); err != nil {
		return nil, fmt.Errorf("store: lock unsubscribe request: %w", err)
	}
	last, err := tx.RecentUnsubscribeRequest(ctx, sender, host)
	if err != nil {
		return nil, err
	}
	if last != nil && (known == nil || *known != last.ID) {
		return last, ErrUnsubscribeRepeat
	}
	r := UnsubscribeRequest{ID: NewULID(), MessageID: messageID, Sender: sender, Host: host, Outcome: UnsubscribePending}
	// clock_timestamp, not now(): a transaction that waited for the lock began
	// before the row it waited for was written, and would sort under it.
	if err := tx.tx.QueryRow(ctx, `
		INSERT INTO app.unsubscribe_requests (id, user_id, message_id, sender, host, created_at)
		VALUES ($1, $2, $3, $4, $5, clock_timestamp())
		RETURNING created_at`,
		r.ID.String(), tx.userID.String(), messageID.String(), sender, host).Scan(&r.CreatedAt); err != nil {
		return nil, fmt.Errorf("store: record unsubscribe request: %w", err)
	}
	return &r, nil
}

// FinishUnsubscribeRequest records the answer. status is 0 when there was none.
func (tx *UserTx) FinishUnsubscribeRequest(ctx context.Context, id ulid.ULID, outcome string, status int) error {
	ct, err := tx.tx.Exec(ctx, `
		UPDATE app.unsubscribe_requests
		   SET outcome = $3, status = NULLIF($4, 0), answered_at = clock_timestamp()
		 WHERE user_id = $1 AND id = $2 AND outcome = 'pending'`,
		tx.userID.String(), id.String(), outcome, status)
	if err != nil {
		return fmt.Errorf("store: record unsubscribe answer: %w", err)
	}
	if ct.RowsAffected() != 1 {
		return fmt.Errorf("store: record unsubscribe answer: %d rows", ct.RowsAffected())
	}
	return nil
}
