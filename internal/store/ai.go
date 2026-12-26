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

// The optional AI tier (#353, ADR-068, migration 00130): what a person agreed to and
// what was used. Private records, not JMAP-visible objects: no change_log rows.

// AIConsent is what a person agreed to when they turned AI help on.
type AIConsent struct {
	Provider string
	Host     string
	Model    string
	External bool
	GivenAt  time.Time
}

// AIConsent is the consent in force, or nil when AI help is off.
func (tx *UserTx) AIConsent(ctx context.Context) (*AIConsent, error) {
	var c AIConsent
	err := tx.tx.QueryRow(ctx, `
		SELECT provider, host, model, is_external, given_at
		  FROM app.ai_consents WHERE user_id = $1 AND withdrawn_at IS NULL`,
		tx.userID.String()).Scan(&c.Provider, &c.Host, &c.Model, &c.External, &c.GivenAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: ai consent: %w", err)
	}
	return &c, nil
}

// GiveAIConsent records a new consent, which replaces the one in force.
func (tx *UserTx) GiveAIConsent(ctx context.Context, c AIConsent) error {
	if err := tx.lockAI(ctx); err != nil {
		return err
	}
	if err := tx.WithdrawAIConsent(ctx); err != nil {
		return err
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.ai_consents (id, user_id, provider, host, model, is_external, given_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp())`,
		NewULID().String(), tx.userID.String(), c.Provider, c.Host, c.Model, c.External); err != nil {
		return fmt.Errorf("store: give ai consent: %w", err)
	}
	return nil
}

// WithdrawAIConsent ends the consent in force, if there is one.
func (tx *UserTx) WithdrawAIConsent(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.ai_consents SET withdrawn_at = clock_timestamp()
		 WHERE user_id = $1 AND withdrawn_at IS NULL`, tx.userID.String()); err != nil {
		return fmt.Errorf("store: withdraw ai consent: %w", err)
	}
	return nil
}

// AIBudgetWindow is how long a call counts toward the limit.
const AIBudgetWindow = 24 * time.Hour

// Outcomes of a call.
const (
	AIUsagePending   = "pending"
	AIUsageOK        = "ok"
	AIUsageFailed    = "failed"
	AIUsageCancelled = "cancelled"
)

// AIBudgetError: the call does not fit in what is left. FreeAt is when enough of the
// earlier calls no longer count, or zero when the call is over the whole limit.
type AIBudgetError struct{ FreeAt time.Time }

func (e *AIBudgetError) Error() string { return "store: over the daily limit for AI help" }

// AICall is a call about to be made.
type AICall struct {
	Provider string
	External bool
	Feature  string
	Messages int
	// Tokens is the most it can use: its input and the longest answer.
	Tokens int64
}

// lockAI makes one person's changes to these records wait for each other.
func (tx *UserTx) lockAI(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"ai:"+tx.userID.String()); err != nil {
		return fmt.Errorf("store: lock ai usage: %w", err)
	}
	return nil
}

// AIUsed is how many tokens the calls of the last 24 hours used or reserved.
func (tx *UserTx) AIUsed(ctx context.Context) (int64, error) {
	var used int64
	if err := tx.tx.QueryRow(ctx, `
		SELECT COALESCE(sum(tokens), 0)::bigint FROM app.ai_usage
		 WHERE user_id = $1 AND created_at > clock_timestamp() - make_interval(secs => $2)`,
		tx.userID.String(), AIBudgetWindow.Seconds()).Scan(&used); err != nil {
		return 0, fmt.Errorf("store: ai usage: %w", err)
	}
	return used, nil
}

// ReserveAI records a call before it is made. When it does not fit under limit it
// records nothing and returns an *AIBudgetError.
func (tx *UserTx) ReserveAI(ctx context.Context, c AICall, limit int64) (ulid.ULID, error) {
	if c.Tokens > limit {
		return ulid.ULID{}, &AIBudgetError{}
	}
	// Two calls at once: the second waits here, then counts the first.
	if err := tx.lockAI(ctx); err != nil {
		return ulid.ULID{}, err
	}
	used, err := tx.AIUsed(ctx)
	if err != nil {
		return ulid.ULID{}, err
	}
	if over := used + c.Tokens - limit; over > 0 {
		// The oldest calls stop counting first.
		var at time.Time
		if err := tx.tx.QueryRow(ctx, `
			SELECT created_at FROM (
				SELECT created_at, sum(tokens) OVER (ORDER BY created_at, id) AS freed
				  FROM app.ai_usage
				 WHERE user_id = $1 AND created_at > clock_timestamp() - make_interval(secs => $2)) u
			 WHERE freed >= $3 ORDER BY created_at LIMIT 1`,
			tx.userID.String(), AIBudgetWindow.Seconds(), over).Scan(&at); err != nil {
			return ulid.ULID{}, fmt.Errorf("store: ai usage: %w", err)
		}
		return ulid.ULID{}, &AIBudgetError{FreeAt: at.Add(AIBudgetWindow)}
	}
	id := NewULID()
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.ai_usage (id, user_id, provider, is_external, feature, messages, tokens, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())`,
		id.String(), tx.userID.String(), c.Provider, c.External, c.Feature, c.Messages, c.Tokens); err != nil {
		return ulid.ULID{}, fmt.Errorf("store: reserve ai usage: %w", err)
	}
	return id, nil
}

// SettleAI records how a call ended. tokens is what it used; nil when nobody knows,
// and then the reservation stands.
func (tx *UserTx) SettleAI(ctx context.Context, id ulid.ULID, outcome string, tokens *int64) error {
	ct, err := tx.tx.Exec(ctx, `
		UPDATE app.ai_usage SET outcome = $3, tokens = COALESCE($4, tokens), finished_at = clock_timestamp()
		 WHERE user_id = $1 AND id = $2 AND outcome = 'pending'`,
		tx.userID.String(), id.String(), outcome, tokens)
	if err != nil {
		return fmt.Errorf("store: settle ai usage: %w", err)
	}
	if ct.RowsAffected() != 1 {
		return fmt.Errorf("store: settle ai usage: %d rows", ct.RowsAffected())
	}
	return nil
}
