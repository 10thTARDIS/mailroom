// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// EDITS THAT DID NOT REACH THEIR CARD (#341, ADR-066 section 3). They stay for 30
// days with the fields that were lost, for the user to apply again or dismiss.

// ErrNoLostEdit: it was applied again, dismissed or forgotten.
var ErrNoLostEdit = errors.New("store: no such lost edit")

// LostEdit is one of them.
type LostEdit struct {
	ID   ulid.ULID
	Book ulid.ULID
	Card ulid.ULID
	// Contact is nil when it is gone.
	Contact *ulid.ULID
	Reason  string
	At      time.Time
	// Lost are the fields that did not get there.
	Lost CardFields
	// Add: the contact was to be added to the book, with these Addresses, or a
	// deleted Card put back. Nothing is in Lost.
	Add bool
	// Group: with Add, the group that was to have a card there; else the card is a
	// group's own.
	Group *LostGroup
	// Delete: the card was to be deleted. Nothing is in Lost.
	Delete    bool
	Addresses []string
	// CanApply: trying again could work.
	CanApply bool
}

// LostGroup names the group a lost edit is about.
type LostGroup struct {
	ID   ulid.ULID // zero unless with Add
	Name string    // "" when it is gone
}

const lostEdits = `
	SELECT i.id, i.book_id, COALESCE(i.card_id::text, ''), i.contact_id, i.op = 'create', i.op = 'delete', COALESCE(i.dead_reason, ''), i.applied_at, i.payload,
	       COALESCE(g.name, ''), COALESCE(c.state, '') = 'group',
	       CASE WHEN i.op = 'create' AND i.card_id IS NOT NULL THEN c.state = 'removed'
	            WHEN i.payload ? 'group' AND i.op = 'create' THEN g.id IS NOT NULL
	            WHEN i.op = 'create' THEN i.contact_id IS NOT NULL AND NOT EXISTS (
	                 SELECT 1 FROM app.address_book_cards o WHERE o.user_id = i.user_id AND o.book_id = i.book_id AND o.contact_id = i.contact_id)
	            ELSE (c.state = 'linked' AND c.contact_id IS NOT NULL OR c.state = 'group') AND (i.op = 'delete' OR NOT c.read_only) END
	         AND b.sync_enabled AND NOT b.read_only
	         AND COALESCE(i.dead_reason, '') <> '` + EditCantHold + `'
	  FROM app.contact_intents i
	  LEFT JOIN app.address_book_cards c ON c.user_id = i.user_id AND c.id = i.card_id
	  LEFT JOIN app.contact_groups g ON g.user_id = i.user_id AND g.id = CASE WHEN i.op = 'create' THEN i.payload->>'group' END
	  JOIN app.address_books b ON b.user_id = i.user_id AND b.id = i.book_id
	 WHERE i.user_id = $1 AND i.state = 'dead' `

func (tx *UserTx) scanLostEdit(r interface{ Scan(...any) error }) (e LostEdit, err error) {
	var id, book, card string
	var contact *string
	var payload []byte
	var group string
	var ofGroup bool
	if err = r.Scan(&id, &book, &card, &contact, &e.Add, &e.Delete, &e.Reason, &e.At, &payload, &group, &ofGroup, &e.CanApply); err != nil {
		return e, err
	}
	e.CanApply = e.CanApply && !tx.writebackDisabled
	for to, from := range map[*ulid.ULID]string{&e.ID: id, &e.Book: book, &e.Card: card} {
		if from == "" {
			continue
		}
		if *to, err = ulid.Parse(from); err != nil {
			return e, err
		}
	}
	if contact != nil {
		c, err := ulid.Parse(*contact)
		if err != nil {
			return e, err
		}
		e.Contact = &c
	}
	if e.Add {
		var p newCardPayload
		if err = json.Unmarshal(payload, &p); err != nil {
			return e, err
		}
		e.Addresses = p.Addresses
		if p.Group != "" {
			e.Group = &LostGroup{Name: group}
			e.Group.ID, err = ulid.Parse(p.Group)
		}
		return e, err
	}
	if err = json.Unmarshal(payload, &e.Lost); err != nil {
		return e, err
	}
	switch g := e.Lost.Group; {
	case g != nil:
		e.Group = &LostGroup{Name: g.Name}
	case ofGroup && e.Lost.Name != nil:
		e.Group = &LostGroup{Name: e.Lost.Name.Was}
	case ofGroup:
		e.Group = &LostGroup{}
	}
	return e, nil
}

// LostEdits returns the newest lost edits, of one contact or of all, and how many
// there are.
func (tx *UserTx) LostEdits(ctx context.Context, contact *ulid.ULID, limit int) (out []LostEdit, total int, err error) {
	var who *string
	if contact != nil {
		s := contact.String()
		who = &s
	}
	const of = ` AND ($2::text IS NULL OR i.contact_id = $2)`
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM (`+lostEdits+of+`) l`, tx.userID.String(), who).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count lost edits: %w", err)
	}
	rows, err := tx.tx.Query(ctx, lostEdits+of+` ORDER BY i.applied_at DESC, i.id DESC LIMIT $3`, tx.userID.String(), who, limit)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list lost edits: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		e, err := tx.scanLostEdit(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: list lost edits: %w", err)
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// ReadLostEdit reads one.
func (tx *UserTx) ReadLostEdit(ctx context.Context, id ulid.ULID) (LostEdit, error) {
	e, err := tx.scanLostEdit(tx.tx.QueryRow(ctx, lostEdits+` AND i.id = $2`, tx.userID.String(), id.String()))
	if isNoRows(err) {
		return e, ErrNoLostEdit
	}
	if err != nil {
		return e, fmt.Errorf("store: read a lost edit: %w", err)
	}
	return e, nil
}

// DropLostEdit takes one off the list: it is applied again.
func (tx *UserTx) DropLostEdit(ctx context.Context, id ulid.ULID) error {
	tag, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_intents WHERE user_id = $1 AND id = $2 AND state = 'dead'`, tx.userID.String(), id.String())
	if err != nil {
		return fmt.Errorf("store: drop a lost edit: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoLostEdit
	}
	return nil
}

// DismissLostEdit is the user's "let it go".
func (tx *UserTx) DismissLostEdit(ctx context.Context, id ulid.ULID) error {
	if err := tx.DropLostEdit(ctx, id); err != nil {
		return err
	}
	return tx.forgetLostPhotos(ctx)
}

// ApplyEditAgain brings the contact in line with patch, and queues fields for the
// card. The patch itself queues nothing for that card: what it says of the
// contact and what the card needs can differ.
func (tx *UserTx) ApplyEditAgain(ctx context.Context, c StoredCard, patch ContactMarkersPatch, fields CardFields) error {
	return tx.inSavepoint(ctx, func() error {
		patch.notToCard = c.ID.String()
		if _, err := tx.SetContactMarkers(ctx, *c.Contact, patch); err != nil {
			return err
		}
		if fields.Empty() {
			return nil
		}
		who := c.Contact.String()
		return tx.insertCardEdit(ctx, c.Book.String(), c.ID.String(), &who, fields)
	})
}
