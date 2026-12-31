// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// IMPORTING A CARD (#340, ADR-066 sections 1 and 2). addressbook.Match decides
// what happens to a card; this writes it, in one savepoint with the contact's one
// change row.

// Card states (address_book_cards.state).
const (
	CardLinked     = "linked"
	CardAsk        = "ask"
	CardUnreadable = "unreadable"
	CardGroup      = "group"
)

// maxCardUID keeps a card's UID inside what an index entry can hold. A longer
// one is not recorded, so such a card is not recognized when it moves.
const maxCardUID = 500

var (
	// ErrAddressBookNotSyncing: the book is gone or was switched off.
	ErrAddressBookNotSyncing = errors.New("store: the address book is not syncing")
	// ErrCardMatchStale: mail or the user changed the contacts since the card was
	// matched. Match again.
	ErrCardMatchStale = errors.New("store: the contacts changed while a card was imported")
)

// NewCard is a card to store.
type NewCard struct {
	// ID is chosen by the caller, because the card is sealed to it.
	ID     ulid.ULID
	BookID ulid.ULID
	URL    string
	UID    string
	ETag   string
	RawCT  []byte
	RawDEK ulid.ULID
	State  string
	// ReadOnly: the reader does not fully understand it.
	ReadOnly bool

	// The rest is for CardLinked. Contact is made with this id when Make is set.
	Contact   ulid.ULID
	Make      bool
	Name      string
	Addresses []string
	Details   []ContactDetail
	Photo     *SealedPhoto

	// Groups is for CardLinked and CardGroup.
	Groups CardGroups
}

// LockAddressBook holds a book for one step of its sync, so that two syncs of it
// can't interleave and it can't be switched off in between.
func (tx *UserTx) LockAddressBook(ctx context.Context, id ulid.ULID) error {
	var on bool
	err := tx.tx.QueryRow(ctx, `SELECT sync_enabled FROM app.address_books WHERE user_id = $1 AND id = $2 FOR NO KEY UPDATE`,
		tx.userID.String(), id.String()).Scan(&on)
	if isNoRows(err) || err == nil && !on {
		return ErrAddressBookNotSyncing
	}
	if err != nil {
		return fmt.Errorf("store: lock address book: %w", err)
	}
	return nil
}

