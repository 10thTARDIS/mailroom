// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/vcard"
)

// CONTACT GROUPS (#342, ADR-071). What is stored is where a group is kept and what
// was read there; who is in it follows from that when it is asked for. So linking,
// merging or deleting a card has no list of members to bring in line. It has to
// call noteGroups, and SettleGroups then tells the clients what came of it, once
// for each transaction.
//
// LOCKS: whoever writes here holds the user's Contact change counter (lockGroups).
// Every change to a contact takes it too, so there is no second lock to wait for
// in another order.

const (
	// MaxContactGroups is how many groups a user has at most. Further names in an
	// address book are not taken up.
	MaxContactGroups = 1000
	// MaxCardGroups and MaxGroupMembers are how many of a card's groups, and of a
	// group card's members, are read.
	MaxCardGroups   = 100
	MaxGroupMembers = 5000
)

// CardGroups is what a card says of groups.
type CardGroups struct {
	// Names are the groups that the person is in, or, with IsGroup, the one that
	// the card is.
	Names   []string
	IsGroup bool
	// Members are the UIDs a group card lists, as vcard.MemberKey has them.
	Members []string
}

// CleanGroupName is a name from an address book as a group has it, and false when
// nothing is left of it or it is too long. A cut name could be another group's.
func CleanGroupName(s string) (string, bool) {
	s = cleanContactName(s, true)
	return s, s != "" && utf8.RuneCountInString(s) <= MaxContactUserName
}

// ContactGroup is a group with who is in it.
type ContactGroup struct {
	ID      ulid.ULID
	Name    string
	Members []ulid.ULID
	// OnlyHere are the members that no address book has in it.
	OnlyHere []ulid.ULID
	Places   []GroupPlace
}

// GroupPlace is an address book that keeps a group.
type GroupPlace struct {
	Book ulid.ULID
	// ByCategory: in its members' cards. Else it has a card of its own.
	ByCategory bool
	// Unknown is how many in a group's card are nobody Mailroom has.
	Unknown int
	// ReadOnly: what Mailroom has of it there can't be changed.
	ReadOnly bool
	// Pending: it is on its way there.
	Pending bool
}

// groupPlaceMembers are the people in groups by what is in address books, with
// the card that says so (place) and their own (card).
const groupPlaceMembers = `
	SELECT p.user_id, p.group_id, k.contact_id, p.card_id AS place, k.id AS card
	  FROM app.contact_group_places p
	  JOIN app.address_book_cards k ON k.user_id = p.user_id AND k.id = p.card_id
	 WHERE p.user_id = $1 AND p.by_category AND k.contact_id IS NOT NULL
	UNION ALL
	SELECT p.user_id, p.group_id, k.contact_id, p.card_id, k.id
	  FROM app.contact_group_places p
	  JOIN app.address_book_cards g ON g.user_id = p.user_id AND g.id = p.card_id
	  JOIN app.contact_group_uids u ON u.user_id = p.user_id AND u.card_id = p.card_id
	  JOIN app.address_book_cards k ON k.user_id = p.user_id AND k.book_id = g.book_id AND k.member_key = u.uid AND k.state = 'linked'
	 WHERE p.user_id = $1 AND NOT p.by_category AND k.contact_id IS NOT NULL`

// groupMembers are the people in groups, each once. One who was merged into
// another is that one. placed: an address book says so.
const groupMembers = `
	SELECT group_id, contact_id, bool_or(placed) AS placed FROM (
	       SELECT group_id, contact_id, true AS placed FROM (` + groupPlaceMembers + `) here
	       UNION ALL
	       SELECT m.group_id, COALESCE(c.merged_into, c.id), false
	         FROM app.contact_group_members m JOIN app.contacts c ON c.user_id = m.user_id AND c.id = m.contact_id
	        WHERE m.user_id = $1) either
	 GROUP BY group_id, contact_id`

