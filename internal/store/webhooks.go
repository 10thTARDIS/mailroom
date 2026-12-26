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

// WEBHOOKS (#371, ADR-076): where a user's API key has Mailroom send word of new mail.
// The secret and the address are sealed bytes here. Like the keys they belong to, these
// are not JMAP-synced objects: a write appends no change_log row.

// How many webhooks there can be (ADR-076 section 1).
const (
	MaxWebhooksPerKey  = 5
	MaxWebhooksPerUser = 10
)

// The events a webhook can ask for.
const (
	WebhookMailReceived = "mail.received"
	WebhookMailChanged  = "mail.changed"
	WebhookMailDeleted  = "mail.deleted"
	// The two that are not asked for.
	WebhookMailResync = "mail.resync"
	WebhookTest       = "webhook.test"
)

// WebhookEvents are the events a webhook can ask for, in the order they are shown.
var WebhookEvents = []string{WebhookMailReceived, WebhookMailChanged, WebhookMailDeleted}

// Webhook states, and why one is off.
const (
	WebhookNew = "new" // no test to this address was accepted yet
	WebhookOn  = "on"
	WebhookOff = "off"

	WebhookOffUser     = "user"
	WebhookOffFailures = "failures"
	WebhookOffGone     = "gone"
)

// WebhookOldSecretFor is how long the secret before the last change also signs.
const WebhookOldSecretFor = 24 * time.Hour

// What is kept of the attempts (ADR-076, consequences).
const (
	WebhookAttemptsKept   = 50
	webhookAttemptsMaxAge = 30 * 24 * time.Hour
)

// Webhook is one webhook as stored.
type Webhook struct {
	ID             ulid.ULID
	KeyID          ulid.ULID
	Name           string
	AddressCT      []byte
	Host           string
	Events         []string
	IncludeDetails bool
	State          string
	OffReason      string // "" unless State is WebhookOff
	SecretCT       []byte
	OldSecretCT    []byte
	OldSecretUntil *time.Time
	// Position is the last Email change that needs no delivery any more.
	Position int64
	// Resync: changes were missed, and the receiver has to be told first.
	Resync bool
	// The delivery being tried, if there is one.
	DeliveryID    *ulid.ULID
	DeliveryTo    *int64
	Attempts      int
	NextAttemptAt *time.Time
	CreatedAt     time.Time
}

// SwitchOn starts a webhook from position, the newest change there is. What happened
// before is not sent. A receiver that has heard from this webhook before is told that it
// missed something.
func (w *Webhook) SwitchOn(position int64) {
	if w.State == WebhookOff || w.Position > 0 {
		w.Resync = true
	}
	w.State, w.OffReason, w.Position = WebhookOn, "", position
	w.dropDelivery()
}

// SwitchOff stops a webhook, for one of the WebhookOff reasons.
func (w *Webhook) SwitchOff(reason string) {
	w.State, w.OffReason = WebhookOff, reason
	w.dropDelivery()
}

// NewAddress points a webhook elsewhere: it is off until a test there is accepted.
func (w *Webhook) NewAddress(ct []byte, host string) {
	w.AddressCT, w.Host, w.State, w.OffReason = ct, host, WebhookNew, ""
	w.dropDelivery()
}

// NewSecret replaces the signing secret. The one before keeps signing for a while.
func (w *Webhook) NewSecret(ct []byte, now time.Time) {
	until := now.Add(WebhookOldSecretFor)
	w.OldSecretCT, w.OldSecretUntil, w.SecretCT = w.SecretCT, &until, ct
}

func (w *Webhook) dropDelivery() {
	w.DeliveryID, w.DeliveryTo, w.Attempts, w.NextAttemptAt = nil, nil, 0, nil
}

const webhookColumns = `id, key_id, name, address_ct, host, events, include_details, state,
	COALESCE(off_reason, ''), secret_ct, old_secret_ct, old_secret_until, position, resync,
	delivery_id, delivery_to, attempts, next_attempt_at, created_at`

