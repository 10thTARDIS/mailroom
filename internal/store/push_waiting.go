// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// Notifications a phone fetches (#308, ADR-075 section 1), for a phone that nothing can
// send to. The notifier decides and words them as for every other device and keeps them
// here. Operational data like the registration it belongs to: no change_log row.

const (
	// maxPushWaiting is how many of one class wait for one phone. The oldest go first: a phone that
	// comes back after a week should not buzz two hundred times.
	maxPushWaiting = 20
	// pushWaitingFor is how long one waits. What is older is no news.
	pushWaitingFor = 72 * time.Hour
)

// The classes of what waits. Each has a limit of its own: mail comes from strangers and
// approvals are asked for by API keys, and neither may push out a security alert.
const (
	PushClassMail   = "mail"
	PushClassNotice = "notice"
	PushClassAlert  = "alert"
)

// PushNote is one notification for a phone that fetches.
type PushNote struct {
	ID ulid.ULID
	// Topic is what it is about: a second one about the same replaces the first.
	Topic string
	// Class is one of PushClass*.
	Class string
	// MessageID is the message it names, if it names one.
	MessageID *ulid.ULID
	// Messages is how many new messages it counts (PushWaitingCount).
	Messages int
	Payload  json.RawMessage
}

// KeepPush keeps one notification until the phone fetches it.
func (tx *UserTx) KeepPush(ctx context.Context, subscription ulid.ULID, n PushNote) error {
	var message *string
	if n.MessageID != nil {
		s := n.MessageID.String()
		message = &s
	}
	// A new id each time: a phone that reports the old one as shown must not take the
	// new one away with it.
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.push_waiting (id, user_id, subscription_id, topic, message_id, messages, payload, class, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp())
		ON CONFLICT (user_id, subscription_id, topic) DO UPDATE SET
			id = EXCLUDED.id, message_id = EXCLUDED.message_id, messages = EXCLUDED.messages,
			payload = EXCLUDED.payload, class = EXCLUDED.class, created_at = EXCLUDED.created_at`,
		NewULID().String(), tx.userID.String(), subscription.String(), n.Topic, message, n.Messages, []byte(n.Payload), n.Class); err != nil {
		return fmt.Errorf("store: keep push: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.push_waiting
		 WHERE user_id = $1 AND subscription_id = $2 AND id IN (
		       SELECT id FROM app.push_waiting
		        WHERE user_id = $1 AND subscription_id = $2 AND class = $4
		        ORDER BY created_at DESC, id DESC OFFSET $3)`,
		tx.userID.String(), subscription.String(), maxPushWaiting, n.Class); err != nil {
		return fmt.Errorf("store: trim waiting pushes: %w", err)
	}
	return nil
}

// PushWaitingCount is how many new messages a notification about topic that still waits
// counts, for the next one to add to. 0 when none waits.
func (tx *UserTx) PushWaitingCount(ctx context.Context, subscription ulid.ULID, topic string) (int, error) {
	n := 0
	err := tx.tx.QueryRow(ctx, `
		SELECT COALESCE(sum(messages), 0) FROM app.push_waiting
		 WHERE user_id = $1 AND subscription_id = $2 AND topic = $3 AND created_at > $4`,
		tx.userID.String(), subscription.String(), topic, time.Now().Add(-pushWaitingFor)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: count waiting pushes: %w", err)
	}
	return n, nil
}

// WaitingPush returns what waits for a phone, oldest first, after removing what the phone
// says it has shown, what is too old, and what names a message that has been read since.
func (tx *UserTx) WaitingPush(ctx context.Context, subscription ulid.ULID, shown []ulid.ULID) ([]PushNote, error) {
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.push_waiting w
		 WHERE w.user_id = $1 AND w.subscription_id = $2
		   AND (w.id = ANY($3) OR w.created_at <= $4
		        OR EXISTS (SELECT 1 FROM app.messages m
		                    WHERE m.user_id = $1 AND m.id = w.message_id AND m.is_seen))`,
		tx.userID.String(), subscription.String(), ulidStrings(shown), time.Now().Add(-pushWaitingFor)); err != nil {
		return nil, fmt.Errorf("store: clear waiting pushes: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, topic, messages, payload FROM app.push_waiting
		 WHERE user_id = $1 AND subscription_id = $2
		 ORDER BY created_at, id`, tx.userID.String(), subscription.String())
	if err != nil {
		return nil, fmt.Errorf("store: waiting pushes: %w", err)
	}
	defer rows.Close()
	var out []PushNote
	for rows.Next() {
		var n PushNote
		var id string
		var payload []byte
		if err := rows.Scan(&id, &n.Topic, &n.Messages, &payload); err != nil {
			return nil, fmt.Errorf("store: scan waiting push: %w", err)
		}
		if n.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse waiting push id %q: %w", id, err)
		}
		n.Payload = payload
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: waiting pushes: %w", err)
	}
	return out, nil
}
