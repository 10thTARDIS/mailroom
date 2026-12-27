// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// WHAT MATCHING AN ADDRESS BOOK NEEDS (#340, ADR-066 section 2). Reads only.

// AddressBookMatching is what Mailroom knows about the addresses in a book.
type AddressBookMatching struct {
	// Holder is the live contact that has each address that is known.
	Holder map[string]ulid.ULID
	// Contacts describes those contacts.
	Contacts map[ulid.ULID]MatchContact
	// Own are the user's own addresses, which are never contacts.
	Own map[string]bool
	// Linked are the contacts that have a card of this book already.
	Linked map[ulid.ULID]bool
}

// MatchContact is what the first link has to respect.
type MatchContact struct {
	Saved bool
	// UserName is the name the user chose, or "".
	UserName string
}

// MatchAddressBook looks up addresses, which are normalized, for one book.
func (tx *UserTx) MatchAddressBook(ctx context.Context, book ulid.ULID, addresses []string) (AddressBookMatching, error) {
	out := AddressBookMatching{Holder: map[string]ulid.ULID{}, Contacts: map[ulid.ULID]MatchContact{},
		Own: map[string]bool{}, Linked: map[ulid.ULID]bool{}}
	rows, err := tx.tx.Query(ctx, `
		SELECT a.address::text, c.id, c.saved_at IS NOT NULL, COALESCE(c.user_display_name, '')
		  FROM app.contact_addresses a
		  JOIN app.contacts c ON c.user_id = a.user_id AND c.id = a.contact_id
		 WHERE a.user_id = $1 AND a.address = ANY($2::citext[])`, tx.userID.String(), addresses)
	if err != nil {
		return out, fmt.Errorf("store: match address book: %w", err)
	}
	var (
		addr, id string
		info     MatchContact
	)
	if _, err := pgx.ForEachRow(rows, []any{&addr, &id, &info.Saved, &info.UserName}, func() error {
		c, err := ulid.Parse(id)
		if err != nil {
			return err
		}
		out.Holder[NormalizeAddress(addr)], out.Contacts[c] = c, info
		return nil
	}); err != nil {
		return out, fmt.Errorf("store: match address book: %w", err)
	}
	// "Own" as ingest and the send path have it, wildcards included.
	asked := map[string]bool{}
	for _, a := range addresses {
		if asked[a] {
			continue
		}
		asked[a] = true
		if _, err := tx.ResolveSendIdentity(ctx, a); err == nil {
			out.Own[a] = true
		} else if !errors.Is(err, ErrFromNotVerified) {
			return out, err
		}
	}
	rows, err = tx.tx.Query(ctx, `
		SELECT DISTINCT contact_id FROM app.address_book_cards
		 WHERE user_id = $1 AND book_id = $2 AND contact_id IS NOT NULL`, tx.userID.String(), book.String())
	if err != nil {
		return out, fmt.Errorf("store: read linked cards: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return out, fmt.Errorf("store: read linked cards: %w", err)
	}
	for _, id := range ids {
		out.Linked[id] = true
	}
	return out, nil
}

// AddressBookCardURLs are the cards of a book that Mailroom has, but for those
// deleted on the server.
func (tx *UserTx) AddressBookCardURLs(ctx context.Context, book ulid.ULID) (map[string]bool, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT href FROM app.address_book_cards
		 WHERE user_id = $1 AND book_id = $2 AND state <> 'removed'`, tx.userID.String(), book.String())
	if err != nil {
		return nil, fmt.Errorf("store: list cards: %w", err)
	}
	urls, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("store: list cards: %w", err)
	}
	out := make(map[string]bool, len(urls))
	for _, u := range urls {
		out[u] = true
	}
	return out, nil
}
