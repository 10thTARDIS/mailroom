// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// WHAT A SYNC DOES TO CARDS MAILROOM HAS (#340, ADR-066 sections 4 and 6). Each
// write is one savepoint, with one Contact change row when, and only when,
// something a contact shows has changed.

// StoredCard is a card as Mailroom has it.
type StoredCard struct {
	ID      ulid.ULID
	URL     string
	UID     string
	ETag    string
	State   string
	Contact *ulid.ULID
	// RawCT is not in a list of cards, nor is Book.
	RawCT []byte
	Book  ulid.ULID
	// ReadOnly is read by LockCard and ReadStoredCard only.
	ReadOnly bool
}

// AddressBookSync is where the last sync of a book left off.
type AddressBookSync struct {
	Token string
	Cards []StoredCard
	// Bytes is how much the cards take up.
	Bytes int64
}

// ReadAddressBookSync reads it. Cards deleted on the server are not in it.
func (tx *UserTx) ReadAddressBookSync(ctx context.Context, book ulid.ULID) (AddressBookSync, error) {
	var out AddressBookSync
	if err := tx.tx.QueryRow(ctx, `
		SELECT sync_token, (SELECT COALESCE(sum(octet_length(raw_ct)), 0) FROM app.address_book_cards c
		                     WHERE c.user_id = b.user_id AND c.book_id = b.id)
		  FROM app.address_books b WHERE user_id = $1 AND id = $2 AND sync_enabled`,
		tx.userID.String(), book.String()).Scan(&out.Token, &out.Bytes); isNoRows(err) {
		return out, ErrAddressBookNotSyncing
	} else if err != nil {
		return out, fmt.Errorf("store: read address book sync: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, href, uid, etag, state FROM app.address_book_cards
		 WHERE user_id = $1 AND book_id = $2 AND state <> 'removed' ORDER BY href`, tx.userID.String(), book.String())
	if err != nil {
		return out, fmt.Errorf("store: read cards: %w", err)
	}
	out.Cards, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c StoredCard, err error) {
		var id string
		if err = row.Scan(&id, &c.URL, &c.UID, &c.ETag, &c.State); err == nil {
			c.ID, err = ulid.Parse(id)
		}
		return c, err
	})
	if err != nil {
		return out, fmt.Errorf("store: read cards: %w", err)
	}
	return out, nil
}

// LockCard reads one card for a change to it, and false when it is gone. The lock
// lets an edit of its contact be queued, which refers to the card and the book
// while it holds the contact.
func (tx *UserTx) LockCard(ctx context.Context, id ulid.ULID) (c StoredCard, found bool, err error) {
	return tx.readCard(ctx, id, " FOR NO KEY UPDATE")
}

// ReadStoredCard is LockCard for looking only.
func (tx *UserTx) ReadStoredCard(ctx context.Context, id ulid.ULID) (c StoredCard, found bool, err error) {
	return tx.readCard(ctx, id, "")
}

func (tx *UserTx) readCard(ctx context.Context, id ulid.ULID, lock string) (c StoredCard, found bool, err error) {
	var contact *string
	var book string
	err = tx.tx.QueryRow(ctx, `
		SELECT book_id, href, uid, etag, state, contact_id, raw_ct, read_only FROM app.address_book_cards
		 WHERE user_id = $1 AND id = $2 AND state <> 'removed'`+lock, tx.userID.String(), id.String()).
		Scan(&book, &c.URL, &c.UID, &c.ETag, &c.State, &contact, &c.RawCT, &c.ReadOnly)
	if isNoRows(err) {
		return c, false, nil
	}
	if err != nil {
		return c, false, fmt.Errorf("store: read a card: %w", err)
	}
	c.ID = id
	if c.Book, err = ulid.Parse(book); err != nil {
		return c, false, fmt.Errorf("store: parse address book id %q: %w", book, err)
	}
	if contact != nil {
		cid, err := ulid.Parse(*contact)
		if err != nil {
			return c, false, fmt.Errorf("store: parse contact id %q: %w", *contact, err)
		}
		c.Contact = &cid
	}
	return c, true, nil
}

// AskedCards are the first cards of a book that wait for the user's answer, in
// the order of their addresses on the server, and how many wait in all.
func (tx *UserTx) AskedCards(ctx context.Context, book ulid.ULID, limit int) (ids []ulid.ULID, total int, err error) {
	const waiting = ` FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2 AND state = 'ask'`
	if err := tx.tx.QueryRow(ctx, `SELECT count(*)`+waiting, tx.userID.String(), book.String()).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count waiting cards: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `SELECT id`+waiting+` ORDER BY href LIMIT $3`, tx.userID.String(), book.String(), limit)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list waiting cards: %w", err)
	}
	if ids, err = collectULIDs(rows); err != nil {
		return nil, 0, fmt.Errorf("store: list waiting cards: %w", err)
	}
	return ids, total, nil
}

// MoveCard records that the server keeps the card at another address now.
func (tx *UserTx) MoveCard(ctx context.Context, id ulid.ULID, url string) error {
	return tx.inSavepoint(ctx, func() error {
		if err := tx.forgetRemovedCard(ctx, id, url); err != nil {
			return err
		}
		// No ETag: the card is read again if this sync gets no further.
		if _, err := tx.tx.Exec(ctx, `UPDATE app.address_book_cards SET href = $3, etag = '', updated_at = now() WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), id.String(), url); err != nil {
			return fmt.Errorf("store: move a card: %w", err)
		}
		return nil
	})
}

