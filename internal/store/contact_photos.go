// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// CONTACT PHOTOS (#343, ADR-072). A photo belongs to a card, or to a contact: that
// is one the user chose in Mailroom. Which one a contact shows is worked out here
// when it is read, so linking, merging and deleting cards have no photo to move.

// ContactPhoto is the photo a contact shows.
type ContactPhoto struct {
	ID ulid.ULID
	// Own: chosen in Mailroom. Else it is a card's.
	Own bool
}

// SealedPhoto is a photo to store. ID is chosen by the caller, because it is sealed
// to it. CT is nil for a card that only has an address of one, and for a contact
// that is to show none.
type SealedPhoto struct {
	ID  ulid.ULID
	CT  []byte
	DEK ulid.ULID
	// Lost is for OwnPhoto: it waits to be applied again, and does not show.
	Lost bool
}

// PhotoEdit is a photo chosen or removed in Mailroom. Now tells the picture: it is
// the digest of its bytes, or "" for none.
type PhotoEdit struct {
	Now string `json:"now"`
}

// shownPhotos are the photos of the contacts $2, for each the one it shows first: the
// contact's own, which may be none; one of a contact merged into it; its cards', the
// one linked first in front. Addresses of photos come last.
const shownPhotos = `
	SELECT COALESCE(c.merged_into, c.id)::text AS who, p.id::text AS photo, p.ct IS NOT NULL AS has, false AS link, true AS own,
	       CASE WHEN c.merged_into IS NULL THEN 0 ELSE 1 END AS place, c.id::text AS then_by, NULL::timestamptz AS linked, false AS fixed
	  FROM app.contact_photos p JOIN app.contacts c ON c.user_id = p.user_id AND c.id = p.contact_id
	 WHERE p.user_id = $1 AND NOT p.lost AND COALESCE(c.merged_into, c.id) = ANY($2) AND (c.merged_into IS NULL OR p.ct IS NOT NULL)
	UNION ALL
	SELECT k.contact_id::text, p.id::text, p.ct IS NOT NULL, p.is_link, false,
	       CASE WHEN p.is_link THEN 3 ELSE 2 END, k.id::text, k.linked_at, k.read_only OR b.read_only
	  FROM app.contact_photos p
	  JOIN app.address_book_cards k ON k.user_id = p.user_id AND k.id = p.card_id
	  JOIN app.address_books b ON b.user_id = k.user_id AND b.id = k.book_id
	 WHERE p.user_id = $1 AND k.contact_id = ANY($2)
	 ORDER BY who, place, linked, then_by`

