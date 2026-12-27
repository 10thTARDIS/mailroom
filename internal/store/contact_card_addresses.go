// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// EMAIL ADDRESSES A CARD DOESN'T HAVE (#341, ADR-066 section 5). Those Mailroom
// learned from mail are sent to a card only when the user says so, by address.

// DetailEmail is an email address in an edit of a card. It is never a detail of a
// contact, which has its addresses apart.
const DetailEmail = "email"

// ErrCantAddAddress: the card is gone or can't be written to, or it has the
// address, or the contact doesn't.
var ErrCantAddAddress = errors.New("store: the address can't be added to the card")

// WritableCard is a card that takes edits.
type WritableCard struct {
	StoredCard
	Of Contact
	// Coming are the addresses on their way to it.
	Coming []string
}

// ReadWritableCard reads one, and false when there is no such card. With hold it
// keeps the contact until the end of the transaction.
func (tx *UserTx) ReadWritableCard(ctx context.Context, id ulid.ULID, hold bool) (c WritableCard, found bool, err error) {
	if c.StoredCard, found, err = tx.ReadStoredCard(ctx, id); err != nil || !found || c.Contact == nil {
		return c, false, err
	}
	if hold {
		if _, err := tx.lockLiveContacts(ctx, *c.Contact); errors.Is(err, ErrContactNotFound) {
			return c, false, nil
		} else if err != nil {
			return c, false, err
		}
	}
	var can bool
	err = tx.tx.QueryRow(ctx, `
		SELECT NOT c.read_only AND b.sync_enabled AND NOT b.read_only AND NOT `+cardDeleting+`
		  FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.id = $2 AND c.state = 'linked' AND c.contact_id = $3`,
		tx.userID.String(), id.String(), c.Contact.String()).Scan(&can)
	if isNoRows(err) || err == nil && (!can || tx.writebackDisabled) {
		return c, false, nil
	}
	if err != nil {
		return c, false, fmt.Errorf("store: read a card to write to: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT d->'now'->>'value' FROM app.contact_intents i, jsonb_array_elements(i.payload->'details') d
		 WHERE i.user_id = $1 AND i.card_id = $2 AND i.op = 'update' AND i.state IN ('pending', 'inflight') AND d->'now'->>'kind' = '`+DetailEmail+`'`,
		tx.userID.String(), id.String())
	if err != nil {
		return c, false, fmt.Errorf("store: read addresses on their way: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return c, false, fmt.Errorf("store: read addresses on their way: %w", err)
		}
		c.Coming = append(c.Coming, a)
	}
	if err := rows.Err(); err != nil {
		return c, false, fmt.Errorf("store: read addresses on their way: %w", err)
	}
	cs, err := tx.GetContacts(ctx, []ulid.ULID{*c.Contact})
	if err != nil || len(cs) == 0 {
		return c, false, err
	}
	c.Of = cs[0]
	return c, true, nil
}

// QueueCardAddresses sends addresses to the card. The caller holds its contact and
// knows that the card lacks them.
func (tx *UserTx) QueueCardAddresses(ctx context.Context, c WritableCard, addresses []string) error {
	var f CardFields
	for _, a := range addresses {
		f.Details = append(f.Details, DetailEdit{Now: &EditedDetail{Kind: DetailEmail, Value: a}})
	}
	return tx.inSavepoint(ctx, func() error {
		who := c.Contact.String()
		if err := tx.insertCardEdit(ctx, c.Book.String(), c.ID.String(), &who, f); err != nil {
			return err
		}
		_, err := tx.AppendChange(ctx, ObjectContact, *c.Contact, OpUpdated)
		return err
	})
}
