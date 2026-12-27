// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/vcard"
)

// THE USER'S CHANGES TO GROUPS (#342, ADR-071 sections 3 and 4). A change goes to
// the places the group has, and only there: each card it concerns gets one edit,
// and what is stored of that card is changed at once. A person with no card in
// those address books is in the group in Mailroom only.
//
// A place that can't be written to refuses what would have to be written there.
// Who is in a group follows from the cards, so Mailroom could not show the change.

var (
	// ErrNoContactGroup: there is no such group (any more).
	ErrNoContactGroup = errors.New("store: no such contact group")
	// ErrContactGroupName: it is empty, too long, or another group's.
	ErrContactGroupName      = errors.New("store: a contact group needs a name")
	ErrContactGroupNameTaken = errors.New("store: another contact group has that name")
	// ErrContactGroupReadOnly: an address book that keeps it can't be changed.
	ErrContactGroupReadOnly = errors.New("store: the contact group is in an address book that can't be changed")
	// ErrContactGroupFull: too many groups, or people in one.
	ErrContactGroupFull = errors.New("store: too many contact groups, or people in one")
	// ErrContactGroupInBook: the address book has it, or it is on its way there.
	ErrContactGroupInBook = errors.New("store: the contact group is in this address book")
)

// ContactGroupPatch is a change of a group. Name nil leaves it.
type ContactGroupPatch struct {
	Name        *string
	Add, Remove []ulid.ULID
	// AddTo is an address book that is to have the group too.
	AddTo *ulid.ULID
}

// groupCard is a card that keeps a group, or one of a person.
type groupCard struct {
	id, book string
	uid      string
	contact  *string
	category bool
	writable bool
}

// cardWritable is whether the card c in the book b takes an edit. $2 is whether
// this server only reads.
const cardWritable = `(NOT c.read_only AND NOT b.read_only AND NOT $2::boolean AND NOT ` + cardDeleting + `)`

func (tx *UserTx) groupCards(ctx context.Context, sql string, args ...any) ([]groupCard, error) {
	rows, err := tx.tx.Query(ctx, sql, append([]any{tx.userID.String(), tx.writebackDisabled}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("store: read cards of a group: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c groupCard, err error) {
		return c, r.Scan(&c.id, &c.book, &c.uid, &c.contact, &c.category, &c.writable)
	})
	if err != nil {
		return nil, fmt.Errorf("store: read cards of a group: %w", err)
	}
	return out, nil
}

// placesOf are the cards that keep a group.
func (tx *UserTx) placesOf(ctx context.Context, group string) ([]groupCard, error) {
	return tx.groupCards(ctx, `
		SELECT c.id, c.book_id, c.uid, c.contact_id, p.by_category, `+cardWritable+`
		  FROM app.contact_group_places p
		  JOIN app.address_book_cards c ON c.user_id = p.user_id AND c.id = p.card_id
		  JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE p.user_id = $1 AND p.group_id = $3 ORDER BY c.id`, group)
}

// cardsOf are a contact's cards, the one linked first in front.
func (tx *UserTx) cardsOf(ctx context.Context, contact string) ([]groupCard, error) {
	return tx.groupCards(ctx, `
		SELECT c.id, c.book_id, c.uid, c.contact_id, false, `+cardWritable+`
		  FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.contact_id = $3 AND c.state = 'linked' ORDER BY c.linked_at, c.id`, contact)
}

func (tx *UserTx) groupExec(ctx context.Context, what, sql string, args ...any) error {
	if _, err := tx.tx.Exec(ctx, sql, append([]any{tx.userID.String()}, args...)...); err != nil {
		return fmt.Errorf("store: %s: %w", what, err)
	}
	return nil
}

// membersOf are who is in a group now.
func (tx *UserTx) membersOf(ctx context.Context, group string) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, `SELECT contact_id FROM (`+groupMembers+`) m WHERE group_id = $2 ORDER BY contact_id`, tx.userID.String(), group)
	if err != nil {
		return nil, fmt.Errorf("store: read group members: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return nil, fmt.Errorf("store: read group members: %w", err)
	}
	return ids, nil
}

// ContactGroupMembers are who is in a group now, and nobody when there is none.
func (tx *UserTx) ContactGroupMembers(ctx context.Context, group ulid.ULID) ([]ulid.ULID, error) {
	return tx.membersOf(ctx, group.String())
}

