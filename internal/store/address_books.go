// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// ADDRESS BOOK CARDS (#338, ADR-066 section 1). A card is one entry in an
// address book on another server, linked to at most one contact. Merging and
// separating contacts moves the links and never touches a card: nothing is
// sent to the server for it.

// moveCardsForMerge links from's cards to into, keeping each one's original
// home. An edit on its way to a card follows the card.
func (tx *UserTx) moveCardsForMerge(ctx context.Context, into, from ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.address_book_cards
		   SET contact_id = $2, merged_from_contact = COALESCE(merged_from_contact, $3), updated_at = now()
		 WHERE user_id = $1 AND contact_id = $3`,
		tx.userID.String(), into.String(), from.String()); err != nil {
		return fmt.Errorf("store: merge address book cards: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE app.address_book_cards SET removed_from = $2 WHERE user_id = $1 AND removed_from = $3`,
		tx.userID.String(), into.String(), from.String()); err != nil {
		return fmt.Errorf("store: merge deleted cards: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_intents SET contact_id = $2
		 WHERE user_id = $1 AND contact_id = $3`,
		tx.userID.String(), into.String(), from.String()); err != nil {
		return fmt.Errorf("store: merge contact intents: %w", err)
	}
	return nil
}

// moveCardsForSeparate gives the cards whose home is `home` to the contact made
// from it, with the edits on their way to them.
func (tx *UserTx) moveCardsForSeparate(ctx context.Context, from, home, to ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `
		WITH moved AS (
			UPDATE app.address_book_cards
			   SET contact_id = $3, merged_from_contact = NULL, updated_at = now()
			 WHERE user_id = $1 AND contact_id = $2 AND merged_from_contact = $4
			RETURNING id
		)
		UPDATE app.contact_intents SET contact_id = $3
		 WHERE user_id = $1 AND card_id IN (SELECT id FROM moved)`,
		tx.userID.String(), from.String(), to.String(), home.String()); err != nil {
		return fmt.Errorf("store: separate address book cards: %w", err)
	}
	return nil
}
