// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
	"mailroom/internal/filingeval"
	"mailroom/internal/kind"
	"mailroom/internal/placement"
	"mailroom/internal/store"
)

// trialClear is how clear the answer has to be, each tried apart.
var trialClear = []float64{0, 0.05, 0.1, 0.2}

// `mailroom-admin filing-meaning-report` (#380): the trial of sorting by meaning within
// one sender's mail. It says what would have been done with the mail that came, and does
// nothing with it. READ-ONLY: it runs in a read-only transaction and keeps nothing.
func runFilingMeaningReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("filing-meaning-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	days := fs.Int("days", 90, "look at the mail that arrived in the last N days")
	samples := fs.Int("samples", 0, "also print the subjects of the newest N decisions, and why")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	if *days < 1 || *samples < 0 {
		return errors.New("filing-meaning-report: --days must be at least 1, and --samples can't be negative")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	model, err := embed.Load(d.cfg.SearchModelDir)
	if err != nil {
		return fmt.Errorf("filing-meaning-report: it needs the model for search by meaning: %w", err)
	}
	since := time.Now().UTC().AddDate(0, 0, -*days)
	var raw []filingeval.Filing
	var names map[ulid.ULID]string
	facts := map[ulid.ULID]kind.Facts{}
	if err := d.store.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if raw, names, e = tx.AreaFilings(ctx); e != nil {
			return e
		}
		want := map[ulid.ULID]bool{}
		for _, f := range raw {
			want[f.Message] = true
		}
		var after ulid.ULID
		for {
			page, e := tx.MessageTabFactsAfter(ctx, after, 2000)
			if e != nil || len(page) == 0 {
				return e
			}
			for _, m := range page {
				if want[m.ID] {
					facts[m.ID] = m.Facts
				}
			}
			after = page[len(page)-1].ID
		}
	}); err != nil {
		return fmt.Errorf("filing-meaning-report: %w", err)
	}
	placed := placedMail(raw, facts, since)
	content, err := mailContent(ctx, d)
	if err != nil {
		return err
	}
	filings := make([]filingeval.Filing, len(placed))
	for i, p := range placed {
		filings[i] = p.Filing
	}
	read, err := addContent(ctx, d.store, content, model, userID, filings)
	if err != nil {
		return fmt.Errorf("filing-meaning-report: %w", err)
	}
	for i := range placed {
		placed[i].Content = filings[i].Content
	}
	subject := func(id ulid.ULID) string { return facts[id].Subject }
	printFilingMeaningReport(os.Stdout, placed, names, read, *days, since, *samples, subject)
	return nil
}

// placedMail is where the mail of the senders is that could be asked about: those whose
// mail the user filed into more than one area. Reading all the rest would only take time.
func placedMail(raw []filingeval.Filing, facts map[ulid.ULID]kind.Facts, since time.Time) []filingeval.Placed {
	set := filingeval.NewSet(raw)
	areas := map[string]map[ulid.ULID]bool{}
	mine := map[ulid.ULID]bool{}
	for _, f := range set.Filings {
		mine[f.Message] = true
		if areas[f.Sender] == nil {
			areas[f.Sender] = map[ulid.ULID]bool{}
		}
		areas[f.Sender][f.Area] = true
	}
	var out []filingeval.Placed
	add := func(f filingeval.Filing) {
		if len(areas[f.Sender]) > 1 {
			out = append(out, filingeval.Placed{Filing: f, Stream: string(kind.StreamFor(facts[f.Message]))})
		}
	}
	for _, f := range set.Filings {
		add(f)
	}
	// Mail the user left alone: only what is asked about, and once for each message.
	newest := map[ulid.ULID]filingeval.Filing{}
	for _, f := range raw {
		if f.By == filingeval.ByUser || mine[f.Message] || f.Arrived.Before(since) {
			continue
		}
		if had, ok := newest[f.Message]; !ok || f.At.After(had.At) {
			newest[f.Message] = f
		}
	}
	for _, f := range newest {
		add(f)
	}
	return out
}

