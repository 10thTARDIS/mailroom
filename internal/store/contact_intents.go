// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// EDITS ON THEIR WAY TO A CARD (#341, ADR-066 section 3). An edit is about named
// fields, each with what it was: "the name was X and is now Y", never "the card
// is now this". It is written in the transaction of the edit itself, so neither
// is there without the other.
//
// In ingest-only mode an edit is written as suppressed, as for mail, and is not
// sent when the mode is lifted.
//
// Only what an address book can hold goes out. Mailroom's own notes, VIP and
// block, and addresses learned from mail never do (section 5).

// Why an edit did not reach the card (contact_intents.dead_reason).
const (
	EditChangedThere = "changedThere" // the field was changed there too, and that stands
	EditDeletedThere = "deletedThere" // the card is gone
	EditRefused      = "refused"      // the server doesn't allow it
	EditReadOnly     = "readOnly"     // the card is not fully understood any more
	EditCantHold     = "cantHold"     // a value a card can't hold
	EditTrouble      = "trouble"      // the server failed too often
)

// NameEdit is a change of the name.
type NameEdit struct {
	Was string `json:"was"`
	Now string `json:"now"`
}

// DetailEdit is a detail changed (both), added (only Now) or removed (only Was).
type DetailEdit struct {
	Was *EditedDetail `json:"was,omitempty"`
	Now *EditedDetail `json:"now,omitempty"`
	// Own: the detail was typed in Mailroom before the contact had the card. The
	// card may not have it, and then nothing goes out.
	Own bool `json:"own,omitempty"`
}

// EditedDetail is a ContactDetail in an edit.
type EditedDetail struct {
	Kind  string   `json:"kind"`
	Label string   `json:"label,omitempty"`
	Value string   `json:"value"`
	Parts []string `json:"parts,omitempty"`
}

// Detail is the detail it names, without an id.
func (e EditedDetail) Detail() ContactDetail {
	return ContactDetail{Kind: e.Kind, Label: e.Label, Value: e.Value, Parts: postalAddressOf(e.Parts)}
}

// CardFields are the fields of one edit.
type CardFields struct {
	Name    *NameEdit    `json:"name,omitempty"`
	Details []DetailEdit `json:"details,omitempty"`
	Group   *GroupEdit   `json:"group,omitempty"`
}

