// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"mailroom/internal/attachtext"
)

// The report is counts and format names, in a fixed shape, and says plainly when
// there is nothing to do. This reads the exact text without a database.
func TestAttachmentTextReportPrintsCountsAndNoNames(t *testing.T) {
	newest := time.Date(2026, 8, 14, 9, 30, 0, 0, time.UTC)
	st := attachtext.Status{
		Enabled: true, Candidates: 120, Searched: 70, Extracted: 55, Refused: 14, Failed: 1, Pending: 50,
		RefusedByReason: map[string]int64{"quarantined": 3, "macroEnabled": 9, "tooLong": 2},
		ByFormat: []attachtext.FormatCounts{
			{Format: "docx", Eligible: 80, Extracted: 40, Refused: 5, Pending: 35},
			{Format: "macro-enabled", Eligible: 9, Refused: 9},
			{Format: "xlsx", Eligible: 31, Extracted: 15, Refused: 0, Pending: 15, Failed: 1},
		},
		ClippedByIndex: 4, PendingMessages: 42, NewestPending: &newest, BackfillQueued: true, PerMinute: 10, EstimatedMinutes: 5,
	}
	var b bytes.Buffer
	printAttachmentTextReport(&b, st)
	out := b.String()
	for _, want := range []string{
		"setting: on",
		"docx", "xlsx", "macro-enabled",
		"120         55       14       50       1",
		"macroEnabled       9",
		"searched so far:   70 of 120 attachments",
		"10 messages a minute",
		"42 messages still waiting",
		"received 2026-08-14",
		"about 5 minutes",
		"job:               queued",
		"indexed only as far as it: 4",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	// By reason, most numerous first.
	if strings.Index(out, "macroEnabled") > strings.Index(out, "quarantined") || strings.Index(out, "quarantined") > strings.Index(out, "tooLong") {
		t.Errorf("refusals are not ordered by count:\n%s", out)
	}
}

func TestAttachmentTextReportSaysWhenThereIsNothingToDoAndWhenOff(t *testing.T) {
	var b bytes.Buffer
	printAttachmentTextReport(&b, attachtext.Status{Enabled: true, PerMinute: 10})
	for _, want := range []string{"none: this user has no attachment", "none refused", "nothing is waiting", "not needed"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("empty report lacks %q:\n%s", want, b.String())
		}
	}
	b.Reset()
	printAttachmentTextReport(&b, attachtext.Status{Enabled: false, PerMinute: 10, PendingMessages: 3, Pending: 3})
	if !strings.Contains(b.String(), "setting: off") || !strings.Contains(b.String(), "none (the setting is off)") {
		t.Errorf("off report:\n%s", b.String())
	}
	b.Reset()
	printAttachmentTextReport(&b, attachtext.Status{Enabled: true, PerMinute: 10, PendingMessages: 3, Pending: 3, Candidates: 3})
	if !strings.Contains(b.String(), "NOT queued although work is waiting") {
		t.Errorf("a stalled backfill is not called out:\n%s", b.String())
	}
}
