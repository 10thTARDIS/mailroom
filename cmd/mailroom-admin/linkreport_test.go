// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"

	"mailroom/internal/linkcheck"
	"mailroom/internal/mime"
)

// link-report on a synthetic corpus (#317).
//
// The fixture is one linkSeed hostile link per signal plus ordinary
// newsletter-style mail. The messages go through the SHIPPED MIME parser and the
// SHIPPED sanitizer (addMessage), not a hand-built struct: a fixture that skips
// them encodes our belief about what the parser hands over, which is the thing
// under test.

func linkRawMail(contentType, body string) string {
	return "From: sender@example.org\r\nTo: you@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: " + contentType + "; charset=utf-8\r\n\r\n" + body + "\r\n"
}

func linkHTMLMail(body string) string {
	return linkRawMail("text/html", "<html><body>"+body+"</body></html>")
}

// The user knows these (written to / saved contact / own).
var linkFixtureKnown = []string{"bankofexample.com", "paypal.com"}

type linkSeed struct {
	name   string
	raw    string
	signal linkcheck.Signal
}

var linkSeededHostile = []linkSeed{
	{"userinfo", linkHTMLMail(`<a href="https://bankofexample.com@evil-one.test/login">Sign in</a>`), linkcheck.UserInfo},
	{"lookalike", linkHTMLMail(`<a href="https://paypa1.com/signin">Sign in</a>`), linkcheck.LookalikeKnown},
	{"textMismatch", linkHTMLMail(`<a href="https://evil-two.test/x">www.bankofexample.com/account</a>`), linkcheck.TextMismatch},
	{"confusable", linkHTMLMail("<a href=\"https://сар.test/\">Open</a>"), linkcheck.ConfusableHost},
	// A plain-text-only message: the URL is never linkified, but it is reported.
	{"ipLiteral (plain text)", linkRawMail("text/plain", "Your parcel: https://203.0.113.9/track?id=1 thanks"), linkcheck.IPLiteral},
}

// Ordinary mail: click-tracked links whose text names another domain, an http
// link from an old mailing list, a legitimate internationalised domain, and a
// link to a known domain with text for the SAME registrable domain.
var linkOrdinaryMail = []string{
	linkHTMLMail(`<p><a href="https://click.esp-mail.test/r/abc">https://shop.example.com/sale</a>
	<a href="https://click.esp-mail.test/r/def">Read more</a>
	<a href="https://click.esp-mail.test/r/ghi"><img src="https://img.example.com/a.png"></a></p>`),
	linkHTMLMail(`<a href="http://old-list.example.net/archive">archive</a> <a href="mailto:a@example.com">write</a>`),
	linkHTMLMail("<a href=\"https://münchen.example.com/\">München</a> <a href=\"https://россия.example.com/\">x</a>"),
	linkHTMLMail(`<a href="https://www.bankofexample.com/statements">bankofexample.com</a>`),
	linkRawMail("text/plain", "Newsletter. Unsubscribe: https://click.esp-mail.test/u/1"),
}

func runLinkFixture(t *testing.T, c linkcheck.Checker) *linkAgg {
	t.Helper()
	agg := newLinkAgg()
	i := 0
	feed := func(raw string) {
		t.Helper()
		msg, err := mime.ParseBytes([]byte(raw))
		if err != nil {
			t.Fatalf("fixture does not parse: %v", err)
		}
		i++
		agg.addMessage(strings.Repeat("0", 25)+string(rune('A'+i)), c, msg)
	}
	for _, s := range linkSeededHostile {
		feed(s.raw)
	}
	for _, raw := range linkOrdinaryMail {
		feed(raw)
	}
	return agg
}

func linkPrecise() []linkcheck.Signal {
	return []linkcheck.Signal{linkcheck.UserInfo, linkcheck.LookalikeKnown, linkcheck.TextMismatch,
		linkcheck.ConfusableHost, linkcheck.IPLiteral}
}