// ImportCard stores a card and, for a linked one, brings its contact up to date:
// saved, with the card's addresses and details, and the card's name unless the
// user chose one. The caller holds LockAddressBook.
func (tx *UserTx) ImportCard(ctx context.Context, c NewCard) error {
	if len(c.UID) > maxCardUID {
		c.UID = ""
	}
	if !utf8.ValidString(c.ETag) {
		c.ETag = "" // as if the server gave none: it is fetched again next time
	}
	return tx.inSavepoint(ctx, func() error {
		if c.State != CardLinked {
			if err := tx.insertCard(ctx, c, nil, nil); err != nil || c.State != CardGroup {
				return err
			}
			return tx.setCardGroups(ctx, c.ID, c.Groups)
		}
		wasSaved := false
		if c.Make {
			if _, err := tx.tx.Exec(ctx, `INSERT INTO app.contacts (id, user_id, saved_at) VALUES ($1, $2, now())`,
				c.Contact.String(), tx.userID.String()); err != nil {
				return fmt.Errorf("store: make a contact for a card: %w", err)
			}
		} else {
			held, err := tx.lockLiveContacts(ctx, c.Contact)
			if errors.Is(err, ErrContactNotFound) {
				return ErrCardMatchStale
			}
			if err != nil {
				return err
			}
			wasSaved = held[c.Contact].savedAt != nil
		}
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.contacts
			   SET saved_at = COALESCE(saved_at, now()),
			       user_display_name = COALESCE(NULLIF(user_display_name, ''), NULLIF($3, ''))
			 WHERE user_id = $1 AND id = $2`, tx.userID.String(), c.Contact.String(), c.Name); err != nil {
			return fmt.Errorf("store: link a card's contact: %w", err)
		}
		for _, a := range c.Addresses {
			if err := tx.addCardAddress(ctx, c.Contact, a); err != nil {
				return err
			}
		}
		if err := tx.insertCard(ctx, c, &c.Contact, &wasSaved); err != nil {
			return err
		}
		if _, err := tx.insertCardDetails(ctx, c.Contact, c.ID, c.Details); err != nil {
			return err
		}
		if err := tx.setCardPhoto(ctx, c.ID, c.Photo); err != nil {
			return err
		}
		op := OpUpdated
		if c.Make {
			op = OpCreated
		}
		if _, err := tx.AppendChange(ctx, ObjectContact, c.Contact, op); err != nil {
			return err
		}
		return tx.setCardGroups(ctx, c.ID, c.Groups)
	})
}

// addCardAddress gives the contact an address it may already have. One that
// another contact got since the match means matching again.
func (tx *UserTx) addCardAddress(ctx context.Context, contact ulid.ULID, address string) error {
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.contact_addresses (id, user_id, contact_id, address, seen_count)
		VALUES ($1, $2, $3, $4, 0)
		ON CONFLICT (user_id, address) DO NOTHING`,
		NewULID().String(), tx.userID.String(), contact.String(), address); err != nil {
		return fmt.Errorf("store: add a card's address: %w", err)
	}
	var holder string
	if err := tx.tx.QueryRow(ctx, `SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = $2`,
		tx.userID.String(), address).Scan(&holder); err != nil {
		return fmt.Errorf("store: read the contact holding an address: %w", err)
	}
	if holder != contact.String() {
		return ErrCardMatchStale
	}
	return nil
}

func (tx *UserTx) insertCard(ctx context.Context, c NewCard, contact *ulid.ULID, wasSaved *bool) error {
	var id *string
	if contact != nil {
		s := contact.String()
		id = &s
	}
	// The address may be that of a card that was deleted, and kept for a while.
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2 AND href = $3 AND state = 'removed'`,
		tx.userID.String(), c.BookID.String(), c.URL); err != nil {
		return fmt.Errorf("store: forget a deleted card: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.address_book_cards (id, user_id, book_id, contact_id, href, uid, etag, raw_ct, raw_dek,
		                                    state, read_only, contact_was_saved, linked_at)
		VALUES ($1, $2, $3, $4::app.ulid, $5, $6, $7, $8, $9, $10, $11, $12, CASE WHEN $4::app.ulid IS NOT NULL THEN now() END)`,
		c.ID.String(), tx.userID.String(), c.BookID.String(), id, c.URL, c.UID, c.ETag, c.RawCT, c.RawDEK.String(),
		c.State, c.ReadOnly, wasSaved); err != nil {
		return fmt.Errorf("store: store a card: %w", err)
	}
	return nil
}

// insertCardDetails puts the card's details after the contact's own. One the
// contact already has, typed by the user or from another card, is not repeated. The
// zero card is for details that come from no address book.
func (tx *UserTx) insertCardDetails(ctx context.Context, contact, card ulid.ULID, details []ContactDetail) (added int, err error) {
	byID, err := tx.contactDetails(ctx, []ulid.ULID{contact})
	if err != nil {
		return 0, err
	}
	have := map[[2]string]bool{}
	for _, d := range byID[contact] {
		have[[2]string{d.Kind, d.Value}] = true
	}
	var next int
	if err := tx.tx.QueryRow(ctx, `SELECT COALESCE(max(position) + 1, 0) FROM app.contact_details WHERE user_id = $1 AND contact_id = $2`,
		tx.userID.String(), contact.String()).Scan(&next); err != nil {
		return 0, fmt.Errorf("store: read contact details: %w", err)
	}
	var from *string
	if card != (ulid.ULID{}) {
		s := card.String()
		from = &s
	}
	batch := &pgx.Batch{}
	for _, d := range details {
		if key := [2]string{d.Kind, d.Value}; have[key] {
			continue
		} else {
			have[key] = true
		}
		var parts []string
		if d.Parts != nil {
			parts = d.Parts.list()
		}
		batch.Queue(`
			INSERT INTO app.contact_details (id, user_id, contact_id, kind, label, value, parts, position, card_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			NewULID().String(), tx.userID.String(), contact.String(), d.Kind, d.Label, d.Value, parts, next, from)
		next++
	}
	if err := tx.tx.SendBatch(ctx, batch).Close(); err != nil {
		return 0, fmt.Errorf("store: write a card's details: %w", err)
	}
	return batch.Len(), nil
}