// attachContactPhotos fills in Photo and PhotoIsLink on each contact.
func (tx *UserTx) attachContactPhotos(ctx context.Context, cs []Contact) error {
	if len(cs) == 0 {
		return nil
	}
	at := map[string]int{}
	ids := make([]string, len(cs))
	for i := range cs {
		ids[i] = cs[i].ID.String()
		at[ids[i]] = i
	}
	rows, err := tx.tx.Query(ctx, `SELECT DISTINCT ON (who) who, photo, has, link, own FROM (`+shownPhotos+`) s ORDER BY who, place, linked, then_by`,
		tx.userID.String(), ids)
	if err != nil {
		return fmt.Errorf("store: read contact photos: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var who, id string
		var has, link, own bool
		if err := rows.Scan(&who, &id, &has, &link, &own); err != nil {
			return fmt.Errorf("store: read contact photos: %w", err)
		}
		c := &cs[at[who]]
		if c.PhotoIsLink = link; !has {
			continue
		}
		c.Photo = &ContactPhoto{Own: own}
		if c.Photo.ID, err = ulid.Parse(id); err != nil {
			return fmt.Errorf("store: parse photo id %q: %w", id, err)
		}
	}
	return rows.Err()
}

// ReadPhoto returns the sealed bytes of a photo, or found false.
func (tx *UserTx) ReadPhoto(ctx context.Context, id ulid.ULID) (ct []byte, found bool, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT ct FROM app.contact_photos WHERE user_id = $1 AND id = $2 AND ct IS NOT NULL`,
		tx.userID.String(), id.String()).Scan(&ct)
	if isNoRows(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: read a photo: %w", err)
	}
	return ct, true, nil
}

// OwnPhoto returns the photo chosen in Mailroom for a contact, one that waits to be
// applied again included. It is nil when there is none, and has no CT when the user
// chose none.
func (tx *UserTx) OwnPhoto(ctx context.Context, contact ulid.ULID) (*SealedPhoto, error) {
	// As shown: the contact's own, then those of contacts merged into it.
	var id string
	var p SealedPhoto
	err := tx.tx.QueryRow(ctx, `
		SELECT p.id, p.ct, p.lost FROM app.contact_photos p JOIN app.contacts c ON c.user_id = p.user_id AND c.id = p.contact_id
		 WHERE p.user_id = $1 AND COALESCE(c.merged_into, c.id) = $2 AND (c.merged_into IS NULL OR p.ct IS NOT NULL)
		 ORDER BY c.merged_into IS NOT NULL, c.id LIMIT 1`, tx.userID.String(), contact.String()).Scan(&id, &p.CT, &p.Lost)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read a contact's own photo: %w", err)
	}
	if p.ID, err = ulid.Parse(id); err != nil {
		return nil, fmt.Errorf("store: parse photo id %q: %w", id, err)
	}
	return &p, nil
}

// SetContactPhoto makes p the photo the user chose for the contact, or with nil makes
// it show none. digest is that of the picture, for the cards it goes to.
func (tx *UserTx) SetContactPhoto(ctx context.Context, contact ulid.ULID, p *SealedPhoto, digest string) error {
	return tx.inSavepoint(ctx, func() error {
		if _, err := tx.lockLiveContacts(ctx, contact); err != nil {
			return err
		}
		var before string
		if err := tx.tx.QueryRow(ctx, `SELECT COALESCE((SELECT photo FROM (`+shownPhotos+`) s WHERE has OR link OR own LIMIT 1), '')`,
			tx.userID.String(), []string{contact.String()}).Scan(&before); err != nil {
			return fmt.Errorf("store: read a contact's photo: %w", err)
		}
		if _, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_photos WHERE user_id = $1 AND contact_id = $2`,
			tx.userID.String(), contact.String()); err != nil {
			return fmt.Errorf("store: replace a contact's photo: %w", err)
		}
		if p == nil {
			if before == "" {
				return nil
			}
			// Only when something else would show in its place.
			if _, err := tx.tx.Exec(ctx, `
				INSERT INTO app.contact_photos (id, user_id, contact_id)
				SELECT $3, $1::text::app.ulid, ($2::text[])[1] WHERE EXISTS (SELECT 1 FROM (`+shownPhotos+`) s)`,
				tx.userID.String(), []string{contact.String()}, NewULID().String()); err != nil {
				return fmt.Errorf("store: remove a contact's photo: %w", err)
			}
		} else if _, err := tx.tx.Exec(ctx, `INSERT INTO app.contact_photos (id, user_id, contact_id, ct, dek) VALUES ($1, $2, $3, $4, $5)`,
			p.ID.String(), tx.userID.String(), contact.String(), p.CT, p.DEK.String()); err != nil {
			return fmt.Errorf("store: store a contact's photo: %w", err)
		}
		cards, err := tx.writableCards(ctx, contact)
		if err != nil {
			return err
		}
		who := contact.String()
		for _, c := range cards {
			if err := tx.insertCardEdit(ctx, c.book, c.card, &who, CardFields{Photo: &PhotoEdit{Now: digest}}); err != nil {
				return err
			}
		}
		_, err = tx.AppendChange(ctx, ObjectContact, contact, OpUpdated)
		return err
	})
}

// QueuePhotoEdit sends a contact's photo to one card: one chosen while the card was
// being made.
func (tx *UserTx) QueuePhotoEdit(ctx context.Context, book, card, contact ulid.ULID, digest string) error {
	who := contact.String()
	return tx.insertCardEdit(ctx, book.String(), card.String(), &who, CardFields{Photo: &PhotoEdit{Now: digest}})
}

