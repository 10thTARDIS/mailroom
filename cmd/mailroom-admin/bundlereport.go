// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/store"
)

// `mailroom-admin bundle-report` — how well each candidate signal picks out
// mail the user does not want to read, measured BEFORE any bundle suggestion
// exists. Read-only: there is no --apply.
//
// The harm to measure is hiding mail the user wanted. So every signal, and the
// combination of all of them, is followed by the false-bundle risk: how many of
// those senders the user has replied to or starred.
//
// A SENDER is keyed as the clean-up assistant ranks senders (the "list" key
// from List-Id when there is one, else the From address), through the same
// store query pieces, so a later bundle and this report agree on what a sender is.
//
// A header signal (List-Id, List-Unsubscribe, kind, ESP class) holds for a
// sender when MORE THAN HALF of its messages in the window carry it, so one odd
// message does not decide. "Never written to" holds when no message's From
// address has outbound_count above zero. "Read rate" is read messages divided by
// all messages in the window, and the signal holds when it is below --read-rate.
// "Replied" is any message of the sender carrying \Answered (the same notion as
// the search term `is:replied`); "starred" is any carrying \Flagged.
//
// PER SIGNAL, NEVER ONE TOTAL. An empty signal is named, because a zero for one
// signal is not the same finding as an empty mailbox.
func runBundleReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("bundle-report", flag.ContinueOnError)
	userFlag := fs.String("user", "", "restrict the report to one user id (default: every active user)")
	days := fs.Int("days", 365, "window: only mail received in the last N days (0 = all mail)")
	readRate := fs.Float64("read-rate", 0.25, "read-rate threshold: the signal holds below this share of messages read")
	batch := fs.Int("batch", 500, "message page size for the keyset scan")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *readRate < 0 || *readRate > 1 {
		return fmt.Errorf("bundle-report: --read-rate must be between 0 and 1")
	}
	if *days < 0 {
		return fmt.Errorf("bundle-report: --days must be 0 or more")
	}

	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("bundle-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, perr := ulid.Parse(*userFlag)
		if perr != nil {
			return fmt.Errorf("bundle-report: parse --user: %w", perr)
		}
		users = []ulid.ULID{u}
	}
	var since *time.Time
	if *days > 0 {
		t := time.Now().UTC().AddDate(0, 0, -*days)
		since = &t
	}

	total := newBundleAgg()
	for _, uid := range users {
		agg := newBundleAgg()
		var after ulid.ULID
		for {
			var page []store.BundleReportRow
			if err := d.store.UserTx(ctx, uid, func(tx *store.UserTx) error {
				var e error
				page, e = tx.BundleReportRowsAfter(ctx, since, after, *batch)
				return e
			}); err != nil {
				return fmt.Errorf("bundle-report: walk messages: %w", err)
			}
			if len(page) == 0 {
				break
			}
			for _, r := range page {
				after = r.ID
				agg.add(r)
			}
		}
		agg.print(os.Stdout, fmt.Sprintf("user %s", uid), *days, *readRate)
		total.merge(agg)
	}
	fmt.Printf("\n\n########## TOTAL across %d user(s) ##########\n", len(users))
	total.print(os.Stdout, "total", *days, *readRate)
	return nil
}

// bundleSignals is the fixed signal order of the report.
var bundleSignals = []string{
	"List-Id present",
	"List-Unsubscribe present",
	"kind list or promotional",
	"ESP class newsletter",
	"never written to",
	"read rate under threshold",
}

// bundleSender is everything the report keeps about one sender key.
type bundleSender struct {
	total, seen                   int
	listID, unsub, kindOK, espNws int
	written, replied, starred     bool
}

// bundleAgg holds one user's senders (or, for the total, every user's).
type bundleAgg struct {
	senders  map[string]*bundleSender
	messages int
	// extra holds merged senders from other users, which cannot share a key
	// namespace with this user's senders.
	extra []*bundleSender
}

func newBundleAgg() *bundleAgg { return &bundleAgg{senders: map[string]*bundleSender{}} }

// add folds one message in. The kind is the shipped classifier's verdict on the
// stored header facts, with HasCorresponded unset (the same input the category
// tabs use), so the report reads what the ingest path would.
func (a *bundleAgg) add(r store.BundleReportRow) {
	s := a.senders[r.Key]
	if s == nil {
		s = &bundleSender{}
		a.senders[r.Key] = s
	}
	a.messages++
	s.total++
	if r.Seen {
		s.seen++
	}
	if r.Facts.ListID != "" {
		s.listID++
	}
	if r.Facts.ListUnsubscribe != "" {
		s.unsub++
	}
	if k := kind.Classify(r.Facts).Kind; k == kind.List || k == kind.Promotional {
		s.kindOK++
	}
	if kind.ESPClassOf(r.Facts) == kind.ESPNewsletter {
		s.espNws++
	}
	s.written = s.written || r.Written
	s.replied = s.replied || r.Answered
	s.starred = s.starred || r.Flagged
}

