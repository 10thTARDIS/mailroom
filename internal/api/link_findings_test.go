// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"mailroom/internal/linkcheck"
	"mailroom/internal/store"
)

func knownExample() *linkcheck.Known {
	return linkcheck.NewKnown([]string{"mail.example.org", "example.com"})
}

const hostileFixture = `<p>` +
	`<a href="https://bank.example@evil.example.net/login">Sign in</a> ` +
	`<a href="https://www.example.com/news">Read more</a> ` +
	`<a href="http://old.example.org/page">an old list</a> ` +
	`<a href="https://examp1e.com/account">your account</a> ` +
	`<a href="https://shop.example.net/a">https://www.example.com/a</a> ` +
	`<a href="https://xn--bcher-kva.example/">Buecher</a> ` +
	`<a href="https://192.0.2.7/x">files</a> ` +
	"<a href=\"https://pаypal.com/\">pay</a> " +
	`<a href="mailto:me@example.com">mail me</a>` +
	`</p>`

func findingsBySignal(entries []linkEntry) map[string][]int {
	m := map[string][]int{}
	for _, e := range entries {
		for _, f := range e.Findings {
			m[f.Signal] = append(m[f.Signal], e.Index)
		}
	}
	return m
}

func newRun(warn ...linkcheck.Signal) *linkRun {
	w := map[linkcheck.Signal]bool{}
	for _, s := range warn {
		w[s] = true
	}
	return &linkRun{checker: linkcheck.Checker{Known: knownExample()}, warn: w, emailID: "01J0EXAMPLEEMAIL00000001"}
}

// Each signal fires on its seeded case and on nothing else, with the link's
// index in document order (mailto is not a link and takes no index).
func TestLinkFindingsPerSignalOnFixture(t *testing.T) {
	entries := newRun().htmlLinkEntries(SanitizeHTML(hostileFixture), "1")
	if len(entries) != 8 {
		t.Fatalf("links = %d, want 8 (mailto carries none): %+v", len(entries), entries)
	}
	want := map[string][]int{
		"userinfo":       {0},
		"insecure":       {2},
		"lookalikeKnown": {3},
		"textMismatch":   {4},
		"punycode":       {5, 7},
		"ipLiteral":      {6},
		"confusableHost": {7},
	}
	got := findingsBySignal(entries)
	for sig, idx := range want {
		if strings.Join(strSlice(got[sig]), ",") != strings.Join(strSlice(idx), ",") {
			t.Errorf("signal %s fired on %v, want %v", sig, got[sig], idx)
		}
	}
	if len(got) != len(want) {
		t.Errorf("signals seen = %v, want only %v", got, want)
	}
	// The ordinary link is index 1 and carries no finding; the real href and
	// host are reported, with xn-- decoded for display.
	if e := entries[1]; len(e.Findings) != 0 || e.Href != "https://www.example.com/news" {
		t.Errorf("ordinary link = %+v", e)
	}
	if entries[5].Host != "bücher.example" {
		t.Errorf("punycode host shown as %q, want it decoded", entries[5].Host)
	}
	for _, e := range entries {
		for _, f := range e.Findings {
			if f.Strength != "annotate" {
				t.Errorf("%s is %q with no signal configured WARN", f.Signal, f.Strength)
			}
		}
	}
}

func strSlice(in []int) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(rune('0' + v))
	}
	return out
}

// Ordinary commercial mail: click-tracked links, an ESP host that is not the
// text's domain, plain http, a legitimate IDN. None of the signals that are
// candidates for WARN (userinfo, lookalikeKnown, confusableHost) fires.
func TestOrdinaryNewsletterRaisesNoWarnCandidate(t *testing.T) {
	news := `<table><tr><td>` +
		`<a href="https://click.esp.example.net/t/abc123?u=https%3A%2F%2Fwww.example.com%2Fsale">Shop the sale</a> ` +
		`<a href="https://click.esp.example.net/t/def456">www.news-shop.example</a> ` +
		`<a href="http://lists.example.org/archive/2019">Archive</a> ` +
		`<a href="https://xn--bcher-kva.example/neu">Neue Bücher</a> ` +
		`<a href="https://www.example.com/unsubscribe">Unsubscribe</a>` +
		`</td></tr></table>`
	entries := newRun().htmlLinkEntries(SanitizeHTML(news), "1")
	if len(entries) != 5 {
		t.Fatalf("links = %d, want 5", len(entries))
	}
	got := findingsBySignal(entries)
	for _, sig := range []string{"userinfo", "lookalikeKnown", "confusableHost", "ipLiteral"} {
		if len(got[sig]) != 0 {
			t.Errorf("ordinary newsletter fired %s on %v", sig, got[sig])
		}
	}
}

