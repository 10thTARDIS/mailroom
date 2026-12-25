// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
)

// CONTACT DETAILS (#338, ADR-066 §9): phones, postal addresses, links,
// organization, title, birthday, nickname and a note, each one row in
// app.contact_details. They are part of the Contact object: SetContactMarkers
// writes them with the contact's other fields, under the one change row.
//
// A list is replaced whole, as the client shows it. A detail keeps its id (and
// with it the home a merge recorded) by naming it; one without an id is new.

// Limits on details. The schema CHECKs the label, and the value at the note's
// length.
const (
	MaxContactDetails     = 100
	MaxContactDetailLabel = 60
	MaxContactDetailValue = 1000
)

// The kinds of detail.
const (
	DetailPhone        = "phone"
	DetailAddress      = "address"
	DetailURL          = "url"
	DetailOrganization = "organization"
	DetailTitle        = "title"
	DetailBirthday     = "birthday"
	DetailNickname     = "nickname"
	DetailNote         = "note"
)

// DetailKinds lists every kind, in the order a card shows them.
var DetailKinds = []string{DetailPhone, DetailAddress, DetailURL, DetailOrganization,
	DetailTitle, DetailBirthday, DetailNickname, DetailNote}

// ErrContactDetailInvalid is wrapped by every refusal of a detail's content;
// the message says which detail and why.
var ErrContactDetailInvalid = errors.New("store: contact detail")

// ContactDetail is one detail of a contact.
type ContactDetail struct {
	// ID is zero for a detail being added.
	ID    ulid.ULID
	Kind  string
	Label string
	// Value is what is shown. For an address it is made from Parts.
	Value string
	// Parts is set for an address only.
	Parts *PostalAddress

	// card is the address book card it came from, or "" (contactDetails only).
	card string
}

// PostalAddress is an address's parts, in vCard ADR order.
type PostalAddress struct {
	POBox, Extended, Street, Locality, Region, PostalCode, Country string
}

func (p PostalAddress) list() []string {
	return []string{p.POBox, p.Extended, p.Street, p.Locality, p.Region, p.PostalCode, p.Country}
}

func postalAddressOf(v []string) *PostalAddress {
	if len(v) != 7 {
		return nil
	}
	return &PostalAddress{v[0], v[1], v[2], v[3], v[4], v[5], v[6]}
}

func (p PostalAddress) line() string {
	parts := slices.DeleteFunc(p.list(), func(s string) bool { return s == "" })
	for i, s := range parts {
		parts[i] = strings.Join(strings.Fields(s), " ")
	}
	return strings.Join(parts, ", ")
}

var birthdayPattern = regexp.MustCompile(`^(\d{4}|-)-(\d{2})-(\d{2})$`)

// validBirthday accepts YYYY-MM-DD, and --MM-DD when the year is not known.
func validBirthday(s string) bool {
	m := birthdayPattern.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	year := m[1]
	if year == "-" {
		year = "2000" // a leap year, so --02-29 is a day
	}
	_, err := time.Parse(time.DateOnly, year+"-"+m[2]+"-"+m[3])
	return err == nil
}