// groupPlaces are the address books that keep groups.
const groupPlaces = `
	SELECT p.group_id, k.book_id, p.by_category, COALESCE(sum(n.unknown), 0)::int AS unknown, false AS pending, bool_or(k.read_only OR b.read_only) AS read_only
	  FROM app.contact_group_places p
	  JOIN app.address_book_cards k ON k.user_id = p.user_id AND k.id = p.card_id
	  JOIN app.address_books b ON b.user_id = k.user_id AND b.id = k.book_id
	  LEFT JOIN LATERAL (
	       SELECT count(*) AS unknown FROM app.contact_group_uids u
	        WHERE NOT p.by_category AND u.user_id = p.user_id AND u.card_id = p.card_id
	          AND NOT EXISTS (SELECT 1 FROM app.address_book_cards o WHERE o.user_id = p.user_id AND o.book_id = k.book_id
	                             AND o.member_key = u.uid AND o.state = 'linked' AND o.contact_id IS NOT NULL)) n ON true
	 WHERE p.user_id = $1
	 GROUP BY p.group_id, k.book_id, p.by_category
	UNION ALL
	SELECT (i.payload->>'group')::app.ulid, i.book_id, false, 0, true, false FROM app.contact_intents i
	 WHERE i.user_id = $1 AND i.op = 'create' AND i.state IN ('pending', 'inflight') AND i.payload ? 'group'`

// ContactGroups returns the user's groups by name.
func (tx *UserTx) ContactGroups(ctx context.Context) ([]ContactGroup, error) {
	rows, err := tx.tx.Query(ctx, `
		WITH m AS (SELECT group_id, array_agg(contact_id::text ORDER BY contact_id::text) AS ids,
		                   array_agg(contact_id::text ORDER BY contact_id::text) FILTER (WHERE NOT placed) AS here FROM (`+groupMembers+`) x GROUP BY group_id),
		     p AS (SELECT group_id, jsonb_agg(jsonb_build_object('Book', book_id, 'ByCategory', by_category, 'Unknown', unknown, 'Pending', pending, 'ReadOnly', read_only)
		                                      ORDER BY book_id::text, by_category) AS places FROM (`+groupPlaces+`) y GROUP BY group_id)
		SELECT g.id, g.name, m.ids, m.here, COALESCE(p.places, '[]')
		  FROM app.contact_groups g LEFT JOIN m ON m.group_id = g.id LEFT JOIN p ON p.group_id = g.id
		 WHERE g.user_id = $1 ORDER BY g.name_key`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list contact groups: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (g ContactGroup, err error) {
		var id string
		var members, here []string
		if err = row.Scan(&id, &g.Name, &members, &here, &g.Places); err != nil {
			return g, err
		}
		if g.ID, err = ulid.Parse(id); err != nil {
			return g, err
		}
		for to, from := range map[*[]ulid.ULID][]string{&g.Members: members, &g.OnlyHere: here} {
			for _, m := range from {
				c, err := ulid.Parse(m)
				if err != nil {
					return g, err
				}
				*to = append(*to, c)
			}
		}
		return g, nil
	})
	if err != nil {
		return nil, fmt.Errorf("store: list contact groups: %w", err)
	}
	return out, nil
}

// GroupAddresses returns the addresses of everyone in the group of this name, at most
// limit of them, and false when there is no such group (#523). Double quotes in the
// group's name don't count, because a search can't be written with one.
func (tx *UserTx) GroupAddresses(ctx context.Context, name string, limit int) ([]string, bool, error) {
	var id string
	err := tx.tx.QueryRow(ctx, `
		SELECT id FROM app.contact_groups
		 WHERE user_id = $1 AND (name_key = $2 OR replace(name_key, '"', '') = $2)
		 ORDER BY name_key = $2 DESC, id LIMIT 1`, tx.userID.String(), vcard.GroupKey(name)).Scan(&id)
	if isNoRows(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: group by name: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT DISTINCT lower(a.address::text)
		  FROM (`+groupMembers+`) g
		  JOIN app.contact_addresses a ON a.user_id = $1 AND a.contact_id = g.contact_id
		 WHERE g.group_id = $2
		 ORDER BY 1 LIMIT $3`, tx.userID.String(), id, limit)
	if err != nil {
		return nil, false, fmt.Errorf("store: group addresses: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, false, fmt.Errorf("store: group addresses: %w", err)
	}
	return out, true, nil
}

// lockGroups takes the Contact change counter without moving it.
func (tx *UserTx) lockGroups(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.change_seq (user_id, object_type, last_seq) VALUES ($1, $2, 0)
		ON CONFLICT (user_id, object_type) DO UPDATE SET last_seq = change_seq.last_seq`,
		tx.userID.String(), ObjectContact); err != nil {
		return fmt.Errorf("store: lock contact groups: %w", err)
	}
	return nil
}