// SettleContactPhoto is called when a photo chosen in Mailroom reached a card, or
// with lost when the card's stands. Once no card waits for it, the card's is the
// contact's photo, so that a newer one from there shows. Where a card that can't be
// changed would show instead of the user's choice, that stays.
func (tx *UserTx) SettleContactPhoto(ctx context.Context, contact ulid.ULID, lost bool) error {
	const own = `user_id = $1 AND contact_id IN (SELECT id FROM app.contacts WHERE user_id = $1 AND COALESCE(merged_into, id) = $2) AND NOT lost`
	sql := `UPDATE app.contact_photos SET lost = true WHERE ` + own
	args := []any{tx.userID.String(), contact.String()}
	if !lost {
		sql = `
			WITH waiting AS (SELECT 1 FROM app.contact_intents
			                  WHERE user_id = $1 AND contact_id = $2 AND state IN ('pending', 'inflight') AND payload ? 'photo'),
			     next AS (SELECT s.fixed FROM (` + strings.ReplaceAll(shownPhotos, "ANY($2)", "$2") + `) s WHERE NOT s.own LIMIT 1)
			DELETE FROM app.contact_photos WHERE ` + own + ` AND NOT EXISTS (SELECT 1 FROM waiting)
			   AND CASE WHEN ct IS NULL THEN NOT EXISTS (SELECT 1 FROM next) ELSE EXISTS (SELECT 1 FROM next WHERE NOT fixed) END`
	}
	tag, err := tx.tx.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("store: settle a contact's photo: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	_, err = tx.AppendChange(ctx, ObjectContact, contact, OpUpdated)
	return err
}

// RestoreOwnPhoto shows a contact's lost photo again.
func (tx *UserTx) RestoreOwnPhoto(ctx context.Context, contact ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.contact_photos SET lost = false
		 WHERE user_id = $1 AND lost AND contact_id IN (SELECT id FROM app.contacts WHERE user_id = $1 AND COALESCE(merged_into, id) = $2)`,
		tx.userID.String(), contact.String()); err != nil {
		return fmt.Errorf("store: restore a contact's photo: %w", err)
	}
	_, err := tx.AppendChange(ctx, ObjectContact, contact, OpUpdated)
	return err
}

// forgetLostPhotos drops the lost photos that no lost edit names any more. Nothing
// shows them, so no client is told.
func (tx *UserTx) forgetLostPhotos(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.contact_photos p USING app.contacts c
		 WHERE p.user_id = $1 AND p.lost AND c.user_id = p.user_id AND c.id = p.contact_id
		   AND NOT EXISTS (SELECT 1 FROM app.contact_intents i WHERE i.user_id = $1 AND i.contact_id = COALESCE(c.merged_into, c.id)
		                      AND i.state = 'dead' AND i.payload ? 'photo')`, tx.userID.String()); err != nil {
		return fmt.Errorf("store: forget lost photos: %w", err)
	}
	return nil
}

