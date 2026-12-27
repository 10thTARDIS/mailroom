// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// Detach takes a card from a contact it does not belong to, and returns the new
// contact made for it (ADR-066 section 2). What came from the card goes along.
// Whoever has mail with an address keeps it. Nothing is sent to the server.
func (c *Connector) Detach(ctx context.Context, st *store.Store, userID, card ulid.ULID) (contact ulid.ULID, err error) {
	return c.relink(ctx, st, userID, func(tx *store.UserTx, master []byte) (ulid.ULID, error) {
		return detach(ctx, tx, master, userID, card)
	})
}

func detach(ctx context.Context, tx *store.UserTx, master []byte, userID, id ulid.ULID) (contact ulid.ULID, err error) {
	// Book, card, contact, as in answer.
	card, found, err := tx.ReadStoredCard(ctx, id)
	if err != nil {
		return contact, err
	}
	if !found {
		return contact, store.ErrCantDetachCard
	}
	if err := tx.LockAddressBook(ctx, card.Book); errors.Is(err, store.ErrAddressBookNotSyncing) {
		return contact, store.ErrCantDetachCard
	} else if err != nil {
		return contact, err
	}
	if card, found, err = tx.LockCard(ctx, id); err != nil {
		return contact, err
	}
	if !found || card.State != store.CardLinked || card.Contact == nil {
		return contact, store.ErrCantDetachCard
	}
	read, err := openCard(master, userID, card)
	if err != nil {
		return contact, err
	}
	if err := tx.DetachCard(ctx, card, read.Name, read.Addresses); err != nil {
		return contact, err
	}
	// Who has the addresses now.
	o, known, err := askedOf(ctx, tx, master, userID, card)
	if err != nil {
		return contact, err
	}
	o.Case, o.Contact = CaseNew, store.NewULID()
	o.Addresses = slices.DeleteFunc(o.Addresses, func(a string) bool { _, held := known.Holder[a]; return held })
	// The same card under the same id, which it is sealed to.
	row := cardRow(id, card.Book, card.RawCT, o)
	row.ReadOnly = row.ReadOnly || card.ReadOnly // a version on the server may be the reason
	return o.Contact, tx.ImportCard(ctx, row)
}