// cleanContactDetails sanitizes and validates a whole list as it will be
// stored. Nothing is cut or dropped silently: what cannot be stored is refused.
func cleanContactDetails(in []ContactDetail) ([]ContactDetail, error) {
	out := make([]ContactDetail, 0, len(in))
	seen := map[ulid.ULID]bool{}
	for i, d := range in {
		bad := func(format string, a ...any) error {
			return fmt.Errorf("%w %d: "+format, append([]any{ErrContactDetailInvalid, i + 1}, a...)...)
		}
		if !slices.Contains(DetailKinds, d.Kind) {
			return nil, bad("kind must be one of %s", strings.Join(DetailKinds, ", "))
		}
		if d.ID != (ulid.ULID{}) {
			if seen[d.ID] {
				return nil, bad("the same id appears twice")
			}
			seen[d.ID] = true
		}
		d.Label = cleanContactName(d.Label, true)
		if utf8.RuneCountInString(d.Label) > MaxContactDetailLabel {
			return nil, bad("a label is at most %d characters", MaxContactDetailLabel)
		}
		limit := MaxContactDetailValue
		switch d.Kind {
		case DetailAddress:
			if d.Parts == nil {
				return nil, bad("an address needs its parts")
			}
			p := d.Parts.list()
			for k := range p {
				s, err := CleanContactNotes(p[k]) // a street may have several lines
				if err != nil {
					return nil, bad("the address is too long")
				}
				p[k] = s
			}
			d.Parts = postalAddressOf(p)
			d.Value = d.Parts.line()
		case DetailNote:
			s, err := CleanContactNotes(d.Value)
			if err != nil {
				return nil, bad("a note is at most %d characters", MaxContactNotes)
			}
			d.Value, limit = s, MaxContactNotes
		default:
			d.Value = cleanContactName(d.Value, true)
		}
		if d.Kind != DetailAddress && d.Parts != nil {
			return nil, bad("only an address has parts")
		}
		if d.Value == "" {
			return nil, bad("it is empty; remove it instead")
		}
		if utf8.RuneCountInString(d.Value) > limit {
			return nil, bad("at most %d characters", limit)
		}
		switch d.Kind {
		case DetailBirthday:
			if !validBirthday(d.Value) {
				return nil, bad("a birthday is YYYY-MM-DD, or --MM-DD without the year")
			}
		case DetailURL:
			// Shown as a link, so only what is safe to follow.
			u, err := url.Parse(d.Value)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, bad("a link starts with https:// or http://")
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func sameDetail(a, b ContactDetail) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.Label != b.Label || a.Value != b.Value {
		return false
	}
	if a.Parts == nil || b.Parts == nil {
		return a.Parts == b.Parts
	}
	return *a.Parts == *b.Parts
}

// replaceContactDetails makes want (already cleaned) the contact's list and
// reports whether anything changed, and what it was before. The caller holds the contact's row lock,
// the savepoint and the change row. An id that is not one of this contact's
// details is refused, so an edit made against an old copy cannot bring back a
// detail that is gone. A list over the limit is refused unless it is no longer
// than the one it replaces: a merge can exceed the limit, and its result must
// stay editable.
func (tx *UserTx) replaceContactDetails(ctx context.Context, contact ulid.ULID, want []ContactDetail) (bool, []ContactDetail, error) {
	byID, err := tx.contactDetails(ctx, []ulid.ULID{contact})
	if err != nil {
		return false, nil, err
	}
	cur := byID[contact]
	if slices.EqualFunc(cur, want, sameDetail) {
		return false, nil, nil
	}
	if len(want) > MaxContactDetails && len(want) > len(cur) {
		return false, nil, fmt.Errorf("%w list: at most %d details", ErrContactDetailInvalid, MaxContactDetails)
	}
	held := map[ulid.ULID]bool{}
	for _, d := range cur {
		held[d.ID] = true
	}
	keep := make([]string, 0, len(want))
	for i, d := range want {
		if d.ID == (ulid.ULID{}) {
			continue
		}
		if !held[d.ID] {
			return false, nil, fmt.Errorf("%w %d: its id is not one of this contact's details", ErrContactDetailInvalid, i+1)
		}
		keep = append(keep, d.ID.String())
	}
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.contact_details
		 WHERE user_id = $1 AND contact_id = $2 AND NOT (id = ANY($3))`,
		tx.userID.String(), contact.String(), keep); err != nil {
		return false, nil, fmt.Errorf("store: remove contact details: %w", err)
	}
	for i, d := range want {
		var parts []string
		if d.Parts != nil {
			parts = d.Parts.list()
		}
		id := d.ID
		if id == (ulid.ULID{}) {
			id = NewULID()
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.contact_details (id, user_id, contact_id, kind, label, value, parts, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (id) DO UPDATE
			   SET kind = EXCLUDED.kind, label = EXCLUDED.label, value = EXCLUDED.value,
			       parts = EXCLUDED.parts, position = EXCLUDED.position`,
			id.String(), tx.userID.String(), contact.String(), d.Kind, d.Label, d.Value, parts, i); err != nil {
			return false, nil, fmt.Errorf("store: write contact detail: %w", err)
		}
	}
	return true, cur, nil
}