func printFilingMeaningReport(w io.Writer, placed []filingeval.Placed, names map[ulid.ULID]string, read contentRead, days int, since time.Time, samples int, subject func(ulid.ULID) string) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	senders := map[string]bool{}
	for _, m := range placed {
		senders[m.Sender] = true
	}
	p("=== filing-meaning-report (#380): would the meaning of a message tell one sender's areas apart? ===\n")
	p("counts and your area names only (no addresses, senders or subjects). Area names are yours: review them before pasting the output anywhere public.\n\n")

	base := filingeval.BySender{}.Replay(placed, since)
	p("THE MAIL\n")
	p("  %d sender(s) whose mail you filed into more than one area\n", len(senders))
	p("  %d message(s) from them arrived in the last %d days\n", base.Arrived, days)
	p("  %d of these: nothing to choose between, by the kind of mail and what you had filed by then\n", base.OneArea)
	p("  %d asked about: you filed %d of them yourself, and left %d where Mailroom had put them\n", base.Asked, base.Filed, base.Left)
	p("  text read: %d message(s) · only the subject, because the text is encrypted: %d · the file can't be read: %d\n\n", read.messages, read.encrypted, read.unreadable)
	if base.Asked == 0 {
		p("Nothing to try it on: 0 messages asked about. Try more --days.\n\nREPORT ONLY: nothing was moved or written.\n")
		return
	}

	c := filingeval.BySender{}.Shuffled(placed, since)
	p("DOES THE MEASUREMENT WORK?\n  with your areas shuffled among each sender's mail: %s (right %s, chance is %s)\n", c.Verdict, placementRatio(c.Got), placementRatio(c.Want))
	if c.Verdict == filingeval.Failed {
		p("\n  THE CONTROL FAILED. Do not use the numbers below.\n")
	}

	p("\nMAIL YOU FILED YOURSELF: %d message(s)\n", base.Filed)
	p("  learned sorting as it is now      answered %4d, right %4d\n", base.NowAnswered, base.NowRight)
	p("  always the sender's usual area    answered %4d, right %4d\n", base.Filed, base.UsualRight)
	p("\n  %-24s %8s %6s %10s %6s   %s\n", "BY MEANING", "ANSWERS", "RIGHT", "PRECISION", "LCB95", "MAIL YOU LEFT ALONE: same area / would have moved")
	trials := make([]filingeval.Trial, len(trialClear))
	for i, clear := range trialClear {
		t := filingeval.BySender{Clear: clear}.Replay(placed, since)
		trials[i] = t
		g := placement.Gate(placement.GateCounts{Kept: t.FiledRight, Corrected: t.FiledAnswered - t.FiledRight})
		title := "whenever it can"
		if clear > 0 {
			title = fmt.Sprintf("when clearer than %.2f", clear)
		}
		p("  %-24s %8d %6d %10s %6s   %d / %d\n", title, t.FiledAnswered, t.FiledRight, placementRatio(g.Precision), placementRatio(g.LCB), t.LeftSame, t.LeftAnswered-t.LeftSame)
	}
	p("\n  The bar to act is that of learned sorting: at least %d answers, and a lower bound of %.2f.\n", placement.GateMinResolved, placement.GateMinLCB)
	p("  Four ways to be careful are four chances to look good by luck. Trust one that clears the bar only when the others are near it.\n")
	p("  LIMITS: mail you left alone may be in the right place, or you may not have looked. Rules, sender warnings and\n  unconfirmed senders are not taken out here, though sorting would never act against them.\n")

	p("\nBY AREA, whenever it can answer\n  %-20s %6s %6s %6s %6s\n", "AREA", "FILED", "RIGHT", "WRONG", "LCB95")
	for _, id := range byName(names, base.Areas) {
		a := base.Areas[id]
		p("  %-20s %6d %6d %6d %6s\n", areaName(names, id), a.Filed, a.Right, a.Wrong, placementRatio(a.Gate.LCB))
	}
	if samples == 0 {
		p("\n--samples N prints the newest decisions with their reasons, for your eyes only.\n")
	} else {
		quote := func(s string) string { return fmt.Sprintf("%q", strings.TrimSpace(s)) }
		p("\nTHE NEWEST DECISIONS (private: don't paste them anywhere public)\n")
		for i := len(base.Decisions) - 1; i >= 0 && i >= len(base.Decisions)-samples; i-- {
			d := base.Decisions[i]
			verdict := "you left it in " + areaName(names, d.Message.Area)
			if d.Message.By == filingeval.ByUser {
				verdict = "you filed it in " + areaName(names, d.Message.Area)
			}
			p("  %s → %s, like %s; %s\n", quote(subject(d.Message.Message)), areaName(names, d.Area), quote(subject(d.Like)), verdict)
		}
	}
	p("\nREPORT ONLY: nothing was moved or written.\n")
}
