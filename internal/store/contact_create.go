// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"net/mail"

	"github.com/oklog/ulid/v2"
)

// A CONTACT THE USER WRITES THEMSELVES (#338, ADR-066 §10). Every other contact
// comes from mail (contacts.go). This one starts from what the user typed: any
// of a name, addresses, notes and details, and no address at all is fine.
//
// A typed address is not a sighting. It is stored with seen_count 0, so it adds
// nothing to the mail counts or dates, and the first real sighting sets its
// dates (bumpContactSighting).

// MaxContactCreateAddresses bounds one create.
const MaxContactCreateAddresses = 50

// Errors for CreateContact.
var (
	// ErrContactEmpty: nothing to tell the contact by.
	ErrContactEmpty = errors.New("store: a contact needs a name, an address or a detail")
	// ErrContactAddressInvalid: an address that is malformed or given twice.
	ErrContactAddressInvalid = errors.New("store: not a valid email address, or given twice")
	// ErrContactAddressOwn: one of the user's own addresses, which are never
	// contacts (upsertContactAddress).
	ErrContactAddressOwn = errors.New("store: that is one of your own addresses")
	// ErrContactTooManyAddresses: more than MaxContactCreateAddresses.
	ErrContactTooManyAddresses = fmt.Errorf("store: at most %d addresses", MaxContactCreateAddresses)
	// ErrContactCreateUnsaved: a contact the user writes is always saved.
	ErrContactCreateUnsaved = errors.New("store: a contact you create is saved")
)

// ContactAddressTakenError: another live contact already has the address.
type ContactAddressTakenError struct {
	Contact ulid.ULID
	Address string
}

func (e *ContactAddressTakenError) Error() string {
	return "store: another contact already has the address " + e.Address
}

// CreateContact makes a saved contact from addresses and patch, and appends its
// one Contact `created` row in the same savepoint. An address another contact
// has is a *ContactAddressTakenError naming that contact: which of the two the
// user means is their choice, so nothing is moved or merged here.
func (tx *UserTx) CreateContact(ctx context.Context, addresses []string, patch ContactMarkersPatch) (ulid.ULID, error) {
	var zero ulid.ULID
	if patch.Saved != nil && !*patch.Saved {
		return zero, ErrContactCreateUnsaved
	}
	clean, err := cleanMarkersPatch(patch)
	if err != nil {
		return zero, err
	}
	if len(addresses) > MaxContactCreateAddresses {
		return zero, ErrContactTooManyAddresses
	}
	if len(addresses) == 0 && clean.userName == nil && len(clean.details) == 0 {
		return zero, ErrContactEmpty
	}
	addrs := make([]string, 0, len(addresses))
	seen := map[string]bool{}
	for _, raw := range addresses {
		a := NormalizeAddress(raw)
		parsed, perr := mail.ParseAddress(a)
		if perr != nil || parsed.Address != a || AddressDomain(a) == "" || seen[a] {
			return zero, ErrContactAddressInvalid
		}
		seen[a] = true
		addrs = append(addrs, a)
	}

	id := NewULID()
	vip, blocked, dest, notes := false, false, BlockToJunk, ""
	if patch.VIP != nil {
		vip = *patch.VIP
	}
	if patch.Blocked != nil {
		blocked = *patch.Blocked
	}
	if patch.BlockDestination != nil {
		dest = *patch.BlockDestination
	}
	if clean.notes != nil {
		notes = *clean.notes
	}
	err = tx.inSavepoint(ctx, func() error {
		for _, a := range addrs {
			if _, e := tx.ResolveSendIdentity(ctx, a); e == nil {
				return ErrContactAddressOwn
			} else if !errors.Is(e, ErrFromNotVerified) {
				return e
			}
		}
		if _, e := tx.tx.Exec(ctx, `
			INSERT INTO app.contacts (id, user_id, user_display_name, notes, vip, blocked,
			                          block_destination, blocked_at, saved_at)
			VALUES ($1, $2, $3, $4, $5, $6::boolean, $7, CASE WHEN $6::boolean THEN now() END, now())`,
			id.String(), tx.userID.String(), clean.userName, notes, vip, blocked, dest); e != nil {
			return fmt.Errorf("store: create contact: %w", e)
		}
		for _, a := range addrs {
			tag, e := tx.tx.Exec(ctx, `
				INSERT INTO app.contact_addresses (id, user_id, contact_id, address, seen_count)
				VALUES ($1, $2, $3, $4, 0)
				ON CONFLICT (user_id, address) DO NOTHING`,
				NewULID().String(), tx.userID.String(), id.String(), a)
			if e != nil {
				return fmt.Errorf("store: create contact address: %w", e)
			}
			if tag.RowsAffected() > 0 {
				continue
			}
			var holder string
			if e := tx.tx.QueryRow(ctx, `
				SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = $2`,
				tx.userID.String(), a).Scan(&holder); e != nil {
				return fmt.Errorf("store: read the contact holding an address: %w", e)
			}
			h, e := ulid.Parse(holder)
			if e != nil {
				return fmt.Errorf("store: parse contact id %q: %w", holder, e)
			}
			return &ContactAddressTakenError{Contact: h, Address: a}
		}
		if len(clean.details) > 0 {
			if _, _, e := tx.replaceContactDetails(ctx, id, clean.details); e != nil {
				return e
			}
		}
		_, e := tx.AppendChange(ctx, ObjectContact, id, OpCreated)
		return e
	})
	if err != nil {
		return zero, err
	}
	return id, nil
}
