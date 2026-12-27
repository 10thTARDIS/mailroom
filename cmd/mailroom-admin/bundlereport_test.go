// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"

	"mailroom/internal/mime"
	"mailroom/internal/store"
)

// bundle-report on a synthetic mailbox (#330): one sender per case. The header
// facts come through the SHIPPED parser and projection (mime.ParseBytes then
// factsFromHeader), so the fixture does not encode our belief about what they
// hand over.

type bundleCase struct {
	name     string
	addr     string // From address, and the sender key when no List-Id
	headers  string // extra headers
	seenOf4  int    // how many of the sender's 4 messages are read
	written  bool
	answered bool
	starred  bool
}

const bundleNewsletterHeaders = "List-Id: <weekly.news.example.com>\r\n" +
	"List-Unsubscribe: <https://news.example.com/u/1>\r\n" +
	"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n" +
	"Precedence: bulk\r\n" +
	"DKIM-Signature: v=1; a=rsa-sha256; d=substack.com; s=s1; b=abc\r\n"

var bundleCases = []bundleCase{
	// Every signal, unread, never written to, never replied to or starred.
	{name: "clean", addr: "clean@news.example.com", headers: bundleNewsletterHeaders},
	// Every signal, but the user replied to it. THE NEGATIVE CONTROL.
	{name: "replied", addr: "replied@news.example.com", headers: strings.Replace(bundleNewsletterHeaders, "weekly.news", "replied.news", 1), answered: true},
	// Every signal, but the user starred it.
	{name: "starred", addr: "starred@news.example.com", headers: strings.Replace(bundleNewsletterHeaders, "weekly.news", "starred.news", 1), starred: true},
	// Every signal but read: the user reads every issue.
	{name: "read", addr: "read@news.example.com", headers: strings.Replace(bundleNewsletterHeaders, "weekly.news", "read.news", 1), seenOf4: 4},
	// Every signal but the user has written to the address.
	{name: "written", addr: "written@news.example.com", headers: strings.Replace(bundleNewsletterHeaders, "weekly.news", "written.news", 1), written: true},
	// List-Id only, unread.
	{name: "listid-only", addr: "a@lists.example.com", headers: "List-Id: <only.lists.example.com>\r\n"},
	// List-Unsubscribe only, unread.
	{name: "unsub-only", addr: "b@shop.example.com", headers: "List-Unsubscribe: <mailto:u@shop.example.com>\r\n"},
	// A person: no bulk header at all, read.
	{name: "person", addr: "friend@example.org", seenOf4: 4},
}

func bundleFixture(t *testing.T) *bundleAgg {
	t.Helper()
	agg := newBundleAgg()
	for _, c := range bundleCases {
		raw := "From: " + c.addr + "\r\nTo: you@example.com\r\nSubject: Issue\r\nMIME-Version: 1.0\r\n" +
			c.headers + "Content-Type: text/plain; charset=utf-8\r\n\r\nbody\r\n"
		msg, err := mime.ParseBytes([]byte(raw))
		if err != nil {
			t.Fatalf("%s: fixture does not parse: %v", c.name, err)
		}
		facts := factsFromHeader(msg)
		key := c.addr
		if lid := msg.Header.Get("List-Id"); lid != "" {
			key = strings.Trim(strings.ToLower(lid), "<>")
		}
		for i := 0; i < 4; i++ {
			agg.add(store.BundleReportRow{
				ID: store.NewULID(), Key: key, Facts: facts,
				Seen: i < c.seenOf4, Answered: c.answered && i == 0, Flagged: c.starred && i == 0,
				Written: c.written,
			})
		}
	}
	return agg
}