// holdGroup holds the contacts a change is about, then the groups. That is the
// order everything else takes them in. more, when set, holds its members too.
func (tx *UserTx) holdGroup(ctx context.Context, live, others []ulid.ULID, more *ulid.ULID) error {
	if len(live) > 0 || len(others) > 0 || more != nil {
		all := slices.Concat(live, others)
		if more != nil {
			members, err := tx.membersOf(ctx, more.String())
			if err != nil {
				return err
			}
			all = append(all, members...)
		}
		if err := tx.groupExec(ctx, "lock contacts", `SELECT 1 FROM app.contacts WHERE user_id = $1 AND id = ANY($2) ORDER BY id FOR UPDATE`,
			ulidStrings(all)); err != nil {
			return err
		}
		if _, err := tx.lockLiveContacts(ctx, live...); err != nil {
			return err
		}
	}
	tx.noteGroups()
	return tx.lockGroups(ctx)
}

// CreateContactGroup makes a group in Mailroom. No address book gets it.
func (tx *UserTx) CreateContactGroup(ctx context.Context, name string, members []ulid.ULID) (id ulid.ULID, err error) {
	name, ok := CleanGroupName(name)
	if !ok || vcard.GroupKey(name) == "" {
		return id, ErrContactGroupName
	}
	id = NewULID()
	return id, tx.inSavepoint(ctx, func() error {
		if err := tx.holdGroup(ctx, members, nil, nil); err != nil {
			return err
		}
		tag, err := tx.tx.Exec(ctx, `
			INSERT INTO app.contact_groups (id, user_id, name, name_key, made_here) SELECT $1, $2::app.ulid, $3, $4, true
			 WHERE (SELECT count(*) FROM app.contact_groups WHERE user_id = $2) < $5`,
			id.String(), tx.userID.String(), name, vcard.GroupKey(name), MaxContactGroups)
		switch {
		case isUniqueViolation(err):
			return ErrContactGroupNameTaken
		case err != nil:
			return fmt.Errorf("store: make a contact group: %w", err)
		case tag.RowsAffected() == 0:
			return ErrContactGroupFull
		}
		return tx.addGroupMembers(ctx, id.String(), name, nil, members)
	})
}

// UpdateContactGroup changes a group, and queues what its address books need.
func (tx *UserTx) UpdateContactGroup(ctx context.Context, id ulid.ULID, p ContactGroupPatch) error {
	return tx.inSavepoint(ctx, func() error {
		var all *ulid.ULID
		if p.Name != nil || p.AddTo != nil {
			all = &id
		}
		if err := tx.holdGroup(ctx, p.Add, p.Remove, all); err != nil {
			return err
		}
		name, err := tx.groupName(ctx, id)
		if err != nil {
			return err
		}
		if p.Name != nil {
			if name, err = tx.renameGroup(ctx, id.String(), name, *p.Name); err != nil {
				return err
			}
		}
		// Before anyone leaves: a category has no other place than its members' cards.
		places, err := tx.placesOf(ctx, id.String())
		if err != nil {
			return err
		}
		if err := tx.removeGroupMembers(ctx, id.String(), name, places, p.Remove); err != nil {
			return err
		}
		if err := tx.addGroupMembers(ctx, id.String(), name, places, p.Add); err != nil {
			return err
		}
		if len(p.Remove) > 0 {
			// Emptied by the user, and not deleted.
			if err := tx.groupExec(ctx, "keep an empty contact group", `
				UPDATE app.contact_groups g SET made_here = true WHERE user_id = $1 AND id = $2
				   AND NOT EXISTS (SELECT 1 FROM app.contact_group_places p WHERE p.user_id = $1 AND p.group_id = g.id)`, id.String()); err != nil {
				return err
			}
		}
		if p.AddTo != nil {
			return tx.addGroupTo(ctx, id.String(), name, p.AddTo.String())
		}
		return nil
	})
}

func (tx *UserTx) groupName(ctx context.Context, id ulid.ULID) (name string, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT name FROM app.contact_groups WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String()).Scan(&name)
	if isNoRows(err) {
		return "", ErrNoContactGroup
	}
	if err != nil {
		return "", fmt.Errorf("store: read a contact group: %w", err)
	}
	return name, nil
}

