// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
)

// FilingSet reads every label of an area's own on the user's mail, for the reports that
// measure filing (internal/filingeval). Read-only. filingeval.NewSet keeps the user's
// and counts the rest, so the rule "only the user teaches" is in one place.
//
// The same mail as learned placement's evidence (ADR-032 section 1): nothing in Trash,
// no drafts. "Arrived" is when Mailroom got the message, as in placement-measure.
func (tx *UserTx) FilingSet(ctx context.Context) (filingeval.Set, map[ulid.ULID]string, error) {
	raw, names, err := tx.AreaFilings(ctx)
	if err != nil {
		return filingeval.Set{}, nil, err
	}
	return filingeval.NewSet(raw), names, nil
}

// AreaFilings is FilingSet before anything is left out: every filing, whoever made it,
// and the names of the areas.
func (tx *UserTx) AreaFilings(ctx context.Context) ([]filingeval.Filing, map[ulid.ULID]string, error) {
	fail := func(err error) ([]filingeval.Filing, map[ulid.ULID]string, error) {
		return nil, nil, fmt.Errorf("store: filing set: %w", err)
	}
	names, _, _, err := tx.measureAreas(ctx)
	if err != nil {
		return fail(err)
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT m.id, COALESCE(m.thread_id, ''), COALESCE(lower(btrim(m.from_address::text)), ''),
		       a.id, ml.applied_by, ml.created_at, m.created_at
		  FROM app.message_labels ml
		  JOIN app.areas a ON a.user_id = ml.user_id AND a.label_id = ml.label_id
		  JOIN app.messages m ON m.user_id = ml.user_id AND m.id = ml.message_id
		 WHERE ml.user_id = $1 AND m.trashed_at IS NULL AND NOT m.is_draft`, tx.userID.String())
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	var raw []filingeval.Filing
	for rows.Next() {
		var f filingeval.Filing
		var message, thread, area string
		var at, arrived time.Time
		if err := rows.Scan(&message, &thread, &f.Sender, &area, &f.By, &at, &arrived); err != nil {
			return fail(err)
		}
		for _, id := range []struct {
			to   *ulid.ULID
			from string
		}{{&f.Message, message}, {&f.Thread, thread}, {&f.Area, area}} {
			if id.from = strings.TrimSpace(id.from); id.from == "" {
				continue
			}
			if *id.to, err = ulid.Parse(id.from); err != nil {
				return fail(err)
			}
		}
		f.At, f.Arrived = at, arrived
		raw = append(raw, f)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return raw, names, nil
}

// CleanAttachmentTypes returns the content types of the attachments of messages, without
// those a virus scan did not find clean: a report may not look at anything of these.
func (tx *UserTx) CleanAttachmentTypes(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID][]string, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT message_id, lower(content_type) FROM app.attachments
		 WHERE user_id = $1 AND message_id = ANY($2) AND scan_status = 'clean'
		 ORDER BY message_id, part_path`, tx.userID.String(), ulidStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("store: clean attachment types: %w", err)
	}
	defer rows.Close()
	out := map[ulid.ULID][]string{}
	for rows.Next() {
		var message, contentType string
		if err := rows.Scan(&message, &contentType); err != nil {
			return nil, fmt.Errorf("store: clean attachment types: %w", err)
		}
		id, err := ulid.Parse(message)
		if err != nil {
			return nil, fmt.Errorf("store: clean attachment types: %w", err)
		}
		out[id] = append(out[id], contentType)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: clean attachment types: %w", err)
	}
	return out, nil
}
