// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"bytes"
	"context"
	"errors"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// sendDeletes deletes the cards the user asked to delete (ADR-066 section 4), and
// only in the version they saw. One that was changed there since stays, and they
// are asked again. The error is as for sendEdits.
func (s *syncRun) sendDeletes(ctx context.Context) error {
	if s.st.WritebackDisabled() {
		return nil
	}
	var all []store.CardDeletion
	if err := s.st.UserTx(ctx, s.userID, func(tx *store.UserTx) (err error) {
		all, err = tx.CardDeletions(ctx, s.book.ID)
		return err
	}); err != nil {
		return err
	}
	for _, d := range all {
		if err := s.deleteCard(ctx, d); err != nil {
			return err
		}
	}
	return nil
}

func (s *syncRun) deleteCard(ctx context.Context, d store.CardDeletion) error {
	var had store.StoredCard
	var seen ReadCard
	found := false
	if err := s.locked(ctx, func(tx *store.UserTx) (err error) {
		if had, found, err = tx.LockCard(ctx, d.Card); err == nil && found {
			seen, err = s.open(had)
		}
		return err
	}); err != nil {
		return err
	}
	if !found {
		return s.deleted(ctx, d, "") // gone there already
	}
	now, err := s.server.Card(ctx, had.URL)
	switch {
	case err != nil:
		return err
	case now.Gone:
		return s.deleted(ctx, d, "")
	case now.Err != nil:
		err = now.Err
	case d.ETag != had.ETag || !bytes.Equal(now.Raw, seen.Raw):
		err = carddav.ErrChanged
	default:
		err = s.server.Delete(ctx, now)
	}
	switch {
	case err == nil:
		return s.deleted(ctx, d, "")
	case errors.Is(err, carddav.ErrChanged):
		return s.deleted(ctx, d, store.EditChangedThere)
	case carddav.Refused(err):
		return s.deleted(ctx, d, store.EditRefused)
	case !cardTrouble(err):
		return err
	case d.Attempts+1 >= maxEditTries:
		return s.deleted(ctx, d, store.EditTrouble)
	}
	return s.locked(ctx, func(tx *store.UserTx) error { return tx.RetryCardEdit(ctx, d.ID, err.Error()) })
}

// deleted ends a deletion. With a reason the card is still there.
func (s *syncRun) deleted(ctx context.Context, d store.CardDeletion, reason string) error {
	return s.locked(ctx, func(tx *store.UserTx) error {
		if reason == "" {
			had, found, err := tx.LockCard(ctx, d.Card)
			if err != nil {
				return err
			}
			if found {
				if err := tx.LetCardGo(ctx, had); err != nil {
					return err
				}
				d.Contact = had.Contact // a merge may have moved it
				s.r.Sent++
			}
		} else if had, found, err := tx.LockCard(ctx, d.Card); err != nil {
			return err
		} else if found && had.State == store.CardGroup {
			// It is still there, so the group is too.
			card, err := s.open(had)
			if err != nil {
				return err
			}
			ch, err := s.version(had, card, card)
			if err != nil {
				return err
			}
			if err := tx.ChangeGroupCard(ctx, ch); err != nil {
				return err
			}
		}
		return tx.EndNewCard(ctx, d.NewCardRequest, reason)
	})
}