func (a *bundleAgg) merge(b *bundleAgg) {
	a.messages += b.messages
	for _, s := range b.senders {
		a.extra = append(a.extra, s)
	}
	a.extra = append(a.extra, b.extra...)
}

func (a *bundleAgg) all() []*bundleSender {
	out := make([]*bundleSender, 0, len(a.senders)+len(a.extra))
	for _, s := range a.senders {
		out = append(out, s)
	}
	return append(out, a.extra...)
}

// holds reports whether signal i holds for the sender.
func (s *bundleSender) holds(i int, readRate float64) bool {
	more := func(n int) bool { return n*2 > s.total }
	switch i {
	case 0:
		return more(s.listID)
	case 1:
		return more(s.unsub)
	case 2:
		return more(s.kindOK)
	case 3:
		return more(s.espNws)
	case 4:
		return !s.written
	case 5:
		return float64(s.seen)/float64(s.total) < readRate
	}
	return false
}

// bundleCount is one row of the report: senders and messages in a set, and the
// false-bundle risk inside it.
type bundleCount struct {
	senders, messages           int
	replied, starred, repliedOr int
}

func (c *bundleCount) add(s *bundleSender) {
	c.senders++
	c.messages += s.total
	if s.replied {
		c.replied++
	}
	if s.starred {
		c.starred++
	}
	if s.replied || s.starred {
		c.repliedOr++
	}
}

// measure returns the per-signal counts, the combination of all of them, and
// the combination's clean candidates (not replied to, not starred).
func (a *bundleAgg) measure(readRate float64) (per []bundleCount, combo, clean bundleCount) {
	per = make([]bundleCount, len(bundleSignals))
	for _, s := range a.all() {
		all := true
		for i := range bundleSignals {
			if s.holds(i, readRate) {
				per[i].add(s)
			} else {
				all = false
			}
		}
		if all {
			combo.add(s)
			if !s.replied && !s.starred {
				clean.add(s)
			}
		}
	}
	return per, combo, clean
}

func (a *bundleAgg) print(w io.Writer, label string, days int, readRate float64) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	per, combo, clean := a.measure(readRate)
	senders := len(a.all())

	p("\n=== %s: bounds ===\n", label)
	if days > 0 {
		p("  window                           mail received in the last %d days\n", days)
	} else {
		p("  window                           all mail (no date limit)\n")
	}
	p("  limit                            none: every message in the window is read\n")
	p("  read-rate threshold              %.2f (a signal holds below this share of messages read)\n", readRate)
	p("  counted as the clean-up assistant counts: not trashed, not junk, not a draft, not from you\n")
	p("  messages examined                %d\n", a.messages)
	p("  senders (list key, else From)    %d\n", senders)
	if senders == 0 {
		p("  - no messages in the window; every count below is vacuous (0 of 0).\n")
	}

	p("\n=== %s: per signal (never one total) ===\n", label)
	p("  %-28s %8s %9s %8s %8s %8s\n", "signal", "senders", "messages", "replied", "starred", "either")
	for i, name := range bundleSignals {
		c := per[i]
		p("  %-28s %8d %9d %8d %8d %8d\n", name, c.senders, c.messages, c.replied, c.starred, c.repliedOr)
	}
	p("  header signals hold when more than half of a sender's messages carry them.\n")
	p("  replied = a message of the sender is marked replied; starred = marked starred.\n")
	for i, name := range bundleSignals {
		if senders > 0 && per[i].senders == 0 {
			p("  - EMPTY: no sender has the signal \"%s\".\n", name)
		}
	}

	p("\n=== %s: all signals together ===\n", label)
	p("  senders with every signal        %d (%d messages)\n", combo.senders, combo.messages)
	p("  of those, replied to             %d\n", combo.replied)
	p("  of those, starred                %d\n", combo.starred)
	p("  of those, replied to or starred  %d   <- false-bundle risk\n", combo.repliedOr)
	p("  clean candidates                 %d senders, %d messages (every signal, never replied to or starred)\n",
		clean.senders, clean.messages)
	if senders > 0 && combo.senders == 0 {
		p("  - EMPTY: no sender has every signal.")
		for i, name := range bundleSignals {
			if per[i].senders == 0 {
				p(" Empty signal: \"%s\".", name)
			}
		}
		p("\n")
	}
}
