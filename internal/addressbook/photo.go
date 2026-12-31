// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/onboarding"
	"mailroom/internal/photo"
	"mailroom/internal/store"
)

const photoInfoV1 = "mailroom-contact-photo-v1"

// PhotoSchemeV1 is the scheme recorded in contact_photos.dek.
var PhotoSchemeV1 = onboarding.SchemeULID("photo-v1")

// linkedPhoto stands for the digest of a photo the card only has an address of.
const linkedPhoto = "link"

func photoDigest(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// withPicture reads the card's photo, which Read leaves alone: that takes time, so it
// is done before a transaction begins. A photo that can't be read is none, and the
// card keeps it.
func (c ReadCard) withPicture(ctx context.Context, user ulid.ULID) (ReadCard, error) {
	if len(c.photoData) == 0 {
		return c, nil
	}
	jpeg, err := photo.Clean(ctx, user.String(), c.photoData)
	if err != nil && ctx.Err() != nil {
		return c, ctx.Err()
	}
	c.photoData = nil // the card has it, and a batch holds many
	if c.picture = jpeg; err != nil {
		c.LeftOut++
	}
	return c, nil
}

// sealedPhoto is the card's photo to store, or nil for none.
func (c ReadCard) sealedPhoto(master []byte, userID ulid.ULID) (*store.SealedPhoto, error) {
	if c.Photo == linkedPhoto {
		return &store.SealedPhoto{ID: store.NewULID()}, nil
	}
	if c.picture == nil {
		return nil, nil
	}
	return sealPhoto(master, userID, c.picture)
}

func sealPhoto(master []byte, userID ulid.ULID, jpeg []byte) (*store.SealedPhoto, error) {
	p := &store.SealedPhoto{ID: store.NewULID(), DEK: PhotoSchemeV1}
	var err error
	p.CT, err = seal(master, photoInfoV1, userID, p.ID, jpeg)
	return p, err
}

// PreparePhoto makes a picture the user chose ready for store.SetContactPhoto. The
// error is one of internal/photo's when it can't be used.
func (c *Connector) PreparePhoto(ctx context.Context, userID ulid.ULID, raw []byte) (*store.SealedPhoto, string, error) {
	jpeg, err := photo.Clean(ctx, userID.String(), raw)
	if err != nil {
		return nil, "", err
	}
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	p, err := sealPhoto(master, userID, jpeg)
	return p, photoDigest(jpeg), err
}

// OpenPhoto returns a contact's photo, a JPEG of our own making.
func (c *Connector) OpenPhoto(ctx context.Context, userID, id ulid.ULID, ct []byte) ([]byte, error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	return OpenPhoto(master, userID, id, ct)
}

// OpenPhoto opens a photo with the master key.
func OpenPhoto(master []byte, userID, id ulid.ULID, ct []byte) ([]byte, error) {
	return open(master, photoInfoV1, userID, id, ct)
}

// ownPhoto is the photo chosen in Mailroom for a contact, if it is still the picture
// with this digest. With "" it is the one the contact shows.
func ownPhoto(ctx context.Context, tx *store.UserTx, master []byte, userID, contact ulid.ULID, digest string) ([]byte, error) {
	p, err := tx.OwnPhoto(ctx, contact)
	if err != nil || p == nil || p.CT == nil || p.Lost && digest == "" {
		return nil, err
	}
	jpeg, err := open(master, photoInfoV1, userID, p.ID, p.CT)
	if err != nil || digest != "" && photoDigest(jpeg) != digest {
		return nil, err
	}
	return jpeg, nil
}

// photoEdits is what the edits do to a card's photo: want is the last picture's
// digest, and seen are those the card may have by now, stored included. at is the
// last edit about it, or -1.
func photoEdits(stored string, edits []store.CardEdit) (want string, seen []string, at int) {
	at = -1
	seen = []string{stored}
	for i, e := range edits {
		if p := e.Fields.Photo; p != nil {
			if at >= 0 {
				seen = append(seen, want)
			}
			want, at = p.Now, i
		}
	}
	return want, seen, at
}

func isBadPhoto(err error) bool {
	return errors.Is(err, photo.ErrNotPhoto) || errors.Is(err, photo.ErrTooLarge)
}
