// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// sendNew writes the cards of contacts that the user added to the book. The error
// is as for sendEdits.
func (s *syncRun) sendNew(ctx context.Context) error {
	if s.st.WritebackDisabled() {
		return nil
	}
	var ids []ulid.ULID
	if err := s.st.UserTx(ctx, s.userID, func(tx *store.UserTx) (err error) {
		ids, err = tx.NewCardRequests(ctx, s.book.ID)
		return err
	}); err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.sendOne(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *syncRun) sendOne(ctx context.Context, id ulid.ULID) error {
	var sent *store.Contact
	var raw, pic []byte
	var back, group *ulid.ULID
	name := ""
	if err := s.locked(ctx, func(tx *store.UserTx) error {
		n, c, found, err := tx.NewCardRequest(ctx, s.book.ID, id)
		if err != nil || !found {
			return err
		}
		if back = n.Card; back != nil {
			return nil
		}
		if group = n.Group; group != nil {
			name, uids, there, err := tx.NewGroupCard(ctx, *group, s.book.ID)
			if err != nil {
				return err
			}
			if !there {
				group = nil
				return tx.EndNewCard(ctx, n, "")
			}
			if raw, err = vcard.NewGroup(id.String(), name, uids, time.Now()); err != nil {
				group = nil
				return tx.EndNewCard(ctx, n, store.EditCantHold)
			}
			return nil
		}
		if c == nil || s.inBook(*c) {
			// Deleted here since, or merged with one that has a card.
			return tx.EndNewCard(ctx, n, "")
		}
		if name, raw, err = cardOf(id, *c, n.Addresses); err != nil {
			return tx.EndNewCard(ctx, n, store.EditCantHold)
		}
		sent = c
		if pic, err = ownPhoto(ctx, tx, s.master, s.userID, c.ID, ""); err != nil || pic == nil {
			return err
		}
		// Without it when it doesn't fit: the photo stays in Mailroom.
		if card, err := vcard.Parse(raw); err != nil {
			return err
		} else if with, err := card.EditPhoto(pic, time.Now()); err == nil {
			raw = with
		} else {
			pic = nil
		}
		return nil
	}); err != nil {
		return err
	}
	if back != nil {
		return s.putBack(ctx, id, *back)
	}
	if sent == nil && group == nil {
		return nil
	}

	card, err := s.create(ctx, id, id.String(), raw)
	if err == nil && group != nil {
		return s.addedGroup(ctx, id, *group, card)
	}
	if err == nil {
		return s.added(ctx, id, card, *sent, name, pic)
	}
	return s.notAdded(ctx, id, err)
}

// notAdded records that a new card did not get there. The error is the server's.
func (s *syncRun) notAdded(ctx context.Context, id ulid.ULID, err error) error {
	if !carddav.Refused(err) && !cardTrouble(err) {
		return err
	}
	return s.locked(ctx, func(tx *store.UserTx) error {
		n, _, found, e := tx.NewCardRequest(ctx, s.book.ID, id)
		switch {
		case e != nil || !found:
			return e
		case carddav.Refused(err):
			return tx.EndNewCard(ctx, n, store.EditRefused)
		case n.Attempts+1 >= maxEditTries:
			return tx.EndNewCard(ctx, n, store.EditTrouble)
		}
		return tx.RetryCardEdit(ctx, id, err.Error())
	})
}

// create writes a new card. The file is named after the request, so a second try
// can't make a second card.
func (s *syncRun) create(ctx context.Context, id ulid.ULID, uid string, raw []byte) (carddav.Card, error) {
	card, err := s.server.Create(ctx, s.book.Href, id.String()+".vcf", raw)
	if errors.Is(err, carddav.ErrChanged) && card.URL != "" {
		// It is there: the answer to an earlier try was lost.
		if card, err = s.server.Card(ctx, card.URL); err == nil && card.Err != nil {
			err = card.Err
		}
		if err == nil && Read(card).UID() != uid {
			err = carddav.ErrChanged
		}
	}
	return card, err
}

func (s *syncRun) inBook(c store.Contact) bool {
	return slices.ContainsFunc(c.Cards, func(k store.ContactCard) bool { return k.Book == s.book.ID && k.ID != (ulid.ULID{}) })
}

// cardOf writes a contact's card. A detail that a card can't hold stays in
// Mailroom only.
func cardOf(uid ulid.ULID, c store.Contact, addresses []string) (name string, raw []byte, err error) {
	var items []vcard.Item
	for _, a := range c.Addresses {
		if slices.Contains(addresses, a.Address) { // it may have been separated since
			items = append(items, vcard.Item{Kind: vcard.Email, Value: a.Address})
		}
	}
	for _, d := range c.Details {
		if i, ok := detailItem(*store.EditedOf(d)); ok {
			items = append(items, i)
		}
	}
	if name = store.CleanLearnedContactName(c.DisplayedName()); name == "" && len(items) > 0 && items[0].Kind == vcard.Email {
		name = items[0].Value
	}
	raw, _, err = vcard.New(uid.String(), name, items, time.Now())
	return name, raw, err
}

// added links the card the server has now to its contact.
func (s *syncRun) added(ctx context.Context, id ulid.ULID, card carddav.Card, sent store.Contact, name string, pic []byte) error {
	read, err := Read(card).withPicture(ctx, s.userID)
	if err != nil {
		return err
	}
	return s.locked(ctx, func(tx *store.UserTx) error {
		n, c, found, err := tx.NewCardRequest(ctx, s.book.ID, id)
		if err != nil || !found {
			return err
		}
		if c == nil || c.ID != sent.ID || s.inBook(*c) {
			// Its contact went meanwhile. This run finds the card as a new one.
			return tx.EndNewCard(ctx, n, "")
		}
		if err := s.grow(nil, card.Raw); err != nil {
			return err
		}
		// The contact has the addresses, or they are someone else's by now.
		o := Outcome{Card: read, Case: CaseLink, Contact: c.ID}
		row, err := newCard(s.master, s.userID, s.book.ID, o)
		if err != nil {
			return err
		}
		if row.Name == "" {
			row.Name = name
		}
		if err := tx.EndNewCard(ctx, n, ""); err != nil {
			return err
		}
		if err := tx.ImportCard(ctx, row); err != nil {
			return err
		}
		var own []store.EditedDetail
		for _, d := range read.Details {
			own = append(own, *store.EditedOf(d))
		}
		if err := tx.AdoptCardDetails(ctx, c.ID, row.ID, own); err != nil {
			return err
		}
		s.r.Sent++
		if err := tx.CatchUpCard(ctx, s.book.ID, row.ID, name, sent.Details, *c); err != nil {
			return err
		}
		// Another photo was chosen meanwhile, or this one was removed.
		chosen, err := ownPhoto(ctx, tx, s.master, s.userID, c.ID, "")
		if err != nil {
			return err
		}
		if photoDigest(chosen) != photoDigest(pic) {
			if err := tx.QueuePhotoEdit(ctx, s.book.ID, row.ID, c.ID, photoDigest(chosen)); err != nil {
				return err
			}
		} else if chosen != nil {
			if err := tx.SettleContactPhoto(ctx, c.ID, false); err != nil {
				return err
			}
		}
		return tx.PlaceGroupsOf(ctx, c.ID, s.book.ID)
	})
}

// addedGroup stores a group's own card that the server has now.
func (s *syncRun) addedGroup(ctx context.Context, id, group ulid.ULID, card carddav.Card) error {
	read := Read(card)
	return s.locked(ctx, func(tx *store.UserTx) error {
		n, _, found, err := tx.NewCardRequest(ctx, s.book.ID, id)
		if err != nil || !found {
			return err // the user deleted the group. This run finds its card as a new one
		}
		if err := tx.EndNewCard(ctx, n, ""); err != nil {
			return err
		}
		if read.Unreadable != "" || !read.Person.IsGroup {
			return nil
		}
		if err := s.grow(nil, card.Raw); err != nil {
			return err
		}
		row, err := newCard(s.master, s.userID, s.book.ID, Outcome{Card: read, Case: CaseGroup})
		if err != nil {
			return err
		}
		s.r.Sent++
		return tx.AddedGroupCard(ctx, group, row)
	})
}
