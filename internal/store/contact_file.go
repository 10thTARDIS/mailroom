// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/vcard"
)

// CONTACTS FROM A FILE (#641, ADR-086). addressbook decides what happens to each
// entry; this reads what it needs to know and writes what it decided. Nothing here
// queues anything for an address book.

// FileMatching is what Mailroom knows about the entries of a file.
type FileMatching struct {
	// Holder is the contact that has each address that is known.
	Holder map[string]ulid.ULID
	// Contacts are those contacts, and saved ones with a name of the file, or with a
	// detail of an entry that has no name.
	Contacts map[ulid.ULID]Contact
	// Own are the user's own addresses, which are never contacts.
	Own map[string]bool
	// Groups are all groups, by vcard.GroupKey.
	Groups map[string]ContactGroup
}

// MatchFile looks up the addresses, which are normalized, the names and the details'
// values of a file.
func (tx *UserTx) MatchFile(ctx context.Context, addresses, names, values []string) (FileMatching, error) {
	out := FileMatching{Contacts: map[ulid.ULID]Contact{}, Groups: map[string]ContactGroup{}}
	m, err := tx.MatchAddressBook(ctx, ulid.ULID{}, addresses)
	if err != nil {
		return out, err
	}
	out.Holder, out.Own = m.Holder, m.Own
	rows, err := tx.tx.Query(ctx, `
		SELECT id FROM app.contacts c
		 WHERE user_id = $1 AND merged_into IS NULL AND saved_at IS NOT NULL
		   AND (user_display_name = ANY($2)
		        OR COALESCE(user_display_name, '') = '' AND EXISTS (
		             SELECT 1 FROM app.contact_details d WHERE d.user_id = $1 AND d.contact_id = c.id AND d.value = ANY($3)))`,
		tx.userID.String(), names, values)
	if err != nil {
		return out, fmt.Errorf("store: match a contact file: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return out, fmt.Errorf("store: match a contact file: %w", err)
	}
	for id := range m.Contacts {
		ids = append(ids, id)
	}
	contacts, err := tx.GetContacts(ctx, ids)
	if err != nil {
		return out, err
	}
	for _, c := range contacts {
		out.Contacts[c.ID] = c
	}
	groups, err := tx.ContactGroups(ctx)
	for _, g := range groups {
		out.Groups[vcard.GroupKey(g.Name)] = g
	}
	return out, err
}

// FileContact is what a file adds to a contact.
type FileContact struct {
	// Contact is made with this id when Make is set.
	Contact ulid.ULID
	Make    bool
	// Join are contacts the user said are the same person. They are merged into it.
	Join      []ulid.ULID
	Name      string // used unless the user chose one
	Addresses []string
	Details   []ContactDetail
}

// AddFileContact writes one entry of a file: its contact is saved, and gets what it
// doesn't have yet. ErrCardMatchStale means to match again.
func (tx *UserTx) AddFileContact(ctx context.Context, c FileContact) error {
	return tx.inSavepoint(ctx, func() error {
		op := OpUpdated
		if c.Make {
			op = OpCreated
			if _, err := tx.tx.Exec(ctx, `INSERT INTO app.contacts (id, user_id, saved_at) VALUES ($1, $2, now())`,
				c.Contact.String(), tx.userID.String()); err != nil {
				return fmt.Errorf("store: make a contact from a file: %w", err)
			}
		} else if _, err := tx.lockLiveContacts(ctx, append([]ulid.ULID{c.Contact}, c.Join...)...); errors.Is(err, ErrContactNotFound) {
			return ErrCardMatchStale
		} else if err != nil {
			return err
		}
		for _, from := range c.Join {
			if _, err := tx.MergeContacts(ctx, c.Contact, from); err != nil {
				return err
			}
		}
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.contacts
			   SET saved_at = COALESCE(saved_at, now()),
			       user_display_name = COALESCE(NULLIF(user_display_name, ''), NULLIF($3, ''))
			 WHERE user_id = $1 AND id = $2`, tx.userID.String(), c.Contact.String(), c.Name); err != nil {
			return fmt.Errorf("store: save a contact from a file: %w", err)
		}
		for _, a := range c.Addresses {
			if err := tx.addCardAddress(ctx, c.Contact, a); err != nil {
				return err
			}
		}
		if _, err := tx.insertCardDetails(ctx, c.Contact, ulid.ULID{}, c.Details); err != nil {
			return err
		}
		_, err := tx.AppendChange(ctx, ObjectContact, c.Contact, op)
		return err
	})
}
