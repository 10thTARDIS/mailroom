// SPDX-License-Identifier: AGPL-3.0-only

package mailsync

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/gmaillabel"
	"mailroom/internal/gmailsync"
	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

// GMAIL SYNC GOES LIVE (#3, ADR-047 §8). These tests drive the real engine
// over the wire against the fake Gmail (internal/sync/gmailtest), which models
// what the live probe found. The store and ingester are the in-memory fakes of
// gmail_test.go; what the real store does with a Trash copy is proved against
// PostgreSQL in gmail_live_integration_test.go.

func (g *gmailStore) RecordGmailSetup(_ context.Context, _, _ ulid.ULID, codes []string, _ time.Time) error {
	g.setups = append(g.setups, append([]string{}, codes...))
	return nil
}

func (g *gmailStore) GmailCensusTaken(context.Context, ulid.ULID, ulid.ULID) (bool, error) {
	return g.census != nil, nil
}

func (g *gmailStore) RecordGmailCensus(_ context.Context, _, _ ulid.ULID, rep gmailsync.CensusSummary, _ time.Time) error {
	if g.censusErr != nil {
		return g.censusErr
	}
	g.census = &rep
	return nil
}

var (
	_ GmailSetupRecorder  = (*gmailStore)(nil)
	_ GmailCensusRecorder = (*gmailStore)(nil)
)

func (g *gmailStore) lastSetup(t *testing.T) []string {
	t.Helper()
	if len(g.setups) == 0 {
		t.Fatal("no Gmail setup state was recorded")
	}
	return g.setups[len(g.setups)-1]
}

