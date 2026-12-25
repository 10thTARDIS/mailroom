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

// ErrCantApply: the card is gone or can't be written to, or can't hold the value.
var ErrCantApply = errors.New("addressbook: the edit can't be applied again")

// ApplyLostEdit makes an edit again that did not reach its card: the contact shows
// it, and it goes to the card as an edit of what the card says now. So a name the
// server kept is replaced. A detail that was changed there is not known to be the
// same one any more, so the user's is added next to it.
func (c *Connector) ApplyLostEdit(ctx context.Context, st *store.Store, userID, id ulid.ULID) error {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	return st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		e, err := tx.ReadLostEdit(ctx, id)
		if err != nil {
			return err
		}
		if !e.CanApply {
			return ErrCantApply
		}
		if e.Add {
			if err := tx.DropLostEdit(ctx, id); err != nil {
				return err
			}
			if e.Group != nil {
				return cantApply(tx.UpdateContactGroup(ctx, e.Group.ID, store.ContactGroupPatch{AddTo: &e.Book}))
			}
			if e.Card != (ulid.ULID{}) {
				return cantApply(tx.PutBackCard(ctx, e.Card))
			}
			return cantApply(tx.AddToAddressBook(ctx, e.Book, *e.Contact, e.Addresses))
		}
		if e.Delete && e.Group == nil {
			if err := tx.DropLostEdit(ctx, id); err != nil {
				return err
			}
			return cantApply(tx.DeleteFromAddressBook(ctx, e.Card))
		}
		// Book, card, contact: the order a sync holds them in.
		if err := tx.LockAddressBook(ctx, e.Book); errors.Is(err, store.ErrAddressBookNotSyncing) {
			return ErrCantApply
		} else if err != nil {
			return err
		}
		card, found, err := tx.LockCard(ctx, e.Card)
		if err != nil {
			return err
		}
		if !found || card.Contact == nil && card.State != store.CardGroup {
			return ErrCantApply
		}
		waiting, err := tx.CardEdits(ctx, card)
		if err != nil {
			return err
		}
		// Read again under the locks. Only one of two calls finds it.
		if e, err = tx.ReadLostEdit(ctx, id); err != nil {
			return err
		}
		if err := tx.DropLostEdit(ctx, id); err != nil {
			return err
		}
		if !e.CanApply {
			return ErrCantApply
		}
		if e.Group != nil {
			return tx.ApplyGroupEditAgain(ctx, card, e)
		}
		there, err := openCard(master, userID, card)
		if err != nil {
			return err
		}
		contacts, err := tx.GetContacts(ctx, []ulid.ULID{*card.Contact})
		if err != nil {
			return err
		}
		if len(contacts) == 0 {
			return ErrCantApply
		}
		patch, fields := again(e.Lost, there, waiting, contacts[0].Details)
		if p := e.Lost.Photo; p != nil {
			if p.Now != "" {
				if pic, err := ownPhoto(ctx, tx, master, userID, *card.Contact, p.Now); err != nil {
					return err
				} else if pic == nil {
					return ErrCantApply // another one was chosen since
				}
			}
			fields.Photo = p
			if err := tx.RestoreOwnPhoto(ctx, *card.Contact); err != nil {
				return err
			}
		}
		return tx.ApplyEditAgain(ctx, card, patch, fields)
	})
}

// again is what an edit made again does to the contact, and what it does to the
// card.
func again(lost store.CardFields, there ReadCard, waiting []store.CardEdit, here []store.ContactDetail) (patch store.ContactMarkersPatch, fields store.CardFields) {
	if n := lost.Name; n != nil && n.Now != "" {
		patch.UserNameSet, patch.UserName = true, &n.Now
		was := there.Name
		if c := nameChain(was, waiting); c != nil {
			was = *c.now
		}
		if was != n.Now {
			fields.Name = &store.NameEdit{Was: was, Now: n.Now}
		}
	}
	list, emails := slices.Clone(here), 0
	for _, d := range lost.Details {
		if d.Now != nil && d.Now.Kind == store.DetailEmail {
			// The contact has it. When the card has it too by now, sending finds that.
			fields.Details = append(fields.Details, d)
			emails++
			continue
		}
		if d.Now == nil {
			if d.Was == nil {
				continue
			}
			if i := valueAt(list, *d.Was); i >= 0 {
				list = slices.Delete(list, i, i+1)
			}
			if i := valueAt(there.Details, *d.Was); i >= 0 {
				fields.Details = append(fields.Details, store.DetailEdit{Was: store.EditedOf(there.Details[i])})
			}
			continue
		}
		now := d.Now.Detail()
		if i := placeOf(list, d); i >= 0 {
			now.ID = list[i].ID
			list[i] = now
		} else {
			list = append(list, now)
		}
		edit := store.DetailEdit{Now: d.Now}
		if i := placeOf(there.Details, d); i >= 0 {
			edit.Was = store.EditedOf(there.Details[i])
		}
		if !sameEdited(edit.Was, edit.Now) {
			fields.Details = append(fields.Details, edit)
		}
	}
	if len(lost.Details) > emails {
		patch.Details = &list
	}
	return patch, fields
}

// placeOf is the detail that an edit made again takes the place of, or -1: the one
// that has the new value already, else the old, else the only one there can be.
func placeOf(list []store.ContactDetail, d store.DetailEdit) int {
	i := valueAt(list, *d.Now)
	if i < 0 && d.Was != nil {
		i = valueAt(list, *d.Was)
	}
	if i < 0 && d.Now.Kind == store.DetailBirthday {
		i = slices.IndexFunc(list, func(c store.ContactDetail) bool { return c.Kind == store.DetailBirthday })
	}
	return i
}

// valueAt finds a detail by its value, the one with the same label first.
func valueAt(list []store.ContactDetail, want store.EditedDetail) int {
	at := -1
	for i, d := range list {
		if d.Kind != want.Kind || d.Value != want.Value {
			continue
		}
		if d.Label == want.Label {
			return i
		}
		if at < 0 {
			at = i
		}
	}
	return at
}

// cantApply is ErrCantApply for whatever keeps a contact out of a book.
func cantApply(err error) error {
	for _, e := range []error{store.ErrCantAddToBook, store.ErrInBook, store.ErrCantDeleteCard, store.ErrCantPutBack, store.ErrNothingToAdd, store.ErrContactAddressNotFound, store.ErrContactNotFound,
		store.ErrNoContactGroup, store.ErrContactGroupInBook} {
		if errors.Is(err, e) {
			return ErrCantApply
		}
	}
	return err
}
