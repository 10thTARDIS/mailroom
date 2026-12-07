// SPDX-License-Identifier: AGPL-3.0-only

package attachtext

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/officetext"
	"mailroom/internal/store"
)

// FormatCounts is one format's tally. Counts only: the report names formats and
// numbers and never a file name or a word of text.
type FormatCounts struct {
	// Format is "docx", "xlsx", "pptx", "odt", "ods", "odp", or one of the three
	// groups the claims alone refuse: "macro-enabled", "older binary format",
	// "mismatched type".
	Format    string
	Eligible  int64 // attachments that name this format
	Extracted int64
	Refused   int64
	Pending   int64
	Failed    int64
}

// Status is the read-only picture behind `mailroom-admin attachment-text-report`
// and Settings' progress line.
type Status struct {
	Enabled bool
	// Candidates is every attachment whose declared type or name says it is an
	// Office or OpenDocument file (including the ones refused on their claims).
	Candidates int64
	// Searched is the candidates visited so far (extracted, refused or failed),
	// the numerator of "N of M attachments searched so far".
	Searched  int64
	Extracted int64
	Refused   int64
	Failed    int64
	Pending   int64
	// RefusedByReason is the refused count per reason code.
	RefusedByReason map[string]int64
	ByFormat        []FormatCounts

	// PendingMessages is how many messages still have something to visit.
	PendingMessages int64
	// NewestPending is the received time of the newest message still waiting: the
	// backfill goes newest first, so everything newer than this is done.
	NewestPending *time.Time
	// ClippedByIndex is how many extracted attachments the index takes only in
	// part (their text exceeds the per-attachment cap).
	ClippedByIndex int64
	// BackfillQueued reports whether the backfill job is outstanding.
	BackfillQueued bool
	// PerMinute is the backfill's rate in messages per minute, and
	// EstimatedMinutes the time left at that rate (0 when nothing is pending).
	PerMinute        int
	EstimatedMinutes int64
}

// formatOf names the group an attachment's claims put it in.
func formatOf(contentType, ext string) (string, bool) {
	f, reason, ok := officetext.Candidate(contentType, "x."+ext)
	if !ok {
		return "", false
	}
	if f != "" {
		return string(f), true
	}
	switch reason {
	case officetext.ReasonMacroEnabled:
		return "macro-enabled", true
	case officetext.ReasonLegacyFormat:
		return "older binary format", true
	}
	return "mismatched type", true
}

// ReadStatus measures one user's extraction state under RLS. It reads
// app.attachments and app.jobs only; it opens no document and no mail blob.
func ReadStatus(ctx context.Context, st *store.Store, userID ulid.ULID, perMinute int) (Status, error) {
	if perMinute <= 0 {
		perMinute = DefaultPerMinute
	}
	var c store.TextCensus
	if err := st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		c, e = tx.TextCensus(ctx)
		return e
	}); err != nil {
		return Status{}, err
	}
	return statusFrom(c, perMinute), nil
}

func statusFrom(c store.TextCensus, perMinute int) Status {
	s := Status{
		Enabled: c.Enabled, RefusedByReason: map[string]int64{},
		PendingMessages: c.PendingMessages, NewestPending: c.NewestPending,
		BackfillQueued: c.BackfillQueued, PerMinute: perMinute, ClippedByIndex: c.ClippedByIndex,
	}
	by := map[string]*FormatCounts{}
	for _, r := range c.Rows {
		format, ok := formatOf(r.ContentType, r.Ext)
		if !ok {
			continue // the SQL pre-filter over-includes; the extractor's own reading has the last word
		}
		f := by[format]
		if f == nil {
			f = &FormatCounts{Format: format}
			by[format] = f
		}
		f.Eligible += r.N
		s.Candidates += r.N
		switch r.State {
		case store.TextExtracted:
			f.Extracted += r.N
			s.Extracted += r.N
			s.Searched += r.N
		case store.TextRefused:
			f.Refused += r.N
			s.Refused += r.N
			s.Searched += r.N
			s.RefusedByReason[r.Reason] += r.N
		case store.TextFailed:
			f.Failed += r.N
			s.Failed += r.N
			s.Searched += r.N
		default:
			f.Pending += r.N
			s.Pending += r.N
		}
	}
	for _, f := range by {
		s.ByFormat = append(s.ByFormat, *f)
	}
	sort.Slice(s.ByFormat, func(i, j int) bool { return strings.Compare(s.ByFormat[i].Format, s.ByFormat[j].Format) < 0 })
	if s.PendingMessages > 0 {
		s.EstimatedMinutes = (s.PendingMessages + int64(perMinute) - 1) / int64(perMinute)
	}
	return s
}
