// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// DELETED CARDS (#341, ADR-066 section 4), kept for 30 days so that they can be put
// back: those deleted on a phone and those deleted from Mailroom.

// ErrCantPutBack: the card isn't kept any more or is on its way back, or its
// address book can't take it.
var ErrCantPutBack = errors.New("store: the card can't be put back")

// RemovedCard is a card that was deleted on its server.
type RemovedCard struct {
	ID        ulid.ULID
	Book      ulid.ULID
	RawCT     []byte
	RemovedAt time.Time
	// CanPutBack: its address book syncs and can be written to. OnItsWay: the user
	// asked for it.
	CanPutBack, OnItsWay bool
}

// cardReturning is whether the deleted card c is to be put back.
const cardReturning = `EXISTS (SELECT 1 FROM app.contact_intents x WHERE x.user_id = c.user_id AND x.card_id = c.id
	AND x.op = 'create' AND x.state IN ('pending', 'inflight'))`

const removedCards = `
	SELECT c.id, c.book_id, c.raw_ct, c.removed_at, b.sync_enabled AND NOT b.read_only,
	       ` + cardReturning + `
	  FROM app.address_book_cards c JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
	 WHERE c.user_id = $1 AND c.state = 'removed'`

func (tx *UserTx) scanRemovedCard(r interface{ Scan(...any) error }) (c RemovedCard, err error) {
	var id, book string
	if err = r.Scan(&id, &book, &c.RawCT, &c.RemovedAt, &c.CanPutBack, &c.OnItsWay); err != nil {
		return c, err
	}
	c.CanPutBack = c.CanPutBack && !c.OnItsWay && !tx.writebackDisabled
	if c.ID, err = ulid.Parse(id); err == nil {
		c.Book, err = ulid.Parse(book)
	}
	return c, err
}

// RemovedCards are the cards deleted last, and how many there are in all.
func (tx *UserTx) RemovedCards(ctx context.Context, limit int) (out []RemovedCard, total int, err error) {
	if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.address_book_cards WHERE user_id = $1 AND state = 'removed'`,
		tx.userID.String()).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count deleted cards: %w", err)
	}
	rows, err := tx.tx.Query(ctx, removedCards+` ORDER BY c.removed_at DESC, c.id LIMIT $2`, tx.userID.String(), limit)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list deleted cards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		c, err := tx.scanRemovedCard(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("store: list deleted cards: %w", err)
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// ReadRemovedCard reads one, and false when it isn't kept any more.
func (tx *UserTx) ReadRemovedCard(ctx context.Context, id ulid.ULID) (RemovedCard, bool, error) {
	c, err := tx.scanRemovedCard(tx.tx.QueryRow(ctx, removedCards+` AND c.id = $2`, tx.userID.String(), id.String()))
	if isNoRows(err) {
		return c, false, nil
	}
	if err != nil {
		return c, false, fmt.Errorf("store: read a deleted card: %w", err)
	}
	return c, true, nil
}

// PutBackCard queues a deleted card to be written to its server again as it was.
// It goes back to the contact it was linked to, unless that is gone or has another
// card there by now: then it is matched as a new card is.
func (tx *UserTx) PutBackCard(ctx context.Context, id ulid.ULID) error {
	return tx.inSavepoint(ctx, func() error {
		var from *string
		err := tx.tx.QueryRow(ctx, `SELECT removed_from FROM app.address_book_cards WHERE user_id = $1 AND id = $2 AND state = 'removed'`,
			tx.userID.String(), id.String()).Scan(&from)
		if isNoRows(err) {
			return ErrCantPutBack
		}
		if err != nil {
			return fmt.Errorf("store: read a deleted card: %w", err)
		}
		var contact *ulid.ULID
		if from != nil {
			c, err := ulid.Parse(*from)
			if err != nil {
				return fmt.Errorf("store: parse contact id %q: %w", *from, err)
			}
			switch _, err := tx.lockLiveContacts(ctx, c); {
			case err == nil:
				contact = &c
			case !errors.Is(err, ErrContactNotFound):
				return err
			}
		}
		// Held, so that asking twice queues one.
		if _, err := tx.tx.Exec(ctx, `SELECT 1 FROM app.address_book_cards WHERE user_id = $1 AND id = $2 FOR NO KEY UPDATE`,
			tx.userID.String(), id.String()); err != nil {
			return fmt.Errorf("store: lock a deleted card: %w", err)
		}
		c, found, err := tx.ReadRemovedCard(ctx, id)
		if err != nil {
			return err
		}
		if !found || !c.CanPutBack {
			return ErrCantPutBack
		}
		if contact != nil {
			cs, err := tx.GetContacts(ctx, []ulid.ULID{*contact})
			if err != nil {
				return err
			}
			for _, k := range cs[0].Cards {
				if k.Book == c.Book {
					contact = nil
					break
				}
			}
		}
		// This try replaces one that failed.
		if _, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_intents WHERE user_id = $1 AND card_id = $2 AND op = 'create' AND state = 'dead'`,
			tx.userID.String(), id.String()); err != nil {
			return fmt.Errorf("store: drop a failed try: %w", err)
		}
		var who *string
		if contact != nil {
			s := contact.String()
			who = &s
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.contact_intents (id, user_id, book_id, card_id, contact_id, op, idempotency_key)
			VALUES ($1::app.ulid, $2, $3, $4, $5, 'create', $1::text)`,
			NewULID().String(), tx.userID.String(), c.Book.String(), id.String(), who); err != nil {
			return fmt.Errorf("store: queue a card to put back: %w", err)
		}
		if contact == nil {
			return nil
		}
		_, err = tx.AppendChange(ctx, ObjectContact, *contact, OpUpdated)
		return err
	})
}

// ForgetRemovedCard drops the kept copy, with the request to put it back.
func (tx *UserTx) ForgetRemovedCard(ctx context.Context, id ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.address_book_cards WHERE user_id = $1 AND id = $2 AND state = 'removed'`,
		tx.userID.String(), id.String()); err != nil {
		return fmt.Errorf("store: forget a deleted card: %w", err)
	}
	return nil
}
