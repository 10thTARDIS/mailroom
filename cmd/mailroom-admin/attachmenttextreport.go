// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"

	"mailroom/internal/attachtext"
)

// `mailroom-admin attachment-text-report` - search inside Office and OpenDocument
// attachments (ADR-058 §9, #21). READ-ONLY, and there is no --apply: the switch is
// the user's own (Settings), and the backfill runs by itself, slowly. This is the
// report that was built first, so that "the backfill ran and found nothing" can be
// told apart from "there was nothing to do".
//
// It prints, for one user:
//
//   - the eligible attachments by format (what their declared type and name say);
//   - per format and in total: extracted, refused, pending, failed;
//   - the refusals by reason (held, risky, macros, encrypted mail, too large,
//     damaged, older binary formats, ...);
//   - the backfill's position (the newest message still waiting; it goes newest
//     first), its rate, whether a job is queued, and the time left at that rate.
//
// Counts and format names only: never a file name, a subject, a message id or a
// word of text, so the output can be pasted into an issue (portability).
func runAttachmentTextReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("attachment-text-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "user id (ULID)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	st, err := attachtext.ReadStatus(ctx, d.store, userID, attachtext.DefaultPerMinute)
	if err != nil {
		return fmt.Errorf("attachment-text-report: %w", err)
	}
	printAttachmentTextReport(os.Stdout, st)
	return nil
}

// printAttachmentTextReport renders the report. Split from the command so a test
// can read the exact text without a database.
func printAttachmentTextReport(w io.Writer, st attachtext.Status) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

	p("Search inside attachments\n")
	if st.Enabled {
		p("  setting: on\n")
	} else {
		p("  setting: off (nothing is extracted and no attachment text is stored)\n")
	}
	p("\nEligible attachments (by declared type and name), and what became of them\n")
	if len(st.ByFormat) == 0 {
		p("  none: this user has no attachment that names an Office or OpenDocument format\n")
	}
	p("  %-22s %9s %10s %8s %8s %7s\n", "format", "eligible", "extracted", "refused", "pending", "failed")
	for _, f := range st.ByFormat {
		p("  %-22s %9d %10d %8d %8d %7d\n", f.Format, f.Eligible, f.Extracted, f.Refused, f.Pending, f.Failed)
	}
	p("  %-22s %9d %10d %8d %8d %7d\n", "total", st.Candidates, st.Extracted, st.Refused, st.Pending, st.Failed)

	p("\nRefused, by reason\n")
	if len(st.RefusedByReason) == 0 {
		p("  none refused\n")
	}
	reasons := make([]string, 0, len(st.RefusedByReason))
	for r := range st.RefusedByReason {
		reasons = append(reasons, r)
	}
	sort.Slice(reasons, func(i, j int) bool {
		if st.RefusedByReason[reasons[i]] != st.RefusedByReason[reasons[j]] {
			return st.RefusedByReason[reasons[i]] > st.RefusedByReason[reasons[j]]
		}
		return reasons[i] < reasons[j]
	})
	for _, r := range reasons {
		p("  %-18s %d\n", r, st.RefusedByReason[r])
	}

	p("\nIndexed in part\n")
	p("  attachments over the per-attachment index cap (1 MiB of text), indexed only as far as it: %d\n", st.ClippedByIndex)

	p("\nBackfill (newest mail first)\n")
	p("  searched so far:   %d of %d attachments\n", st.Searched, st.Candidates)
	p("  rate:              %d messages a minute, per user\n", st.PerMinute)
	if st.PendingMessages == 0 {
		p("  position:          nothing is waiting\n")
	} else {
		pos := "unknown"
		if st.NewestPending != nil {
			pos = st.NewestPending.UTC().Format("2006-01-02")
		}
		p("  position:          %d messages still waiting; the newest of them was received %s\n", st.PendingMessages, pos)
		p("  time left:         about %s at this rate\n", humanMinutes(st.EstimatedMinutes))
	}
	switch {
	case !st.Enabled:
		p("  job:               none (the setting is off)\n")
	case st.BackfillQueued:
		p("  job:               queued\n")
	case st.PendingMessages > 0:
		p("  job:               NOT queued although work is waiting; it is seeded when the server starts\n")
	default:
		p("  job:               not needed\n")
	}
}

func humanMinutes(m int64) string {
	switch {
	case m < 90:
		return fmt.Sprintf("%d minutes", m)
	case m < 60*48:
		return fmt.Sprintf("%.1f hours", float64(m)/60)
	default:
		return fmt.Sprintf("%.1f days", float64(m)/(60*24))
	}
}
