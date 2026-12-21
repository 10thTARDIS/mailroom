// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/dkimverify"
	"mailroom/internal/mime"
	"mailroom/internal/ml"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin unsubscribe-report`: the "measure first" step of one-click
// unsubscribe (RFC 8058). It counts, per message and per sender, which of five
// forms each message's unsubscribe headers take, so the action is built where
// it can work. It does NOT unsubscribe anything.
//
// THE FIVE FORMS, best first. A message carrying both an https and a mailto
// URI counts under its best form.
//
//	oneClickCovered  one https URI + List-Unsubscribe-Post: List-Unsubscribe=One-Click
//	                 + a valid DKIM signature covering BOTH headers (RFC 8058 §4)
//	oneClickUncov.   the same headers, but no covering valid signature
//	httpsOnly        an https URI, no one-click header
//	mailtoOnly       a mailto: URI and no https one
//	none             nothing usable (absent, malformed, or only http:/other schemes)
//
// ⚠ NO NETWORK. DKIM is judged from what is stored, never re-verified: the
// store keeps no per-signature verdict, only the receiving server's
// Authentication-Results header in the message blob. "Covered" therefore means:
//
//  1. the TOPMOST TRUSTED Authentication-Results header (the same trust rule as
//     learned placement; MAILROOM_AUTHSERV_IDS) carries dkim=pass, and
//  2. a DKIM-Signature in the message has an h= tag listing BOTH
//     List-Unsubscribe and List-Unsubscribe-Post, and
//  3. that signature is the one that passed: a passing clause's header.d (or
//     header.i) names the signature's d= domain. When no passing clause says
//     which domain passed, the rule falls back to "a pass result, plus a
//     signature whose h= covers both headers". That is an APPROXIMATION, and
//     the report counts how many messages rested on it.
//
// An h= tag names a header once, which signs the instance closest to the body;
// the report does not check for added copies (over-signing). Not checked: the
// body hash and the signature itself (that needs the key from DNS).
//
// Senders are keyed as the clean-up assistant ranks them (store.UnsubRefsAfter
// reuses its SQL): the list key when the message has a List-Id, else the From
// address. Drafts and mail Mailroom wrote are skipped and counted.
//
// READ-ONLY. There is no --apply.
func runUnsubscribeReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("unsubscribe-report", flag.ContinueOnError)
	userFlag := fs.String("user", "", "restrict the report to one user id (default: every active user)")
	top := fs.Int("top", 10, "list up to this many senders per one-click form")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *top < 0 {
		return fmt.Errorf("unsubscribe-report: --top must not be negative")
	}

	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	trusted, err := trustedAuthservEntries()
	if err != nil {
		return err
	}
	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("unsubscribe-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, perr := ulid.Parse(*userFlag)
		if perr != nil {
			return fmt.Errorf("unsubscribe-report: parse --user: %w", perr)
		}
		users = []ulid.ULID{u}
	}

	total := newUnsubAgg()
	for _, uid := range users {
		agg, err := unsubReportForUser(ctx, d, uid, trusted)
		if err != nil {
			return err
		}
		agg.print(os.Stdout, fmt.Sprintf("user %s", uid), len(trusted), *top)
		total.merge(agg)
	}
	fmt.Printf("\n\n########## TOTAL across %d user(s) ##########\n", len(users))
	total.print(os.Stdout, "total", len(trusted), *top)
	return nil
}

type unsubForm int

// Forms in best-first order; the array index into unsubFormNames.
const (
	formOneClickCovered unsubForm = iota
	formOneClickUncovered
	formHTTPSOnly
	formMailtoOnly
	formNone
	numUnsubForms
)

var unsubFormNames = [numUnsubForms]string{
	"one-click, covering valid DKIM signature",
	"one-click, no covering valid signature",
	"https List-Unsubscribe, no one-click",
	"mailto: only",
	"none",
}

// why a one-click message is not covered.
const (
	whyNoCoveringSig = iota // no DKIM-Signature h= lists both headers
	whyNoTrustedPass        // a covering signature exists; no trusted dkim=pass
	whyWrongSig             // trusted pass names a different signing domain
	numWhy
)

var unsubWhyNames = [numWhy]string{
	"no signature in the message lists both headers in h=",
	"a covering signature exists but no trusted Authentication-Results says dkim=pass",
	"dkim=pass is for a different signing domain than the covering signature",
}

// unsubVerdict is the classification of one message.
type unsubVerdict struct {
	form unsubForm
	// why is set when form == formOneClickUncovered.
	why int
	// approx: covered, but no passing clause named the domain (the approximation).
	approx bool
	// For form == formNone, the reason, so a malformed header is not read as
	// an absent one.
	noneMalformed, noneHTTPOnly, noneOtherScheme bool
	// side signals, independent of the form
	postWithoutHTTPS bool // List-Unsubscribe-Post present but no single https URI
	postNotOneClick  bool // List-Unsubscribe-Post present with another value (or repeated)
	manyHTTPS        bool // more than one https URI, so one-click is not offered
}

// parseUnsubURIs reads a List-Unsubscribe value: RFC 2369 URIs in angle
// brackets, separated by commas. malformed is true when a header value holds
// no well-formed <...> item at all.
func parseUnsubURIs(values []string) (uris []string, malformed bool) {
	for _, v := range values {
		found := false
		for {
			i := strings.IndexByte(v, '<')
			if i < 0 {
				break
			}
			j := strings.IndexByte(v[i:], '>')
			if j < 0 {
				break
			}
			if u := strings.TrimSpace(v[i+1 : i+j]); u != "" {
				uris = append(uris, u)
				found = true
			}
			v = v[i+j+1:]
		}
		if !found {
			malformed = true
		}
	}
	return uris, malformed
}

// classifyUnsub judges one parsed message. received and trusted decide which
// Authentication-Results header may be believed. It does no I/O.
func classifyUnsub(msg *mime.Message, raw []byte, received time.Time, trustedEntries []string) unsubVerdict {
	var v unsubVerdict
	lu := msg.Header.Values("List-Unsubscribe")
	uris, malformed := parseUnsubURIs(lu)
	var nHTTPS, nMailto, nHTTP, nOther int
	for _, u := range uris {
		pu, err := url.Parse(u)
		if err != nil {
			malformed = true
			continue
		}
		switch strings.ToLower(pu.Scheme) {
		case "https":
			if pu.Host == "" || pu.Hostname() == "" {
				malformed = true
				continue
			}
			nHTTPS++
		case "mailto":
			nMailto++
		case "http":
			nHTTP++
		default:
			nOther++
		}
	}

	post := msg.Header.Values("List-Unsubscribe-Post")
	oneClickHeader := len(post) == 1 && strings.EqualFold(strings.TrimSpace(post[0]), "List-Unsubscribe=One-Click")
	if len(post) > 0 && !oneClickHeader {
		v.postNotOneClick = true
	}
	v.manyHTTPS = nHTTPS > 1
	if len(post) > 0 && nHTTPS != 1 {
		v.postWithoutHTTPS = true
	}

	switch {
	case nHTTPS == 1 && oneClickHeader:
		v.form, v.why, v.approx = judgeCoverage(msg, raw, received, trustedEntries)
	case nHTTPS >= 1:
		v.form = formHTTPSOnly
	case nMailto >= 1:
		v.form = formMailtoOnly
	default:
		v.form = formNone
		v.noneMalformed = malformed
		v.noneHTTPOnly = nHTTP > 0
		v.noneOtherScheme = nOther > 0
	}
	return v
}

// judgeCoverage applies the three-part rule in the file comment.
func judgeCoverage(msg *mime.Message, raw []byte, received time.Time, trustedEntries []string) (form unsubForm, why int, approx bool) {
	var covering []dkimverify.Signature
	for _, s := range dkimverify.Signatures(raw) {
		if s.Covers("List-Unsubscribe") && s.Covers("List-Unsubscribe-Post") {
			covering = append(covering, s)
		}
	}
	if len(covering) == 0 {
		return formOneClickUncovered, whyNoCoveringSig, false
	}
	ar := ml.TopmostTrustedAuthResults(msg.Header.Values("Authentication-Results"), ml.TrustedAt(trustedEntries, received))
	var passes []ml.ResultClause
	for _, c := range ar.Clauses {
		if c.Method == "dkim" && c.Result == "pass" {
			passes = append(passes, c)
		}
	}
	if len(passes) == 0 {
		return formOneClickUncovered, whyNoTrustedPass, false
	}
	unnamed := false
	for _, c := range passes {
		doms := passDomains(c)
		if len(doms) == 0 {
			unnamed = true
			continue
		}
		for _, s := range covering {
			for _, d := range doms {
				if d == s.Domain {
					return formOneClickCovered, 0, false
				}
			}
		}
	}
	if unnamed {
		return formOneClickCovered, 0, true
	}
	return formOneClickUncovered, whyWrongSig, false
}

// passDomains is the signing domain(s) a dkim clause names: header.d, else the
// domain of header.i (with any leading subdomain left to the d= match below,
// so an i= is compared as written and by its parent labels).
func passDomains(c ml.ResultClause) []string {
	var out []string
	for _, d := range c.Props["header.d"] {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, i := range c.Props["header.i"] {
		i = strings.ToLower(strings.TrimSpace(i))
		if at := strings.LastIndexByte(i, '@'); at >= 0 {
			i = i[at+1:]
		}
		// An i= domain is the d= domain or a subdomain of it: offer every parent.
		for i != "" && strings.Contains(i, ".") {
			out = append(out, i)
			_, rest, ok := strings.Cut(i, ".")
			if !ok {
				break
			}
			i = rest
		}
	}
	return out
}

type unsubSender struct {
	forms [numUnsubForms]int
}

func (s *unsubSender) best() unsubForm {
	for f := unsubForm(0); f < numUnsubForms; f++ {
		if s.forms[f] > 0 {
			return f
		}
	}
	return formNone
}

type unsubAgg struct {
	examined   int // messages classified
	unreadable int // blob or MIME failure: NOT classified
	skipped    int // drafts and mail Mailroom wrote
	fromUser   int // from one of the user's own addresses (not a sender)
	unkeyed    int // no List-Id and no From: the ranking skips these, so does this

	msgs    [numUnsubForms]int
	why     [numWhy]int
	approx  int // covered on the approximation
	bothURI int // https and mailto together (counted under the best form)

	noneAbsent, noneMalformed, noneHTTPOnly, noneOther int
	postWithoutHTTPS, postNotOneClick, manyHTTPS       int

	senders map[string]*unsubSender
}

func newUnsubAgg() *unsubAgg { return &unsubAgg{senders: map[string]*unsubSender{}} }

func (a *unsubAgg) merge(b *unsubAgg) {
	a.examined += b.examined
	a.unreadable += b.unreadable
	a.skipped += b.skipped
	a.fromUser += b.fromUser
	a.unkeyed += b.unkeyed
	for i := range a.msgs {
		a.msgs[i] += b.msgs[i]
	}
	for i := range a.why {
		a.why[i] += b.why[i]
	}
	a.approx += b.approx
	a.bothURI += b.bothURI
	a.noneAbsent += b.noneAbsent
	a.noneMalformed += b.noneMalformed
	a.noneHTTPOnly += b.noneHTTPOnly
	a.noneOther += b.noneOther
	a.postWithoutHTTPS += b.postWithoutHTTPS
	a.postNotOneClick += b.postNotOneClick
	a.manyHTTPS += b.manyHTTPS
	for k, s := range b.senders {
		t := a.senders[k]
		if t == nil {
			t = &unsubSender{}
			a.senders[k] = t
		}
		for i := range s.forms {
			t.forms[i] += s.forms[i]
		}
	}
}

// senderKey is the clean-up ranking's key: the list key when present, else the
// From address.
func unsubSenderKey(ref store.UnsubRef) string {
	if ref.ListKey != "" {
		return "list:" + ref.ListKey
	}
	if ref.FromAddress != "" {
		return "address:" + ref.FromAddress
	}
	return ""
}

func (a *unsubAgg) addMessage(ref store.UnsubRef, msg *mime.Message, raw []byte, trusted []string) {
	if ref.Draft || ref.LocallyAuthored {
		a.skipped++
		return
	}
	if ref.FromUser {
		a.fromUser++
		return
	}
	key := unsubSenderKey(ref)
	if key == "" {
		a.unkeyed++
		return
	}
	v := classifyUnsub(msg, raw, ref.ReceivedAt, trusted)
	a.examined++
	a.msgs[v.form]++
	if v.form == formOneClickUncovered {
		a.why[v.why]++
	}
	if v.approx {
		a.approx++
	}
	if v.form == formNone {
		switch {
		case v.noneMalformed:
			a.noneMalformed++
		case v.noneHTTPOnly:
			a.noneHTTPOnly++
		case v.noneOtherScheme:
			a.noneOther++
		default:
			a.noneAbsent++
		}
	}
	if v.postWithoutHTTPS {
		a.postWithoutHTTPS++
	}
	if v.postNotOneClick {
		a.postNotOneClick++
	}
	if v.manyHTTPS {
		a.manyHTTPS++
	}
	uris, _ := parseUnsubURIs(msg.Header.Values("List-Unsubscribe"))
	var hasHTTPS, hasMailto bool
	for _, u := range uris {
		l := strings.ToLower(u)
		hasHTTPS = hasHTTPS || strings.HasPrefix(l, "https://")
		hasMailto = hasMailto || strings.HasPrefix(l, "mailto:")
	}
	if hasHTTPS && hasMailto {
		a.bothURI++
	}
	s := a.senders[key]
	if s == nil {
		s = &unsubSender{}
		a.senders[key] = s
	}
	s.forms[v.form]++
}

func unsubReportForUser(ctx context.Context, d *deps, userID ulid.ULID, trusted []string) (*unsubAgg, error) {
	agg := newUnsubAgg()
	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return nil, err
	}
	master, err := d.keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("unsubscribe-report: master key: %w", err)
	}
	dek, err := crypto.DeriveKey(master, userID[:], syncrunner.MailBlobInfoV1)
	crypto.Zero(master)
	if err != nil {
		return nil, fmt.Errorf("unsubscribe-report: derive mail dek: %w", err)
	}
	defer crypto.Zero(dek)

	const batch = 200
	var after ulid.ULID
	for {
		var page []store.UnsubRef
		if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			var e error
			page, e = tx.UnsubRefsAfter(ctx, after, batch)
			return e
		}); err != nil {
			return nil, fmt.Errorf("unsubscribe-report: walk messages: %w", err)
		}
		if len(page) == 0 {
			break
		}
		for _, ref := range page {
			after = ref.ID
			if ref.Draft || ref.LocallyAuthored {
				agg.skipped++
				continue
			}
			if ref.FromUser {
				agg.fromUser++
				continue
			}
			raw, err := readMailBlob(ctx, blobs, userID, dek, ref.ContentHash)
			if err != nil {
				agg.unreadable++
				d.log.Warn("unsubscribe-report: read blob failed", "message", ref.ID, "err", err)
				continue
			}
			msg, err := mime.ParseBytes(raw)
			if err != nil {
				agg.unreadable++
				d.log.Warn("unsubscribe-report: parse failed", "message", ref.ID, "err", err)
				continue
			}
			agg.addMessage(ref, msg, raw, trusted)
		}
	}
	return agg, nil
}

func (a *unsubAgg) print(w io.Writer, label string, trustedIDs, top int) {
	p := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	p("\n=== %s: corpus ===\n", label)
	p("  messages examined                %d\n", a.examined)
	p("  skipped (drafts, mail Mailroom wrote)  %d\n", a.skipped)
	p("  skipped (from your own addresses) %d\n", a.fromUser)
	p("  skipped (no List-Id and no From) %d\n", a.unkeyed)
	if a.examined == 0 {
		p("  — no messages examined; every count below is vacuous (0 of 0).\n")
	}
	if a.unreadable > 0 {
		p("  ⚠ unreadable (blob or MIME)       %d — NOT examined, so every count below is a\n", a.unreadable)
		p("    LOWER BOUND over what this report could actually read.\n")
	}
	p("  trusted authserv-ids configured  %d\n", trustedIDs)
	if trustedIDs == 0 {
		p("  ⚠ none are configured, so no Authentication-Results header is believed and the\n")
		p("    covered count below is structurally 0; it says nothing about this mailbox.\n")
	}
	p("  Nothing is fetched or resolved: DKIM is judged from stored Authentication-Results\n")
	p("  plus each DKIM-Signature's h= tag (see below), never re-verified.\n")

	p("\n=== %s: messages by form (best form per message; https+mailto counts as https) ===\n", label)
	for f := unsubForm(0); f < numUnsubForms; f++ {
		p("  %-44s %9d\n", unsubFormNames[f], a.msgs[f])
	}
	p("  messages carrying both an https and a mailto URI (counted under the best form)  %d\n", a.bothURI)
	p("\n  one-click but NOT covered, by reason:\n")
	for i := 0; i < numWhy; i++ {
		p("    %-78s %6d\n", unsubWhyNames[i], a.why[i])
	}
	p("  ⚠ APPROXIMATION: the store keeps the receiving server's Authentication-Results, not\n")
	p("    which signature passed. When the passing dkim clause names its domain (header.d or\n")
	p("    header.i) the covering signature must match it. When it names none, \"covered\" means\n")
	p("    a pass result plus a signature whose h= lists both headers. Covered on that fallback: %d of %d.\n",
		a.approx, a.msgs[formOneClickCovered])
	p("  Not checked: body hash, signature value, over-signed duplicates of the headers.\n")

	p("\n=== %s: where the odd ones landed ===\n", label)
	p("  none, no List-Unsubscribe header     %9d\n", a.noneAbsent)
	p("  none, malformed List-Unsubscribe     %9d\n", a.noneMalformed)
	p("  none, only http: URIs (not https)    %9d\n", a.noneHTTPOnly)
	p("  none, only other schemes             %9d\n", a.noneOther)
	p("  List-Unsubscribe-Post but not one single https URI  %d\n", a.postWithoutHTTPS)
	p("  List-Unsubscribe-Post with another value, or repeated  %d\n", a.postNotOneClick)
	p("  more than one https URI (one-click not offered)    %d\n", a.manyHTTPS)

	p("\n=== %s: senders (list key when present, else From address) ===\n", label)
	var withForm, bestOf [numUnsubForms]int
	for _, s := range a.senders {
		for f := unsubForm(0); f < numUnsubForms; f++ {
			if s.forms[f] > 0 {
				withForm[f]++
			}
		}
		bestOf[s.best()]++
	}
	p("  distinct senders                 %d\n", len(a.senders))
	p("  %-44s %12s %12s\n", "form", "senders with", "best form of")
	for f := unsubForm(0); f < numUnsubForms; f++ {
		p("  %-44s %12d %12d\n", unsubFormNames[f], withForm[f], bestOf[f])
	}
	p("  \"senders with\": at least one message in that form (a sender can appear in several);\n")
	p("  \"best form of\": each sender once, under its best form (sums to the distinct senders).\n")
	for _, f := range []unsubForm{formOneClickCovered, formOneClickUncovered} {
		a.printTop(w, f, top)
	}
}

func (a *unsubAgg) printTop(w io.Writer, f unsubForm, top int) {
	type kv struct {
		k string
		n int
	}
	var rows []kv
	for k, s := range a.senders {
		if s.forms[f] > 0 {
			rows = append(rows, kv{k, s.forms[f]})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].n != rows[j].n {
			return rows[i].n > rows[j].n
		}
		return rows[i].k < rows[j].k
	})
	shown := len(rows)
	if shown > top {
		shown = top
	}
	_, _ = fmt.Fprintf(w, "\n  %s: showing %d of %d sender(s) (--top %d)\n", unsubFormNames[f], shown, len(rows), top)
	for _, r := range rows[:shown] {
		_, _ = fmt.Fprintf(w, "    %6d  %s\n", r.n, printableTrunc(r.k, 80))
	}
}