// Plain-text bodies get findings from the URLs in the text.
func TestPlainTextLinksGetFindings(t *testing.T) {
	text := "See https://bank.example@evil.example.net/login. Or (http://old.example.org/x), and www.example.com.\n"
	entries := newRun().plainLinkEntries(text, "1")
	if len(entries) != 2 {
		t.Fatalf("links = %+v", entries)
	}
	if entries[0].Href != "https://bank.example@evil.example.net/login" || entries[0].Type != "text/plain" ||
		entries[0].Findings[0].Signal != "userinfo" {
		t.Errorf("first = %+v (trailing punctuation must not be part of the href)", entries[0])
	}
	if entries[1].Href != "http://old.example.org/x" || entries[1].Findings[0].Signal != "insecure" {
		t.Errorf("second = %+v", entries[1])
	}
}

func guardedValue(t *testing.T, run *linkRun, guard bool, body string) string {
	t.Helper()
	raw := "From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" + body + "\r\n"
	var r *linkRun
	if run != nil {
		cp := *run
		cp.guard = guard
		r = &cp
	}
	b := buildEmailBody([]byte(raw), hashOf(raw), bodyArgs{FetchHTMLBodyValues: true, GuardLinks: guard, links: r})
	v, _ := b.values["1"].(map[string]any)
	if v == nil {
		t.Fatalf("no body value for part 1: %v", b.values)
	}
	return v["value"].(string)
}

// With no signal configured WARN (the launch posture) guardLinks changes
// nothing at all: the HTML is byte-identical to the unguarded render and to
// SanitizeHTML.
func TestGuardLinksIsByteIdenticalWithNoWarnSignal(t *testing.T) {
	plain := guardedValue(t, nil, false, hostileFixture)
	if strings.TrimSpace(plain) != SanitizeHTML(hostileFixture) {
		t.Fatal("the unguarded render is not SanitizeHTML: the baseline is wrong")
	}
	guarded := guardedValue(t, newRun(), true, hostileFixture)
	if guarded != plain {
		t.Errorf("guardLinks with every signal annotating changed the HTML:\n got %s\nwant %s", guarded, plain)
	}
	if strings.Contains(guarded, "/go/") {
		t.Error("a /go/ route appeared with no WARN signal")
	}
}

// With userinfo and ipLiteral forced to WARN, exactly those two anchors are
// rewritten, to the index route, and nothing else changes.
func TestGuardLinksRewritesExactlyTheWarnAnchors(t *testing.T) {
	run := newRun(linkcheck.UserInfo, linkcheck.IPLiteral)
	base := SanitizeHTML(hostileFixture)
	guarded := strings.TrimSpace(guardedValue(t, run, true, hostileFixture))

	for _, route := range []string{`href="/go/01J0EXAMPLEEMAIL00000001/1/0"`, `href="/go/01J0EXAMPLEEMAIL00000001/1/6"`} {
		if !strings.Contains(guarded, route) {
			t.Errorf("missing %s in %s", route, guarded)
		}
	}
	if n := strings.Count(guarded, "/go/"); n != 2 {
		t.Errorf("%d anchors rewritten, want exactly 2: %s", n, guarded)
	}
	// Fails closed: no part of either destination remains.
	for _, leak := range []string{"evil.example.net", "bank.example@", "192.0.2.7"} {
		if strings.Contains(guarded, leak) {
			t.Errorf("the rewritten HTML still names %q: %s", leak, guarded)
		}
	}
	// NEGATIVE CONTROL: every anchor that did not warn is untouched, including
	// the ordinary one and the ones that annotate.
	for _, keep := range []string{
		`href="https://www.example.com/news"`, `href="http://old.example.org/page"`,
		`href="https://examp1e.com/account"`, `href="https://xn--bcher-kva.example/"`,
		`href="mailto:me@example.com"`, `rel="noopener noreferrer nofollow"`,
	} {
		if !strings.Contains(guarded, keep) {
			t.Errorf("a non-warn anchor changed: %s missing from %s", keep, guarded)
		}
	}
	// Everything outside the two hrefs is the same document.
	undo := strings.NewReplacer(`/go/01J0EXAMPLEEMAIL00000001/1/0`, "https://bank.example@evil.example.net/login",
		`/go/01J0EXAMPLEEMAIL00000001/1/6`, "https://192.0.2.7/x").Replace(guarded)
	if undo != base {
		t.Errorf("more than the two hrefs changed:\n got %s\nwant %s", undo, base)
	}
	// The rewrite is the same index the findings report, so the route resolves.
	idx := newRun(linkcheck.UserInfo, linkcheck.IPLiteral).htmlLinkEntries(base, "1")
	if idx[0].Findings[0].Strength != "warn" || idx[6].Index != 6 || idx[6].Href != "https://192.0.2.7/x" {
		t.Errorf("findings and rewrite disagree: %+v", idx)
	}
}

