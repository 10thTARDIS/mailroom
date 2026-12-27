// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/photo"
	"mailroom/internal/store"
)

// CONTACT PHOTOS (#343, ADR-072). What is served is always a JPEG that Mailroom made
// itself: the picture that came in, from a card or from the user, is decoded once
// and never leaves again.

// photoBlobPrefix starts the blobId of a photo; its id follows. A photo is not a
// file in the blob store, and its blobId names nothing else.
const photoBlobPrefix = "photo-"

// maxPhotosPerSet bounds one call: each picture can take seconds to read.
const maxPhotosPerSet = 10

func contactPhotoObject(p *store.ContactPhoto) any {
	if p == nil {
		return nil
	}
	source := "addressBook"
	if p.Own {
		source = "mailroom"
	}
	return map[string]any{"blobId": photoBlobPrefix + p.ID.String(), "source": source}
}

// servePhoto answers the download route for a photo. An API key gets none: a face is
// not needed to sort mail.
func (a *API) servePhoto(w http.ResponseWriter, r *http.Request, userID ulid.ULID, name string) {
	id, err := ulid.ParseStrict(name)
	if err != nil || principalFrom(r.Context()) != nil || a.addressBooks == nil {
		blobNotFound(w)
		return
	}
	var ct []byte
	found := false
	if err := a.store.UserTx(r.Context(), userID, func(tx *store.UserTx) (err error) {
		ct, found, err = tx.ReadPhoto(r.Context(), id)
		return err
	}); err != nil {
		http.Error(w, "cannot read the photo", http.StatusInternalServerError)
		return
	}
	if !found {
		blobNotFound(w)
		return
	}
	jpeg, err := a.addressBooks.OpenPhoto(r.Context(), userID, id, ct)
	if err != nil {
		http.Error(w, "cannot read the photo", http.StatusInternalServerError)
		return
	}
	writeBlobHeaders(w, "image/jpeg", downloadName(r, "photo.jpg"), int64(len(jpeg)), "")
	// Another picture has another id.
	w.Header().Set("Cache-Control", immutableCacheControl)
	_, _ = w.Write(jpeg) //nolint:gosec // a JPEG of our own making, served as one with nosniff
}

// photoPatch is the photo property of one create or update.
type photoPatch struct {
	photo  *store.SealedPhoto // nil: none
	digest string
	upload []byte // the content hash of the upload it was made from
	refuse *SetError
}

// contactPhotos reads the photos that a Contact/set names, before its transaction
// begins. Its keys are those of the create and update maps, each with a letter in
// front.
func (a *API) contactPhotos(ctx context.Context, userID ulid.ULID, args emailSetArgs) (map[string]photoPatch, *MethodError) {
	out := map[string]photoPatch{}
	for kind, m := range map[string]map[string]json.RawMessage{"c": args.Create, "u": args.Update} {
		for id, raw := range m {
			var in struct {
				Photo json.RawMessage `json:"photo"`
			}
			// Another shape is refused where the patch is read.
			if json.Unmarshal(raw, &in) != nil || in.Photo == nil {
				continue
			}
			refused := func(typ, why string) {
				out[kind+id] = photoPatch{refuse: &SetError{Type: typ, Description: why, Properties: []string{"photo"}}}
			}
			if principalFrom(ctx) != nil {
				refused(setForbidden, "photo is set by a person, not an API key")
				continue
			}
			var blobID *string
			if json.Unmarshal(in.Photo, &blobID) != nil {
				refused(setInvalidProps, "photo is the blobId of an upload, or null")
				continue
			}
			if blobID == nil {
				out[kind+id] = photoPatch{}
				continue
			}
			if len(out) >= maxPhotosPerSet {
				refused(setInvalidProps, fmt.Sprintf("one call can set at most %d photos", maxPhotosPerSet))
				continue
			}
			p, err := a.readUploadedPhoto(ctx, userID, *blobID)
			switch {
			case errors.Is(err, photo.ErrTooLarge):
				refused(setInvalidProps, fmt.Sprintf("the picture is too large: at most %d MB and %d megapixels, or half as many pixels in a progressive JPEG", photo.MaxBytes>>20, photo.MaxPixels/1_000_000))
			case errors.Is(err, photo.ErrNotPhoto):
				refused(setInvalidProps, "the upload is not a JPEG, PNG or GIF picture")
			case errors.Is(err, errNoUpload):
				refused(setInvalidProps, "photo names no upload of this account")
			case err != nil:
				return nil, &MethodError{Type: errServerFail, Description: err.Error()}
			default:
				out[kind+id] = p
			}
		}
	}
	return out, nil
}

var errNoUpload = errors.New("api: no such upload")

func (a *API) readUploadedPhoto(ctx context.Context, userID ulid.ULID, blobID string) (p photoPatch, err error) {
	ref, err := parseBlobID(blobID)
	if err != nil || ref.part != "" || a.blobs == nil || a.addressBooks == nil {
		return p, errNoUpload
	}
	size := int64(0)
	found := false
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		size, found, err = tx.UploadSize(ctx, ref.hash)
		return err
	}); err != nil {
		return p, err
	}
	switch {
	case !found:
		return p, errNoUpload
	case size > photo.MaxBytes:
		return p, photo.ErrTooLarge
	}
	raw, err := a.blobs.ReadRaw(ctx, userID, ref.hash)
	if err != nil {
		return p, err
	}
	p.upload = ref.hash
	p.photo, p.digest, err = a.addressBooks.PreparePhoto(ctx, userID, raw)
	if errors.Is(err, photo.ErrNotPhoto) || errors.Is(err, photo.ErrTooLarge) {
		// It was sent to be a photo, and nothing else will take it away.
		if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error { return a.dropUpload(ctx, tx, ref.hash) }); err != nil {
			return p, err
		}
	}
	return p, err
}

func (a *API) dropUpload(ctx context.Context, tx *store.UserTx, hash []byte) error {
	gone, err := tx.ReclaimUpload(ctx, hash)
	if err != nil {
		return err
	}
	return a.reclaimBlobFiles(ctx, tx.UserID(), gone)
}

// setPhoto writes one. The upload goes: it can say where the picture was taken, and
// nothing needs it any more.
func (a *API) setPhoto(ctx context.Context, tx *store.UserTx, contact ulid.ULID, p photoPatch) error {
	if err := tx.SetContactPhoto(ctx, contact, p.photo, p.digest); err != nil {
		return err
	}
	if p.upload == nil {
		return nil
	}
	return a.dropUpload(ctx, tx, p.upload)
}

func photoBlobID(s string) (id string, ok bool) { return strings.CutPrefix(s, photoBlobPrefix) }
