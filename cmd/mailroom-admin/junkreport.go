// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"mailroom/internal/sieve"
	"os"
	"sort"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/store"
)

// `mailroom-admin junk-report` (#312, part of #86): what the user's own junk
// corrections look like, measured BEFORE junk learning (ADR-064) may act on any
// of it. Read-only: no --apply, nothing is written, a test proves it.
//
// THE DATA SOURCE is app.junk_evidence: one row per Mark as junk, Not junk, or
// move into or out of Junk that the USER made on a browser session or a signed-in
// app device (starting with v2.1.0). A move a rule, an agent, a block, ingest or
// Mailroom's own placement made is never recorded, so it cannot be counted here.
//
// ⚠ RECORDING BEGAN WHEN THIS INSTANCE REACHED 2.1.0. An upgraded instance holds
// nothing from before. A report that printed "0 corrections in 365 days" would
// read as a finding about the user when it is a fact about the recorder, so every
// user's section says how much history exists (measured from the first recorded
// correction) and an empty account says "no corrections", never a zero rate.
//
// ⚠ PER SIGNAL AND PER DIRECTION, NEVER ONE TOTAL. Corrections into Junk and out
// of Junk are different harms (a missed spam message costs one more click; a
// wanted message moved out of sight is the harm ADR-064 is built around) and
// every count here keeps them apart.
//
// ⚠ A BOUNDED RESULT NAMES ITS BOUND. Below junkReportGate corrections (ADR-064's
// gate size) the report prints counts and says "rates are not meaningful"; it
// does not print a percentage that a reader would take as a measurement.
//
// SIGNALS are read from stored state only (no network, no message bytes). A signal
// Mailroom does not store is listed as "not available", never computed.
const junkReportGate = 40 // ADR-064 section 6: at least 40 resolved decisions

var junkReportWindowDays = [...]int{30, 90, 365}

// Directions index the per-direction arrays: 0 into Junk, 1 out of Junk.
const (
	jrInto = 0
	jrOut  = 1
)

var junkReportDirName = [2]string{"into Junk", "out of Junk"}

func junkDirIndex(direction string) int {
	if direction == store.JunkEvidenceNotJunk {
		return jrOut
	}
	return jrInto
}

// junkSignalNames is the order signals print in; junkSignalOf reads one.
var junkSignalNames = [...]string{
	"authentication failed (stored verdict)",
	"DKIM-signed",
	"List-Id present",
	"List-Unsubscribe present",
	"bulk precedence",
	"auto-submitted",
	"more than one recipient",
	"first message from this sender",
	"sender is a saved contact (as of now)",
}

func junkSignalOf(s store.JunkReportSignals, i int) bool {
	return [...]bool{s.AuthFail, s.DKIMSigned, s.ListID, s.ListUnsubscribe, s.BulkPrecedence,
		s.AutoSubmitted, s.MultiRecipient, s.FirstTimeSender, s.SavedContact}[i]
}

// junkSignalsNotAvailable are the inputs ADR-064 names that Mailroom does not
// keep in stored state, so this report cannot show them.
var junkSignalsNotAvailable = []string{
	"SPF, DKIM and DMARC results one by one (only the combined failure verdict is stored)",
	"Mailroom's own DKIM check and From-domain alignment",
	"replied-to threads",
	"link signals",
	"only in Bcc",
}

// junkRecur is the recurrence measurement for one direction.
type junkRecur struct {
	Senders         int // distinct senders corrected (with a From address)
	NoSender        int // corrections whose message had no From address
	Recurring       int // senders with at least one later message
	Messages        int // later messages from those senders
	InJunk          int // ... that are in Junk now
	NotInJunk       int // ... that are not
	SendersInJunk   int // distinct senders with at least one later message in Junk
	SendersNotInJnk int // distinct senders with at least one later message not in Junk
}

// junkCounts is everything printed for one account (or for the total). It is
// additive, so the TOTAL section is a sum.
type junkCounts struct {
	Window      [3][2]int // corrections per window and direction
	All         [2]int    // corrections in all recorded history
	Signal      [len(junkSignalNames)][2]int
	Recurrence  [2]junkRecur
	Sources     map[string]int
	Kind        map[string]*[2]int // computed from stored headers, per kind value
	ESP         map[string]*[2]int // computed from stored headers, per ESP class
	HistoryDays int                // 0 when unknown (total section)
}

