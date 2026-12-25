// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// DeletedCard is a card deleted on its server, as the user knew it.
type DeletedCard struct {
	ID, Book             ulid.ULID
	Name                 string
	Addresses            []string
	At                   time.Time
	CanPutBack, OnItsWay bool
}

// DeletedCards returns those deleted last, and how many are kept in all.
func (c *Connector) DeletedCards(ctx context.Context, st *store.Store, userID ulid.ULID, limit int) (out []DeletedCard, total int, err error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		cards, n, err := tx.RemovedCards(ctx, limit)
		if err != nil {
			return err
		}
		total = n
		for _, k := range cards {
			card, err := openCard(master, userID, store.StoredCard{ID: k.ID, RawCT: k.RawCT})
			if err != nil {
				return err
			}
			out = append(out, DeletedCard{ID: k.ID, Book: k.Book, Name: card.Name, Addresses: card.Addresses, At: k.RemovedAt,
				CanPutBack: k.CanPutBack, OnItsWay: k.OnItsWay})
		}
		return nil
	})
	return out, total, err
}

// putBack writes a deleted card to the server again, byte for byte as it was.
func (s *syncRun) putBack(ctx context.Context, id, card ulid.ULID) error {
	var was ReadCard
	found := false
	if err := s.locked(ctx, func(tx *store.UserTx) error {
		k, ok, err := tx.ReadRemovedCard(ctx, card)
		if err != nil || !ok {
			return err
		}
		found = true
		was, err = openCard(s.master, s.userID, store.StoredCard{ID: k.ID, RawCT: k.RawCT})
		return err
	}); err != nil || !found {
		return err
	}
	now, err := s.create(ctx, id, was.UID(), was.Raw)
	if err != nil {
		return s.notAdded(ctx, id, err)
	}
	read, err := Read(now).withPicture(ctx, s.userID)
	if err != nil {
		return err
	}
	return s.locked(ctx, func(tx *store.UserTx) error {
		n, c, found, err := tx.NewCardRequest(ctx, s.book.ID, id)
		if err != nil || !found {
			return err
		}
		if err := tx.EndNewCard(ctx, n, ""); err != nil {
			return err
		}
		if err := tx.ForgetRemovedCard(ctx, card); err != nil {
			return err
		}
		s.r.Sent++
		if c == nil || s.inBook(*c) || read.Unreadable != "" || read.Person.IsGroup {
			return nil // this run finds it as a new card
		}
		if err := s.grow(nil, now.Raw); err != nil {
			return err
		}
		known, err := tx.MatchAddressBook(ctx, s.book.ID, read.Addresses)
		if err != nil {
			return err
		}
		o := Outcome{Card: read, Case: CaseLink, Contact: c.ID}
		others := false
		for _, a := range read.Addresses {
			// One that someone else has by now stays with them.
			who, held := known.Holder[a]
			switch {
			case known.Own[a]:
			case held && who != c.ID:
				others = true
			default:
				o.Addresses = append(o.Addresses, a)
			}
		}
		if others && len(o.Addresses) == 0 {
			return nil // it is that person's card by now, and matched as such
		}
		row, err := newCard(s.master, s.userID, s.book.ID, o)
		if err != nil {
			return err
		}
		if err := tx.ImportCard(ctx, row); err != nil {
			return err
		}
		// A contact that kept the details has them already: they are the card's again.
		var own []store.EditedDetail
		for _, d := range read.Details {
			own = append(own, *store.EditedOf(d))
		}
		return tx.AdoptCardDetails(ctx, c.ID, row.ID, own)
	})
}