// DeleteContactGroup deletes a group, also from its address books. The people in it
// and their cards stay.
func (tx *UserTx) DeleteContactGroup(ctx context.Context, id ulid.ULID) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.holdGroup(ctx, nil, nil, &id); err != nil {
			return err
		}
		name, err := tx.groupName(ctx, id)
		if err != nil {
			return err
		}
		places, err := tx.placesOf(ctx, id.String())
		if err != nil {
			return err
		}
		for _, p := range places {
			switch {
			case !p.writable:
				return ErrContactGroupReadOnly
			case p.category:
				err = tx.editCardGroups(ctx, p, p.contact, CardFields{Group: &GroupEdit{Name: name, Remove: []string{name}}})
			default:
				err = tx.deleteGroupCard(ctx, p, name)
			}
			if err != nil {
				return err
			}
		}
		if err := tx.groupExec(ctx, "drop a new group card", `
			DELETE FROM app.contact_intents WHERE user_id = $1 AND op = 'create' AND payload->>'group' = $2`, id.String()); err != nil {
			return err
		}
		// Without a place and not made here, SettleGroups drops it and says so.
		return tx.groupExec(ctx, "delete a contact group", `UPDATE app.contact_groups SET made_here = false WHERE user_id = $1 AND id = $2`, id.String())
	})
}

// deleteGroupCard queues the deletion of a group's own card, as it is now.
func (tx *UserTx) deleteGroupCard(ctx context.Context, c groupCard, name string) error {
	if err := tx.groupExec(ctx, "queue a deletion", `
		INSERT INTO app.contact_intents (id, user_id, book_id, card_id, op, payload, idempotency_key)
		SELECT $3::app.ulid, user_id, book_id, id, 'delete', jsonb_build_object('etag', etag, 'group', jsonb_build_object('name', $4::text)), $3::text
		  FROM app.address_book_cards WHERE user_id = $1 AND id = $2`, c.id, NewULID().String(), name); err != nil {
		return err
	}
	id, err := ulid.Parse(c.id)
	if err != nil {
		return fmt.Errorf("store: parse card id %q: %w", c.id, err)
	}
	return tx.dropCardGroups(ctx, id)
}

func (tx *UserTx) renameGroup(ctx context.Context, id, was, to string) (string, error) {
	name, ok := CleanGroupName(to)
	key := vcard.GroupKey(name)
	if !ok || key == "" {
		return "", ErrContactGroupName
	}
	if name == was {
		return name, nil
	}
	places, err := tx.placesOf(ctx, id)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(places, func(p groupCard) bool { return !p.writable }) {
		return "", ErrContactGroupReadOnly
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE app.contact_groups SET name = $3, name_key = $4 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id, name, key); isUniqueViolation(err) {
		return "", ErrContactGroupNameTaken
	} else if err != nil {
		return "", fmt.Errorf("store: rename a contact group: %w", err)
	}
	for _, p := range places {
		f := CardFields{Name: &NameEdit{Was: was, Now: name}}
		if p.category {
			if key == vcard.GroupKey(was) {
				continue // the same group for every card that says it
			}
			f = CardFields{Group: &GroupEdit{Name: name, Add: []string{name}, Remove: []string{was}}}
		}
		if err := tx.insertCardEdit(ctx, p.book, p.id, p.contact, f); err != nil {
			return "", err
		}
	}
	return name, nil
}

func (tx *UserTx) removeGroupMembers(ctx context.Context, id, name string, places []groupCard, who []ulid.ULID) error {
	if len(who) == 0 {
		return nil
	}
	if err := tx.groupExec(ctx, "remove group members", `
		DELETE FROM app.contact_group_members WHERE user_id = $1 AND group_id = $2 AND contact_id IN (
		       SELECT id FROM app.contacts WHERE user_id = $1 AND (id = ANY($3) OR merged_into = ANY($3)))`, id, ulidStrings(who)); err != nil {
		return err
	}
	for _, w := range who {
		contact := w.String()
		cards, err := tx.cardsOf(ctx, contact)
		if err != nil {
			return err
		}
		for _, p := range places {
			f := CardFields{Group: &GroupEdit{Name: name}}
			if p.category {
				if p.contact == nil || *p.contact != contact {
					continue
				}
				f.Group.Remove = []string{name}
			} else {
				for _, c := range cards {
					if c.book == p.book && c.uid != "" {
						f.Group.Remove = append(f.Group.Remove, vcard.MemberKey(c.uid))
					}
				}
				if f.Group.Remove, err = tx.listed(ctx, p.id, f.Group.Remove); err != nil {
					return err
				}
				if len(f.Group.Remove) == 0 {
					continue
				}
			}
			if !p.writable {
				return ErrContactGroupReadOnly
			}
			if err := tx.editCardGroups(ctx, p, &contact, f); err != nil {
				return err
			}
		}
	}
	return nil
}