// junkKindOf is the kind and ESP class of a corrected message, computed from its
// stored header facts the way the category tabs compute them (HasCorresponded is
// never set, so the answer does not depend on the user's own behavior).
func junkKindOf(f kind.Facts) (string, string) {
	return string(kind.Classify(f).Kind), junkESPName(kind.ESPClassOf(f))
}

func junkESPName(e kind.ESPClass) string {
	switch e {
	case kind.ESPMarketing:
		return "marketing"
	case kind.ESPTransactional:
		return "transactional"
	case kind.ESPNewsletter:
		return "newsletter"
	case kind.ESPMixed:
		return "mixed"
	}
	return "none"
}

func bump(m *map[string]*[2]int, key string, d int) {
	if *m == nil {
		*m = map[string]*[2]int{}
	}
	if (*m)[key] == nil {
		(*m)[key] = &[2]int{}
	}
	(*m)[key][d]++
}

func (c *junkCounts) add(o junkCounts) {
	for k, v := range o.Kind {
		for d := 0; d < 2; d++ {
			for i := 0; i < v[d]; i++ {
				bump(&c.Kind, k, d)
			}
		}
	}
	for k, v := range o.ESP {
		for d := 0; d < 2; d++ {
			for i := 0; i < v[d]; i++ {
				bump(&c.ESP, k, d)
			}
		}
	}
	for w := range c.Window {
		for d := range c.Window[w] {
			c.Window[w][d] += o.Window[w][d]
		}
	}
	for d := 0; d < 2; d++ {
		c.All[d] += o.All[d]
		for s := range c.Signal {
			c.Signal[s][d] += o.Signal[s][d]
		}
		r, x := &c.Recurrence[d], o.Recurrence[d]
		r.Senders += x.Senders
		r.NoSender += x.NoSender
		r.Recurring += x.Recurring
		r.Messages += x.Messages
		r.InJunk += x.InJunk
		r.NotInJunk += x.NotInJunk
		r.SendersInJunk += x.SendersInJunk
		r.SendersNotInJnk += x.SendersNotInJnk
	}
}

// junkUserReport is one user's measurements.
type junkUserReport struct {
	User         ulid.ULID
	First        time.Time // first recorded correction; zero when none
	Accounts     []string  // names, in order
	PerAccount   []junkCounts
	AnyCorrected bool
}

// buildJunkReport is the pure core: the stored rows in, the counts out. now is a
// parameter so a test fixes the windows.
func buildJunkReport(uid ulid.ULID, data store.JunkReportData, now time.Time) junkUserReport {
	rep := junkUserReport{User: uid}
	idx := map[ulid.ULID]int{}
	for _, a := range data.Accounts {
		idx[a.ID] = len(rep.Accounts)
		rep.Accounts = append(rep.Accounts, a.Name)
		rep.PerAccount = append(rep.PerAccount, junkCounts{Sources: map[string]int{}})
	}
	slot := func(id ulid.ULID) *junkCounts {
		i, ok := idx[id]
		if !ok { // evidence cascades with its account, so this is a defensive branch
			idx[id] = len(rep.Accounts)
			rep.Accounts = append(rep.Accounts, "(unknown account)")
			rep.PerAccount = append(rep.PerAccount, junkCounts{Sources: map[string]int{}})
			i = idx[id]
		}
		return &rep.PerAccount[i]
	}

	type key struct {
		acct   ulid.ULID
		sender string
		dir    int
	}
	firstAt := map[key]time.Time{}
	for _, c := range data.Corrections {
		d := junkDirIndex(c.Direction)
		pc := slot(c.AccountID)
		rep.AnyCorrected = true
		if rep.First.IsZero() || c.CreatedAt.Before(rep.First) {
			rep.First = c.CreatedAt
		}
		pc.All[d]++
		pc.Sources[c.Source]++
		for w, days := range junkReportWindowDays {
			if !c.CreatedAt.Before(now.AddDate(0, 0, -days)) {
				pc.Window[w][d]++
			}
		}
		for s := range junkSignalNames {
			if junkSignalOf(c.Signals, s) {
				pc.Signal[s][d]++
			}
		}
		kn, esp := junkKindOf(c.Facts)
		bump(&pc.Kind, kn, d)
		bump(&pc.ESP, esp, d)
		if c.Sender == "" {
			pc.Recurrence[d].NoSender++
			continue
		}
		k := key{c.AccountID, c.Sender, d}
		if t, ok := firstAt[k]; !ok || c.CreatedAt.Before(t) {
			firstAt[k] = c.CreatedAt
		}
	}

	// Recurrence: per (account, sender, direction), the messages that arrived
	// AFTER the sender's first correction in that direction.
	type tally struct{ junk, other int }
	later := map[key]*tally{}
	for _, a := range data.Arrivals {
		for d := 0; d < 2; d++ {
			k := key{a.AccountID, a.Sender, d}
			t0, ok := firstAt[k]
			if !ok || !a.ReceivedAt.After(t0) {
				continue
			}
			if later[k] == nil {
				later[k] = &tally{}
			}
			if a.InJunk {
				later[k].junk++
			} else {
				later[k].other++
			}
		}
	}
	for k := range firstAt {
		r := &slot(k.acct).Recurrence[k.dir]
		r.Senders++
		if t := later[k]; t != nil {
			r.Recurring++
			r.InJunk += t.junk
			r.NotInJunk += t.other
			r.Messages += t.junk + t.other
			if t.junk > 0 {
				r.SendersInJunk++
			}
			if t.other > 0 {
				r.SendersNotInJnk++
			}
		}
	}
	for i := range rep.PerAccount {
		if !rep.First.IsZero() {
			rep.PerAccount[i].HistoryDays = int(now.Sub(rep.First).Hours() / 24)
		}
	}
	return rep
}

