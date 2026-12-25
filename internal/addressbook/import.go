// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

const (
	// importBatch is how many cards one transaction holds. Each batch is matched
	// against what the ones before it wrote, which is what Match does within one
	// pass, so the size changes nothing about the result.
	importBatch = 50
	// importTries is how often a batch is matched again when mail or the user
	// changed the contacts under it.
	importTries = 5
)

// Import brings in every card of a book that Mailroom doesn't have, and reports
// what it did in the terms FirstSync used to say what it would do. An error part
// way leaves the finished batches, and the next run goes on from there.
//
// The user must have turned the book's sync on, and turning it off stops the run
// at the next batch.
func (c *Connector) Import(ctx context.Context, st *store.Store, userID ulid.ULID, server Book, book store.AddressBook) (Report, error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	var r Report
	var batch []ReadCard
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		done, err := importCards(ctx, st, master, userID, book.ID, batch)
		if err != nil {
			return err
		}
		r.count(done)
		batch = batch[:0]
		return nil
	}
	if err := readBook(ctx, st, userID, server, book, &r, func(card ReadCard) error {
		if batch = append(batch, card); len(batch) < importBatch {
			return nil
		}
		return flush()
	}); err != nil {
		return r, err
	}
	if err := flush(); err != nil {
		return r, err
	}
	return r, r.addsUp()
}

func importCards(ctx context.Context, st *store.Store, master []byte, userID, book ulid.ULID, cards []ReadCard) (done []Outcome, err error) {
	var addresses []string
	for _, c := range cards {
		addresses = append(addresses, c.Addresses...)
	}
	for range importTries {
		err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
			if err := tx.LockAddressBook(ctx, book); err != nil {
				return err
			}
			known, err := tx.MatchAddressBook(ctx, book, addresses)
			if err != nil {
				return err
			}
			done = Match(cards, known)
			for _, o := range done {
				card, err := newCard(master, userID, book, o)
				if err != nil {
					return err
				}
				if err := tx.ImportCard(ctx, card); err != nil {
					return err
				}
			}
			return nil
		})
		if !errors.Is(err, store.ErrCardMatchStale) {
			return done, err
		}
	}
	return nil, err
}

// cardStates are what is stored for each case. A card the user is asked about
// waits, linked to nothing.
var cardStates = [caseCount]string{
	CaseNew:        store.CardLinked,
	CaseNoAddress:  store.CardLinked,
	CaseLink:       store.CardLinked,
	CaseSeveral:    store.CardAsk,
	CaseSecond:     store.CardAsk,
	CaseGroup:      store.CardGroup,
	CaseUnreadable: store.CardUnreadable,
}

func newCard(master []byte, userID, book ulid.ULID, o Outcome) (store.NewCard, error) {
	id := store.NewULID()
	raw := o.Card.Raw
	if len(raw) > vcard.MaxBytes {
		raw = nil // the row says the card is there; its bytes are over the limit
	}
	ct, err := SealCard(master, userID, id, raw)
	if err != nil {
		return store.NewCard{}, err
	}
	return store.NewCard{ID: id, BookID: book, URL: o.Card.URL, UID: store.CleanLearnedContactName(o.Card.Person.UID), ETag: o.Card.ETag,
		RawCT: ct, RawDEK: CardSchemeV1, State: cardStates[o.Case], ReadOnly: o.Card.ReadOnly,
		Contact: o.Contact, Make: o.Case == CaseNew || o.Case == CaseNoAddress,
		Name: o.Card.Name, Addresses: o.Addresses, Details: o.Card.Details}, nil
}