// listed are those of the UIDs that a group's card has.
func (tx *UserTx) listed(ctx context.Context, card string, uids []string) ([]string, error) {
	rows, err := tx.tx.Query(ctx, `SELECT uid FROM app.contact_group_uids WHERE user_id = $1 AND card_id = $2 AND uid = ANY($3) ORDER BY uid`,
		tx.userID.String(), card, uids)
	if err != nil {
		return nil, fmt.Errorf("store: read a group card's members: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: read a group card's members: %w", err)
	}
	return out, nil
}

func (tx *UserTx) addGroupMembers(ctx context.Context, id, name string, places []groupCard, who []ulid.ULID) error {
	if len(who) == 0 {
		return nil
	}
	now, err := tx.membersOf(ctx, id)
	if err != nil {
		return err
	}
	for _, w := range who {
		if slices.Contains(now, w) {
			continue
		}
		if now = append(now, w); len(now) > MaxGroupMembers {
			return ErrContactGroupFull
		}
		placed, err := tx.placeMember(ctx, places, name, w.String(), "")
		if err != nil {
			return err
		}
		if placed {
			continue
		}
		if err := tx.groupExec(ctx, "add a group member", `
			INSERT INTO app.contact_group_members (user_id, group_id, contact_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			id, w.String()); err != nil {
			return err
		}
	}
	return nil
}

// placeMember puts a contact in a group in each address book that keeps the group
// and has a card of theirs, or in book only when it is set. It reports whether
// there was one.
func (tx *UserTx) placeMember(ctx context.Context, places []groupCard, name, contact, book string) (placed bool, err error) {
	cards, err := tx.cardsOf(ctx, contact)
	if err != nil {
		return false, err
	}
	done := map[string]bool{}
	for _, category := range []bool{false, true} { // a book with both forms takes the group's own card
		for _, p := range places {
			if p.category != category || done[p.book] || book != "" && p.book != book {
				continue
			}
			i := slices.IndexFunc(cards, func(c groupCard) bool {
				return c.book == p.book && (category && c.writable || !category && p.writable && c.uid != "")
			})
			if i < 0 {
				continue
			}
			done[p.book], placed = true, true
			to, add := p, cards[i].uid
			if category {
				to, add = cards[i], name
				to.category = true
			}
			if err := tx.editCardGroups(ctx, to, &contact, CardFields{Group: &GroupEdit{Name: name, Add: []string{add}}}); err != nil {
				return false, err
			}
		}
	}
	return placed, nil
}

// addGroupTo puts the group in another address book, in the form that book uses.
func (tx *UserTx) addGroupTo(ctx context.Context, id, name, book string) error {
	var can, has, cards, categories bool
	err := tx.tx.QueryRow(ctx, `
		SELECT sync_enabled AND NOT read_only,
		       EXISTS (SELECT 1 FROM (`+groupPlaces+`) p WHERE p.group_id = $3 AND p.book_id = b.id),
		       EXISTS (SELECT 1 FROM app.address_book_cards c WHERE c.user_id = $1 AND c.book_id = b.id AND c.state = 'group'),
		       EXISTS (SELECT 1 FROM app.contact_group_places p JOIN app.address_book_cards c ON c.user_id = $1 AND c.id = p.card_id
		                WHERE p.user_id = $1 AND p.by_category AND c.book_id = b.id)
		  FROM app.address_books b WHERE user_id = $1 AND id = $2`, tx.userID.String(), book, id).Scan(&can, &has, &cards, &categories)
	if isNoRows(err) || err == nil && (!can || tx.writebackDisabled) {
		return ErrCantAddToBook
	}
	if err != nil {
		return fmt.Errorf("store: read address book: %w", err)
	}
	if has {
		return ErrContactGroupInBook
	}
	if categories && !cards {
		placed := false
		members, err := tx.membersOf(ctx, id)
		if err != nil {
			return err
		}
		for _, m := range members {
			did, err := tx.placeMember(ctx, []groupCard{{book: book, category: true}}, name, m.String(), book)
			if err != nil {
				return err
			}
			placed = placed || did
		}
		if placed {
			return tx.dropPlacedMembers(ctx, id)
		}
		// Nobody in it has a card there, so only a card of its own can say it.
	}
	payload, err := json.Marshal(newCardPayload{Addresses: []string{}, Group: id})
	if err != nil {
		return fmt.Errorf("store: encode a new card: %w", err)
	}
	return tx.groupExec(ctx, "queue a group card", `
		INSERT INTO app.contact_intents (id, user_id, book_id, op, payload, idempotency_key)
		VALUES ($2::app.ulid, $1, $3, 'create', $4, $2::text)`, NewULID().String(), book, payload)
}

// dropPlacedMembers forgets that people are in a group in Mailroom when an address
// book says it, so that they leave it when they leave it there. And the group goes
// when it is deleted there: it is in an address book now.
func (tx *UserTx) dropPlacedMembers(ctx context.Context, group string) error {
	if err := tx.groupExec(ctx, "place a contact group", `
		UPDATE app.contact_groups SET made_here = false WHERE user_id = $1 AND id = $2 AND made_here
		   AND EXISTS (SELECT 1 FROM app.contact_group_places WHERE user_id = $1 AND group_id = $2)`, group); err != nil {
		return err
	}
	return tx.groupExec(ctx, "drop group members", `
		DELETE FROM app.contact_group_members m USING app.contacts c
		 WHERE m.user_id = $1 AND m.group_id = $2 AND c.user_id = $1 AND c.id = m.contact_id
		   AND COALESCE(c.merged_into, c.id) IN (SELECT contact_id FROM (`+groupPlaceMembers+`) p WHERE p.group_id = $2)`, group)
}

// editCardGroups changes what is stored of a card's groups, or of a group card's
// members, and queues the same for the card. contact is whom it is about.
func (tx *UserTx) editCardGroups(ctx context.Context, c groupCard, contact *string, f CardFields) error {
	g := f.Group
	type step struct {
		sql  string
		vals []string
	}
	steps := []step{
		{`DELETE FROM app.contact_group_uids WHERE user_id = $1 AND card_id = $2 AND uid = ANY($3)`, memberKeys(g.Remove)},
		{`INSERT INTO app.contact_group_uids (user_id, card_id, uid) SELECT $1::app.ulid, $2::app.ulid, u FROM unnest($3::text[]) u ON CONFLICT DO NOTHING`, memberKeys(g.Add)},
	}
	if c.category {
		steps = []step{
			{`DELETE FROM app.contact_group_places p USING app.contact_groups g WHERE p.user_id = $1 AND p.card_id = $2 AND p.by_category
			     AND g.user_id = $1 AND g.id = p.group_id AND g.name_key = ANY($3)`, groupKeys(g.Remove)},
			{`INSERT INTO app.contact_group_places (user_id, group_id, card_id, by_category)
			  SELECT $1::app.ulid, id, $2::app.ulid, true FROM app.contact_groups WHERE user_id = $1 AND name_key = ANY($3) ON CONFLICT DO NOTHING`, groupKeys(g.Add)},
		}
	}
	for _, s := range steps {
		if len(s.vals) == 0 {
			continue
		}
		if err := tx.groupExec(ctx, "edit a card's groups", s.sql, c.id, s.vals); err != nil {
			return err
		}
	}
	return tx.insertCardEdit(ctx, c.book, c.id, contact, f)
}

func groupKeys(names []string) (out []string) {
	for _, n := range names {
		out = append(out, vcard.GroupKey(n))
	}
	return out
}

func memberKeys(uids []string) (out []string) {
	for _, u := range uids {
		out = append(out, vcard.MemberKey(u))
	}
	return out
}

// PlaceGroupsOf puts a contact whose card is new in a book in the groups that the
// book keeps and the contact is in, in Mailroom only so far.
func (tx *UserTx) PlaceGroupsOf(ctx context.Context, contact, book ulid.ULID) error {
	if err := tx.lockGroups(ctx); err != nil {
		return err
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT DISTINCT g.id, g.name FROM app.contact_groups g
		  JOIN app.contact_group_members m ON m.user_id = g.user_id AND m.group_id = g.id
		  JOIN app.contacts c ON c.user_id = g.user_id AND c.id = m.contact_id AND COALESCE(c.merged_into, c.id) = $2
		 WHERE g.user_id = $1 ORDER BY g.id`, tx.userID.String(), contact.String())
	if err != nil {
		return fmt.Errorf("store: read a contact's groups: %w", err)
	}
	groups, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (g [2]string, err error) { return g, r.Scan(&g[0], &g[1]) })
	if err != nil {
		return fmt.Errorf("store: read a contact's groups: %w", err)
	}
	for _, g := range groups {
		places, err := tx.placesOf(ctx, g[0])
		if err != nil {
			return err
		}
		placed, err := tx.placeMember(ctx, places, g[1], contact.String(), book.String())
		if err != nil {
			return err
		}
		if placed {
			if err := tx.dropPlacedMembers(ctx, g[0]); err != nil {
				return err
			}
		}
	}
	return nil
}

