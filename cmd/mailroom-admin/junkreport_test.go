// SPDX-License-Identifier: AGPL-3.0-only

package main

// junk-report (#312): the pure core, driven by a synthetic fixture. The real
// read-only proof and the "a rule's move is never counted" control run against a
// database (internal/store/junk_report_integration_test.go, CI only).

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"mailroom/internal/kind"
	"mailroom/internal/store"
)

var jrNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func jrAgo(days int) time.Time { return jrNow.AddDate(0, 0, -days) }

// jrFixture: account A holds both directions and a recurring sender; account B
// is empty.
func jrFixture() store.JunkReportData {
	a, b := store.NewULID(), store.NewULID()
	corr := func(dir, sender string, days int, sig store.JunkReportSignals) store.JunkReportCorrection {
		return store.JunkReportCorrection{AccountID: a, Direction: dir, Source: store.JunkSourceMove,
			CreatedAt: jrAgo(days), Sender: sender, Signals: sig}
	}
	into, out := store.JunkEvidenceJunk, store.JunkEvidenceNotJunk
	d := store.JunkReportData{
		Accounts: []store.JunkReportAccount{{ID: a, Name: "work"}, {ID: b, Name: "empty"}},
		Corrections: []store.JunkReportCorrection{
			corr(into, "s1@example.com", 100, store.JunkReportSignals{AuthFail: true, ListID: true}),
			corr(into, "s2@example.com", 10, store.JunkReportSignals{AuthFail: true}),
			corr(out, "s3@example.com", 5, store.JunkReportSignals{FirstTimeSender: true}),
			corr(into, "s4@example.com", 400, store.JunkReportSignals{}),
		},
	}
	// s1 is a list (List-Id, List-Unsubscribe with one-click post, bulk); s3 is a
	// person with a plain message.
	d.Corrections[0].Facts = kind.Facts{FromAddress: "s1@example.com", FromDomain: "example.com",
		ListID: "<news.example.com>", ListUnsubscribe: "<mailto:u@example.com>",
		ListUnsubscribePost: "List-Unsubscribe=One-Click", Precedence: "bulk", RecipientCount: 1}
	d.Corrections[2].Facts = kind.Facts{FromAddress: "s3@example.com", FromDomain: "example.com",
		Subject: "lunch?", RecipientCount: 1, IsReply: true}
	add := func(acct store.JunkReportAccount, sender string, days int, inJunk bool) {
		d.Arrivals = append(d.Arrivals, store.JunkReportArrival{AccountID: acct.ID, Sender: sender, ReceivedAt: jrAgo(days), InJunk: inJunk})
	}
	A, B := d.Accounts[0], d.Accounts[1]
	add(A, "s1@example.com", 200, true) // before the correction: not recurrence
	add(A, "s1@example.com", 50, true)
	add(A, "s1@example.com", 20, false)
	add(B, "s1@example.com", 20, false) // another account: not this account's recurrence
	add(A, "s3@example.com", 3, true)
	add(A, "s3@example.com", 2, false)
	return d
}

func TestJunkReportCountsBothDirectionsAndRecurrence(t *testing.T) {
	rep := buildJunkReport(store.NewULID(), jrFixture(), jrNow)
	a := rep.PerAccount[0]

	// windows: 30 days holds s2 (into) and s3 (out); 90 the same (s1 is 100 days
	// old); 365 adds s1; s4 (400 days) is only in all-history.
	want := [3][2]int{{1, 1}, {1, 1}, {2, 1}}
	if a.Window != want {
		t.Errorf("windows = %v, want %v", a.Window, want)
	}
	if a.All != [2]int{3, 1} {
		t.Errorf("all = %v, want [3 1]", a.All)
	}
	if got := a.Signal[0]; got != [2]int{2, 0} { // auth failed
		t.Errorf("auth-failed signal = %v, want [2 0]", got)
	}
	if got := a.Signal[7]; got != [2]int{0, 1} { // first-time sender
		t.Errorf("first-time signal = %v, want [0 1]", got)
	}

	into := a.Recurrence[jrInto]
	if want := (junkRecur{Senders: 3, Recurring: 1, Messages: 2, InJunk: 1, NotInJunk: 1, SendersInJunk: 1, SendersNotInJnk: 1}); into != want {
		t.Errorf("into-Junk recurrence = %+v, want %+v", into, want)
	}
	out := a.Recurrence[jrOut]
	if want := (junkRecur{Senders: 1, Recurring: 1, Messages: 2, InJunk: 1, NotInJunk: 1, SendersInJunk: 1, SendersNotInJnk: 1}); out != want {
		t.Errorf("out-of-Junk recurrence = %+v, want %+v", out, want)
	}
	// Messages and senders are counted apart: 2 messages came from 1 sender.
	if into.Messages == into.Recurring {
		t.Error("messages and senders must be counted separately")
	}
}

