// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
)

// ErrCantDetachCard: the card is not a contact's (any more), its address book is
// not syncing, something is still on its way to it, or its contact would have
// nothing left.
var ErrCantDetachCard = errors.New("store: the card can't be taken from its contact")

// DetachCard takes away from a contact what a card brought it, for a card that is
// someone else's: beyond what RemoveCard does, its name, and its addresses unless
// there is mail with them. The caller holds the book and the card, and imports the
// card again.
func (tx *UserTx) DetachCard(ctx context.Context, c StoredCard, name string, addresses []string) error {
	return tx.inSavepoint(ctx, func() error {
		contact := c.Contact.String()
		if _, err := tx.lockLiveContacts(ctx, *c.Contact); errors.Is(err, ErrContactNotFound) {
			return ErrCantDetachCard
		} else if err != nil {
			return err
		}
		var busy bool
		if err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.contact_intents
			 WHERE user_id = $1 AND card_id = $2 AND state IN ('pending', 'inflight'))`, tx.userID.String(), c.ID.String()).Scan(&busy); err != nil {
			return fmt.Errorf("store: read a card's edits: %w", err)
		}
		if busy {
			return ErrCantDetachCard
		}
		if err := tx.RemoveCard(ctx, c, name); err != nil {
			return err
		}
		// Another card may list the address too, as in ChangeCard.
		if _, err := tx.tx.Exec(ctx, `
			DELETE FROM app.contact_addresses
			 WHERE user_id = $1 AND contact_id = $2 AND address = ANY($3::citext[]) AND seen_count = 0 AND outbound_count = 0
			   AND NOT EXISTS (SELECT 1 FROM app.address_book_cards o WHERE o.user_id = $1 AND o.contact_id = $2)`,
			tx.userID.String(), contact, addresses); err != nil {
			return fmt.Errorf("store: take a card's addresses: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `UPDATE app.contacts SET user_display_name = NULL WHERE user_id = $1 AND id = $2 AND user_display_name = $3`,
			tx.userID.String(), contact, name); err != nil {
			return fmt.Errorf("store: take a card's name: %w", err)
		}
		var left bool
		if err := tx.tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM app.contact_addresses WHERE user_id = $1 AND contact_id = $2)
			    OR EXISTS (SELECT 1 FROM app.address_book_cards WHERE user_id = $1 AND contact_id = $2)`,
			tx.userID.String(), contact).Scan(&left); err != nil {
			return fmt.Errorf("store: read what a contact has left: %w", err)
		}
		if !left {
			return ErrCantDetachCard
		}
		return nil
	})
}