func scanWebhook(row interface{ Scan(...any) error }) (Webhook, error) {
	var (
		w        Webhook
		id, key  string
		delivery *string
	)
	err := row.Scan(&id, &key, &w.Name, &w.AddressCT, &w.Host, &w.Events, &w.IncludeDetails, &w.State,
		&w.OffReason, &w.SecretCT, &w.OldSecretCT, &w.OldSecretUntil, &w.Position, &w.Resync,
		&delivery, &w.DeliveryTo, &w.Attempts, &w.NextAttemptAt, &w.CreatedAt)
	if err != nil {
		return Webhook{}, err
	}
	if w.ID, err = ulid.Parse(id); err != nil {
		return Webhook{}, err
	}
	if w.KeyID, err = ulid.Parse(key); err != nil {
		return Webhook{}, err
	}
	if delivery != nil {
		d, err := ulid.Parse(*delivery)
		if err != nil {
			return Webhook{}, err
		}
		w.DeliveryID = &d
	}
	return w, nil
}

// ListWebhooks returns the caller's webhooks, oldest first.
func (tx *UserTx) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+webhookColumns+`
		  FROM app.webhooks WHERE user_id = $1 ORDER BY created_at, id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list webhooks: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Webhook, error) { return scanWebhook(r) })
	if err != nil {
		return nil, fmt.Errorf("store: list webhooks: %w", err)
	}
	return out, nil
}

// LockWebhooks is ListWebhooks while nobody else can add or rename one: the caller
// checks the limits and the names against what it returns.
func (tx *UserTx) LockWebhooks(ctx context.Context) ([]Webhook, error) {
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"webhooks:"+tx.userID.String()); err != nil {
		return nil, fmt.Errorf("store: lock webhooks: %w", err)
	}
	return tx.ListWebhooks(ctx)
}

// LockWebhook reads one of the caller's webhooks for a change.
func (tx *UserTx) LockWebhook(ctx context.Context, id ulid.ULID) (Webhook, bool, error) {
	w, err := scanWebhook(tx.tx.QueryRow(ctx, `SELECT `+webhookColumns+`
		  FROM app.webhooks WHERE user_id = $1 AND id = $2 FOR UPDATE`, tx.userID.String(), id.String()))
	if isNoRows(err) {
		return Webhook{}, false, nil
	}
	if err != nil {
		return Webhook{}, false, fmt.Errorf("store: lock webhook: %w", err)
	}
	return w, true, nil
}

// ErrWebhookKey is a webhook for a key that cannot have one.
var ErrWebhookKey = errors.New("store: this API key cannot have a webhook")

// CreateWebhook adds a webhook. The caller holds LockWebhooks. The key is locked, so a
// key that is being revoked cannot get a webhook after its others were deleted.
func (tx *UserTx) CreateWebhook(ctx context.Context, w Webhook) error {
	k, found, err := tx.LockAPIKey(ctx, w.KeyID)
	if err != nil {
		return err
	}
	if !found || k.RevokedAt != nil || k.Kind != KeyKindKey {
		return ErrWebhookKey
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.webhooks (id, user_id, key_id, name, address_ct, host, events, include_details, secret_ct)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		w.ID.String(), tx.userID.String(), w.KeyID.String(), w.Name, w.AddressCT, w.Host, w.Events,
		w.IncludeDetails, w.SecretCT); err != nil {
		return fmt.Errorf("store: create webhook: %w", err)
	}
	return nil
}

// UpdateWebhook writes everything about a webhook but its key and its age. The caller
// read it with LockWebhook in this transaction.
func (tx *UserTx) UpdateWebhook(ctx context.Context, w Webhook) error {
	var delivery *string
	if w.DeliveryID != nil {
		d := w.DeliveryID.String()
		delivery = &d
	}
	var off *string
	if w.OffReason != "" {
		off = &w.OffReason
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.webhooks SET name = $3, address_ct = $4, host = $5, events = $6, include_details = $7,
		       state = $8, off_reason = $9, secret_ct = $10, old_secret_ct = $11, old_secret_until = $12,
		       position = $13, resync = $14, delivery_id = $15, delivery_to = $16, attempts = $17,
		       next_attempt_at = $18
		 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), w.ID.String(), w.Name, w.AddressCT, w.Host, w.Events, w.IncludeDetails,
		w.State, off, w.SecretCT, w.OldSecretCT, w.OldSecretUntil,
		w.Position, w.Resync, delivery, w.DeliveryTo, w.Attempts, w.NextAttemptAt)
	if err != nil {
		return fmt.Errorf("store: update webhook: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("store: update webhook: it is gone")
	}
	return nil
}

// DeleteWebhook removes a webhook and what is kept of its attempts.
func (tx *UserTx) DeleteWebhook(ctx context.Context, id ulid.ULID) (found bool, err error) {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM app.webhooks WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String())
	if err != nil {
		return false, fmt.Errorf("store: delete webhook: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// deleteKeyWebhooks ends a revoked key's webhooks, secrets included.
func (tx *UserTx) deleteKeyWebhooks(ctx context.Context, key ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.webhooks WHERE user_id = $1 AND key_id = $2`,
		tx.userID.String(), key.String()); err != nil {
		return fmt.Errorf("store: delete a key's webhooks: %w", err)
	}
	return nil
}

