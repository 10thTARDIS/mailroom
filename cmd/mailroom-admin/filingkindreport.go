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
	"mailroom/internal/kind"
	"mailroom/internal/store"
)

// kindMail is what filing-kind-report keeps of a message.
type kindMail struct {
	sender string
	stream kind.Stream
}

// `mailroom-admin filing-kind-report` (#627): learned sorting goes by the sender. How
// many senders send several kinds of mail, and what would going by the sender AND the
// kind change? READ-ONLY. Counts and area names only.
func runFilingKindReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("filing-kind-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	days := fs.Int("days", 0, "count senders from the mail of the last N days only (0: all mail)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	if *days < 0 {
		return errors.New("filing-kind-report: --days can't be negative")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	mail := map[ulid.ULID]kindMail{}
	var raw []filingeval.Filing
	var names map[ulid.ULID]string
	if err := d.store.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		if raw, names, e = tx.AreaFilings(ctx); e != nil {
			return e
		}
		var after ulid.ULID
		for {
			page, e := tx.MessageTabFactsAfter(ctx, after, 2000)
			if e != nil || len(page) == 0 {
				return e
			}
			for _, m := range page {
				mail[m.ID] = kindMail{sender: strings.ToLower(strings.TrimSpace(m.Facts.FromAddress)), stream: kind.StreamFor(m.Facts)}
			}
			after = page[len(page)-1].ID
		}
	}); err != nil {
		return fmt.Errorf("filing-kind-report: %w", err)
	}
	// A message's id holds when Mailroom made it, which is when it arrived here.
	var since ulid.ULID
	if *days > 0 {
		if err := since.SetTime(ulid.Timestamp(time.Now().AddDate(0, 0, -*days))); err != nil {
			return fmt.Errorf("filing-kind-report: %w", err)
		}
	}
	printFilingKindReport(os.Stdout, mail, raw, names, since)
	return nil
}