// GroupEdit is a change of the groups a person's card says they are in, by name, or
// of the UIDs a group's own card lists.
type GroupEdit struct {
	// Name is the group's, for the user to tell it by.
	Name   string   `json:"name"`
	Add    []string `json:"add,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// Empty reports whether nothing is in it.
func (f CardFields) Empty() bool { return f.Name == nil && len(f.Details) == 0 && f.Group == nil }

// CardEdit is one waiting edit of a card.
type CardEdit struct {
	ID       ulid.ULID
	Attempts int
	Fields   CardFields
}

// EditedOf is a detail as an edit names it.
func EditedOf(d ContactDetail) *EditedDetail {
	out := &EditedDetail{Kind: d.Kind, Label: d.Label, Value: d.Value}
	if d.Parts != nil {
		out.Parts = d.Parts.list()
	}
	return out
}

// queueCardEdits writes an edit for each card that a change of the contact
// concerns: a detail goes to the card it came from, a new one to the card linked
// first, and the name to every card. One that can't be written to is left alone,
// and the change stays in Mailroom. Nothing goes to the card except, "" for none.
// The caller holds the contact.
func (tx *UserTx) queueCardEdits(ctx context.Context, contact ulid.ULID, name *NameEdit, before, after []ContactDetail, except string) error {
	if name == nil && len(before)+len(after) == 0 {
		return nil
	}
	type target struct{ card, book string }
	rows, err := tx.tx.Query(ctx, `
		SELECT c.id, c.book_id FROM app.address_book_cards c
		  JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.contact_id = $2 AND c.state = 'linked' AND NOT c.read_only AND NOT b.read_only
		 ORDER BY c.linked_at, c.id`, tx.userID.String(), contact.String())
	if err != nil {
		return fmt.Errorf("store: read a contact's cards: %w", err)
	}
	cards, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (t target, err error) {
		return t, r.Scan(&t.card, &t.book)
	})
	if err != nil {
		return fmt.Errorf("store: read a contact's cards: %w", err)
	}
	if len(cards) == 0 {
		return nil
	}
	who := contact.String()
	fields := map[string]*CardFields{}
	for _, c := range cards {
		fields[c.card] = &CardFields{Name: name}
	}
	put := func(card string, e DetailEdit) {
		if card == "" && except != "" {
			return
		}
		if card == "" {
			card = cards[0].card
		}
		if f := fields[card]; f != nil {
			f.Details = append(f.Details, e)
		}
	}
	for _, e := range detailEdits(before, after) {
		put(e.card, e.DetailEdit)
	}
	for _, c := range cards {
		if f := fields[c.card]; c.card != except && !f.Empty() {
			if err := tx.insertCardEdit(ctx, c.book, c.card, &who, *f); err != nil {
				return err
			}
		}
	}
	return nil
}

// detailEdit is one with the card the detail came from, or "".
type detailEdit struct {
	DetailEdit
	card string
}

// detailEdits are the differences between two lists of a contact's details. One
// without an id, or one that was not there before, is new.
func detailEdits(before, after []ContactDetail) (out []detailEdit) {
	for _, was := range before {
		i := slices.IndexFunc(after, func(d ContactDetail) bool { return d.ID == was.ID })
		own := was.card == ""
		add := func(e DetailEdit) { out = append(out, detailEdit{e, was.card}) }
		switch {
		case i < 0:
			add(DetailEdit{Was: EditedOf(was), Own: own})
		case after[i].Kind != was.Kind:
			add(DetailEdit{Was: EditedOf(was), Own: own})
			add(DetailEdit{Now: EditedOf(after[i])})
		case !sameDetail(was, after[i]):
			add(DetailEdit{Was: EditedOf(was), Now: EditedOf(after[i]), Own: own})
		}
	}
	for _, d := range after {
		if !slices.ContainsFunc(before, func(was ContactDetail) bool { return was.ID == d.ID }) {
			out = append(out, detailEdit{DetailEdit{Now: EditedOf(d)}, ""})
		}
	}
	return out
}

func (tx *UserTx) insertCardEdit(ctx context.Context, book, card string, contact *string, f CardFields) error {
	payload, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("store: encode a card edit: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.contact_intents (id, user_id, book_id, card_id, contact_id, op, payload, idempotency_key, state)
		VALUES ($1::app.ulid, $2, $3, $4, $5, 'update', $6, $1::text,
		        CASE WHEN $7 THEN 'suppressed' ELSE 'pending' END::app.intent_state)`,
		NewULID().String(), tx.userID.String(), book, card, contact, payload, tx.writebackDisabled); err != nil {
		return fmt.Errorf("store: queue a card edit: %w", err)
	}
	return nil
}

// CardsWithEdits are the cards of a book that have waiting edits, those that have
// waited longest first. A card that is to be deleted is left alone until it is known
// whether it stays.
func (tx *UserTx) CardsWithEdits(ctx context.Context, book ulid.ULID) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT i.card_id FROM app.contact_intents i JOIN app.address_book_cards c ON c.user_id = i.user_id AND c.id = i.card_id
		 WHERE i.user_id = $1 AND i.book_id = $2 AND i.state IN ('pending', 'inflight') AND i.op = 'update' AND NOT `+cardDeleting+`
		 GROUP BY i.card_id ORDER BY min(i.id)`, tx.userID.String(), book.String())
	if err != nil {
		return nil, fmt.Errorf("store: list edited cards: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("store: list edited cards: %w", err)
	}
	return ids, nil
}

// BooksWithNewEdits are the books with an edit that was not tried yet.
func (tx *UserTx) BooksWithNewEdits(ctx context.Context) (map[ulid.ULID]bool, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT DISTINCT book_id FROM app.contact_intents
		 WHERE user_id = $1 AND state IN ('pending', 'inflight') AND attempts = 0`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list edited address books: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("store: list edited address books: %w", err)
	}
	out := map[ulid.ULID]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// CardEdits are the waiting edits of a card, oldest first. It holds the card's