func TestJunkReportEmptyAccountSaysNoCorrections(t *testing.T) {
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), jrFixture(), jrNow)}, jrNow)
	text := buf.String()
	i := strings.Index(text, "account empty:")
	if i < 0 {
		t.Fatalf("no section for the empty account:\n%s", text)
	}
	section := text[i:]
	if j := strings.Index(section, "\n\n"); j > 0 {
		section = section[:j]
	}
	if !strings.Contains(section, "no corrections recorded") {
		t.Errorf("empty account section = %q, want \"no corrections recorded\"", section)
	}
	if strings.Contains(section, "%") || strings.Contains(section, " 0 into Junk") {
		t.Errorf("empty account printed a rate or zero count: %q", section)
	}
}

func TestJunkReportNoEvidenceAtAllSaysRecordingBegan(t *testing.T) {
	data := store.JunkReportData{Accounts: []store.JunkReportAccount{{ID: store.NewULID(), Name: "only"}}}
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), data, jrNow)}, jrNow)
	text := buf.String()
	for _, want := range []string{"no corrections recorded. Recording began when this instance reached 2.1.0", "TOTAL", "no corrections recorded"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "%") {
		t.Errorf("a report with no corrections printed a rate:\n%s", text)
	}
}

func TestJunkReportPrintsHistoryAndTheBound(t *testing.T) {
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), jrFixture(), jrNow)}, jrNow)
	text := buf.String()
	for _, want := range []string{
		"recording began when this instance reached 2.1.0; 400 days of history",
		"fewer than 40 corrections: rates are not meaningful",
		"not available: link signals",
		"senders corrected into Junk: 3",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "365 days: 2 into Junk, 1 out of Junk (fewer than 40 corrections: rates are not meaningful)") {
		t.Errorf("the window line must carry the bound:\n%s", text)
	}
	// 4 corrections is under the gate: no percentage may appear anywhere.
	if strings.Contains(text, "%)") {
		t.Errorf("a rate was printed below the gate:\n%s", text)
	}
}

func TestJunkReportShortHistoryIsSaid(t *testing.T) {
	d := jrFixture()
	d.Corrections = d.Corrections[1:3] // 10 and 5 days old: 10 days of history
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), d, jrNow)}, jrNow)
	text := buf.String()
	if !strings.Contains(text, "365 days: 1 into Junk, 1 out of Junk") || !strings.Contains(text, "[only 10 days of history]") {
		t.Errorf("a 365-day window over 10 days of history must say so:\n%s", text)
	}
}

func TestJunkReportRatesAppearAtTheGate(t *testing.T) {
	acct := store.NewULID()
	d := store.JunkReportData{Accounts: []store.JunkReportAccount{{ID: acct, Name: "busy"}}}
	for i := 0; i < junkReportGate; i++ {
		d.Corrections = append(d.Corrections, store.JunkReportCorrection{AccountID: acct, Direction: store.JunkEvidenceJunk,
			CreatedAt: jrAgo(1), Sender: "x@example.com", Signals: store.JunkReportSignals{AuthFail: i < 10}})
	}
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), d, jrNow)}, jrNow)
	text := buf.String()
	if !strings.Contains(text, "10 of 40 (25.0%)") {
		t.Errorf("40 corrections must print the rate:\n%s", text)
	}
	if strings.Contains(text, "into Junk (40 corrections; fewer than") {
		t.Errorf("the bound was printed at the gate size:\n%s", text)
	}
}