func TestLinkReportFindsEachSeededSignalExactlyOnce(t *testing.T) {
	agg := runLinkFixture(t, linkcheck.Checker{Known: linkcheck.NewKnown(linkFixtureKnown)})

	if want := len(linkSeededHostile) + len(linkOrdinaryMail); agg.messages != want {
		t.Fatalf("messages examined = %d, want %d", agg.messages, want)
	}
	for _, s := range linkSeededHostile {
		sa := agg.signals[s.signal]
		if sa.messages != 1 || sa.links != 1 || len(sa.hosts) != 1 {
			t.Errorf("%s: messages=%d links=%d hosts=%d, want exactly one of each (ordinary mail must add none)",
				s.signal, sa.messages, sa.links, len(sa.hosts))
		}
	}
	// The two signals ADR-063 says ordinary mail legitimately carries are
	// counted, not forbidden: the old-list http link, and the IDN link.
	if got := agg.signals[linkcheck.Insecure].links; got != 1 {
		t.Errorf("insecure links = %d, want 1 (the old mailing list)", got)
	}
	if got := agg.signals[linkcheck.Punycode].links; got != 3 {
		t.Errorf("punycode links = %d, want 3 (the two legitimate IDNs and the seeded Cyrillic host, which is an IDN too)", got)
	}
	// The broad mismatch is the NORMAL case for click-tracked mail, which is why
	// only the narrow form is a signal.
	if got := agg.signals[linkcheck.TextMismatchBroad].links; got < 2 {
		t.Errorf("textMismatchBroad links = %d, want the click-tracked and linkSeed mismatches", got)
	}
	if agg.messagesHit != len(linkSeededHostile) {
		t.Errorf("messages with a precise hit = %d, want %d (the linkSeed ones only)", agg.messagesHit, len(linkSeededHostile))
	}
	if agg.textLinks != 2 || agg.htmlLinks != 11 {
		t.Errorf("html/text links = %d/%d", agg.htmlLinks, agg.textLinks)
	}
}

// NEGATIVE CONTROL: remove one detector and its linkSeed case must go
// undetected, while every other signal is untouched. Without this, "each
// signal found once" could be satisfied by a report that finds everything for
// the wrong reason.
func TestLinkReportNegativeControlRemovedDetectorMissesItsSeed(t *testing.T) {
	base := runLinkFixture(t, linkcheck.Checker{Known: linkcheck.NewKnown(linkFixtureKnown)})
	for _, removed := range linkPrecise() {
		c := linkcheck.Checker{Known: linkcheck.NewKnown(linkFixtureKnown), Skip: map[linkcheck.Signal]bool{removed: true}}
		got := runLinkFixture(t, c)
		for _, s := range linkPrecise() {
			if s == removed {
				if got.signals[s].links != 0 {
					t.Errorf("with %s removed it still reports %d link(s)", s, got.signals[s].links)
				}
				continue
			}
			if got.signals[s].links != base.signals[s].links {
				t.Errorf("removing %s changed %s: %d -> %d", removed, s, base.signals[s].links, got.signals[s].links)
			}
		}
		if got.messagesHit != base.messagesHit-1 {
			t.Errorf("removing %s: messages hit %d -> %d, want one fewer", removed, base.messagesHit, got.messagesHit)
		}
	}
}

// With no known domains, the two known-dependent signals are silent: the
// report must say so rather than let the zero read as a clean mailbox.
func TestLinkReportEmptyKnownSetIsStated(t *testing.T) {
	agg := runLinkFixture(t, linkcheck.Checker{})
	for _, s := range []linkcheck.Signal{linkcheck.LookalikeKnown, linkcheck.TextMismatch} {
		if agg.signals[s].links != 0 {
			t.Errorf("%s fired with no known domains", s)
		}
	}
	var out bytes.Buffer
	agg.print(&out, "t", false)
	if !strings.Contains(out.String(), "known set is EMPTY") {
		t.Errorf("report does not say the known set is empty:\n%s", out.String())
	}
}