// noteGroups says that who is in a group, or where one is kept, may have changed.
func (tx *UserTx) noteGroups() { tx.groupsNoted = true }

// setCardGroups makes a stored card's groups what the card says now. A group's own
// card that has a new name renames the group, if it is kept nowhere else.
func (tx *UserTx) setCardGroups(ctx context.Context, card ulid.ULID, g CardGroups) error {
	tx.noteGroups()
	uid, id := tx.userID.String(), card.String()
	var names, keys []string
	for _, n := range g.Names {
		if k := vcard.GroupKey(n); k != "" && !slices.Contains(keys, k) && len(keys) < MaxCardGroups {
			names, keys = append(names, n), append(keys, k)
		}
	}
	if len(keys) == 0 && !g.IsGroup {
		return tx.dropCardGroups(ctx, card)
	}
	if err := tx.lockGroups(ctx); err != nil {
		return err
	}
	if g.IsGroup && len(keys) == 1 {
		if err := tx.renameWithCard(ctx, card, names[0], keys[0]); err != nil {
			return err
		}
	}
	if err := tx.ensureGroups(ctx, names); err != nil {
		return err
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM app.contact_group_places p USING app.contact_groups g
		   WHERE p.user_id = $1 AND p.card_id = $2 AND g.user_id = $1 AND g.id = p.group_id
		     AND (p.by_category = $4 OR NOT g.name_key = ANY(COALESCE($3::text[], '{}')))`,
			[]any{uid, id, keys, g.IsGroup}},
		{`INSERT INTO app.contact_group_places (user_id, group_id, card_id, by_category)
		  SELECT $1::app.ulid, id, $2::app.ulid, NOT $4::boolean FROM app.contact_groups WHERE user_id = $1 AND name_key = ANY($3)
		  ON CONFLICT DO NOTHING`, []any{uid, id, keys, g.IsGroup}},
		{`DELETE FROM app.contact_group_uids WHERE user_id = $1 AND card_id = $2 AND NOT uid = ANY(COALESCE($3::text[], '{}'))`,
			[]any{uid, id, g.Members}},
		{`INSERT INTO app.contact_group_uids (user_id, card_id, uid) SELECT DISTINCT $1::app.ulid, $2::app.ulid, u FROM unnest($3::text[]) u
		  ON CONFLICT DO NOTHING`, []any{uid, id, g.Members}},
	} {
		if _, err := tx.tx.Exec(ctx, q.sql, q.args...); err != nil {
			return fmt.Errorf("store: set a card's groups: %w", err)
		}
	}
	return nil
}

// ensureGroups makes the groups of these names that there are not, up to
// MaxContactGroups in all. The caller has lockGroups.
func (tx *UserTx) ensureGroups(ctx context.Context, names []string) error {
	ids := make([]string, len(names))
	for i := range ids {
		ids[i] = NewULID().String()
	}
	return tx.groupExec(ctx, "make contact groups", `
		INSERT INTO app.contact_groups (id, user_id, name, name_key)
		SELECT id, $1::app.ulid, name, key FROM unnest($2::text[], $3::text[], $4::text[]) WITH ORDINALITY AS n(id, name, key, i)
		 WHERE NOT EXISTS (SELECT 1 FROM app.contact_groups g WHERE g.user_id = $1 AND g.name_key = n.key)
		 ORDER BY i LIMIT GREATEST($5 - (SELECT count(*) FROM app.contact_groups WHERE user_id = $1), 0)`,
		ids, names, groupKeys(names), MaxContactGroups)
}

// renameWithCard gives the group that only this card keeps the card's new name.
// If another group has that name, the people who are in this one in Mailroom only
// go there.
func (tx *UserTx) renameWithCard(ctx context.Context, card ulid.ULID, name, key string) error {
	uid := tx.userID.String()
	var group string
	err := tx.tx.QueryRow(ctx, `
		SELECT p.group_id FROM app.contact_group_places p JOIN app.contact_groups g ON g.user_id = p.user_id AND g.id = p.group_id
		 WHERE p.user_id = $1 AND p.card_id = $2 AND NOT p.by_category AND (g.name_key = $3 OR NOT EXISTS (
		       SELECT 1 FROM app.contact_group_places o WHERE o.user_id = $1 AND o.group_id = p.group_id AND o.card_id <> $2))`,
		uid, card.String(), key).Scan(&group)
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: read a card's group: %w", err)
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_groups g SET name = $3, name_key = $4 WHERE user_id = $1 AND id = $2
		   AND NOT EXISTS (SELECT 1 FROM app.contact_groups o WHERE o.user_id = $1 AND o.name_key = $4 AND o.id <> $2)`,
		uid, group, name, key)
	if err != nil {
		return fmt.Errorf("store: rename a contact group: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}
	for _, sql := range []string{
		`INSERT INTO app.contact_group_members (user_id, group_id, contact_id)
		 SELECT $1::app.ulid, o.id, m.contact_id FROM app.contact_group_members m JOIN app.contact_groups o ON o.user_id = $1 AND o.name_key = $3
		  WHERE m.user_id = $1 AND m.group_id = $2 ON CONFLICT DO NOTHING`,
		`UPDATE app.contact_groups o SET made_here = true FROM app.contact_groups g
		  WHERE o.user_id = $1 AND o.name_key = $3 AND g.user_id = $1 AND g.id = $2 AND g.made_here`,
		// Now it goes with its last place.
		`UPDATE app.contact_groups SET made_here = false WHERE user_id = $1 AND id = $2 AND name_key <> $3`,
	} {
		if _, err := tx.tx.Exec(ctx, sql, uid, group, key); err != nil {
			return fmt.Errorf("store: join contact groups: %w", err)
		}
	}
	return nil
}

// dropCardGroups forgets what a card said of groups: it is gone from the server, or
// says nothing any more.
func (tx *UserTx) dropCardGroups(ctx context.Context, card ulid.ULID) error {
	tx.noteGroups()
	for _, sql := range []string{
		`DELETE FROM app.contact_group_places WHERE user_id = $1 AND card_id = $2`,
		`DELETE FROM app.contact_group_uids WHERE user_id = $1 AND card_id = $2`,
	} {
		if _, err := tx.tx.Exec(ctx, sql, tx.userID.String(), card.String()); err != nil {
			return fmt.Errorf("store: drop a card's groups: %w", err)
		}
	}
	return nil
}

// keepGroupsHere keeps in Mailroom what is about to go from there with a card, or
// with all cards of an account: who is in which group. A group that is kept
// nowhere else stays, except one whose own card the user deletes.
func (tx *UserTx) keepGroupsHere(ctx context.Context, cardOrAccount ulid.ULID, account bool) error {
	if err := tx.lockGroups(ctx); err != nil {
		return err
	}
	tx.noteGroups()
	const cards = `SELECT k.id FROM app.address_book_cards k JOIN app.address_books b ON b.user_id = k.user_id AND b.id = k.book_id
	                WHERE k.user_id = $1 AND (k.id = $2 OR b.account_id = $2)`
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.contact_group_members (user_id, group_id, contact_id)
		SELECT DISTINCT user_id, group_id, contact_id FROM (`+groupPlaceMembers+`) m WHERE card IN (`+cards+`)
		ON CONFLICT DO NOTHING`, tx.userID.String(), cardOrAccount.String()); err != nil {
		return fmt.Errorf("store: keep group members: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_groups g SET made_here = true
		 WHERE user_id = $1 AND NOT made_here
		   AND EXISTS (SELECT 1 FROM app.contact_group_places p WHERE p.user_id = $1 AND p.group_id = g.id AND (p.by_category OR $3)
		                  AND p.card_id IN (`+cards+`))
		   AND NOT EXISTS (SELECT 1 FROM app.contact_group_places p WHERE p.user_id = $1 AND p.group_id = g.id AND p.card_id NOT IN (`+cards+`))`,
		tx.userID.String(), cardOrAccount.String(), account); err != nil {
		return fmt.Errorf("store: keep contact groups: %w", err)
	}
	return nil
}

// moveGroupsForSeparate gives the groups that `home` was in, in Mailroom only, to
// the contact made from it. A merge needs no counterpart: groupMembers follows it.
func (tx *UserTx) moveGroupsForSeparate(ctx context.Context, home, to ulid.ULID) error {
	tx.noteGroups()
	if _, err := tx.tx.Exec(ctx, `UPDATE app.contact_group_members SET contact_id = $3 WHERE user_id = $1 AND contact_id = $2`,
		tx.userID.String(), home.String(), to.String()); err != nil {
		return fmt.Errorf("store: separate contact groups: %w", err)
	}
	return nil
}

// SettleGroups drops the groups that are kept nowhere any more, and appends the
// ContactGroup change rows for what is different since the last time. Store.UserTx
// calls it before commit; a caller that needs the new state calls it itself.
func (tx *UserTx) SettleGroups(ctx context.Context) error {
	if !tx.groupsNoted {
		return nil
	}
	tx.groupsNoted = false
	if err := tx.lockGroups(ctx); err != nil {
		return err
	}
	changed := func(sql string) (ids []ulid.ULID, err error) {
		rows, err := tx.tx.Query(ctx, sql, tx.userID.String())
		if err != nil {
			return nil, err
		}
		return collectULIDs(rows)
	}
	// With shown = '' no client was ever told of the group.
	gone, err := changed(`
		WITH gone AS (DELETE FROM app.contact_groups g WHERE user_id = $1 AND NOT made_here
		                 AND NOT EXISTS (SELECT 1 FROM app.contact_group_places p WHERE p.user_id = $1 AND p.group_id = g.id)
		              RETURNING id, shown)
		SELECT id FROM gone WHERE shown <> '' ORDER BY id`)
	if err != nil {
		return fmt.Errorf("store: drop contact groups: %w", err)
	}
	fresh, err := changed(`SELECT id FROM app.contact_groups WHERE user_id = $1 AND shown = '' ORDER BY id`)
	if err != nil {
		return fmt.Errorf("store: read new contact groups: %w", err)
	}
	moved, err := changed(`
		WITH m AS (SELECT group_id, string_agg(contact_id::text || CASE WHEN placed THEN '' ELSE '*' END, ',' ORDER BY contact_id::text) AS s FROM (` + groupMembers + `) x GROUP BY group_id),
		     p AS (SELECT group_id, string_agg(concat_ws(' ', book_id, by_category, unknown, pending, read_only), ',' ORDER BY book_id::text, by_category) AS s
		             FROM (` + groupPlaces + `) y GROUP BY group_id),
		     now AS (SELECT g.id, md5(jsonb_build_array(g.name, m.s, p.s)::text) AS shown
		               FROM app.contact_groups g LEFT JOIN m ON m.group_id = g.id LEFT JOIN p ON p.group_id = g.id WHERE g.user_id = $1)
		UPDATE app.contact_groups g SET shown = now.shown FROM now
		 WHERE g.user_id = $1 AND g.id = now.id AND g.shown <> now.shown
		RETURNING g.id`)
	if err != nil {
		return fmt.Errorf("store: compare contact groups: %w", err)
	}
	moved = slices.DeleteFunc(moved, func(id ulid.ULID) bool { return slices.Contains(fresh, id) })
	slices.SortFunc(moved, ulid.ULID.Compare)
	return errors.Join(
		tx.AppendChanges(ctx, ObjectContactGroup, gone, OpDestroyed),
		tx.AppendChanges(ctx, ObjectContactGroup, fresh, OpCreated),
		tx.AppendChanges(ctx, ObjectContactGroup, moved, OpUpdated))
}

// ChangeGroupCard stores a new version of a group's own card.
func (tx *UserTx) ChangeGroupCard(ctx context.Context, c CardChange) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.storeCardVersion(ctx, c); err != nil {
			return err
		}
		return tx.setCardGroups(ctx, c.Card.ID, c.Groups)
	})
}