// forgetRemovedCard drops the kept copy of a deleted card when its address, in
// the same book as card, is used again.
func (tx *UserTx) forgetRemovedCard(ctx context.Context, card ulid.ULID, url string) error {
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.address_book_cards
		 WHERE user_id = $1 AND href = $3 AND state = 'removed'
		   AND book_id = (SELECT book_id FROM app.address_book_cards WHERE user_id = $1 AND id = $2)`,
		tx.userID.String(), card.String(), url); err != nil {
		return fmt.Errorf("store: forget a deleted card: %w", err)
	}
	return nil
}

// DropCard removes a card that is linked to nothing, to import it afresh.
func (tx *UserTx) DropCard(ctx context.Context, id ulid.ULID) error {
	tx.noteGroups()
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.address_book_cards WHERE user_id = $1 AND id = $2 AND contact_id IS NULL`,
		tx.userID.String(), id.String()); err != nil {
		return fmt.Errorf("store: drop a card: %w", err)
	}
	return nil
}

// ForgetRemovedCards drops the kept copies of cards that the server deleted
// before the given time, in every address book of the user, except one that is on
// its way back. Nothing a contact
// shows changes: RemoveCard took that away.
func (tx *UserTx) ForgetRemovedCards(ctx context.Context, before time.Time) (int64, error) {
	tag, err := tx.tx.Exec(ctx, `
		DELETE FROM app.address_book_cards c WHERE c.user_id = $1 AND c.state = 'removed' AND c.removed_at < $2 AND NOT `+cardReturning,
		tx.userID.String(), before)
	if err != nil {
		return 0, fmt.Errorf("store: forget deleted cards: %w", err)
	}
	return tag.RowsAffected(), nil
}

// AnySealedCard returns one stored card, whatever its state, and false when the
// user has none. The restore drill opens it.
func (tx *UserTx) AnySealedCard(ctx context.Context) (c StoredCard, found bool, err error) {
	var id string
	err = tx.tx.QueryRow(ctx, `
		SELECT id, state, raw_ct FROM app.address_book_cards WHERE user_id = $1 ORDER BY id LIMIT 1`,
		tx.userID.String()).Scan(&id, &c.State, &c.RawCT)
	if isNoRows(err) {
		return c, false, nil
	}
	if err == nil {
		c.ID, err = ulid.Parse(id)
	}
	if err != nil {
		return c, false, fmt.Errorf("store: read a sealed card: %w", err)
	}
	return c, true, nil
}