// WebhookPosition is the newest Email change there is: where a webhook starts.
func (tx *UserTx) WebhookPosition(ctx context.Context) (int64, error) {
	var seq int64
	err := tx.tx.QueryRow(ctx, `SELECT last_seq FROM app.change_seq WHERE user_id = $1 AND object_type = $2`,
		tx.userID.String(), ObjectEmail).Scan(&seq)
	if err != nil && !isNoRows(err) {
		return 0, fmt.Errorf("store: read the newest change: %w", err)
	}
	return seq, nil
}

// WebhookAttempt is one request to a receiver.
type WebhookAttempt struct {
	WebhookID  ulid.ULID
	DeliveryID ulid.ULID
	At         time.Time
	Event      string
	Messages   int
	Reason     string // "" when it was accepted
	Status     int    // 0 without an answer
}

// RecordWebhookAttempt keeps an attempt, and drops those past the limits.
func (tx *UserTx) RecordWebhookAttempt(ctx context.Context, a WebhookAttempt) error {
	var reason *string
	if a.Reason != "" {
		reason = &a.Reason
	}
	var status *int
	if a.Status != 0 {
		status = &a.Status
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.webhook_attempts (id, user_id, webhook_id, delivery_id, at, event, messages, reason, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		NewULID().String(), tx.userID.String(), a.WebhookID.String(), a.DeliveryID.String(), a.At, a.Event,
		a.Messages, reason, status); err != nil {
		return fmt.Errorf("store: record webhook attempt: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.webhook_attempts
		 WHERE user_id = $1 AND webhook_id = $2
		   AND (at < $3 OR id NOT IN (SELECT id FROM app.webhook_attempts
		                               WHERE user_id = $1 AND webhook_id = $2
		                               ORDER BY at DESC, id DESC LIMIT $4))`,
		tx.userID.String(), a.WebhookID.String(), a.At.Add(-webhookAttemptsMaxAge), WebhookAttemptsKept); err != nil {
		return fmt.Errorf("store: drop old webhook attempts: %w", err)
	}
	return nil
}

// ListWebhookAttempts returns what is kept of the attempts, newest first: of one webhook,
// or with a nil id the newest one of each.
func (tx *UserTx) ListWebhookAttempts(ctx context.Context, id *ulid.ULID) ([]WebhookAttempt, error) {
	const columns = `webhook_id, delivery_id, at, event, messages, COALESCE(reason, ''), COALESCE(status, 0)`
	q, args := `SELECT DISTINCT ON (webhook_id) `+columns+` FROM app.webhook_attempts
		 WHERE user_id = $1 ORDER BY webhook_id, at DESC, id DESC`, []any{tx.userID.String()}
	if id != nil {
		q, args = `SELECT `+columns+` FROM app.webhook_attempts
		 WHERE user_id = $1 AND webhook_id = $2 ORDER BY at DESC, id DESC`, append(args, id.String())
	}
	rows, err := tx.tx.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store: list webhook attempts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (WebhookAttempt, error) {
		var (
			a         WebhookAttempt
			hook, del string
		)
		if err := r.Scan(&hook, &del, &a.At, &a.Event, &a.Messages, &a.Reason, &a.Status); err != nil {
			return a, err
		}
		var err error
		if a.WebhookID, err = ulid.Parse(hook); err != nil {
			return a, err
		}
		a.DeliveryID, err = ulid.Parse(del)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list webhook attempts: %w", err)
	}
	return out, nil
}