func TestBundleReportCountsEverySignalAndTheCombination(t *testing.T) {
	agg := bundleFixture(t)
	per, combo, clean := agg.measure(0.25)

	type exp struct{ senders, replied, starred int }
	wantPer := []exp{
		{6, 1, 1}, // List-Id: the five newsletters and listid-only
		{6, 1, 1}, // List-Unsubscribe: the five newsletters and unsub-only
		{6, 1, 1}, // kind list or promotional: the five newsletters and listid-only (List-Id alone reads as a list)
		{5, 1, 1}, // ESP newsletter: the five newsletters
		{7, 1, 1}, // never written to: everyone but "written"
		{6, 1, 1}, // read rate under 0.25: all but "read" and "person"
	}
	for i, w := range wantPer {
		got := per[i]
		if got.senders != w.senders || got.messages != w.senders*4 || got.replied != w.replied || got.starred != w.starred {
			t.Errorf("signal %q: got senders=%d messages=%d replied=%d starred=%d, want senders=%d messages=%d replied=%d starred=%d",
				bundleSignals[i], got.senders, got.messages, got.replied, got.starred, w.senders, w.senders*4, w.replied, w.starred)
		}
	}
	// Every signal: clean, replied, starred (read has a read rate of 1, written was written to).
	if combo.senders != 3 || combo.messages != 12 || combo.replied != 1 || combo.starred != 1 || combo.repliedOr != 2 {
		t.Errorf("combination: got %+v, want 3 senders, 12 messages, 1 replied, 1 starred, 2 either", combo)
	}
	if clean.senders != 1 || clean.messages != 4 {
		t.Errorf("clean candidates: got %+v, want exactly the one clean sender", clean)
	}
}

// NEGATIVE CONTROL (#330): a sender the user replied to is never a clean
// candidate, even when every other signal holds.
func TestBundleReportRepliedSenderIsNeverClean(t *testing.T) {
	agg := newBundleAgg()
	row := func(key string, answered bool) store.BundleReportRow {
		raw := "From: " + key + "\r\nTo: you@example.com\r\nSubject: s\r\n" + bundleNewsletterHeaders + "\r\nbody\r\n"
		msg, err := mime.ParseBytes([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		return store.BundleReportRow{ID: store.NewULID(), Key: key, Facts: factsFromHeader(msg), Answered: answered}
	}
	agg.add(row("replied@news.example.com", true))
	agg.add(row("quiet@news.example.com", false))
	_, combo, clean := agg.measure(0.25)
	if combo.senders != 2 {
		t.Fatalf("both senders carry every signal, got %d in the combination", combo.senders)
	}
	if clean.senders != 1 {
		t.Fatalf("clean candidates: got %d, want 1 (the replied-to sender must be excluded)", clean.senders)
	}
}

func TestBundleReportPrintsBoundsAndNamesEmptySignals(t *testing.T) {
	var buf bytes.Buffer
	bundleFixture(t).print(&buf, "user x", 365, 0.25)
	out := buf.String()
	for _, w := range []string{"last 365 days", "limit                            none", "threshold              0.25", "false-bundle risk"} {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "EMPTY") {
		t.Errorf("no signal is empty in the fixture, output says so:\n%s", out)
	}

	// A mailbox of people: every bulk signal is empty and is named.
	people := newBundleAgg()
	msg, err := mime.ParseBytes([]byte("From: friend@example.org\r\nTo: you@example.com\r\nSubject: hi\r\n\r\nhi\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	people.add(store.BundleReportRow{ID: store.NewULID(), Key: "friend@example.org", Facts: factsFromHeader(msg), Seen: true})
	buf.Reset()
	people.print(&buf, "user y", 0, 0.25)
	for _, w := range []string{`EMPTY: no sender has the signal "List-Id present"`, `no sender has every signal`, "all mail (no date limit)"} {
		if !strings.Contains(buf.String(), w) {
			t.Errorf("empty-result output lacks %q:\n%s", w, buf.String())
		}
	}
	empty := newBundleAgg()
	buf.Reset()
	empty.print(&buf, "user z", 365, 0.25)
	if !strings.Contains(buf.String(), "0 of 0") {
		t.Errorf("no-mail output must say it is vacuous:\n%s", buf.String())
	}
}