// contactDetails reads the details of the named contacts, each list in order.
func (tx *UserTx) contactDetails(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID][]ContactDetail, error) {
	out := map[ulid.ULID][]ContactDetail{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT contact_id, id, kind, label, value, parts, COALESCE(card_id, '')
		  FROM app.contact_details
		 WHERE user_id = $1 AND contact_id = ANY($2)
		 ORDER BY contact_id, position, id`,
		tx.userID.String(), ulidStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("store: read contact details: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			d        ContactDetail
			cid, did string
			parts    []string
		)
		if err := rows.Scan(&cid, &did, &d.Kind, &d.Label, &d.Value, &parts, &d.card); err != nil {
			return nil, fmt.Errorf("store: scan contact detail: %w", err)
		}
		c, err := ulid.Parse(cid)
		if err != nil {
			return nil, fmt.Errorf("store: parse contact id %q: %w", cid, err)
		}
		if d.ID, err = ulid.Parse(did); err != nil {
			return nil, fmt.Errorf("store: parse contact detail id %q: %w", did, err)
		}
		d.Parts = postalAddressOf(parts)
		out[c] = append(out[c], d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: read contact details: %w", err)
	}
	return out, nil
}

// attachContactDetails fills in Details on each contact, in one query.
func (tx *UserTx) attachContactDetails(ctx context.Context, cs []Contact) error {
	ids := make([]ulid.ULID, len(cs))
	for i := range cs {
		ids[i] = cs[i].ID
	}
	byID, err := tx.contactDetails(ctx, ids)
	if err != nil {
		return err
	}
	for i := range cs {
		cs[i].Details = byID[cs[i].ID]
	}
	return nil
}

// moveDetailsForMerge moves from's details after into's own, keeping each
// one's original home. Two alike stay two: which to drop is the user's choice.
func (tx *UserTx) moveDetailsForMerge(ctx context.Context, into, from ulid.ULID) (int, error) {
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_details
		   SET contact_id = $2::app.ulid, merged_from_contact = COALESCE(merged_from_contact, $3::app.ulid),
		       position = position + (SELECT COALESCE(max(d.position) + 1, 0) FROM app.contact_details d
		                               WHERE d.user_id = $1 AND d.contact_id = $2::app.ulid)
		 WHERE user_id = $1 AND contact_id = $3::app.ulid`,
		tx.userID.String(), into.String(), from.String())
	if err != nil {
		return 0, fmt.Errorf("store: merge contact details: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// moveDetailsForSeparate gives the details whose home is `home` to the contact
// made from it. A detail the user edited after the merge goes too, as edited.
func (tx *UserTx) moveDetailsForSeparate(ctx context.Context, from, home, to ulid.ULID) (int, error) {
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_details SET contact_id = $3, merged_from_contact = NULL
		 WHERE user_id = $1 AND contact_id = $2 AND merged_from_contact = $4`,
		tx.userID.String(), from.String(), to.String(), home.String())
	if err != nil {
		return 0, fmt.Errorf("store: separate contact details: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// CleanContactDetail returns one detail as it would be stored, or why it can't be.
func CleanContactDetail(d ContactDetail) (ContactDetail, error) {
	out, err := cleanContactDetails([]ContactDetail{d})
	if err != nil {
		return d, err
	}
	return out[0], nil
}