// guardLinks off means no rewrite even when a signal is WARN.
func TestGuardLinksOffNeverRewrites(t *testing.T) {
	got := strings.TrimSpace(guardedValue(t, newRun(linkcheck.UserInfo), false, hostileFixture))
	if got != SanitizeHTML(hostileFixture) || strings.Contains(got, "/go/") {
		t.Errorf("a WARN signal rewrote without guardLinks: %s", got)
	}
}

// An agent (API key) always reads the real hrefs: guardLinks is ignored for a
// key, and the findings are still produced (ADR-063 section 9).
func TestAgentNeverGetsAGoRoute(t *testing.T) {
	a := &API{linkWarn: map[linkcheck.Signal]bool{linkcheck.UserInfo: true}}
	args := bodyArgs{GuardLinks: true}
	props := map[string]bool{"linkFindings": true, "bodyValues": true}

	session := a.linkRunFor(context.Background(), knownExample(), "E1", props, args)
	if session == nil || !session.guard {
		t.Fatalf("CONTROL FAILED: a session asking for guardLinks does not get it: %+v", session)
	}
	agent := withPrincipal(context.Background(), newPrincipal(store.APIKey{}, ""))
	run := a.linkRunFor(agent, knownExample(), "E1", props, args)
	if run == nil || run.guard {
		t.Fatalf("an API key got guardLinks: %+v", run)
	}
	raw := guardedValue(t, run, run.guard, hostileFixture)
	if strings.Contains(raw, "/go/") || !strings.Contains(raw, "evil.example.net") {
		t.Errorf("an agent's body has a /go/ route or lost its real href: %s", raw)
	}
	// The findings are the agent's, with the real href beside the signal.
	raw2 := "From: a@example.com\r\nSubject: s\r\nContent-Type: text/html\r\n\r\n" + hostileFixture + "\r\n"
	b := buildEmailBody([]byte(raw2), hashOf(raw2), bodyArgs{links: run})
	if len(b.links) == 0 || b.links[0].Href != "https://bank.example@evil.example.net/login" || !b.links[0].warns() {
		t.Errorf("agent findings = %+v", b.links)
	}
	// Asking with no property and no guardLinks analyses nothing.
	if a.linkRunFor(context.Background(), nil, "E1", map[string]bool{"bodyValues": true}, bodyArgs{}) != nil {
		t.Error("link analysis ran for a request that asked for none")
	}
}