// hiddenRig is a gmail rig whose server lists only INBOX and the named system
// mailboxes ("all", "trash", "spam").
func hiddenRig(t *testing.T, names ...string) *gmailRig {
	t.Helper()
	r := &gmailRig{t: t, g: gmailtest.New(t), st: newGmailStore(), ing: newGmailIngester(),
		clock: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	r.g.AddMailbox(&gmailtest.Mailbox{Name: "INBOX", Attrs: []string{`\HasNoChildren`}})
	for _, n := range names {
		switch n {
		case "all":
			r.g.AddMailbox(&gmailtest.Mailbox{Name: allMail, Attrs: []string{`\HasNoChildren`, `\All`}})
		case "trash":
			r.g.AddMailbox(&gmailtest.Mailbox{Name: "[Gmail]/Trash", Attrs: []string{`\HasNoChildren`, `\Trash`}})
		case "spam":
			r.g.AddMailbox(&gmailtest.Mailbox{Name: "[Gmail]/Spam", Attrs: []string{`\HasNoChildren`, `\Junk`}})
		}
	}
	r.cfg = r.g.Listen(sync.TLSInsecure)
	r.ing.st = r.st.fakeStore
	r.req = withCfg(testReq(), r.cfg)
	r.req.Gmail = &GmailSync{LabelSweepInterval: time.Hour}
	r.e = New(r.st, r.ing, sync.DialRead, WithClock(func() time.Time { return r.clock }), WithFetchChunk(4))
	return r
}

// ALL MAIL HIDDEN FROM IMAP: refused, never an empty sync, said in plain
// English naming the exact Gmail setting, recorded for the health panel, and
// cleared by itself on the first pass that finds All Mail listed.
func TestGmailAllMailHiddenRefusesThenClears(t *testing.T) {
	r := hiddenRig(t, "trash", "spam") // All Mail is the one hidden
	body := []byte("Message-ID: <a@example.com>\r\n\r\nx")

	sum, err := r.passErr()
	if !errors.Is(err, ErrGmailAllMailHidden) {
		t.Fatalf("hidden All Mail: err = %v, want ErrGmailAllMailHidden", err)
	}
	for _, want := range []string{"Settings", "See all settings", "Labels", "System labels", "Show in IMAP for All Mail"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if got := r.st.lastSetup(t); !reflect.DeepEqual(got, []string{gmaillabel.SetupAllMailHidden}) {
		t.Errorf("recorded setup = %v, want only %s", got, gmaillabel.SetupAllMailHidden)
	}
	if !reflect.DeepEqual(sum.GmailSetup, []string{gmaillabel.SetupAllMailHidden}) {
		t.Errorf("summary setup = %v", sum.GmailSetup)
	}
	// Never an empty view synced silently, and never the label folders as a fallback.
	if len(r.g.Selects()) != 0 || sum.MessagesIngested != 0 {
		t.Errorf("a refused pass selected %v and ingested %d", r.g.Selects(), sum.MessagesIngested)
	}

	// The person turns Show in IMAP on: All Mail is listed and the same engine
	// syncs on its next pass, and the recorded state is empty again.
	r.g.AddMailbox(&gmailtest.Mailbox{Name: allMail, Attrs: []string{`\HasNoChildren`, `\All`}})
	r.g.Append(allMail, &gmailtest.Message{Body: body, Labels: []string{`\Inbox`}, MsgID: 1, ThrID: 1})
	r.primeAllMail()
	sum = r.pass()
	if sum.MessagesIngested != 1 {
		t.Errorf("after the fix: ingested %d, want 1", sum.MessagesIngested)
	}
	if got := r.st.lastSetup(t); len(got) != 0 {
		t.Errorf("recorded setup after the fix = %v, want it cleared", got)
	}
}

// Trash or Spam hidden is a WARNING: the account syncs (All Mail is what is
// read), the state is recorded, and a missing Trash does not block. Decided
// from the model: Trash and Spam are read for the messages that LIVE there,
// and nothing in the model needs them to exist.
func TestGmailTrashAndSpamHiddenWarnButSync(t *testing.T) {
	r := hiddenRig(t, "all")
	r.g.Append(allMail, &gmailtest.Message{Body: []byte("Message-ID: <a@example.com>\r\n\r\nx"), Labels: []string{`\Inbox`}, MsgID: 1})
	r.primeAllMail()
	sum := r.pass()
	if sum.MessagesIngested != 1 {
		t.Fatalf("ingested %d, want 1: a hidden Trash/Spam must not stop All Mail syncing", sum.MessagesIngested)
	}
	want := []string{gmaillabel.SetupTrashHidden, gmaillabel.SetupSpamHidden}
	if got := r.st.lastSetup(t); !reflect.DeepEqual(got, want) {
		t.Errorf("recorded setup = %v, want %v", got, want)
	}
	if gmaillabel.HasBlocking(want) {
		t.Error("a hidden Trash or Spam is classed as blocking")
	}
}

// A system mailbox that STOPS BEING LISTED is hidden, not deleted: the
// folder-deletion reconciler must not drop its provenance and soft-delete what
// lives only there (ADR-047 §8).
func TestGmailHiddenTrashIsNotAFolderDeletion(t *testing.T) {
	r := newGmailRig(t, 0, 0)
	r.add(1, 100, nil)
	r.g.Append("[Gmail]/Trash", &gmailtest.Message{Body: []byte("Message-ID: <t@example.com>\r\n\r\nx"), MsgID: 50})
	r.primeAllMail()
	r.pass()
	trashRow := r.st.rows["[Gmail]/Trash"]
	if trashRow == nil || trashRow.specialUse != `\Trash` {
		t.Fatalf("the Trash row was not recorded with its role: %+v", trashRow)
	}

	r.g.RemoveMailbox("[Gmail]/Trash") // "Show in IMAP" turned off for Trash
	sum, err := r.passErr()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.st.deleteCalls) != 0 || sum.MailboxesDeleted != 0 {
		t.Errorf("a Gmail system mailbox that stopped being listed was reconciled as deleted: calls=%v deleted=%d",
			r.st.deleteCalls, sum.MailboxesDeleted)
	}
	if got := r.st.lastSetup(t); !reflect.DeepEqual(got, []string{gmaillabel.SetupTrashHidden}) {
		t.Errorf("recorded setup = %v, want the Trash warning", got)
	}

	// Control: an ordinary label folder that disappears IS reconciled, so the
	// absence above is the guard and not a reconciler that never runs.
	r.g.RemoveMailbox("Work")
	if _, err := r.passErr(); err != nil {
		t.Fatal(err)
	}
	if len(r.st.deleteCalls) != 1 {
		t.Errorf("a deleted label folder was not reconciled (control): %v", r.st.deleteCalls)
	}
}

// CENSUS FIRST: a newly enabled Gmail account's first pass reads its size
// (no body), records it and imports nothing; the next pass imports.
func TestGmailFirstPassIsTheCensus(t *testing.T) {
	r := newGmailRig(t, 0, 0)
	r.req.Gmail.CensusFirst = true
	r.req.Gmail.DailyBudgetBytes = 1000
	r.add(6, 100, func(int) []string { return []string{`\Inbox`} })
	r.g.Append("[Gmail]/Trash", &gmailtest.Message{Body: []byte("Message-ID: <t@example.com>\r\n\r\nx"), MsgID: 50})
	r.primeAllMail()

	sum := r.pass()
	if sum.GmailCensus == nil || r.st.census == nil {
		t.Fatalf("no census was taken or recorded: summary=%v stored=%v", sum.GmailCensus, r.st.census)
	}
	if got := r.st.census.Messages; got != 7 {
		t.Errorf("census messages = %d, want 7 (6 in All Mail, 1 in Trash)", got)
	}
	if r.st.census.EstimatedBytes < 600 || r.st.census.DailyBudgetBytes != 1000 || r.st.census.DaysAtHistoryBudget < 1 {
		t.Errorf("census = %+v", *r.st.census)
	}
	served, bodies := r.g.BodyBytesServed()
	if served != 0 || bodies != 0 || sum.MessagesIngested != 0 {
		t.Errorf("the census pass downloaded %d bytes in %d bodies and ingested %d: nothing may be downloaded before the size is shown",
			served, bodies, sum.MessagesIngested)
	}
	for _, f := range r.g.Fetches() {
		if strings.Contains(f, "BODY") {
			t.Errorf("the census pass fetched a body: %s", f)
		}
	}

	// The next pass imports, and does not take a second census.
	r.st.census.Messages = 99 // a marker: a re-run would overwrite it with 7
	sum = r.pass()
	if sum.GmailCensus != nil || r.st.census.Messages != 99 {
		t.Error("the census ran again on the second pass")
	}
	if sum.MessagesIngested == 0 {
		t.Error("the import did not start on the pass after the census")
	}
}

// A census that cannot be recorded does not keep the mail from arriving: the
// import goes ahead (the daily budget still bounds it) and the failure is
// reported on that pass.
func TestGmailCensusFailureFailsOpenLoudly(t *testing.T) {
	r := newGmailRig(t, 0, 0)
	r.req.Gmail.CensusFirst = true
	r.st.censusErr = errors.New("disk full")
	r.add(2, 100, nil)
	r.primeAllMail()
	sum, err := r.passErr()
	if err != nil {
		t.Fatal(err)
	}
	if sum.MessagesIngested != 2 {
		t.Errorf("ingested %d, want 2: a failed census must not hold the import back", sum.MessagesIngested)
	}
	if len(sum.Errors) != 1 || !strings.Contains(sum.Errors[0].Err.Error(), "census") {
		t.Errorf("the census failure was not reported: %v", sum.Errors)
	}
}

// CHANGEDSINCE (ADR-047 §4, verified live §8): a label changed in Gmail is
// picked up by the CONDSTORE pass, with the label sweep OFF.
func TestGmailLabelChangeIsFoundByChangedSince(t *testing.T) {
	r := newGmailRig(t, 0, 0) // sweep disabled: only CONDSTORE can see it
	r.add(4, 100, func(int) []string { return []string{`\Inbox`} })
	r.primeAllMail()
	r.pass()
	r.g.ResetCounters()
	r.g.SetLabels(allMail, 3, "Receipts")
	sum := r.pass()
	if got := r.ing.changes[3]; !reflect.DeepEqual(got, []string{"Receipts"}) {
		t.Fatalf("the label change was not applied: %v", got)
	}
	if sum.GmailLabelSweeps != 0 {
		t.Errorf("the sweep ran (%d) although it is off", sum.GmailLabelSweeps)
	}
	found := false
	for _, f := range r.g.Fetches() {
		if strings.Contains(f, "CHANGEDSINCE") && strings.Contains(f, "X-GM-LABELS") {
			found = true
		}
	}
	if !found {
		t.Errorf("no FETCH ... CHANGEDSINCE with X-GM-LABELS was issued: %v", r.g.Fetches())
	}

	// Control: with MODSEQ NOT bumped by a label change and no sweep, the change
	// is NOT seen. That is what proves CHANGEDSINCE (and not something else)
	// found it above.
	r2 := newGmailRig(t, 0, 0)
	r2.g.LabelChangeBumpsModSeq = false
	r2.add(4, 100, func(int) []string { return []string{`\Inbox`} })
	r2.primeAllMail()
	r2.pass()
	r2.g.SetLabels(allMail, 3, "Receipts")
	r2.pass()
	if _, seen := r2.ing.changes[3]; seen {
		t.Error("control: a label change that does not bump MODSEQ was seen with no sweep; the test above does not prove CHANGEDSINCE")
	}
}

// NO QRESYNC (verified live, §8): an expunge from All Mail is not reported by
// VANISHED, so it is found by comparing the UIDs the server lists with the ones
// held — the observation the reaper makes.
func TestGmailExpungeIsFoundByComparingUIDs(t *testing.T) {
	r := newGmailRig(t, 0, 0)
	r.add(4, 100, nil)
	r.primeAllMail()
	r.pass()
	r.g.Expunge(allMail, 2)
	r.clock = r.clock.Add(48 * time.Hour) // past the observation cadence
	if _, err := r.passErr(); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.g.Commands() {
		u := strings.ToUpper(c)
		if strings.Contains(u, "QRESYNC") || strings.Contains(u, "VANISHED") {
			t.Errorf("a QRESYNC command was issued to a server that has none: %s", c)
		}
	}
	var observed []int64
	seen := false
	for _, c := range r.st.reapCalls {
		if c.MailboxID == r.st.rows[allMail].id {
			observed, seen = c.ObservedUIDs, true
		}
	}
	if !seen {
		t.Fatal("All Mail was never observed (UID SEARCH ALL): an expunge cannot be found")
	}
	if !sameSet(observed, 1, 3, 4) {
		t.Errorf("the observation listed %v, want the UIDs still present (1 3 4): UID 2 is the expunged one", observed)
	}
}
