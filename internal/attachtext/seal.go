// SPDX-License-Identifier: AGPL-3.0-only

package attachtext

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
)

// WHERE THE EXTRACTED TEXT LIVES, AND WHY IT IS SEALED (ADR-058 §9).
//
// The text is stored in app.attachment_text as an XChaCha20-Poly1305 envelope
// under the user's own mail key, with the user and attachment ids as associated
// data, so a row cannot be replayed under another attachment or another user. A
// document's words are mail content like the body and are protected like it:
// the database never holds them in the clear. (The search index does, and says
// so; ADR-006 and the search package doc require its volume to be encrypted.)
//
// The text is compressed first. Ciphertext does not compress, and Postgres
// stores a megabyte-class bytea out of line; extracted prose and spreadsheet
// text shrink by about four times, and the cost is paid once per document.

// maxOpenedBytes bounds what Open will inflate: the extractor's cap of 1,000,000
// characters is at most four million bytes of UTF-8, so a sealed text that
// inflates past this is not one we wrote.
const maxOpenedBytes = 4_100_000

func aad(userID, attachmentID ulid.ULID) []byte {
	out := make([]byte, 0, 32)
	out = append(out, userID[:]...)
	return append(out, attachmentID[:]...)
}

// Hash is the SHA-256 of the extracted text: the value written to
// app.attachments.extracted_text_hash.
func Hash(text string) []byte {
	h := sha256.Sum256([]byte(text))
	return h[:]
}

// Seal compresses and seals text under dek for one attachment.
func Seal(dek []byte, userID, attachmentID ulid.ULID, text string) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return nil, fmt.Errorf("attachtext: compress: %w", err)
	}
	if _, err := io.WriteString(zw, text); err != nil {
		return nil, fmt.Errorf("attachtext: compress: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("attachtext: compress: %w", err)
	}
	sealed, err := crypto.Seal(dek, nil, buf.Bytes(), aad(userID, attachmentID))
	if err != nil {
		return nil, fmt.Errorf("attachtext: seal: %w", err)
	}
	return sealed, nil
}

// Open reverses Seal. A wrong key, a wrong attachment or user, a tampered row
// or an implausibly large inflation fails and returns no text.
func Open(dek []byte, userID, attachmentID ulid.ULID, sealed []byte) (string, error) {
	pt, err := crypto.Open(dek, sealed, aad(userID, attachmentID))
	if err != nil {
		return "", fmt.Errorf("attachtext: open: %w", err)
	}
	defer crypto.Zero(pt)
	zr := flate.NewReader(bytes.NewReader(pt))
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, maxOpenedBytes+1))
	if err != nil {
		return "", fmt.Errorf("attachtext: inflate: %w", err)
	}
	if len(out) > maxOpenedBytes {
		return "", errors.New("attachtext: stored text is larger than the extractor can produce")
	}
	return string(out), nil
}