func TestParseLinkWarnSignals(t *testing.T) {
	got, err := ParseLinkWarnSignals(" userinfo, LookalikeKnown ,,")
	if err != nil || !got[linkcheck.UserInfo] || !got[linkcheck.LookalikeKnown] || len(got) != 2 {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseLinkWarnSignals(""); err != nil || len(got) != 0 {
		t.Errorf("empty = %v, %v: the default must warn on nothing", got, err)
	}
	if _, err := ParseLinkWarnSignals("userinfo,punnycode"); err == nil || !strings.Contains(err.Error(), "punnycode") {
		t.Errorf("a misspelt signal must be an error naming it, got %v", err)
	}
}

// The compose path never sees link analysis: outbound sanitising keeps its
// anchors exactly and never produces a /go/ route.
func TestOutboundSanitizeIsUnchangedByLinkAnalysis(t *testing.T) {
	out := SanitizeOutboundHTML(hostileFixture)
	if strings.Contains(out, "/go/") || !strings.Contains(out, `href="https://bank.example@evil.example.net/login"`) ||
		strings.Contains(out, "noopener") {
		t.Errorf("outbound = %s", out)
	}
}

// findings are listed per part for a real MIME message, each part once.
func TestLinkFindingsPropertyOverAlternativeMessage(t *testing.T) {
	raw := "From: a@example.com\r\nTo: b@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=\"b\"\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\nvisit http://old.example.org/x now\r\n" +
		"--b\r\nContent-Type: text/html\r\n\r\n<a href=\"https://bank.example@evil.example.net/\">go</a>\r\n--b--\r\n"
	run := newRun()
	run.findings = true
	b := buildEmailBody([]byte(raw), hashOf(raw), bodyArgs{links: run})
	got := linkFindingsProperty(b).([]linkEntry)
	if len(got) != 2 || got[0].PartID != "1" || got[0].Type != "text/plain" || got[1].PartID != "2" || got[1].Type != "text/html" {
		t.Fatalf("entries = %+v", got)
	}
	if linkFindingsProperty(&emailBody{}) == nil {
		t.Error("a message with no links must be an empty array, not null")
	}
	if linkFindingsProperty(&emailBody{unreadable: true}) != nil {
		t.Error("an unreadable message must be null")
	}
}

// The findings the API reports ARE linkcheck's: the same seeded links run
// through linkcheck directly (ExtractHTML / ExtractText + Checker) and through
// the render-time analysis give identical links, indexes, hosts and signals.
func TestLinkFindingsEqualLinkcheckDirectly(t *testing.T) {
	run := newRun()
	direct := linkcheck.Checker{Known: knownExample()}

	type row struct {
		Href, Host string
		Signals    []string
	}
	viaDirect := func(links []linkcheck.Link) []row {
		var out []row
		for _, l := range links {
			res := direct.Check(l)
			r := row{Href: l.Href, Host: res.Host, Signals: []string{}}
			for _, f := range res.Findings {
				if f.Signal != linkcheck.TextMismatchBroad {
					r.Signals = append(r.Signals, string(f.Signal))
				}
			}
			out = append(out, r)
		}
		return out
	}
	viaAPI := func(entries []linkEntry) []row {
		var out []row
		for i, e := range entries {
			if e.Index != i {
				t.Errorf("entry %d has index %d", i, e.Index)
			}
			r := row{Href: e.Href, Host: e.Host, Signals: []string{}}
			for _, f := range e.Findings {
				r.Signals = append(r.Signals, f.Signal)
			}
			out = append(out, r)
		}
		return out
	}

	sanitized := SanitizeHTML(hostileFixture)
	want, got := viaDirect(linkcheck.ExtractHTML(sanitized)), viaAPI(run.htmlLinkEntries(sanitized, "1"))
	if len(want) != 8 || !reflect.DeepEqual(want, got) {
		t.Errorf("HTML: linkcheck %+v\n API %+v", want, got)
	}
	// CONTROL: the comparison can see a difference (a different known set).
	other := (&linkRun{checker: linkcheck.Checker{}, emailID: "E"}).htmlLinkEntries(sanitized, "1")
	if reflect.DeepEqual(want, viaAPI(other)) {
		t.Error("CONTROL FAILED: findings did not change with the known-domain set, so the equality above proves little")
	}

	text := "See https://bank.example@evil.example.net/login. Or (http://old.example.org/x), and https://examp1e.com/a.\n"
	wantT, gotT := viaDirect(linkcheck.ExtractText(text)), viaAPI(run.plainLinkEntries(text, "1"))
	if len(wantT) != 3 || !reflect.DeepEqual(wantT, gotT) {
		t.Errorf("text: linkcheck %+v\n API %+v", wantT, gotT)
	}
}

// Q130: punycode and insecure may annotate but never warn, so the operator
// setting refuses them outright rather than accepting a decision the ADR forbids.
func TestLinkWarnSignalsRefusesTheNeverWarnSignals(t *testing.T) {
	for _, s := range []string{"punycode", "insecure", "userinfo,Insecure"} {
		if _, err := ParseLinkWarnSignals(s); err == nil {
			t.Errorf("ParseLinkWarnSignals(%q) accepted a signal that must never warn", s)
		}
	}
	got, err := ParseLinkWarnSignals("userinfo, lookalikeKnown")
	if err != nil || !got["userinfo"] || !got["lookalikeKnown"] {
		t.Fatalf("the promotable signals must still be accepted: %v, %v", got, err)
	}
}

// The warning page emphasises `domain`; it must be the public-suffix answer,
// private section included, never a two-label guess.
func TestLinkEntryDomainIsThePublicSuffixAnswer(t *testing.T) {
	for host, want := range map[string]string{
		"https://login.evil.github.io/x":  "evil.github.io",
		"https://www.bank.example.co.uk/": "example.co.uk",
		"https://192.0.2.1/":              "",
	} {
		res := linkcheck.Checker{}.Check(linkcheck.Link{Href: host})
		if res.Registrable != want {
			t.Errorf("%s: domain %q, want %q", host, res.Registrable, want)
		}
	}
}