func junkPct(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
}

// renderJunkCounts prints one account's (or the total's) block.
func renderJunkCounts(w io.Writer, name string, c junkCounts, historyDays int, haveHistory bool) {
	p := func(f string, a ...any) { _, _ = fmt.Fprintf(w, f, a...) }
	p("  %s:\n", name)
	if c.All[jrInto]+c.All[jrOut] == 0 {
		p("    no corrections recorded\n")
		return
	}
	p("    corrections, by window (into Junk / out of Junk):\n")
	for wi, days := range junkReportWindowDays {
		in, out := c.Window[wi][jrInto], c.Window[wi][jrOut]
		line := fmt.Sprintf("      %3d days: %d into Junk, %d out of Junk", days, in, out)
		if in+out == 0 {
			line += " (no corrections in this window)"
		} else if in+out < junkReportGate {
			line += fmt.Sprintf(" (fewer than %d corrections: rates are not meaningful)", junkReportGate)
		}
		if haveHistory && historyDays < days {
			line += fmt.Sprintf(" [only %d days of history]", historyDays)
		}
		p("%s\n", line)
	}
	p("    all recorded history: %d into Junk, %d out of Junk\n", c.All[jrInto], c.All[jrOut])

	p("    signals on corrected mail, over all recorded history (stored state only):\n")
	for d := 0; d < 2; d++ {
		n := c.All[d]
		switch {
		case n == 0:
			p("      %s: no corrections\n", junkReportDirName[d])
			continue
		case n < junkReportGate:
			p("      %s (%d corrections; fewer than %d corrections: rates are not meaningful):\n", junkReportDirName[d], n, junkReportGate)
		default:
			p("      %s (%d corrections):\n", junkReportDirName[d], n)
		}
		for s, label := range junkSignalNames {
			if n < junkReportGate {
				p("        %-42s %d of %d\n", label, c.Signal[s][d], n)
			} else {
				p("        %-42s %d of %d (%s)\n", label, c.Signal[s][d], n, junkPct(c.Signal[s][d], n))
			}
		}
	}
	p("      kind and ESP class are computed now from stored headers, the same way the category tabs compute them:\n")
	for d := 0; d < 2; d++ {
		n := c.All[d]
		if n == 0 {
			continue
		}
		p("        %s:\n", junkReportDirName[d])
		for _, grp := range []struct {
			label string
			m     map[string]*[2]int
		}{{"kind", c.Kind}, {"ESP class", c.ESP}} {
			keys := make([]string, 0, len(grp.m))
			for k, v := range grp.m {
				if v[d] > 0 {
					keys = append(keys, k)
				}
			}
			sort.Strings(keys)
			for _, k := range keys {
				if n < junkReportGate {
					p("          %-9s %-14s %d of %d\n", grp.label, k, grp.m[k][d], n)
				} else {
					p("          %-9s %-14s %d of %d (%s)\n", grp.label, k, grp.m[k][d], n, junkPct(grp.m[k][d], n))
				}
			}
		}
	}
	for _, s := range junkSignalsNotAvailable {
		p("      not available: %s\n", s)
	}

	p("    recurrence: mail from a corrected sender that arrived after the first correction (messages and senders counted apart):\n")
	for d := 0; d < 2; d++ {
		r := c.Recurrence[d]
		if r.Senders == 0 && r.NoSender == 0 {
			p("      senders corrected %s: no corrections\n", junkReportDirName[d])
			continue
		}
		p("      senders corrected %s: %d", junkReportDirName[d], r.Senders)
		if r.NoSender > 0 {
			p(" (%d corrections had no From address and are not keyed)", r.NoSender)
		}
		p("\n")
		if r.Senders == 0 {
			continue
		}
		p("        senders with later mail: %d of %d\n", r.Recurring, r.Senders)
		p("        later messages: %d; in Junk now: %d, not in Junk: %d\n", r.Messages, r.InJunk, r.NotInJunk)
		p("        senders with a later message in Junk: %d; not in Junk: %d (a sender can be in both)\n", r.SendersInJunk, r.SendersNotInJnk)
		if r.Senders < junkReportGate {
			p("        fewer than %d senders: rates are not meaningful\n", junkReportGate)
		}
	}
}

