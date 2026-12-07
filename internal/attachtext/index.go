// SPDX-License-Identifier: AGPL-3.0-only

package attachtext

import (
	"context"
	"log/slog"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/search"
	"mailroom/internal/store"
)

// IndexSource is the search indexer's view of the extracted text: it reads the
// sealed rows under RLS (so it can only ever return the indexed user's own) and
// opens them with the user's mail key. It satisfies search.AttachmentTexts.
type IndexSource struct {
	st  *store.Store
	dek DEKFunc
	log *slog.Logger
}

// NewIndexSource binds the store and the key resolver.
func NewIndexSource(st *store.Store, dek DEKFunc, log *slog.Logger) *IndexSource {
	if log == nil {
		log = slog.Default()
	}
	return &IndexSource{st: st, dek: dek, log: log}
}

var _ search.AttachmentTexts = (*IndexSource)(nil)

// Texts returns, per message, its attachments' texts joined by a blank line, each
// clipped to search.MaxAttachmentTextBytes. A row that will not open (a key
// problem, a tampered row) is skipped and counted in the log, never fatal: one
// bad row must not wedge a user's whole index, and the document is rebuilt the
// next time its text changes.
func (s *IndexSource) Texts(ctx context.Context, userID ulid.ULID, messageIDs []ulid.ULID) (map[ulid.ULID]string, error) {
	var rows []store.SealedText
	if err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		rows, e = tx.AttachmentTexts(ctx, messageIDs)
		return e
	}); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	dek, err := s.dek(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer crypto.Zero(dek)

	parts := map[ulid.ULID][]string{}
	skipped := 0
	for _, r := range rows {
		text, err := Open(dek, userID, r.AttachmentID, r.Sealed)
		if err != nil {
			skipped++
			continue
		}
		if len(text) > search.MaxAttachmentTextBytes {
			text = text[:search.MaxAttachmentTextBytes]
			// Do not leave half a rune on the end.
			text = strings.ToValidUTF8(text, "")
		}
		parts[r.MessageID] = append(parts[r.MessageID], text)
	}
	if skipped > 0 {
		s.log.Warn("attachment text: stored texts that could not be opened were left out of the index",
			"user_id", userID.String(), "rows", skipped)
	}
	out := make(map[ulid.ULID]string, len(parts))
	for id, ps := range parts {
		out[id] = strings.Join(ps, "\n\n")
	}
	return out, nil
}
