// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// THE CARDS THE USER IS ASKED ABOUT (ADR-066 section 2). Whom a card may belong
// to is worked out when they look and again when they answer, because mail and
// the user go on changing the contacts.

var (
	// ErrNoQuestion: the card is gone, was answered, or its book is switched off.
	ErrNoQuestion = errors.New("addressbook: the card is not waiting for an answer")
	// ErrNotAsked: the answer names a contact the card's addresses don't lead to.
	ErrNotAsked = errors.New("addressbook: the card can't belong to that contact")
)

// Question is one waiting card.
type Question struct {
	Card      ulid.ULID
	Name      string
	Addresses []string // without the user's own
	// Contacts are those that have one of the addresses. Second: there is one, and
	// it has another card of this address book.
	Contacts []ulid.ULID
	Second   bool
}

// Questions returns the first waiting cards of a book, and how many wait in all.
func (c *Connector) Questions(ctx context.Context, st *store.Store, userID, book ulid.ULID, limit int) (out []Question, total int, err error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		ids, n, err := tx.AskedCards(ctx, book, limit)
		if err != nil {
			return err
		}
		total = n
		for _, id := range ids {
			// One at a time: a card can hold a photo.
			card, found, err := tx.ReadStoredCard(ctx, id)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			o, _, err := askedOf(ctx, tx, master, userID, card)
			if err != nil {
				return err
			}
			out = append(out, Question{Card: id, Name: o.Card.Name, Addresses: o.Addresses, Contacts: o.Ask, Second: o.Case == CaseSecond})
		}
		return nil
	})
	return out, total, err
}

// askedOf matches a stored card again. Ask holds whoever it may belong to, also
// when that has come down to one contact.
func askedOf(ctx context.Context, tx *store.UserTx, master []byte, userID ulid.ULID, card store.StoredCard) (Outcome, store.AddressBookMatching, error) {
	read, err := openCard(master, userID, card)
	if err != nil {
		return Outcome{}, store.AddressBookMatching{}, err
	}
	known, err := tx.MatchAddressBook(ctx, card.Book, read.Addresses)
	if err != nil {
		return Outcome{}, known, err
	}
	o := Match([]ReadCard{read}, known)[0]
	if o.Case == CaseLink {
		o.Ask = []ulid.ULID{o.Contact}
	}
	return o, known, nil
}

// Answer links a waiting card and returns its contact. With no contacts it is
// someone else, who becomes a new contact. With several they are one person: they
// are merged into the first, which Separate undoes.
//
// An address that a contact the user did not name has stays with that contact.
func (c *Connector) Answer(ctx context.Context, st *store.Store, userID, card ulid.ULID, contacts []ulid.ULID) (contact ulid.ULID, err error) {
	return c.relink(ctx, st, userID, func(tx *store.UserTx, master []byte) (ulid.ULID, error) {
		return answer(ctx, tx, master, userID, card, contacts)
	})
}

func (c *Connector) relink(ctx context.Context, st *store.Store, userID ulid.ULID, do func(*store.UserTx, []byte) (ulid.ULID, error)) (contact ulid.ULID, err error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return contact, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	for range importTries {
		err = st.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
			contact, err = do(tx, master)
			return err
		})
		if !errors.Is(err, store.ErrCardMatchStale) {
			break
		}
	}
	return contact, err
}

func answer(ctx context.Context, tx *store.UserTx, master []byte, userID, id ulid.ULID, contacts []ulid.ULID) (contact ulid.ULID, err error) {
	// The book is held first, as a sync does, so that the two can't wait for each
	// other. The card is read again under it.
	card, found, err := tx.ReadStoredCard(ctx, id)
	if err != nil {
		return contact, err
	}
	if !found {
		return contact, ErrNoQuestion
	}
	if err := tx.LockAddressBook(ctx, card.Book); errors.Is(err, store.ErrAddressBookNotSyncing) {
		return contact, ErrNoQuestion
	} else if err != nil {
		return contact, err
	}
	if card, found, err = tx.LockCard(ctx, id); err != nil {
		return contact, err
	}
	if !found || card.State != store.CardAsk {
		return contact, ErrNoQuestion
	}
	o, known, err := askedOf(ctx, tx, master, userID, card)
	if err != nil {
		return contact, err
	}
	for i, who := range contacts {
		if !slices.Contains(o.Ask, who) || slices.Contains(contacts[:i], who) {
			return contact, ErrNotAsked
		}
	}
	o.Case, o.Contact = CaseNew, store.NewULID()
	if len(contacts) > 0 {
		o.Case, o.Contact = CaseLink, contacts[0]
		for _, from := range contacts[1:] {
			if _, err := tx.MergeContacts(ctx, o.Contact, from); err != nil {
				return contact, err
			}
		}
	}
	o.Addresses = slices.DeleteFunc(o.Addresses, func(a string) bool {
		holder, held := known.Holder[a]
		return held && !slices.Contains(contacts, holder)
	})
	// The same card, linked. It is sealed to its id, which stays.
	if err := tx.DropCard(ctx, id); err != nil {
		return contact, err
	}
	return o.Contact, tx.ImportCard(ctx, cardRow(id, card.Book, card.RawCT, o))
}
