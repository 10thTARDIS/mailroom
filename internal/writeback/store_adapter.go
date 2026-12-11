// SPDX-License-Identifier: AGPL-3.0-only

package writeback

import (
	"context"

	"mailroom/internal/store"

	"github.com/oklog/ulid/v2"
)

// StoreIntents adapts *store.Store to the engine's IntentStore interface for a
// single user. Each method opens its own short UserTx, so the engine never
// holds a database transaction open across a network IMAP round-trip: claim in
// one transaction, apply via IMAP with no transaction held, then mark the
// outcome in another. RLS scopes every statement to userID (fail closed).
type StoreIntents struct {
	store  *store.Store
	userID ulid.ULID
}

var _ IntentStore = (*StoreIntents)(nil)

// NewStoreIntents builds an IntentStore bound to one user's identity.
func NewStoreIntents(s *store.Store, userID ulid.ULID) *StoreIntents {
	return &StoreIntents{store: s, userID: userID}
}

// ClaimPendingIntents claims a batch of pending intents in one transaction.
func (s *StoreIntents) ClaimPendingIntents(ctx context.Context, accountID ulid.ULID, limit int) ([]store.Intent, error) {
	var out []store.Intent
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		out, err = tx.ClaimPendingIntents(ctx, accountID, limit)
		return err
	})
	return out, err
}

// MessageProvenanceTargetsForAccount reads EVERY live copy of a message in an
// account — one message can have several, and reaching only one of them is what
// made removals revert on the next sync (#296).
func (s *StoreIntents) MessageProvenanceTargetsForAccount(ctx context.Context, messageID, accountID ulid.ULID) ([]store.ProvenanceTarget, error) {
	var targets []store.ProvenanceTarget
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		targets, err = tx.MessageProvenanceTargetsForAccount(ctx, messageID, accountID)
		return err
	})
	return targets, err
}

// MarkIntentApplied transitions one intent inflight->applied and reports
// whether a row moved.
func (s *StoreIntents) MarkIntentApplied(ctx context.Context, id ulid.ULID) (bool, error) {
	var moved bool
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		moved, err = tx.MarkIntentApplied(ctx, id)
		return err
	})
	return moved, err
}

// MarkIntentFailed retries or dead-letters one intent and reports whether a
// row moved.
func (s *StoreIntents) MarkIntentFailed(ctx context.Context, id ulid.ULID, errMsg, deadReason string) (bool, error) {
	var moved bool
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		moved, err = tx.MarkIntentFailed(ctx, id, errMsg, deadReason)
		return err
	})
	return moved, err
}

// PurgeExpungeStillEligible re-runs the purge sweep's own eligibility predicate
// at apply time (#555), in its own short transaction like every other method
// here.
func (s *StoreIntents) PurgeExpungeStillEligible(ctx context.Context, messageID, accountID ulid.ULID) (bool, store.ExpungeSkip, error) {
	var (
		eligible bool
		skip     store.ExpungeSkip
	)
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		eligible, skip, err = tx.PurgeExpungeStillEligible(ctx, messageID, accountID)
		return err
	})
	return eligible, skip, err
}

// WithdrawIntent drops a claimed intent that must not be applied after all.
func (s *StoreIntents) WithdrawIntent(ctx context.Context, id ulid.ULID) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		return tx.WithdrawIntent(ctx, id)
	})
}

// RecordGmailLabels moves one live Gmail copy's gm_labels baseline by a
// confirmed label delta (#52, ADR-047 §3).
func (s *StoreIntents) RecordGmailLabels(ctx context.Context, provenanceID ulid.ULID, add, remove []string) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		_, err := tx.RecordGmailLabelDelta(ctx, provenanceID, add, remove)
		return err
	})
}

// RecordStoredFlags records an acknowledged STORE on one live provenance row
// (#576).
func (s *StoreIntents) RecordStoredFlags(ctx context.Context, provenanceID ulid.ULID, add, remove []string) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		_, err := tx.ApplyStoredFlagDelta(ctx, provenanceID, add, remove)
		return err
	})
}

var _ GmailLabelStore = (*StoreIntents)(nil)

// LabelNameFoldCount counts the user's mirrored labels sharing a name ignoring
// case (the case rule, gmail_labels.go).
func (s *StoreIntents) LabelNameFoldCount(ctx context.Context, name string) (int, error) {
	var n int
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		n, err = tx.LabelNameFoldCount(ctx, name)
		return err
	})
	return n, err
}

// RecordGmailLabelRenamed moves the account's gm_labels baselines after a
// confirmed label RENAME.
func (s *StoreIntents) RecordGmailLabelRenamed(ctx context.Context, accountID ulid.ULID, from, to string) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		_, err := tx.RecordGmailLabelRenamed(ctx, accountID, from, to)
		return err
	})
}

// RecordGmailLabelDeleted takes a label out of the account's gm_labels
// baselines after a confirmed (or already-done) label DELETE.
func (s *StoreIntents) RecordGmailLabelDeleted(ctx context.Context, accountID ulid.ULID, name string) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		_, err := tx.RecordGmailLabelDeleted(ctx, accountID, name)
		return err
	})
}

// GmailLabelNameNow resolves a queued label write's current Gmail name.
func (s *StoreIntents) GmailLabelNameNow(ctx context.Context, accountID, after ulid.ULID, atom, carried string) (name string, gone bool, err error) {
	err = s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var terr error
		name, gone, terr = tx.GmailLabelNameNow(ctx, accountID, after, atom, carried)
		return terr
	})
	return name, gone, err
}

// GmailLabelRenameSuperseded reports whether a later label op overtook a rename.
func (s *StoreIntents) GmailLabelRenameSuperseded(ctx context.Context, accountID, after ulid.ULID, to string) (bool, error) {
	var yes bool
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var terr error
		yes, terr = tx.GmailLabelRenameSuperseded(ctx, accountID, after, to)
		return terr
	})
	return yes, err
}

var _ GmailLabelCopyStore = (*StoreIntents)(nil)

// GmailLabelCopies lists the account's copies in All Mail whose Gmail label
// state for name differs from Mailroom's.
func (s *StoreIntents) GmailLabelCopies(ctx context.Context, accountID ulid.ULID, mailboxes []string, name string) ([]store.GmailLabelCopy, error) {
	var out []store.GmailLabelCopy
	err := s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		var err error
		out, err = tx.GmailLabelCopies(ctx, accountID, mailboxes, name)
		return err
	})
	return out, err
}

// RecordGmailLabelDeltas records one confirmed label change on many copies in
// one transaction.
func (s *StoreIntents) RecordGmailLabelDeltas(ctx context.Context, provenanceIDs []ulid.ULID, add, remove []string) error {
	return s.store.UserTx(ctx, s.userID, func(tx *store.UserTx) error {
		for _, id := range provenanceIDs {
			if _, err := tx.RecordGmailLabelDelta(ctx, id, add, remove); err != nil {
				return err
			}
		}
		return nil
	})
}
