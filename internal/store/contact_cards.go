// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// ADDING A CONTACT TO AN ADDRESS BOOK (#341, ADR-066 section 5). Only the user
// does that, naming the book and the email addresses: some of them Mailroom
// learned by itself. The rest of the card is written when it is sent.

var (
	// ErrCantAddToBook: the book doesn't sync, can't be written to, or this server
	// only reads.
	ErrCantAddToBook = errors.New("store: the contact can't be added to this address book")
	// ErrInBook: the contact has a card there, or one on its way.
	ErrInBook = errors.New("store: the contact is in this address book")
	// ErrNothingToAdd: a card needs a name or an address.
	ErrNothingToAdd = errors.New("store: the contact has neither a name nor an address to send")
)

// ContactCard is a card a contact has, or one on its way to an address book.
type ContactCard struct {
	ID       ulid.ULID // zero for one on its way
	Book     ulid.ULID
	ReadOnly bool
}

// attachContactCards fills in Cards on each contact, in one query.
func (tx *UserTx) attachContactCards(ctx context.Context, cs []Contact) error {
	if len(cs) == 0 {
		return nil
	}
	at := map[string]int{}
	ids := make([]string, len(cs))
	for i := range cs {
		ids[i] = cs[i].ID.String()
		at[ids[i]] = i
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT c.contact_id::text, c.id::text, c.book_id::text, c.read_only OR b.read_only, c.linked_at
		  FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.contact_id = ANY($2)
		UNION ALL
		SELECT contact_id::text, NULL, book_id::text, false, NULL FROM app.contact_intents
		 WHERE user_id = $1 AND contact_id = ANY($2) AND op = 'create' AND state IN ('pending', 'inflight')
		 ORDER BY 5 NULLS LAST, 2, 3`, tx.userID.String(), ids)
	if err != nil {
		return fmt.Errorf("store: read contact cards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var contact, book string
		var id *string
		var c ContactCard
		var linked any
		if err := rows.Scan(&contact, &id, &book, &c.ReadOnly, &linked); err != nil {
			return fmt.Errorf("store: read contact cards: %w", err)
		}
		if c.Book, err = ulid.Parse(book); err != nil {
			return fmt.Errorf("store: parse address book id %q: %w", book, err)
		}
		if id != nil {
			if c.ID, err = ulid.Parse(*id); err != nil {
				return fmt.Errorf("store: parse card id %q: %w", *id, err)
			}
		}
		cs[at[contact]].Cards = append(cs[at[contact]].Cards, c)
	}
	return rows.Err()
}

// NewCardRequest is a contact on its way to a book.
type NewCardRequest struct {
	ID       ulid.ULID
	Attempts int
	Contact  *ulid.ULID // nil when it was deleted since
	// Addresses are those the user chose.
	Addresses []string
}

type newCardPayload struct {
	Addresses []string `json:"addresses"`
}

// AddToAddressBook queues a new card for the contact, with these of its addresses.
func (tx *UserTx) AddToAddressBook(ctx context.Context, book, contact ulid.ULID, addresses []string) error {
	return tx.inSavepoint(ctx, func() error {
		if _, err := tx.lockLiveContacts(ctx, contact); err != nil {
			return err
		}
		var can bool
		err := tx.tx.QueryRow(ctx, `SELECT sync_enabled AND NOT read_only FROM app.address_books WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), book.String()).Scan(&can)
		if isNoRows(err) || err == nil && (!can || tx.writebackDisabled) {
			return ErrCantAddToBook
		}
		if err != nil {
			return fmt.Errorf("store: read address book: %w", err)
		}
		cs, err := tx.GetContacts(ctx, []ulid.ULID{contact})
		if err != nil {
			return err
		}
		if len(cs) == 0 {
			return ErrContactNotFound
		}
		c := cs[0]
		if slices.ContainsFunc(c.Cards, func(k ContactCard) bool { return k.Book == book }) {
			return ErrInBook
		}
		p := newCardPayload{Addresses: []string{}}
		for _, a := range c.Addresses {
			if slices.ContainsFunc(addresses, func(w string) bool { return strings.EqualFold(w, a.Address) }) {
				p.Addresses = append(p.Addresses, a.Address)
			}
		}
		if len(p.Addresses) < len(addresses) {
			return ErrContactAddressNotFound
		}
		if c.DisplayedName() == "" && len(p.Addresses) == 0 {
			return ErrNothingToAdd
		}
		payload, err := json.Marshal(p)
		if err != nil {
			return fmt.Errorf("store: encode a new card: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.contact_intents (id, user_id, book_id, contact_id, op, payload, idempotency_key)
			VALUES ($1::app.ulid, $2, $3, $4, 'create', $5, $1::text)`,
			NewULID().String(), tx.userID.String(), book.String(), contact.String(), payload); err != nil {
			return fmt.Errorf("store: queue a new card: %w", err)
		}
		_, err = tx.AppendChange(ctx, ObjectContact, contact, OpUpdated)
		return err
	})
}

const newCardRequests = `SELECT id, attempts, contact_id, payload FROM app.contact_intents
	 WHERE user_id = $1 AND book_id = $2 AND op = 'create' AND state IN ('pending', 'inflight')`

func scanNewCardRequest(r pgx.Row) (n NewCardRequest, err error) {
	var id string
	var contact *string
	var payload []byte
	if err = r.Scan(&id, &n.Attempts, &contact, &payload); err != nil {
		return n, err
	}
	if n.ID, err = ulid.Parse(id); err != nil {
		return n, err
	}
	if contact != nil {
		c, err := ulid.Parse(*contact)
		if err != nil {
			return n, err
		}
		n.Contact = &c
	}
	var p newCardPayload
	err = json.Unmarshal(payload, &p)
	n.Addresses = p.Addresses
	return n, err
}

// NewCardRequests are the contacts on their way to a book, oldest first.
func (tx *UserTx) NewCardRequests(ctx context.Context, book ulid.ULID) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, `SELECT id FROM (`+newCardRequests+`) n ORDER BY id`, tx.userID.String(), book.String())
	if err != nil {
		return nil, fmt.Errorf("store: list new cards: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("store: list new cards: %w", err)
	}
	return ids, nil
}

// NewCardRequest reads one with its contact, which it holds until the end of the
// transaction. found is false when it is no longer waiting, and the contact is nil
// when it is gone.
func (tx *UserTx) NewCardRequest(ctx context.Context, book, id ulid.ULID) (n NewCardRequest, c *Contact, found bool, err error) {
	read := func() error {
		n, err = scanNewCardRequest(tx.tx.QueryRow(ctx, newCardRequests+` AND id = $3`, tx.userID.String(), book.String(), id.String()))
		if err != nil && !isNoRows(err) {
			return fmt.Errorf("store: read a new card: %w", err)
		}
		found = err == nil
		return nil
	}
	if err := read(); err != nil || !found || n.Contact == nil {
		return n, nil, found, err
	}
	who := *n.Contact
	if _, err := tx.lockLiveContacts(ctx, who); errors.Is(err, ErrContactNotFound) {
		return n, nil, true, nil
	} else if err != nil {
		return n, nil, false, err
	}
	// A merge before the lock gave it to another contact: next time.
	if err := read(); err != nil || !found || n.Contact == nil || *n.Contact != who {
		return n, nil, false, err
	}
	cs, err := tx.GetContacts(ctx, []ulid.ULID{who})
	if err != nil || len(cs) == 0 {
		return n, nil, err == nil, err
	}
	return n, &cs[0], true, nil
}

// EndNewCard ends a request for a new card, with a reason when there is none. The
// contact stops showing one on its way.
func (tx *UserTx) EndNewCard(ctx context.Context, n NewCardRequest, reason string) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.FinishCardEdit(ctx, n.ID, reason, CardFields{}); err != nil {
			return err
		}
		if n.Contact == nil {
			return nil
		}
		_, err := tx.AppendChange(ctx, ObjectContact, *n.Contact, OpUpdated)
		return err
	})
}

// CatchUpCard queues what the user changed while the contact's new card was being
// sent. sent and now are the contact then and now.
func (tx *UserTx) CatchUpCard(ctx context.Context, book, card ulid.ULID, sentName string, sent []ContactDetail, now Contact) error {
	var f CardFields
	if n := now.UserDisplayName; n != nil && *n != "" && *n != sentName {
		f.Name = &NameEdit{Was: sentName, Now: *n}
	}
	for _, e := range detailEdits(sent, now.Details) {
		f.Details = append(f.Details, e.DetailEdit)
	}
	if f.Empty() {
		return nil
	}
	return tx.insertCardEdit(ctx, book.String(), card.String(), now.ID.String(), f)
}
