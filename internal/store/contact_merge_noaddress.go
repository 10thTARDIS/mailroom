// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// MergedContact is a contact that was merged into another and brought no
// address with it (#338). Such a contact is one the user wrote, or a card with
// only a phone number.
type MergedContact struct {
	ID ulid.ULID
	// Name is what it went by: its name, else its first detail; may be "".
	Name string
}

// mergedNoAddress reads, for each named contact, the contacts merged into it
// that brought no address and are still part of it. A tombstone outlives the
// separate that took it back out, so being one is not enough: it counts while
// its merge record stands, or while a detail or card of its is still here. A
// tombstone with an address here is separated by that address instead.
func (tx *UserTx) mergedNoAddress(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID][]MergedContact, error) {
	out := map[ulid.ULID][]MergedContact{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT t.merged_into, t.id,
		       COALESCE(NULLIF(t.user_display_name, ''), NULLIF(t.display_name, ''),
		                (SELECT d.value FROM app.contact_details d
		                  WHERE d.user_id = t.user_id AND d.contact_id = t.merged_into AND d.merged_from_contact = t.id
		                  ORDER BY d.position, d.id LIMIT 1), '')
		  FROM app.contacts t
		 WHERE t.user_id = $1 AND t.merged_into = ANY($2)
		   AND NOT EXISTS (SELECT 1 FROM app.contact_addresses a
		                    WHERE a.user_id = t.user_id AND a.contact_id = t.merged_into AND a.merged_from_contact = t.id)
		   AND (EXISTS (SELECT 1 FROM app.contact_merges m
		                 WHERE m.user_id = t.user_id AND m.from_contact = t.id AND cardinality(m.addresses) = 0)
		        OR EXISTS (SELECT 1 FROM app.contact_details d
		                    WHERE d.user_id = t.user_id AND d.contact_id = t.merged_into AND d.merged_from_contact = t.id)
		        OR EXISTS (SELECT 1 FROM app.address_book_cards b
		                    WHERE b.user_id = t.user_id AND b.contact_id = t.merged_into AND b.merged_from_contact = t.id))
		 ORDER BY t.merged_into, t.id`,
		tx.userID.String(), ulidStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("store: read merged contacts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var into, id string
		var m MergedContact
		if err := rows.Scan(&into, &id, &m.Name); err != nil {
			return nil, fmt.Errorf("store: scan merged contact: %w", err)
		}
		x, err := ulid.Parse(into)
		if err != nil {
			return nil, fmt.Errorf("store: parse contact id %q: %w", into, err)
		}
		if m.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse contact id %q: %w", id, err)
		}
		out[x] = append(out[x], m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read merged contacts: %w", err)
	}
	return out, nil
}

// attachMergedNoAddress fills in MergedNoAddress on each contact, in one query.
func (tx *UserTx) attachMergedNoAddress(ctx context.Context, cs []Contact) error {
	ids := make([]ulid.ULID, len(cs))
	for i := range cs {
		ids[i] = cs[i].ID
	}
	byID, err := tx.mergedNoAddress(ctx, ids)
	if err != nil {
		return err
	}
	for i := range cs {
		cs[i].MergedNoAddress = byID[cs[i].ID]
	}
	return nil
}

// hasOwnDetailOrCard reports whether contact id has a detail or an address book
// card that no merge brought in.
func (tx *UserTx) hasOwnDetailOrCard(ctx context.Context, id ulid.ULID) (bool, error) {
	var own bool
	if err := tx.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM app.contact_details
		                WHERE user_id = $1 AND contact_id = $2 AND merged_from_contact IS NULL)
		    OR EXISTS (SELECT 1 FROM app.address_book_cards
		                WHERE user_id = $1 AND contact_id = $2 AND merged_from_contact IS NULL)`,
		tx.userID.String(), id.String()).Scan(&own); err != nil {
		return false, fmt.Errorf("store: read a contact's own details: %w", err)
	}
	return own, nil
}
