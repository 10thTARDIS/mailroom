// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// Book reads one address book. *carddav.Client satisfies it.
type Book interface {
	Changes(ctx context.Context, book, token string) (carddav.Changes, error)
	Cards(ctx context.Context, book string, urls []string, each func(carddav.Card) error) error
	Card(ctx context.Context, url string) (carddav.Card, error)
	Save(ctx context.Context, was carddav.Card, raw []byte) (carddav.Card, error)
	Delete(ctx context.Context, was carddav.Card) error
	Create(ctx context.Context, book, name string, raw []byte) (carddav.Card, error)
}

// ErrIncomplete: the server cut its listing short, so no count can be trusted.
var ErrIncomplete = errors.New("addressbook: the server did not list the whole address book")

// Report is what the first sync of a book would do. Nothing was written.
type Report struct {
	// Listed is how many cards the server says there are. Every one of them is in
	// exactly one of AlreadyHere, Gone, NotFetched, Moved, Changed and Cases.
	Listed int
	// AlreadyHere: Mailroom has the card from an earlier sync.
	AlreadyHere int
	// Gone: deleted on the server between the listing and the fetch.
	Gone int
	// Moved and Changed are cards Mailroom had, and Removed those it had that the
	// server deleted. A first sync has none.
	Moved, Changed, Removed int
	// Sent are the cards that got the user's edits.
	Sent int
	// NotFetched: the server has a problem with that card alone.
	NotFetched int
	Cases      [caseCount]int
	// The rest count cards, or what is in them, within Cases.

	// ReadOnly cards are shown, and never written back.
	ReadOnly int
	// KeepsName: linked contacts whose name the user chose and the card differs.
	KeepsName int
	// Saves: contacts that become saved, new ones included. Saved contacts count
	// as known senders.
	Saves int
	// OwnAddresses and BadAddresses are addresses that are left out: the user's
	// own, and those that are not usable.
	OwnAddresses int
	BadAddresses int
	// LeftOut are other values a contact can't hold. They stay in the card.
	LeftOut int
}

// Count is the number of cards in a case.
func (r Report) Count(c Case) int { return r.Cases[c] }

// readBook lists a book and gives each card Mailroom doesn't have yet to card, in
// the order Match works in. r gets the counts of the others. No transaction is
// open while the server is answering.
func readBook(ctx context.Context, st *store.Store, userID ulid.ULID, server Book, book store.AddressBook, r *Report, card func(ReadCard) error) error {
	ch, err := server.Changes(ctx, book.Href, "")
	if err != nil {
		return err
	}
	if !ch.Complete {
		return ErrIncomplete
	}
	r.Listed = len(ch.Cards)
	var here map[string]bool
	if err := st.UserTx(ctx, userID, func(tx *store.UserTx) (e error) {
		here, e = tx.AddressBookCardURLs(ctx, book.ID)
		return e
	}); err != nil {
		return err
	}
	var urls []string
	for _, c := range ch.Cards {
		if here[c.URL] {
			r.AlreadyHere++
			continue
		}
		urls = append(urls, c.URL)
	}
	slices.Sort(urls)
	return server.Cards(ctx, book.Href, urls, func(c carddav.Card) error {
		switch {
		case c.Gone:
			r.Gone++
		case c.Err != nil:
			r.NotFetched++
		default:
			return card(Read(c))
		}
		return nil
	})
}

func (r *Report) count(outcomes []Outcome) {
	for _, o := range outcomes {
		r.Cases[o.Case]++
		r.OwnAddresses += o.Own
		r.BadAddresses += o.Card.BadAddresses
		r.LeftOut += o.Card.LeftOut
		if o.Card.ReadOnly {
			r.ReadOnly++
		}
		if o.KeepsName {
			r.KeepsName++
		}
		if o.Saves {
			r.Saves++
		}
	}
}

// addsUp fails when a card was lost on the way.
func (r Report) addsUp() error {
	if n := r.AlreadyHere + r.Gone + r.NotFetched + r.Moved + r.Changed + sum(r.Cases[:]); n != r.Listed {
		return fmt.Errorf("addressbook: %d cards listed and %d accounted for", r.Listed, n)
	}
	return nil
}

// Preview signs in and reports what a first sync would do.
func (c *Connector) Preview(ctx context.Context, st *store.Store, userID ulid.ULID, a store.AddressBookAccount, book store.AddressBook) (Report, error) {
	server, err := c.Open(ctx, userID, a)
	if err != nil {
		return Report{}, err
	}
	return FirstSync(ctx, st, userID, server, book)
}

// FirstSync reads a whole address book and reports what importing it would do.
// Nothing is written, here or on the server. No transaction is open while the
// server is answering.
func FirstSync(ctx context.Context, st *store.Store, userID ulid.ULID, server Book, book store.AddressBook) (Report, error) {
	var r Report
	var cards []ReadCard
	var addresses []string
	if err := readBook(ctx, st, userID, server, book, &r, func(c ReadCard) error {
		addresses = append(addresses, c.Addresses...)
		c.Raw, c.photoData = nil, nil // thousands of cards, some with photos
		cards = append(cards, c)
		return nil
	}); err != nil {
		return Report{}, err
	}
	var known store.AddressBookMatching
	if err := st.UserTx(ctx, userID, func(tx *store.UserTx) (e error) {
		known, e = tx.MatchAddressBook(ctx, book.ID, addresses)
		return e
	}); err != nil {
		return Report{}, err
	}
	r.count(Match(cards, known))
	return r, r.addsUp()
}

func sum(v []int) (n int) {
	for _, x := range v {
		n += x
	}
	return n
}
