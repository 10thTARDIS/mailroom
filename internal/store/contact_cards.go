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
	// Deleting: the user asked for it to be deleted there.
	Deleting bool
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
		SELECT c.contact_id::text, c.id::text, c.book_id::text, c.read_only OR b.read_only, c.linked_at, `+cardDeleting+`
		  FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.contact_id = ANY($2)
		UNION ALL
		SELECT contact_id::text, NULL, book_id::text, false, NULL, false FROM app.contact_intents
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
		if err := rows.Scan(&contact, &id, &book, &c.ReadOnly, &linked, &c.Deleting); err != nil {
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
	// Card is a deleted card to put back as it was, or nil.
	Card *ulid.ULID
	// Group is a group that is to have a card of its own there, or nil.
	Group *ulid.ULID
}

type newCardPayload struct {
	Addresses []string `json:"addresses"`
	Group     string   `json:"group,omitempty"`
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

const newCardRequests = `SELECT id, attempts, contact_id, card_id, payload FROM app.contact_intents
	 WHERE user_id = $1 AND book_id = $2 AND op = 'create' AND state IN ('pending', 'inflight')`

func scanNewCardRequest(r pgx.Row) (n NewCardRequest, err error) {
	var id string
	var contact, card *string
	var payload []byte
	if err = r.Scan(&id, &n.Attempts, &contact, &card, &payload); err != nil {
		return n, err
	}
	if card != nil {
		k, err := ulid.Parse(*card)
		if err != nil {
			return n, err
		}
		n.Card = &k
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
	if err = json.Unmarshal(payload, &p); err != nil {
		return n, err
	}
	n.Addresses = p.Addresses
	if p.Group != "" {
		g, err := ulid.Parse(p.Group)
		if err != nil {
			return n, err
		}
		n.Group = &g
	}
	return n, nil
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
		if n.Group != nil {
			tx.noteGroups()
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
	who := now.ID.String()
	return tx.insertCardEdit(ctx, book.String(), card.String(), &who, f)
}

// ErrCantDeleteCard: the card is gone, is on its way out, or can't be written to.
var ErrCantDeleteCard = errors.New("store: the card can't be deleted")

// cardDeleting is whether the card c is to be deleted.
const cardDeleting = `EXISTS (SELECT 1 FROM app.contact_intents x WHERE x.user_id = c.user_id AND x.card_id = c.id
	AND x.op = 'delete' AND x.state IN ('pending', 'inflight'))`

type deleteCardPayload struct {
	ETag string `json:"etag"`
}

// DeleteFromAddressBook queues the deletion of a card on its server, as the user
// sees it now. Edits still on their way to it wait, in case
// it stays.
func (tx *UserTx) DeleteFromAddressBook(ctx context.Context, card ulid.ULID) error {
	return tx.inSavepoint(ctx, func() error {
		c, found, err := tx.ReadStoredCard(ctx, card)
		if err != nil {
			return err
		}
		if !found || c.Contact == nil || tx.writebackDisabled {
			return ErrCantDeleteCard
		}
		if _, err := tx.lockLiveContacts(ctx, *c.Contact); err != nil {
			return err
		}
		// A card that isn't understood can still be deleted.
		payload := `{}`
		err = tx.tx.QueryRow(ctx, `
			SELECT jsonb_build_object('etag', c.etag)::text FROM app.address_book_cards c
			  JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
			 WHERE c.user_id = $1 AND c.id = $2 AND c.contact_id = $3 AND c.state = 'linked' AND b.sync_enabled AND NOT b.read_only
			   AND NOT `+cardDeleting, tx.userID.String(), card.String(), c.Contact.String()).Scan(&payload)
		if isNoRows(err) {
			return ErrCantDeleteCard
		}
		if err != nil {
			return fmt.Errorf("store: read a card to delete: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.contact_intents (id, user_id, book_id, card_id, contact_id, op, payload, idempotency_key)
			VALUES ($1::app.ulid, $2, $3, $4, $5, 'delete', $6, $1::text)`,
			NewULID().String(), tx.userID.String(), c.Book.String(), card.String(), c.Contact.String(), payload); err != nil {
			return fmt.Errorf("store: queue a deletion: %w", err)
		}
		_, err = tx.AppendChange(ctx, ObjectContact, *c.Contact, OpUpdated)
		return err
	})
}

// CardDeletion is a card on its way out.
type CardDeletion struct {
	NewCardRequest // without Addresses
	Card           ulid.ULID
	// ETag is the version the user saw, "" when the server gave none.
	ETag string
}

// CardDeletions are those of a book, oldest first.
func (tx *UserTx) CardDeletions(ctx context.Context, book ulid.ULID) (out []CardDeletion, err error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, attempts, contact_id, card_id, payload FROM app.contact_intents
		 WHERE user_id = $1 AND book_id = $2 AND op = 'delete' AND state IN ('pending', 'inflight') ORDER BY id`,
		tx.userID.String(), book.String())
	if err != nil {
		return nil, fmt.Errorf("store: list deletions: %w", err)
	}
	out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (d CardDeletion, err error) {
		var id, card string
		var contact *string
		var payload []byte
		if err = r.Scan(&id, &d.Attempts, &contact, &card, &payload); err != nil {
			return d, err
		}
		if d.ID, err = ulid.Parse(id); err != nil {
			return d, err
		}
		if d.Card, err = ulid.Parse(card); err != nil {
			return d, err
		}
		if contact != nil {
			c, err := ulid.Parse(*contact)
			if err != nil {
				return d, err
			}
			d.Contact = &c
		}
		var p deleteCardPayload
		err = json.Unmarshal(payload, &p)
		d.ETag = p.ETag
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list deletions: %w", err)
	}
	return out, nil
}

// LetCardGo is what the user's own deletion of a card does here: the contact stays
// as it is, details included, and the sealed card is kept so that it can be put
// back. The caller holds the card.
func (tx *UserTx) LetCardGo(ctx context.Context, c StoredCard) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.keepGroupsHere(ctx, c.ID, false); err != nil {
			return err
		}
		if err := tx.keepPhotosHere(ctx, c.ID); err != nil {
			return err
		}
		if _, err := tx.tx.Exec(ctx, `
			DELETE FROM app.contact_intents WHERE user_id = $1 AND card_id = $2 AND op = 'update' AND state IN ('pending', 'inflight')`,
			tx.userID.String(), c.ID.String()); err != nil {
			return fmt.Errorf("store: drop a card's edits: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `UPDATE app.contact_details SET card_id = NULL WHERE user_id = $1 AND card_id = $2`,
			tx.userID.String(), c.ID.String()); err != nil {
			return fmt.Errorf("store: keep a card's details: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.address_book_cards SET state = 'removed', removed_at = now(), removed_from = contact_id, contact_id = NULL, updated_at = now()
			 WHERE user_id = $1 AND id = $2`, tx.userID.String(), c.ID.String()); err != nil {
			return fmt.Errorf("store: let a card go: %w", err)
		}
		if err := tx.setCardPhoto(ctx, c.ID, nil); err != nil {
			return err
		}
		return tx.dropCardGroups(ctx, c.ID)
	})
}