func TestLinkReportOutputPerSignalAndVerboseEscapesHosts(t *testing.T) {
	// A host carrying a terminal escape sequence and a newline.
	hostile := linkHTMLMail("<a href=\"https://evil\x1b[31m.test@host.test/\">x</a>" +
		"<a href=\"https://bankofexample.com@a\u202eb.test/\">y</a>")
	agg := newLinkAgg()
	msg, err := mime.ParseBytes([]byte(hostile))
	if err != nil {
		t.Fatal(err)
	}
	agg.addMessage("MSGID", linkcheck.Checker{Known: linkcheck.NewKnown(linkFixtureKnown)}, msg)
	// Feed hosts with controls directly too: the printer must not trust the sample.
	agg.samples[linkcheck.IPLiteral] = []linkSample{{messageID: "M", where: "html", host: "bad\x1b[2Jhost\nline", resembles: "x\x07y"}}
	agg.signals[linkcheck.IPLiteral].sampleSeen = 1

	var out bytes.Buffer
	agg.print(&out, "user X", true)
	s := out.String()
	for _, want := range []string{"messages examined", "links examined", "unreadable", "per signal", "distinct hosts"} {
		if want == "unreadable" {
			continue // only printed when non-zero
		}
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	for _, sig := range linkcheck.Signals {
		if !strings.Contains(s, string(sig)) {
			t.Errorf("output lacks a row for %s", sig)
		}
	}
	if strings.ContainsAny(s, "\x1b\x07\u202e") {
		t.Errorf("a control character reached the output: %q", s)
	}
	if !strings.Contains(s, "bad[2Jhostline") {
		t.Errorf("escaped host missing from the verbose sample:\n%s", s)
	}
	// Negative control for the assertion above: the raw string DOES contain one.
	if !strings.ContainsAny("bad\x1b[2Jhost", "\x1b") {
		t.Fatal("control check is vacuous")
	}
}

func TestLinkReportVerboseSampleIsBounded(t *testing.T) {
	agg := newLinkAgg()
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(`<a href="http://h` + strings.Repeat("x", i%5) + string(rune('a'+i%26)) + `.example.net/">l</a>`)
	}
	msg, err := mime.ParseBytes([]byte(linkHTMLMail(b.String())))
	if err != nil {
		t.Fatal(err)
	}
	agg.addMessage("M", linkcheck.Checker{}, msg)
	if got := len(agg.samples[linkcheck.Insecure]); got != linkSampleLimit {
		t.Fatalf("sample size = %d, want the bound %d", got, linkSampleLimit)
	}
	var out bytes.Buffer
	agg.print(&out, "u", true)
	if !strings.Contains(out.String(), "showing 10 of 40") {
		t.Errorf("the bound is not stated:\n%s", out.String())
	}
}

// "in HTML" counts only messages whose hit is in an HTML link, because only
// those can reach the warning page (plain-text URLs are never made into links).
// The seeded HTML signals count there; the plain-text-only IP literal does not.
// A message carrying the same link in both parts counts once in each column.
func TestLinkReportCountsHTMLHitsApart(t *testing.T) {
	agg := runLinkFixture(t, linkcheck.Checker{Known: linkcheck.NewKnown(linkFixtureKnown)})
	for _, s := range []linkcheck.Signal{linkcheck.UserInfo, linkcheck.LookalikeKnown, linkcheck.TextMismatch, linkcheck.ConfusableHost} {
		if sa := agg.signals[s]; sa.messages != 1 || sa.htmlMessages != 1 {
			t.Errorf("%s: messages=%d in HTML=%d, want 1 and 1", s, sa.messages, sa.htmlMessages)
		}
	}
	if sa := agg.signals[linkcheck.IPLiteral]; sa.messages != 1 || sa.htmlMessages != 0 {
		t.Errorf("plain-text IP literal: messages=%d in HTML=%d, want 1 and 0", sa.messages, sa.htmlMessages)
	}

	both := "From: sender@example.org\r\nTo: you@example.com\r\nSubject: s\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/alternative; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSign in: https://bankofexample.com@evil-one.test/login\r\n" +
		"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<a href=\"https://bankofexample.com@evil-one.test/login\">Sign in</a>\r\n--b--\r\n"
	msg, err := mime.ParseBytes([]byte(both))
	if err != nil {
		t.Fatal(err)
	}
	one := newLinkAgg()
	one.addMessage(strings.Repeat("0", 26), linkcheck.Checker{}, msg)
	if sa := one.signals[linkcheck.UserInfo]; sa.messages != 1 || sa.htmlMessages != 1 || sa.links != 2 {
		t.Errorf("same link in both parts: messages=%d in HTML=%d links=%d, want 1, 1, 2", sa.messages, sa.htmlMessages, sa.links)
	}
}