// renderJunkReport prints every user and the TOTAL.
func renderJunkReport(w io.Writer, reps []junkUserReport, now time.Time) {
	_, _ = fmt.Fprintln(w, "=== junk-report (#312): the user's own junk corrections, read-only ===")
	_, _ = fmt.Fprintln(w, "Source: junk evidence, recorded only for the user's own Mark as junk, Not junk and moves into or out of Junk.")
	_, _ = fmt.Fprintln(w, "Rules, agents, blocks, ingest and Mailroom's own placements are never recorded.")
	var total junkCounts
	total.Sources = map[string]int{}
	for _, r := range reps {
		_, _ = fmt.Fprintf(w, "\nuser %s\n", r.User)
		if !r.AnyCorrected {
			_, _ = fmt.Fprintln(w, "  no corrections recorded. Recording began when this instance reached 2.1.0; nothing from before is held.")
		} else {
			days := int(now.Sub(r.First).Hours() / 24)
			_, _ = fmt.Fprintf(w, "  recording began when this instance reached 2.1.0; %d days of history (first recorded correction %s)\n",
				days, r.First.UTC().Format("2006-01-02"))
		}
		for i, name := range r.Accounts {
			// The account name is the user's own text: drop control characters so
			// it cannot drive the operator's terminal (as sieve-report does).
			renderJunkCounts(w, "account "+sieve.Printable(name), r.PerAccount[i], r.PerAccount[i].HistoryDays, r.AnyCorrected)
			total.add(r.PerAccount[i])
		}
	}
	_, _ = fmt.Fprintf(w, "\n")
	_, _ = fmt.Fprintf(w, "TOTAL (%d users; distinct senders are summed per account)\n", len(reps))
	renderJunkCounts(w, "all accounts", total, 0, false)
}

func runJunkReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("junk-report", flag.ContinueOnError)
	userFlag := fs.String("user", "", "restrict the report to one user id (default: every active user)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("junk-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, perr := ulid.Parse(*userFlag)
		if perr != nil {
			return fmt.Errorf("junk-report: parse -user: %w", perr)
		}
		users = []ulid.ULID{u}
	}
	now := time.Now().UTC()
	var reps []junkUserReport
	for _, uid := range users {
		var data store.JunkReportData
		if err := d.store.UserTx(ctx, uid, func(tx *store.UserTx) error {
			var e error
			data, e = tx.JunkReport(ctx)
			return e
		}); err != nil {
			return fmt.Errorf("junk-report: user %s: %w", uid, err)
		}
		reps = append(reps, buildJunkReport(uid, data, now))
	}
	sort.SliceStable(reps, func(i, j int) bool { return reps[i].User.String() < reps[j].User.String() })
	renderJunkReport(os.Stdout, reps, now)
	return nil
}