func printFilingKindReport(w io.Writer, mail map[ulid.ULID]kindMail, raw []filingeval.Filing, names map[ulid.ULID]string, since ulid.ULID) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	streams := []kind.Stream{kind.Code, kind.Bulk, kind.Event, kind.Person, kind.NoStream}
	label := map[kind.Stream]string{kind.Code: "code", kind.Bulk: "bulk", kind.Event: "event", kind.Person: "person", kind.NoStream: "not known"}

	p("=== filing-kind-report (#627): one sender, several kinds of mail ===\n")
	p("counts and your area names only (no addresses, senders or subjects). Area names are yours: review them before pasting the output anywhere public.\n")
	p("  code: sign-in codes and links · bulk: newsletters, lists, advertising · event: receipts, notices · person: written by somebody\n\n")

	senders := map[string]map[kind.Stream]int{}
	total := map[kind.Stream]int{}
	counted := 0
	for id, m := range mail {
		if m.sender == "" || id.Compare(since) < 0 {
			continue
		}
		counted++
		total[m.stream]++
		if senders[m.sender] == nil {
			senders[m.sender] = map[kind.Stream]int{}
		}
		senders[m.sender][m.stream]++
	}
	p("THE MAIL\n  %d message(s) from %d sender(s)\n", counted, len(senders))
	for _, s := range streams {
		p("  %-10s %6d\n", label[s], total[s])
	}

	repeat, mixed, mixedMail, lesser := 0, 0, 0, 0
	for _, by := range senders {
		n, known, kinds, most := 0, 0, 0, 0
		for s, c := range by {
			n += c
			if s == kind.NoStream {
				continue
			}
			known += c
			most = max(most, c)
			if c >= 2 {
				kinds++
			}
		}
		if n >= 4 {
			repeat++
		}
		if kinds >= 2 {
			mixed++
			mixedMail += n
			lesser += known - most
		}
	}
	p("\nSENDERS WITH SEVERAL KINDS\n")
	p("  %d of %d sender(s) with at least four messages have two or more of at least two kinds\n", mixed, repeat)
	p("  they sent %d message(s), and %d of these are not of the sender's most common kind\n", mixedMail, lesser)

	// What the person filed teaches.
	type key struct {
		sender string
		stream kind.Stream
	}
	taught := map[string]map[kind.Stream]map[ulid.ULID]int{}
	yours := filingeval.NewSet(raw)
	for _, f := range yours.Filings {
		m, ok := mail[f.Message]
		if !ok {
			continue
		}
		if taught[f.Sender] == nil {
			taught[f.Sender] = map[kind.Stream]map[ulid.ULID]int{}
		}
		if taught[f.Sender][m.stream] == nil {
			taught[f.Sender][m.stream] = map[ulid.ULID]int{}
		}
		taught[f.Sender][m.stream][f.Area]++
	}
	apart, together, manyAreas := 0, 0, 0
	for _, by := range taught {
		areas, split := map[ulid.ULID]bool{}, true
		for _, in := range by {
			for a := range in {
				areas[a] = true
			}
			split = split && len(in) == 1
		}
		switch {
		case len(areas) < 2:
			together++
		case split:
			apart++
			manyAreas++
		default:
			manyAreas++
		}
	}
	p("\nWHAT YOU FILED YOURSELF\n")
	p("  %d message(s), from %d sender(s): %d always into one area, %d into several\n", len(yours.Filings), len(taught), together, manyAreas)
	p("  the kind alone tells the areas apart for %d of the %d\n", apart, manyAreas)

	// Mail that was sorted by sender: does the sender's filed mail include its kind?
	type row struct{ n, sameKind, unknown, otherKind, domain int }
	rows := map[ulid.ULID]*row{}
	all := row{}
	lost := map[key]bool{}
	for _, f := range raw {
		m, ok := mail[f.Message]
		if f.By != store.LabelByLearned || !ok {
			continue
		}
		if rows[f.Area] == nil {
			rows[f.Area] = &row{}
		}
		for _, r := range []*row{rows[f.Area], &all} {
			r.n++
			switch {
			case len(taught[f.Sender]) == 0:
				r.domain++
			case m.stream == kind.NoStream:
				r.unknown++
			case len(taught[f.Sender][m.stream]) > 0:
				r.sameKind++
			default:
				r.otherKind++
			}
		}
		if m.stream != kind.NoStream && len(taught[f.Sender]) > 0 && len(taught[f.Sender][m.stream]) == 0 {
			lost[key{f.Sender, m.stream}] = true
		}
	}
	p("\nMAIL THAT LEARNED SORTING FILED BY SENDER\n")
	p("  %-24s %6s  %10s  %10s  %10s  %10s\n", "AREA", "FILED", "SAME KIND", "NOT KNOWN", "OTHER KIND", "BY DOMAIN")
	line := func(name string, r row) {
		p("  %-24s %6d  %10d  %10d  %10d  %10d\n", name, r.n, r.sameKind, r.unknown, r.otherKind, r.domain)
	}
	areas := make([]ulid.ULID, 0, len(rows))
	for a := range rows {
		areas = append(areas, a)
	}
	slices.SortFunc(areas, func(a, b ulid.ULID) int { return rows[b].n - rows[a].n })
	for _, a := range areas {
		line(areaName(names, a), *rows[a])
	}
	line("ALL", all)
	p("  same kind: you filed mail of this kind from the sender. Nothing changes.\n")
	p("  not known: goes by the sender alone, as today.\n")
	p("  other kind: you filed only other kinds from the sender. By sender and kind this mail would no longer follow them: %d sender(s) and kinds.\n", len(lost))
	p("  by domain: you have no filed mail from this very address now. It went by others at the same domain, or you changed your filings since.\n")
	p("  LIMIT: whether that is better depends on what the mail is, and this can't tell.\n")
	p("\nREPORT ONLY: nothing was written.\n")
}
