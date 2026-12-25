// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/api"
	"mailroom/internal/crypto"
	"mailroom/internal/linkcheck"
	"mailroom/internal/mime"
	"mailroom/internal/sieve"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin link-report` — ADR-063 step 0 (#317): measure the link signals
// against a real corpus BEFORE any of them is allowed to warn anyone.
//
// Every signal ships as ANNOTATE; promotion to WARN is a later change that needs
// this report's per-signal review (ADR-063 §4). The detection is
// internal/linkcheck, the SAME code the render-time analysis calls, so what this
// reports is what a reader would be shown.
//
// ⚠ PER SIGNAL, NEVER ONE TOTAL (CLAUDE.md, #177/#191/#206). Each signal prints
// messages hit, links hit, distinct hosts and the most links one message
// carried: "a promoted signal that would warn on most of a newsletter" is caught
// by the last column, not by the first.
//
// ⚠ THE KNOWN-DOMAIN SET IS PRINTED, because two signals are defined against it
// and a zero from an empty set is not a zero from a clean mailbox: with no known
// domains lookalikeKnown and textMismatch are structurally silent.
//
// ⚠ textMismatchBroad IS NOT AN ADR-063 SIGNAL. It is the broad form of
// textMismatch, printed so the narrow form's rate can be read against the
// population it is carved out of (click-tracked mail makes the broad form the
// normal case).
//
// Nothing is fetched or resolved. Hosts come from the message's own bytes.
// READ-ONLY; there is no --apply.
func runLinkReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("link-report", flag.ContinueOnError)
	verbose := fs.Bool("verbose", false, "print a bounded sample of hits per signal")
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
		return fmt.Errorf("link-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, perr := ulid.Parse(*userFlag)
		if perr != nil {
			return fmt.Errorf("link-report: parse -user: %w", perr)
		}
		users = []ulid.ULID{u}
	}

	total := newLinkAgg()
	for _, uid := range users {
		agg, err := linkReportForUser(ctx, d, uid, *verbose)
		if err != nil {
			return err
		}
		agg.print(os.Stdout, fmt.Sprintf("user %s", uid), *verbose)
		total.merge(agg)
	}
	fmt.Printf("\n\n########## TOTAL across %d user(s) ##########\n", len(users))
	total.print(os.Stdout, "total", false)
	return nil
}

// linkSampleLimit bounds --verbose: a sample for review by eye, not a dump.
const linkSampleLimit = 10

type linkSample struct {
	messageID string
	where     string // "html" or "text"
	host      string
	resembles string
}

type signalAgg struct {
	messages int
	// htmlMessages counts messages with a hit in an HTML link. Plain-text URLs
	// are never made into links (ADR-063 §6), so only these can reach the
	// warning page; a signal's plain-text hits only add a note.
	htmlMessages int
	links        int
	hosts        map[string]bool
	maxPerMsg    int
	sampleSeen   int // hits seen, so the bound can be stated
}

type linkAgg struct {
	messages    int // messages examined (readable)
	unreadable  int // blob or MIME failure: NOT examined
	htmlLinks   int
	textLinks   int
	unparsed    int // http(s)-looking links the parser could not read a host from
	knownCount  int // distinct known registrable domains
	signals     map[linkcheck.Signal]*signalAgg
	samples     map[linkcheck.Signal][]linkSample
	messagesHit int // messages with at least one finding of any precise signal
}

func newLinkAgg() *linkAgg {
	a := &linkAgg{signals: map[linkcheck.Signal]*signalAgg{}, samples: map[linkcheck.Signal][]linkSample{}}
	for _, s := range linkcheck.Signals {
		a.signals[s] = &signalAgg{hosts: map[string]bool{}}
	}
	return a
}

func (a *linkAgg) merge(b *linkAgg) {
	a.messages += b.messages
	a.unreadable += b.unreadable
	a.htmlLinks += b.htmlLinks
	a.textLinks += b.textLinks
	a.unparsed += b.unparsed
	a.knownCount += b.knownCount
	a.messagesHit += b.messagesHit
	for s, sa := range b.signals {
		t := a.signals[s]
		t.messages += sa.messages
		t.htmlMessages += sa.htmlMessages
		t.links += sa.links
		t.sampleSeen += sa.sampleSeen
		if sa.maxPerMsg > t.maxPerMsg {
			t.maxPerMsg = sa.maxPerMsg
		}
		for h := range sa.hosts {
			t.hosts[h] = true
		}
	}
}

// addMessage examines one parsed message: the HTML part as the SANITIZER shows
// it (api.SanitizeHTML, so the report sees what a reader sees and nothing the
// sanitizer strips), and the plain-text part's URLs.
func (a *linkAgg) addMessage(id string, c linkcheck.Checker, msg *mime.Message) {
	a.messages++
	perMsg := map[linkcheck.Signal]int{}
	inHTML := map[linkcheck.Signal]bool{}
	hit := false
	judge := func(where string, links []linkcheck.Link) {
		for _, l := range links {
			r := c.Check(l)
			if !r.Parsed {
				a.unparsed++
				continue
			}
			if where == "html" {
				a.htmlLinks++
			} else {
				a.textLinks++
			}
			seen := map[linkcheck.Signal]bool{}
			for _, f := range r.Findings {
				sa := a.signals[f.Signal]
				if !seen[f.Signal] {
					seen[f.Signal] = true
					sa.links++
					perMsg[f.Signal]++
					if where == "html" {
						inHTML[f.Signal] = true
					}
					sa.hosts[r.Host] = true
					sa.sampleSeen++
					if len(a.samples[f.Signal]) < linkSampleLimit {
						a.samples[f.Signal] = append(a.samples[f.Signal],
							linkSample{messageID: id, where: where, host: r.Host, resembles: f.Resembles})
					}
					if f.Signal != linkcheck.TextMismatchBroad && f.Signal != linkcheck.Insecure && f.Signal != linkcheck.Punycode {
						hit = true
					}
				}
			}
		}
	}
	if msg.HTML != "" {
		judge("html", linkcheck.ExtractHTML(api.SanitizeHTML(msg.HTML)))
	}
	if msg.Text != "" {
		judge("text", linkcheck.ExtractText(msg.Text))
	}
	for s := range inHTML {
		a.signals[s].htmlMessages++
	}
	for s, n := range perMsg {
		sa := a.signals[s]
		sa.messages++
		if n > sa.maxPerMsg {
			sa.maxPerMsg = n
		}
	}
	if hit {
		a.messagesHit++
	}
}

func linkReportForUser(ctx context.Context, d *deps, userID ulid.ULID, verbose bool) (*linkAgg, error) {
	agg := newLinkAgg()

	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return nil, err
	}
	master, err := d.keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("link-report: master key: %w", err)
	}
	dek, err := crypto.DeriveKey(master, userID[:], syncrunner.MailBlobInfoV1)
	crypto.Zero(master)
	if err != nil {
		return nil, fmt.Errorf("link-report: derive mail dek: %w", err)
	}
	defer crypto.Zero(dek)

	var domains []string
	if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		domains, e = tx.LinkKnownDomains(ctx)
		return e
	}); err != nil {
		return nil, fmt.Errorf("link-report: known domains: %w", err)
	}
	known := linkcheck.NewKnown(domains)
	agg.knownCount = known.Len()
	checker := linkcheck.Checker{Known: known}

	const batch = 200
	var after ulid.ULID
	for {
		var page []store.MessageAuthRef
		if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			var e error
			page, e = tx.MessageAuthRefsAfter(ctx, after, batch)
			return e
		}); err != nil {
			return nil, fmt.Errorf("link-report: walk messages: %w", err)
		}
		if len(page) == 0 {
			break
		}
		for _, ref := range page {
			after = ref.ID
			raw, err := readMailBlob(ctx, blobs, userID, dek, ref.ContentHash)
			if err != nil {
				agg.unreadable++
				d.log.Warn("link-report: read blob failed", "message", ref.ID, "err", err)
				continue
			}
			msg, err := mime.ParseBytes(raw)
			if err != nil {
				agg.unreadable++
				d.log.Warn("link-report: parse failed", "message", ref.ID, "err", err)
				continue
			}
			agg.addMessage(ref.ID.String(), checker, msg)
		}
	}
	return agg, nil
}

// printableTrunc makes sender-controlled text safe for a terminal (no control
// characters) and bounded, cutting on a rune boundary.
func printableTrunc(s string, n int) string {
	// sieve.Printable drops C0/C1 controls; format characters (bidi overrides,
	// zero-width joiners) are dropped too, because a right-to-left override in a
	// host would reorder what the operator reads on the terminal.
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return -1
		}
		return r
	}, sieve.Printable(s))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func (a *linkAgg) print(w io.Writer, label string, listSamples bool) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	p("\n=== %s: corpus ===\n", label)
	p("  messages examined                %d\n", a.messages)
	p("  links examined (http/https)      %d  (%d in HTML anchors, %d plain-text URLs)\n",
		a.htmlLinks+a.textLinks, a.htmlLinks, a.textLinks)
	p("  links with no readable host      %d  (not judged)\n", a.unparsed)
	if a.messages == 0 {
		p("  — no messages examined; every count below is vacuous (0 of 0).\n")
	}
	if a.unreadable > 0 {
		p("  ⚠ unreadable (blob or MIME)       %d — NOT examined, so every count below is a\n", a.unreadable)
		p("    LOWER BOUND over what this report could actually read.\n")
	}
	p("  known domains (own, written to, saved contacts)  %d\n", a.knownCount)
	if a.knownCount == 0 {
		p("  ⚠ the known set is EMPTY: lookalikeKnown and textMismatch cannot fire, so their\n")
		p("    zeros below say nothing about this mailbox.\n")
	}

	p("\n=== %s: per signal (never one total) ===\n", label)
	p("  %-18s %9s %9s %9s %14s %12s\n", "signal", "messages", "in HTML", "links", "distinct hosts", "max in a msg")
	for _, s := range linkcheck.Signals {
		sa := a.signals[s]
		note := ""
		if s == linkcheck.TextMismatchBroad {
			note = "  (measurement only, not an ADR-063 signal)"
		}
		p("  %-18s %9d %9d %9d %14d %12d%s\n", s, sa.messages, sa.htmlMessages, sa.links, len(sa.hosts), sa.maxPerMsg, note)
	}
	p("  \"in HTML\": messages with a hit in an HTML link. Only those can reach the\n")
	p("    warning page; plain-text URLs are never made into links, so they only get a note.\n")
	p("  messages with a precise-signal hit (userinfo, lookalikeKnown, textMismatch,\n")
	p("    confusableHost, ipLiteral)         %d of %d\n", a.messagesHit, a.messages)
	if a.messagesHit == 0 {
		p("  ⚠ zero precise hits is consistent BOTH with a clean mailbox AND with a broken\n")
		p("    detector; the unit tests' seeded cases, not this corpus, establish the latter.\n")
	}

	if listSamples {
		p("\n=== %s: sample of hits per signal (--verbose; at most %d each, hosts escaped) ===\n", label, linkSampleLimit)
		sigs := make([]linkcheck.Signal, 0, len(a.samples))
		for s := range a.samples {
			sigs = append(sigs, s)
		}
		sort.Slice(sigs, func(i, j int) bool { return sigs[i] < sigs[j] })
		for _, s := range sigs {
			sa := a.signals[s]
			p("  %s: showing %d of %d link hit(s)\n", s, len(a.samples[s]), sa.sampleSeen)
			for _, h := range a.samples[s] {
				extra := ""
				if h.resembles != "" {
					extra = "  resembles=" + printableTrunc(h.resembles, 60)
				}
				p("    %s  %-4s %s%s\n", h.messageID, h.where, printableTrunc(h.host, 80), extra)
			}
		}
	}
}