// A move a rule or an assistant made never enters junk evidence, so it reaches
// this report only as mail that now sits in Junk. It must not turn into a
// correction (the store-level control is the integration test).
func TestJunkReportMailInJunkWithoutEvidenceIsNotACorrection(t *testing.T) {
	acct := store.NewULID()
	d := store.JunkReportData{
		Accounts: []store.JunkReportAccount{{ID: acct, Name: "a"}},
		Arrivals: []store.JunkReportArrival{{AccountID: acct, Sender: "rule@example.com", ReceivedAt: jrAgo(2), InJunk: true}},
	}
	rep := buildJunkReport(store.NewULID(), d, jrNow)
	if rep.AnyCorrected || rep.PerAccount[0].All != [2]int{} || rep.PerAccount[0].Recurrence[jrInto].Senders != 0 {
		t.Errorf("mail in Junk without evidence was counted: %+v", rep.PerAccount[0])
	}
}

func TestJunkReportDoesNotMutateItsInput(t *testing.T) {
	d := jrFixture()
	snap := append([]store.JunkReportCorrection(nil), d.Corrections...)
	snapA := append([]store.JunkReportArrival(nil), d.Arrivals...)
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), d, jrNow)}, jrNow)
	if !reflect.DeepEqual(snap, d.Corrections) || !reflect.DeepEqual(snapA, d.Arrivals) {
		t.Error("the report changed its input rows")
	}
}

func TestJunkReportTotalSumsAccounts(t *testing.T) {
	d := jrFixture()
	reps := []junkUserReport{buildJunkReport(store.NewULID(), d, jrNow), buildJunkReport(store.NewULID(), d, jrNow)}
	var buf bytes.Buffer
	renderJunkReport(&buf, reps, jrNow)
	text := buf.String()
	i := strings.Index(text, "TOTAL")
	if i < 0 || !strings.Contains(text[i:], "all recorded history: 6 into Junk, 2 out of Junk") {
		t.Errorf("TOTAL must sum both users:\n%s", text)
	}
}

// An account name is the user's own text; a control sequence in it must not
// reach the operator's terminal.
func TestJunkReportStripsControlCharactersFromAccountNames(t *testing.T) {
	data := jrFixture()
	data.Accounts[0].Name = "work\x1b[2J\x07"
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{buildJunkReport(store.NewULID(), data, jrNow)}, jrNow)
	if strings.ContainsAny(buf.String(), "\x1b\x07") {
		t.Fatalf("control characters reached the output: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "account work") {
		t.Fatalf("the account's name is gone: %q", buf.String())
	}
}

func TestJunkReportCountsKindFromStoredHeaders(t *testing.T) {
	rep := buildJunkReport(store.NewULID(), jrFixture(), jrNow)
	a := rep.PerAccount[0]
	list := junkKindWant(t, jrFixture().Corrections[0].Facts)
	if list == string(kind.Personal) {
		t.Fatalf("fixture list mail classified as personal")
	}
	if got := a.Kind[list]; got == nil || got[jrInto] != 1 || got[jrOut] != 0 {
		t.Errorf("kind %q = %v, want 1 into Junk, 0 out", list, got)
	}
	if got := a.Kind[string(kind.Personal)]; got == nil || got[jrOut] != 1 || got[jrInto] != 0 {
		t.Errorf("kind personal = %v, want 0 into Junk, 1 out", got)
	}
	var buf bytes.Buffer
	renderJunkReport(&buf, []junkUserReport{rep}, jrNow)
	for _, want := range []string{"computed now from stored headers, the same way the category tabs compute them", "kind      personal"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("missing %q in:\n%s", want, buf.String())
		}
	}
}

func junkKindWant(t *testing.T, f kind.Facts) string {
	t.Helper()
	return string(kind.Classify(f).Kind)
}

func TestJunkESPNames(t *testing.T) {
	if junkESPName(kind.ESPNewsletter) != "newsletter" || junkESPName(kind.ESPNone) != "none" {
		t.Error("ESP class names")
	}
}