// setCardPhoto makes p the card's photo; nil is none.
func (tx *UserTx) setCardPhoto(ctx context.Context, card ulid.ULID, p *SealedPhoto) error {
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.contact_photos WHERE user_id = $1 AND card_id = $2`, tx.userID.String(), card.String()); err != nil {
		return fmt.Errorf("store: replace a card's photo: %w", err)
	}
	if p == nil {
		return nil
	}
	var dek *string
	if p.CT != nil {
		s := p.DEK.String()
		dek = &s
	}
	if _, err := tx.tx.Exec(ctx, `INSERT INTO app.contact_photos (id, user_id, card_id, is_link, ct, dek) VALUES ($1, $2, $3, $4, $5, $6)`,
		p.ID.String(), tx.userID.String(), card.String(), p.CT == nil, p.CT, dek); err != nil {
		return fmt.Errorf("store: store a card's photo: %w", err)
	}
	return nil
}

// keepPhotosHere makes the photos that go with a card, or with an account's cards,
// their contacts' own, as far as those show them. They keep their ids, which they
// are sealed to.
func (tx *UserTx) keepPhotosHere(ctx context.Context, cardOrAccount ulid.ULID) error {
	// A lost photo makes room: what it was to be sent to goes.
	const cards = `
		SELECT DISTINCT ON (k.contact_id) k.contact_id, p.id, k.id = $2 OR b.account_id = $2 AS goes
		  FROM app.contact_photos p
		  JOIN app.address_book_cards k ON k.user_id = p.user_id AND k.id = p.card_id
		  JOIN app.address_books b ON b.user_id = k.user_id AND b.id = k.book_id
		 WHERE p.user_id = $1 AND p.ct IS NOT NULL AND k.contact_id IS NOT NULL
		 ORDER BY k.contact_id, goes, k.linked_at, k.id`
	if _, err := tx.tx.Exec(ctx, `
		DELETE FROM app.contact_photos o USING (`+cards+`) g
		 WHERE o.user_id = $1 AND o.contact_id = g.contact_id AND o.lost AND g.goes`, tx.userID.String(), cardOrAccount.String()); err != nil {
		return fmt.Errorf("store: keep photos: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `
		UPDATE app.contact_photos p SET card_id = NULL, contact_id = g.contact_id
		  FROM (`+cards+`) g
		 WHERE p.user_id = $1 AND p.id = g.id AND g.goes
		   AND NOT EXISTS (SELECT 1 FROM app.contact_photos o WHERE o.user_id = $1 AND o.contact_id = g.contact_id)
		RETURNING p.contact_id`, tx.userID.String(), cardOrAccount.String())
	if err != nil {
		return fmt.Errorf("store: keep photos: %w", err)
	}
	kept, err := collectULIDs(rows)
	if err != nil {
		return fmt.Errorf("store: keep photos: %w", err)
	}
	return tx.AppendChanges(ctx, ObjectContact, kept, OpUpdated)
}

// movePhotoForSeparate gives the photo chosen for `home` to the contact made from it.
func (tx *UserTx) movePhotoForSeparate(ctx context.Context, home, to ulid.ULID) error {
	if _, err := tx.tx.Exec(ctx, `UPDATE app.contact_photos SET contact_id = $3 WHERE user_id = $1 AND contact_id = $2`,
		tx.userID.String(), home.String(), to.String()); err != nil {
		return fmt.Errorf("store: separate contact photos: %w", err)
	}
	return nil
}

// cardTarget is a card an edit can go to.
type cardTarget struct{ card, book string }

// writableCards are the cards of a contact that can be written to, the one linked
// first in front.
func (tx *UserTx) writableCards(ctx context.Context, contact ulid.ULID) ([]cardTarget, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT c.id, c.book_id FROM app.address_book_cards c
		  JOIN app.address_books b ON b.user_id = c.user_id AND b.id = c.book_id
		 WHERE c.user_id = $1 AND c.contact_id = $2 AND c.state = 'linked' AND NOT c.read_only AND NOT b.read_only
		 ORDER BY c.linked_at, c.id`, tx.userID.String(), contact.String())
	if err != nil {
		return nil, fmt.Errorf("store: read a contact's cards: %w", err)
	}
	cards, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (t cardTarget, err error) {
		return t, r.Scan(&t.card, &t.book)
	})
	if err != nil {
		return nil, fmt.Errorf("store: read a contact's cards: %w", err)
	}
	return cards, nil
}

// UploadSize returns the size of an upload that is not a message's bytes.
func (tx *UserTx) UploadSize(ctx context.Context, hash []byte) (size int64, found bool, err error) {
	err = tx.tx.QueryRow(ctx, `
		SELECT size_plain FROM app.blobs b WHERE user_id = $1 AND content_hash = $2
		   AND NOT EXISTS (SELECT 1 FROM app.messages m WHERE m.user_id = $1 AND m.content_hash = b.content_hash)`,
		tx.userID.String(), hash).Scan(&size)
	if isNoRows(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("store: read an upload: %w", err)
	}
	return size, true, nil
}

// ReclaimUpload drops an upload that nothing uses. The caller deletes the file of
// what comes back, before the transaction ends (blobreclaim.go).
func (tx *UserTx) ReclaimUpload(ctx context.Context, hash []byte) ([][]byte, error) {
	return tx.reclaimUnreferencedBlobs(ctx, [][]byte{hash})
}