// NewGroupCard is a group's own card to be written: its name, and the UIDs of those
// in it who have a card in the book. found is false when the group is gone.
func (tx *UserTx) NewGroupCard(ctx context.Context, group, book ulid.ULID) (name string, uids []string, found bool, err error) {
	if name, err = tx.groupName(ctx, group); errors.Is(err, ErrNoContactGroup) {
		return "", nil, false, nil
	} else if err != nil {
		return "", nil, false, err
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT DISTINCT ON (m.contact_id) k.uid FROM (`+groupMembers+`) m
		  JOIN app.address_book_cards k ON k.user_id = $1 AND k.contact_id = m.contact_id AND k.book_id = $3 AND k.state = 'linked' AND k.uid <> ''
		 WHERE m.group_id = $2 ORDER BY m.contact_id, k.linked_at, k.id`, tx.userID.String(), group.String(), book.String())
	if err != nil {
		return "", nil, false, fmt.Errorf("store: read a new group card: %w", err)
	}
	if uids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return "", nil, false, fmt.Errorf("store: read a new group card: %w", err)
	}
	return name, uids, true, nil
}

// AddedGroupCard stores the card a group has on the server now, and queues what
// changed while it was being sent. c.Groups is what the card says.
func (tx *UserTx) AddedGroupCard(ctx context.Context, group ulid.ULID, c NewCard) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.lockGroups(ctx); err != nil {
			return err
		}
		name, want, found, err := tx.NewGroupCard(ctx, group, c.BookID)
		if err != nil || !found {
			return err
		}
		sent := ""
		if len(c.Groups.Names) > 0 {
			sent = c.Groups.Names[0]
		}
		c.Groups.Names = []string{name}
		if err := tx.ImportCard(ctx, c); err != nil {
			return err
		}
		f := CardFields{Group: &GroupEdit{Name: name}}
		for _, u := range want {
			if !slices.Contains(c.Groups.Members, vcard.MemberKey(u)) {
				f.Group.Add = append(f.Group.Add, u)
			}
		}
		for _, u := range c.Groups.Members {
			if !slices.Contains(memberKeys(want), u) {
				f.Group.Remove = append(f.Group.Remove, u)
			}
		}
		if len(f.Group.Add)+len(f.Group.Remove) > 0 {
			if err := tx.editCardGroups(ctx, groupCard{id: c.ID.String(), book: c.BookID.String()}, nil, f); err != nil {
				return err
			}
		}
		if sent != name {
			if err := tx.insertCardEdit(ctx, c.BookID.String(), c.ID.String(), nil, CardFields{Name: &NameEdit{Was: sent, Now: name}}); err != nil {
				return err
			}
		}
		return tx.dropPlacedMembers(ctx, group.String())
	})
}

// ApplyGroupEditAgain makes an edit of a card's groups again that did not reach it,
// or its deletion. The caller holds the card.
func (tx *UserTx) ApplyGroupEditAgain(ctx context.Context, card StoredCard, e LostEdit) error {
	return tx.inSavepoint(ctx, func() error {
		tx.noteGroups()
		if err := tx.lockGroups(ctx); err != nil {
			return err
		}
		c := groupCard{id: card.ID.String(), book: card.Book.String(), category: card.State == CardLinked}
		var who *string
		if e.Contact != nil {
			s := e.Contact.String()
			who = &s
		}
		if e.Delete {
			name := ""
			if e.Group != nil {
				name = e.Group.Name
			}
			return tx.deleteGroupCard(ctx, c, name)
		}
		if n := e.Lost.Name; n != nil && !c.category {
			if err := tx.renameWithCard(ctx, card.ID, n.Now, vcard.GroupKey(n.Now)); err != nil {
				return err
			}
			if err := tx.insertCardEdit(ctx, c.book, c.id, who, CardFields{Name: n}); err != nil {
				return err
			}
		}
		g := e.Lost.Group
		if g == nil {
			return nil
		}
		if c.category && len(g.Add) > 0 {
			// The group may be gone since.
			if err := tx.ensureGroups(ctx, g.Add); err != nil {
				return err
			}
		}
		return tx.editCardGroups(ctx, c, who, CardFields{Group: g})
	})
}