// CardChange is a new version of a linked card. Old is what the stored version
// said, which is how a name or an address is known to have come from the card.
type CardChange struct {
	Card     StoredCard
	UID      string
	ETag     string
	RawCT    []byte
	ReadOnly bool

	OldName, Name           string
	OldAddresses, Addresses []string
	Details                 []ContactDetail
	Groups                  CardGroups
	// PhotoChanged: it is Photo now, which is nil for none.
	PhotoChanged bool
	Photo        *SealedPhoto
}

// ChangeCard stores the new version and brings the contact in line with it. It
// reports whether anything a contact shows changed.
//
// What the user did in Mailroom stands: a name they typed, and an address that
// mail has come from or gone to.
func (tx *UserTx) ChangeCard(ctx context.Context, c CardChange) (changed bool, err error) {
	err = tx.inSavepoint(ctx, func() error {
		if err := tx.storeCardVersion(ctx, c); err != nil {
			return err
		}
		if c.Card.Contact == nil {
			return nil // its contact was deleted; the card stays
		}
		contact := *c.Card.Contact
		count := func(sql string, args ...any) error {
			tag, err := tx.tx.Exec(ctx, sql, append([]any{tx.userID.String(), contact.String()}, args...)...)
			if err != nil {
				return fmt.Errorf("store: change a card's contact: %w", err)
			}
			changed = changed || tag.RowsAffected() > 0
			return nil
		}
		if c.Name != c.OldName {
			if err := count(`
				UPDATE app.contacts SET user_display_name = NULLIF($4, '')
				 WHERE user_id = $1 AND id = $2 AND COALESCE(user_display_name, '') IN ('', $3)
				   AND COALESCE(user_display_name, '') <> $4`, c.OldName, c.Name); err != nil {
				return err
			}
		}
		// Another card may list the address too, so it goes only with the last.
		if err := count(`
			DELETE FROM app.contact_addresses
			 WHERE user_id = $1 AND contact_id = $2 AND address = ANY($3::citext[]) AND NOT address = ANY(COALESCE($4::citext[], '{}'))
			   AND seen_count = 0 AND outbound_count = 0
			   AND NOT EXISTS (SELECT 1 FROM app.address_book_cards o WHERE o.user_id = $1 AND o.contact_id = $2 AND o.id <> $5)`,
			c.OldAddresses, c.Addresses, c.Card.ID.String()); err != nil {
			return err
		}
		for _, a := range c.Addresses {
			// The contact that has an address keeps it (section 1).
			if err := count(`
				INSERT INTO app.contact_addresses (id, user_id, contact_id, address, seen_count)
				VALUES ($4, $1, $2, $3, 0) ON CONFLICT (user_id, address) DO NOTHING`, a, NewULID().String()); err != nil {
				return err
			}
		}
		details, err := tx.changeCardDetails(ctx, contact, c.Card.ID, c.Details)
		if err != nil {
			return err
		}
		if c.PhotoChanged {
			if err := tx.setCardPhoto(ctx, c.Card.ID, c.Photo); err != nil {
				return err
			}
		}
		if changed = changed || details || c.PhotoChanged; changed {
			if _, err = tx.AppendChange(ctx, ObjectContact, contact, OpUpdated); err != nil {
				return err
			}
		}
		return tx.setCardGroups(ctx, c.Card.ID, c.Groups)
	})
	return changed && err == nil, err
}

func (tx *UserTx) storeCardVersion(ctx context.Context, c CardChange) error {
	if len(c.UID) > maxCardUID {
		c.UID = ""
	}
	if !utf8.ValidString(c.ETag) {
		c.ETag = ""
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.address_book_cards SET uid = $3, etag = $4, raw_ct = $5, read_only = $6, updated_at = now()
		 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), c.Card.ID.String(), c.UID, c.ETag, c.RawCT, c.ReadOnly); err != nil {
		return fmt.Errorf("store: change a card: %w", err)
	}
	return nil
}