// contact, or for a group's own card the groups, until the end of the transaction, so that none is added meanwhile. The
// caller holds the card.
func (tx *UserTx) CardEdits(ctx context.Context, c StoredCard) ([]CardEdit, error) {
	if c.Contact != nil {
		if _, err := tx.tx.Exec(ctx, `SELECT 1 FROM app.contacts WHERE user_id = $1 AND id = $2 FOR UPDATE`,
			tx.userID.String(), c.Contact.String()); err != nil {
			return nil, fmt.Errorf("store: lock a card's contact: %w", err)
		}
	} else if c.State == CardGroup {
		if err := tx.lockGroups(ctx); err != nil {
			return nil, err
		}
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, attempts, payload FROM app.contact_intents
		 WHERE user_id = $1 AND card_id = $2 AND state IN ('pending', 'inflight') AND op = 'update'
		 ORDER BY id`, tx.userID.String(), c.ID.String())
	if err != nil {
		return nil, fmt.Errorf("store: read card edits: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (e CardEdit, err error) {
		var id string
		var payload []byte
		if err = r.Scan(&id, &e.Attempts, &payload); err != nil {
			return e, err
		}
		if e.ID, err = ulid.Parse(id); err != nil {
			return e, err
		}
		return e, json.Unmarshal(payload, &e.Fields)
	})
	if err != nil {
		return nil, fmt.Errorf("store: read card edits: %w", err)
	}
	return out, nil
}

// FinishCardEdit ends an edit. With a reason, lost are the fields that did not
// reach the card. A request for a new card keeps what it was.
func (tx *UserTx) FinishCardEdit(ctx context.Context, id ulid.ULID, reason string, lost CardFields) error {
	payload, err := json.Marshal(lost)
	if err != nil {
		return fmt.Errorf("store: encode a card edit: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_intents
		   SET state = CASE WHEN $3 = '' THEN 'applied' ELSE 'dead' END::app.intent_state,
		       dead_reason = NULLIF($3, ''), attempts = attempts + 1, applied_at = now(),
		       payload = CASE WHEN $3 = '' OR op <> 'update' THEN payload ELSE $4::jsonb END
		 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String(), reason, payload); err != nil {
		return fmt.Errorf("store: finish a card edit: %w", err)
	}
	return nil
}

// RetryCardEdit counts a failed try. The text is for the operator.
func (tx *UserTx) RetryCardEdit(ctx context.Context, id ulid.ULID, why string) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE app.contact_intents SET attempts = attempts + 1, last_error = $3 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id.String(), why); err != nil {
		return fmt.Errorf("store: count a card edit's try: %w", err)
	}
	return nil
}

// AdoptCardDetails marks details that were added in Mailroom and are in the card
// now as the card's, so that later changes there reach them.
func (tx *UserTx) AdoptCardDetails(ctx context.Context, contact, card ulid.ULID, added []EditedDetail) error {
	for _, d := range added {
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.contact_details SET card_id = $3
			 WHERE user_id = $1 AND contact_id = $2 AND card_id IS NULL AND kind = $4 AND value = $5`,
			tx.userID.String(), contact.String(), card.String(), d.Kind, d.Value); err != nil {
			return fmt.Errorf("store: adopt a card's detail: %w", err)
		}
	}
	return nil
}

// ForgetCardEdits drops the edits that ended before the given time.
func (tx *UserTx) ForgetCardEdits(ctx context.Context, before time.Time) error {
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.contact_intents WHERE user_id = $1 AND state NOT IN ('pending', 'inflight') AND COALESCE(applied_at, created_at) < $2`,
		tx.userID.String(), before); err != nil {
		return fmt.Errorf("store: forget card edits: %w", err)
	}
	return nil
}
