// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
	"mailroom/internal/placement"
	"mailroom/internal/store"
)

// `mailroom-admin filing-report` (#376): how much of where the user files mail does the
// SENDER already explain? READ-ONLY. Counts and area names only.
//
// It is the first question before a model that reads mail: such a model can only help
// with what this report leaves over. The numbers come from internal/filingeval, which
// tests itself on the same mail and says so here.
func runFilingReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("filing-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	splitDays := fs.Int("split-days", store.MeasureSplitDays, "days before now that the split day D falls: filings before it teach, mail from it on scores")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	if *splitDays < 1 {
		return errors.New("filing-report: --split-days must be at least 1")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	var set filingeval.Set
	var names map[ulid.ULID]string
	if err := d.store.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		set, names, e = tx.FilingSet(ctx)
		return e
	}); err != nil {
		return fmt.Errorf("filing-report: %w", err)
	}
	return printFilingReport(os.Stdout, set, names, time.Now().UTC().AddDate(0, 0, -*splitDays).Truncate(24*time.Hour))
}

func printFilingReport(w io.Writer, set filingeval.Set, names map[ulid.ULID]string, day time.Time) error {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	share := func(n, of int) string {
		if of == 0 {
			return "-"
		}
		return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(of))
	}
	split := set.Split(day, filingeval.Later)
	res, err := filingeval.Evaluate(split, &filingeval.SenderOnly{})
	if err != nil {
		return fmt.Errorf("filing-report: %w", err)
	}
	controls, err := filingeval.Controls(split, func() filingeval.Model { return &filingeval.SenderOnly{} })
	if err != nil {
		return fmt.Errorf("filing-report: %w", err)
	}

	p("=== filing-report (#376): how much of your filing the sender explains ===\n")
	p("counts and your area names only (no addresses, senders or subjects). Area names are yours: review them before pasting the output anywhere public.\n\n")

	p("THE MAIL\n")
	p("  %d message(s) you filed into an area yourself\n", len(set.Filings))
	others := make([]string, 0, len(set.NotUser))
	for by := range set.NotUser {
		others = append(others, by)
	}
	slices.Sort(others)
	for i, by := range others {
		others[i] = fmt.Sprintf("%s %d", by, set.NotUser[by])
	}
	if len(others) == 0 {
		others = []string{"none"}
	}
	p("  not counted, because somebody else filed it: %s\n", strings.Join(others, " · "))
	p("  not counted: %d without a usable sender\n", set.NoSender)
	p("  split day D = %s: %d filing(s) before it teach, %d message(s) that arrived from it on score\n",
		day.Format("2006-01-02"), res.Train, res.Test)
	p("  neither: %d that arrived before D and were filed after\n", split.FiledLate)
	p("  LIMIT: only mail you filed has a known answer. Mail that was in the right place already is not here.\n\n")

	p("DOES THE MEASUREMENT WORK? (the same measurement where the answer is known)\n")
	control := func(name string, c filingeval.Control, got, want string) {
		p("  %-24s %-8s %s %s, %s %s\n", name, string(c.Verdict), got, placementRatio(c.Got), want, placementRatio(c.Want))
	}
	control("taught shuffled areas:", controls.Shuffled, "right", "chance is")
	control("taught the answers:", controls.NoSplit, "right", "with the split it was")
	if !controls.OK() {
		p("\n  A CONTROL FAILED. Do not use the numbers below.\n")
	}
	p("\n")

	areas, all := filingeval.Residuals(split)
	p("WHAT THE SENDER EXPLAINS (filed where most of the sender's earlier mail was)\n")
	if all.Filed() == 0 {
		p("  nothing to score: 0 later messages, from %d filed in all. Try a larger --split-days.\n\n", len(set.Filings))
	} else {
		p("  %-20s %6s %10s %7s | %6s %8s %11s %12s\n", "AREA", "FILED", "EXPLAINED", "", "MIXED", "CHANGED", "NEW SENDER", "SAME DOMAIN")
		row := func(name string, r filingeval.Residual) {
			p("  %-20s %6d %10d %7s | %6d %8d %11d %12d\n", name, r.Filed(), r.Explained, share(r.Explained, r.Filed()), r.Mixed, r.Changed, r.NewSender, r.NewSameDomain)
		}
		for _, id := range byName(names, areas) {
			row(areaName(names, id), areas[id])
		}
		row("ALL", all)
		if all.Left() == 0 {
			p("  LEFT OVER: zero, from %d examined.\n", all.Filed())
		} else {
			p("  LEFT OVER: %d of %d (%s), of which %d from new senders whose domain says the right area.\n",
				all.Left(), all.Filed(), share(all.Left(), all.Filed()), all.NewSameDomain)
		}
		p("  mixed: the sender had been filed into several areas, and the usual one was wrong.\n")
		p("  changed: the sender had always gone to one other area.\n\n")

		p("HOW OFTEN THE SENDER ALONE WOULD BE RIGHT, by the area it names\n")
		p("  %-20s %8s %6s %6s %10s %6s  %s\n", "AREA", "ANSWERS", "RIGHT", "WRONG", "PRECISION", "LCB95", "")
		for _, id := range byName(names, res.Areas) {
			a := res.Areas[id]
			word := "good enough to act on"
			switch {
			case !a.Gate.Judged:
				word = fmt.Sprintf("too few to judge (%d needed)", placement.GateMinResolved)
			case a.Gate.Stopped:
				word = "not good enough to act on"
			}
			p("  %-20s %8d %6d %6d %10s %6s  %s\n", areaName(names, id), a.Gate.Resolved, a.Right, a.Wrong,
				placementRatio(a.Gate.Precision), placementRatio(a.Gate.LCB), word)
		}
		p("\n")
	}

	t := filingeval.MeasureTopics(set)
	p("ONE SENDER, SEVERAL TOPICS (all your filings, no split)\n")
	p("  %d sender(s): %d always to one area · %d moved to another area once and stayed · %d back and forth\n",
		t.Senders, t.OneArea, t.Moved, t.Alternating)
	p("  back and forth: %d message(s), %d of them outside the sender's usual area (from %d examined)\n",
		t.AlternatingFilings, t.OutsideUsual, t.Filings)
	p("  Only the mail of the last kind needs its content read to be told apart. A sender with\n" +
		"  one message in another area counts as moved, so this is a lower bound.\n")
	p("\nREPORT ONLY: nothing was written.\n")
	return nil
}

// byName orders the areas of a table by name, and by id where names are equal.
func byName[V any](names map[ulid.ULID]string, m map[ulid.ULID]V) []ulid.ULID {
	ids := make([]ulid.ULID, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b ulid.ULID) int {
		if c := strings.Compare(names[a], names[b]); c != 0 {
			return c
		}
		return a.Compare(b)
	})
	return ids
}