// changeCardDetails makes the card's details what it says now. One that is still
// in the card keeps its row and its place.
func (tx *UserTx) changeCardDetails(ctx context.Context, contact, card ulid.ULID, want []ContactDetail) (bool, error) {
	byID, err := tx.contactDetails(ctx, []ulid.ULID{contact})
	if err != nil {
		return false, err
	}
	rows, err := tx.tx.Query(ctx, `SELECT id FROM app.contact_details WHERE user_id = $1 AND card_id = $2`, tx.userID.String(), card.String())
	if err != nil {
		return false, fmt.Errorf("store: read a card's details: %w", err)
	}
	ids, err := collectULIDs(rows)
	if err != nil {
		return false, fmt.Errorf("store: read a card's details: %w", err)
	}
	mine := map[ulid.ULID]bool{}
	for _, id := range ids {
		mine[id] = true
	}
	var gone []ulid.ULID
	for _, d := range byID[contact] {
		if !mine[d.ID] {
			continue
		}
		still := false
		for _, w := range want {
			w.ID = d.ID
			still = still || sameDetail(d, w)
		}
		if !still {
			gone = append(gone, d.ID)
		}
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_details WHERE user_id = $1 AND id = ANY($2)`,
		tx.userID.String(), ulidStrings(gone)); err != nil {
		return false, fmt.Errorf("store: remove a card's details: %w", err)
	}
	added, err := tx.insertCardDetails(ctx, contact, card, want)
	return len(gone) > 0 || added > 0, err
}

// RemoveCard is the server's deletion of a card (ADR-066 section 4). What came
// only from the card goes, the contact and all that is Mailroom's own stay, and
// the sealed card is kept so that it can be put back. name is the card's.
func (tx *UserTx) RemoveCard(ctx context.Context, c StoredCard, name string) error {
	return tx.inSavepoint(ctx, func() error {
		var wasSaved *bool
		if err := tx.tx.QueryRow(ctx, `
			WITH old AS (SELECT id, contact_was_saved, contact_id FROM app.address_book_cards WHERE user_id = $1 AND id = $2)
			UPDATE app.address_book_cards t
			   SET state = 'removed', removed_at = now(), removed_from = old.contact_id, contact_id = NULL, updated_at = now()
			  FROM old WHERE t.user_id = $1 AND t.id = old.id
			RETURNING old.contact_was_saved`, tx.userID.String(), c.ID.String()).Scan(&wasSaved); err != nil {
			return fmt.Errorf("store: remove a card: %w", err)
		}
		if err := tx.dropCardGroups(ctx, c.ID); err != nil {
			return err
		}
		if err := tx.setCardPhoto(ctx, c.ID, nil); err != nil {
			return err
		}
		if c.Contact == nil {
			return nil
		}
		if _, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_details WHERE user_id = $1 AND card_id = $2`,
			tx.userID.String(), c.ID.String()); err != nil {
			return fmt.Errorf("store: remove a card's details: %w", err)
		}
		contact := c.Contact.String()
		// "Not saved before" passes to another card of the contact, which now is
		// what keeps it saved. With none left, the contact goes back.
		if wasSaved != nil && !*wasSaved {
			tag, err := tx.tx.Exec(ctx, `
				UPDATE app.address_book_cards SET contact_was_saved = false
				 WHERE user_id = $1 AND contact_id = $2`, tx.userID.String(), contact)
			if err != nil {
				return fmt.Errorf("store: remove a card: %w", err)
			}
			if tag.RowsAffected() == 0 {
				if _, err := tx.tx.Exec(ctx, `UPDATE app.contacts SET saved_at = NULL WHERE user_id = $1 AND id = $2`,
					tx.userID.String(), contact); err != nil {
					return fmt.Errorf("store: remove a card: %w", err)
				}
			}
		}
		// The card's name gives way to one learned from mail, if there is one.
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.contacts SET user_display_name = NULL
			 WHERE user_id = $1 AND id = $2 AND user_display_name = $3 AND display_name <> ''`,
			tx.userID.String(), contact, name); err != nil {
			return fmt.Errorf("store: remove a card: %w", err)
		}
		_, err := tx.AppendChange(ctx, ObjectContact, *c.Contact, OpUpdated)
		return err
	})
}

// Address book states (address_books.state) a sync leaves.
const (
	AddressBookOK     = "ok"
	AddressBookPaused = "paused"
	AddressBookError  = "error"
)

// FinishAddressBookSync records how a sync ended. A nil token keeps the old one,
// so that the next sync sees the same changes again. The time alone is not a
// change a client is told of: a quiet sync writes no change row (section 6).
func (tx *UserTx) FinishAddressBookSync(ctx context.Context, book ulid.ULID, token *string, state, detail string) error {
	return tx.inSavepoint(ctx, func() error {
		var moved bool
		if err := tx.tx.QueryRow(ctx, `
			WITH old AS (SELECT id, state, state_detail FROM app.address_books WHERE user_id = $1 AND id = $2 FOR UPDATE)
			UPDATE app.address_books b
			   SET sync_token = COALESCE($3, b.sync_token), state = $4, state_detail = $5,
			       last_synced_at = CASE WHEN $4 = 'ok' THEN now() ELSE b.last_synced_at END
			  FROM old WHERE b.user_id = $1 AND b.id = old.id
			RETURNING (old.state, old.state_detail) IS DISTINCT FROM (b.state, b.state_detail)`,
			tx.userID.String(), book.String(), token, state, detail).Scan(&moved); isNoRows(err) {
			return ErrAddressBookNotSyncing
		} else if err != nil {
			return fmt.Errorf("store: finish address book sync: %w", err)
		}
		if !moved {
			return nil
		}
		_, err := tx.AppendChange(ctx, ObjectAddressBook, book, OpUpdated)
		return err
	})
}

// KeepUnreadableCard records that the server now has a version of a linked card
// that can't be shown. The contact and the stored card stay as they are: that
// version is the last one that says which name and addresses came from the card.
func (tx *UserTx) KeepUnreadableCard(ctx context.Context, id ulid.ULID, etag string) error {
	tx.noteGroups()
	if !utf8.ValidString(etag) {
		etag = ""
	}
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.address_book_cards SET etag = $3, read_only = true, updated_at = now()
		 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String(), etag); err != nil {
		return fmt.Errorf("store: keep an unreadable card: %w", err)
	}
	return nil
}

// SetAddressBookAccountState records what a sync found out about an account. It
// changes nothing when the user signed in again meanwhile: used is the sealed
// password the sync had, and its failure says nothing about a newer one.
func (tx *UserTx) SetAddressBookAccountState(ctx context.Context, id ulid.ULID, used []byte, state, detail string) error {
	return tx.inSavepoint(ctx, func() error {
		tag, err := tx.tx.Exec(ctx, `
			UPDATE app.address_book_accounts SET state = $4, state_detail = $5, checked_at = now()
			 WHERE user_id = $1 AND id = $2 AND credentials_ct = $3 AND (state, state_detail) IS DISTINCT FROM ($4, $5)`,
			tx.userID.String(), id.String(), used, state, detail)
		if err != nil {
			return fmt.Errorf("store: set address book account state: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		_, err = tx.AppendChange(ctx, ObjectAddressBookAccount, id, OpUpdated)
		return err
	})
}

const (
	addressBookIdle = "idle"
	// mayRemove is state_detail between the user's yes and the sync that acts on it.
	mayRemove = "may remove %d"
)

// AllowAddressBookRemovals is the user's answer for a paused address book: the
// next sync may remove as many cards as they were shown, and pauses again at more.
// With missing 0 it may remove none, and only looks again. It reports false when
// the book is not paused over that number.
func (tx *UserTx) AllowAddressBookRemovals(ctx context.Context, book ulid.ULID, missing int) (ok bool, err error) {
	err = tx.inSavepoint(ctx, func() error {
		tag, err := tx.tx.Exec(ctx, `
			UPDATE app.address_books SET state = 'idle', state_detail = $4
			 WHERE user_id = $1 AND id = $2 AND state = 'paused' AND ($3 = '0' OR state_detail LIKE $3 || ' of %')`,
			tx.userID.String(), book.String(), strconv.Itoa(missing), fmt.Sprintf(mayRemove, missing))
		if err != nil {
			return fmt.Errorf("store: allow address book removals: %w", err)
		}
		if ok = tag.RowsAffected() > 0; !ok {
			return nil
		}
		_, err = tx.AppendChange(ctx, ObjectAddressBook, book, OpUpdated)
		return err
	})
	return ok && err == nil, err
}
