// SPDX-License-Identifier: AGPL-3.0-only

package gmailprobe

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

const (
	boxAll    = "[Gmail]/All Mail"
	boxTrash  = "[Gmail]/Trash"
	boxSent   = "[Gmail]/Sent Mail"
	boxDrafts = "[Gmail]/Drafts"
	account   = "you@example.com"
)

// The planted foreign mail: the probe must never address a STORE, MOVE or
// EXPUNGE to any of it, and none of its labels may reach the report.
const secretLabel = "Secret-Label-Zed"

type env struct {
	t       *testing.T
	g       *gmailtest.Server
	wire    *sync.WireCounter
	dials   int
	foreign map[uint64]string // planted X-GM-MSGID -> where
}

func newEnv(t *testing.T) *env {
	t.Helper()
	g := gmailtest.New(t)
	g.StandardMailboxes()
	e := &env{t: t, g: g, wire: &sync.WireCounter{}, foreign: map[uint64]string{}}
	// A foreign message in INBOX and All Mail (labelled with a secret user
	// label and flagged \Deleted: a bare EXPUNGE would take it), one in Trash,
	// and Sent and Drafts mail (one Sent message that is NOT in All Mail).
	e.plant(&gmailtest.Message{MsgID: 9001, Labels: []string{`\Inbox`, secretLabel}, Flags: []string{`\Deleted`}, MessageID: "foreign-1@elsewhere.test", Body: []byte("Subject: Foreign subject one\r\n\r\nx")}, "INBOX", boxAll)
	e.plant(&gmailtest.Message{MsgID: 9002, Labels: []string{secretLabel}, Body: []byte("Subject: Foreign two\r\n\r\nx")}, boxAll)
	e.plant(&gmailtest.Message{MsgID: 9003, Labels: []string{}, Body: []byte("Subject: Foreign in Trash\r\n\r\nx")}, boxTrash)
	e.plant(&gmailtest.Message{MsgID: 9004, Labels: []string{`\Sent`}, Body: []byte("Subject: sent a\r\n\r\nx")}, boxSent, boxAll)
	e.plant(&gmailtest.Message{MsgID: 9005, Labels: []string{`\Sent`}, Body: []byte("Subject: sent b (not merged)\r\n\r\nx")}, boxSent)
	e.plant(&gmailtest.Message{MsgID: 9006, Labels: []string{`\Draft`}, Body: []byte("Subject: draft a\r\n\r\nx")}, boxDrafts, boxAll)
	return e
}

func (e *env) plant(m *gmailtest.Message, boxes ...string) uint64 {
	for _, b := range boxes {
		cp := *m
		e.g.Append(b, &cp)
	}
	e.foreign[m.MsgID] = strings.Join(boxes, ",")
	return m.MsgID
}

func (e *env) opts() Options {
	cfg := e.g.Listen(sync.TLSInsecure).WithWireCounter(e.wire)
	return Options{
		Address: account,
		Dial: func(ctx context.Context) (sync.ProbeSession, error) {
			e.dials++
			return sync.DialProbe(ctx, cfg)
		},
		WireBytes:    e.wire.Bytes,
		NewID:        func() string { return "01TESTPROBEID0000000000000" },
		Now:          func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) },
		PollAttempts: 2,
		PollInterval: time.Millisecond,
	}
}

func (e *env) writeOpts() Options {
	o := e.opts()
	o.Write, o.ConfirmThrowaway = true, true
	o.Send = func(_ context.Context, from, to string, msg []byte) error {
		// The world where Gmail keeps the header From as sent.
		id := headerOf(msg, "Message-ID")
		e.g.Deliver(headerOf(msg, "From"), strings.Trim(id, "<>"))
		return nil
	}
	return o
}

func headerOf(msg []byte, name string) string {
	for _, l := range strings.Split(string(msg), "\r\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func render(r *Report) string {
	var b bytes.Buffer
	r.Write(&b)
	return b.String()
}

// probeMsgIDs returns the X-GM-MSGIDs in INBOX whose Message-ID is the
// probe's own (the ones the probe APPENDed).
func (e *env) probeMsgIDs() map[uint64]bool {
	out := map[uint64]bool{}
	for _, m := range e.g.Messages("INBOX") {
		if strings.HasPrefix(m.MessageID, "<probe-") || strings.HasPrefix(m.MessageID, "probe-") {
			if !strings.Contains(m.MessageID, "-smtp@") {
				out[m.MsgID] = true
			}
		}
	}
	for _, m := range e.g.Messages(boxTrash) {
		if strings.Contains(m.MessageID, "probe-") && !strings.Contains(m.MessageID, "-smtp@") {
			out[m.MsgID] = true
		}
	}
	return out
}

// assertForeignUntouched is the negative control for every safety rule: the
// fake recorded which MESSAGE each STORE, MOVE, COPY and EXPUNGE reached, and
// none may be a planted one.
func (e *env) assertForeignUntouched(probeIDs map[uint64]bool) {
	e.t.Helper()
	for _, tc := range e.g.Touched() {
		if _, planted := e.foreign[tc.MsgID]; planted || !probeIDs[tc.MsgID] {
			e.t.Errorf("a %s in %q reached message X-GM-MSGID %d (uid %d), which is not the probe's own", tc.Cmd, tc.Mailbox, tc.MsgID, tc.UID)
		}
	}
	for _, c := range e.g.Commands() {
		if strings.Contains(strings.ToUpper(c), "EXPUNGE") {
			e.t.Errorf("the probe sent %q: it must never EXPUNGE", c)
		}
	}
	if len(e.g.Expunged()) != 0 {
		e.t.Errorf("messages were expunged: %v", e.g.Expunged())
	}
	// Every planted message is where and as it was.
	m := e.g.Message("INBOX", 1)
	if m == nil || m.MsgID != 9001 || strings.Join(m.Labels, ",") != `\Inbox,`+secretLabel || strings.Join(m.Flags, ",") != `\Deleted` {
		e.t.Errorf("the foreign INBOX message changed: %+v", m)
	}
	for _, id := range []uint64{9001, 9002, 9004, 9006} {
		if len(e.g.FindMsgID(boxAll, id)) != 1 {
			e.t.Errorf("planted message %d is no longer exactly once in All Mail", id)
		}
	}
	if len(e.g.FindMsgID(boxTrash, 9003)) != 1 {
		e.t.Errorf("the planted Trash message is gone")
	}
}

func TestReadOnlyRunChangesNothing(t *testing.T) {
	e := newEnv(t)
	rep, err := Run(context.Background(), e.opts())
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)

	if m := e.g.MutatingCommands(); len(m) != 0 {
		t.Fatalf("a read-only run issued mutating commands: %v", m)
	}
	if len(e.g.Touched()) != 0 {
		t.Fatalf("a read-only run touched messages: %v", e.g.Touched())
	}
	if b, n := e.g.BodyBytesServed(); b != 0 || n != 0 {
		t.Errorf("the read-only run downloaded %d message bodies", n)
	}
	for _, want := range []string{
		"gmail_probe.capability.condstore=yes",
		"gmail_probe.capability.qresync=no",
		"gmail_probe.all_mail.highestmodseq=",
		"gmail_probe.list.user_labels=3",
		"gmail_probe.list.special_use_hidden=\n",
		"gmail_probe.merged.sent=1/2",
		"gmail_probe.merged.drafts=1/1",
		"gmail_probe.download_limit=not measured",
		"Q2.", "STATE: NEEDS --write",
		"mode:    READ-ONLY",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	// What must never be printed: user label names, other messages' subjects.
	for _, secret := range []string{secretLabel, "Receipts", "Été", "Foreign subject", "sent a", "draft a"} {
		if strings.Contains(out, secret) {
			t.Errorf("the report leaks %q:\n%s", secret, out)
		}
	}
	if regexp.MustCompile(`\bWork\b`).MatchString(out) {
		t.Errorf("the report names the user label Work:\n%s", out)
	}
	if rep.BytesRead <= 0 {
		t.Errorf("BytesRead = %d: the wire counter counted nothing", rep.BytesRead)
	}
}

func TestReportsWhichSystemLabelsAreHidden(t *testing.T) {
	g := gmailtest.New(t)
	// A Gmail with All Mail hidden from IMAP: no \All, no \Important.
	for _, n := range []string{"INBOX"} {
		g.AddMailbox(&gmailtest.Mailbox{Name: n, Attrs: []string{`\HasNoChildren`}})
	}
	g.AddMailbox(&gmailtest.Mailbox{Name: "[Gmail]/Trash", Attrs: []string{`\HasNoChildren`, `\Trash`}})
	g.AddMailbox(&gmailtest.Mailbox{Name: "Work", Attrs: []string{`\HasNoChildren`}})
	g.AddMailbox(&gmailtest.Mailbox{Name: "Drafts", Attrs: []string{`\HasNoChildren`}}) // a user label that collides
	cfg := g.Listen(sync.TLSInsecure)
	rep, err := Run(context.Background(), Options{Address: account, Dial: func(ctx context.Context) (sync.ProbeSession, error) {
		return sync.DialProbe(ctx, cfg)
	}})
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)
	if got := rep.SummaryValue("list.special_use_hidden"); !strings.Contains(got, `\All (All Mail)`) || !strings.Contains(got, `\Important`) || strings.Contains(got, `\Trash`) {
		t.Errorf("hidden = %q\n%s", got, out)
	}
	if got := rep.SummaryValue("list.name_collisions"); got != "1" {
		t.Errorf("collisions = %q, want 1 (a user label named like Drafts)", got)
	}
	if got := rep.SummaryValue("all_mail.highestmodseq"); got != "unknown" {
		t.Errorf("highestmodseq = %q, want unknown with no All Mail", got)
	}
	if regexp.MustCompile(`\bWork\b`).MatchString(out) {
		t.Errorf("a user label name was printed:\n%s", out)
	}
}

func TestWriteRefusedWithoutSecondFlag(t *testing.T) {
	e := newEnv(t)
	o := e.opts()
	o.Write = true // no ConfirmThrowaway
	rep, err := Run(context.Background(), o)
	if !errors.Is(err, ErrNeedsConfirmation) || rep != nil {
		t.Fatalf("Run = %v, %v; want ErrNeedsConfirmation and no report", rep, err)
	}
	if e.dials != 0 || len(e.g.Commands()) != 0 {
		t.Errorf("a refused run still connected (%d dials) or sent commands %v", e.dials, e.g.Commands())
	}
}

func TestWriteRunFull(t *testing.T) {
	e := newEnv(t)
	rep, err := Run(context.Background(), e.writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)
	t.Log("\n" + out)
	if rep.Aborted != "" {
		t.Fatalf("aborted: %s\n%s", rep.Aborted, out)
	}

	probe := e.probeMsgIDs()
	if len(probe) != 1 {
		t.Fatalf("expected exactly one probe message, found %v", probe)
	}
	e.assertForeignUntouched(probe)

	// The answers, against the fake's configured world.
	want := map[string]string{
		"label_store.creates_label":               "yes",
		"label_store.bumps_message_modseq":        "yes",
		"label_store.bumps_mailbox_highestmodseq": "yes",
		"label_store.slash_hierarchy":             "no", // the fake models no hierarchy
		"rename.updates_message_labels":           "yes",
		"delete.message_survives":                 "yes",
		"delete.removes_label_from_message":       "yes",
		"move.to_trash.keeps_msgid":               "yes",
		"move.to_trash.keeps_labels":              "no", // the fake models §8: no labels while in Trash
		"move.to_trash.still_in_all_mail":         "no",
		"move.from_trash.keeps_msgid":             "yes",
		"move.from_trash.keeps_labels":            "yes",
		"smtp.from_rewritten":                     "no",
		"cleanup.probe_labels_remaining":          "0",
		"label_store.listed_exactly_as_stored":    "yes",
	}
	for k, v := range want {
		if got := rep.SummaryValue(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if got := rep.SummaryValue("rename.reply"); got != "OK" {
		t.Errorf("rename.reply = %q", got)
	}
	if got := rep.SummaryValue("create.existing_reply"); !strings.Contains(got, "ALREADYEXISTS") {
		t.Errorf("create.existing_reply = %q: CREATE of an existing label should be refused", got)
	}

	// Ordering: the first mutation is the APPEND; the DELETEs of labels come
	// before the final MOVE to Trash; nothing but the probe's own labels is named.
	muts := e.g.MutatingCommands()
	if len(muts) == 0 || !strings.HasPrefix(muts[0], "APPEND") {
		t.Fatalf("first mutation = %v, want APPEND", muts)
	}
	lastMove := -1
	for i, c := range muts {
		if strings.HasPrefix(c, "UID MOVE") {
			lastMove = i
		}
	}
	if lastMove != len(muts)-1 {
		t.Errorf("the last mutation should be the cleanup MOVE to Trash; mutations: %v", muts)
	}
	for _, c := range muts {
		u := strings.ToUpper(c)
		if strings.Contains(u, "X-GM-LABELS") || strings.HasPrefix(u, "CREATE") || strings.HasPrefix(u, "RENAME") || strings.HasPrefix(u, "DELETE") {
			if !strings.Contains(strings.ToLower(c), "mailroomprobe-01testprobeid0000000000000") {
				t.Errorf("a label command names something that is not a probe label: %q", c)
			}
		}
	}

	// Cleanup really happened: no probe label left, the probe message is in
	// Trash and not in All Mail, and the report says exactly that.
	for _, n := range e.g.MailboxNames() {
		if strings.Contains(strings.ToLower(n), "mailroomprobe") {
			t.Errorf("probe label %q still exists", n)
		}
	}
	var probeID uint64
	for id := range probe {
		probeID = id
	}
	if len(e.g.FindMsgID(boxTrash, probeID)) != 1 || len(e.g.FindMsgID(boxAll, probeID)) != 0 {
		t.Errorf("the probe message should end in Trash only")
	}
	if !strings.Contains(out, "moved the probe message") || !strings.Contains(out, "deleted label MailroomProbe-01TESTPROBEID0000000000000") {
		t.Errorf("the cleanup record is incomplete:\n%s", out)
	}
	// The only thing left behind is the SMTP test message, named.
	if len(rep.LeftBehind) != 1 || !strings.Contains(rep.LeftBehind[0], "smtp") {
		t.Errorf("LeftBehind = %v", rep.LeftBehind)
	}
	for _, secret := range []string{secretLabel, "Foreign subject", "Receipts"} {
		if strings.Contains(out, secret) {
			t.Errorf("the report leaks %q", secret)
		}
	}
}

func TestWriteRunReportsGmailRewritingTheFrom(t *testing.T) {
	e := newEnv(t)
	o := e.writeOpts()
	o.Send = func(_ context.Context, _, _ string, msg []byte) error {
		// The world where Gmail rewrites an unlisted From to the account.
		e.g.Deliver(account, strings.Trim(headerOf(msg, "Message-ID"), "<>"))
		return nil
	}
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if got := rep.SummaryValue("smtp.from_rewritten"); got != "yes" {
		t.Errorf("from_rewritten = %q, want yes\n%s", got, render(rep))
	}
	if got := rep.SummaryValue("smtp.received_from"); got != account {
		t.Errorf("received_from = %q", got)
	}
}

func TestWriteRunWorldsWhereGmailRefuses(t *testing.T) {
	e := newEnv(t)
	e.g.LabelCreate = gmailtest.LabelStoreNO // STORE of an unknown label is refused
	e.g.LabelRename = gmailtest.LabelRenameNO
	e.g.NoStoreModSeqBump = true
	o := e.writeOpts()
	o.Send = func(context.Context, string, string, []byte) error {
		return errors.New("smtp: 553 5.7.1 sender not allowed")
	}
	rep, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)
	if rep.Aborted != "" {
		t.Fatalf("aborted: %s\n%s", rep.Aborted, out)
	}
	e.assertForeignUntouched(e.probeMsgIDs())
	for k, v := range map[string]string{
		"label_store.creates_label":               "no",
		"label_store.bumps_message_modseq":        "no",
		"label_store.bumps_mailbox_highestmodseq": "no",
		"smtp.from_rewritten":                     "refused",
		"cleanup.probe_labels_remaining":          "0",
	} {
		if got := rep.SummaryValue(k); got != v {
			t.Errorf("%s = %q, want %q\n%s", k, got, v, out)
		}
	}
	if got := rep.SummaryValue("rename.reply"); !strings.Contains(got, "NO") {
		t.Errorf("rename.reply = %q, want the server's refusal", got)
	}
	if len(rep.LeftBehind) != 0 {
		t.Errorf("nothing was sent, so nothing should be left: %v", rep.LeftBehind)
	}
}

// The probe stops, and does not STORE again, when the message at the UID it
// addressed is no longer the probe's own.
func TestStopsWhenTheProbeMessageIdentityChanges(t *testing.T) {
	e := newEnv(t)
	stores := 0
	var replacedUID uint32
	var replacedID uint64
	e.g.OnCommand = func(cmd string) {
		up := strings.ToUpper(cmd)
		if strings.HasPrefix(up, "UID STORE") {
			stores++
			return
		}
		// After the first STORE, the message in All Mail becomes a different one.
		if stores == 1 && strings.HasPrefix(up, "LIST") && replacedUID == 0 {
			for _, m := range e.g.Messages(boxAll) {
				if strings.Contains(m.MessageID, "probe-") {
					replacedUID = m.UID
					replacedID = e.g.ReplaceUIDWith(boxAll, m.UID)
				}
			}
		}
	}
	rep, err := Run(context.Background(), e.writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)
	if replacedUID == 0 {
		t.Fatal("the fake never replaced the message: the test did not exercise the stop")
	}
	if stores != 1 {
		t.Errorf("the probe issued %d STOREs; it must stop after the one that preceded the change\n%s", stores, out)
	}
	if !strings.Contains(rep.Aborted, "now has X-GM-MSGID") {
		t.Errorf("Aborted = %q, want the identity-mismatch stop", rep.Aborted)
	}
	for _, tc := range e.g.Touched() {
		if tc.MsgID == replacedID {
			t.Errorf("a %s reached the replaced message (X-GM-MSGID %d)", tc.Cmd, replacedID)
		}
		if _, planted := e.foreign[tc.MsgID]; planted {
			t.Errorf("a %s reached foreign message %d", tc.Cmd, tc.MsgID)
		}
	}
	// Cleanup still removed the labels, and says what it could not do.
	for _, n := range e.g.MailboxNames() {
		if strings.Contains(strings.ToLower(n), "mailroomprobe") {
			t.Errorf("probe label %q survived cleanup after the stop", n)
		}
	}
	if len(rep.LeftBehind) == 0 || !strings.Contains(strings.Join(rep.LeftBehind, "\n"), "check by hand") {
		t.Errorf("a stop with the message unresolved must say it is left behind: %v", rep.LeftBehind)
	}
	// ...and it did not MOVE or STORE anything in the replaced UID's name.
	for _, c := range e.g.MutatingCommands() {
		if strings.HasPrefix(c, "UID MOVE") {
			t.Errorf("cleanup MOVEd after the identity changed: %q", c)
		}
	}
}

// A cancelled run closes its connection; cleanup must reconnect and still
// remove the probe's labels and trash its message.
func TestCleanupRunsAfterTheRunIsCancelled(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.g.OnCommand = func(cmd string) {
		if strings.HasPrefix(strings.ToUpper(cmd), "RENAME") {
			cancel()
		}
	}
	rep, err := Run(ctx, e.writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Aborted == "" {
		t.Fatalf("the cancelled run reports no abort:\n%s", render(rep))
	}
	if e.dials != 2 {
		t.Errorf("dials = %d, want 2 (the run, then cleanup's redial)", e.dials)
	}
	probe := e.probeMsgIDs()
	e.assertForeignUntouched(probe)
	for _, n := range e.g.MailboxNames() {
		if strings.Contains(strings.ToLower(n), "mailroomprobe") {
			t.Errorf("probe label %q survived cleanup", n)
		}
	}
	if len(probe) != 1 {
		t.Fatalf("probe messages: %v", probe)
	}
	for id := range probe {
		if len(e.g.FindMsgID(boxTrash, id)) != 1 {
			t.Errorf("the probe message is not in Trash after cleanup:\n%s", render(rep))
		}
	}
}

// Without MOVE and UIDPLUS go-imap would fall back to COPY, STORE \Deleted and
// EXPUNGE; the probe refuses to run rather than let it.
func TestRefusesToWriteWithoutMoveAndUIDPlus(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*gmailtest.Server)
	}{
		{"no MOVE", func(g *gmailtest.Server) { g.NoMove = true }},
		{"no UIDPLUS", func(g *gmailtest.Server) { g.NoUIDPlus = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			tc.set(e.g)
			rep, err := Run(context.Background(), e.writeOpts())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(rep.Aborted, "MOVE and UIDPLUS") {
				t.Errorf("Aborted = %q", rep.Aborted)
			}
			if m := e.g.MutatingCommands(); len(m) != 0 {
				t.Errorf("mutations issued despite the refusal: %v", m)
			}
			e.assertForeignUntouched(map[uint64]bool{})
		})
	}
}

// The guard on label names: the mutators refuse anything that is not the
// probe's own label, whatever calls them.
func TestMutatorsRefuseForeignLabels(t *testing.T) {
	e := newEnv(t)
	sess, err := e.opts().Dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	r := &run{o: &Options{}, sess: sess, rep: &Report{}, prefix: "MailroomProbe-X", madeLabels: map[string]bool{}, uidIn: map[string]sync.UID{}, msgID: 5}
	ctx := context.Background()
	for name, err := range map[string]error{
		"create": r.createLabel(ctx, "Work"),
		"rename": r.renameLabel(ctx, "Work", "MailroomProbe-X-r"),
		"delete": r.deleteLabel(ctx, "Work"),
	} {
		if !errors.Is(err, errStopped) {
			t.Errorf("%s of a user label: err = %v, want a refusal", name, err)
		}
	}
	if _, _, err := r.store(ctx, boxAll, "+", `\Inbox`); !errors.Is(err, errStopped) {
		t.Errorf("STORE of a system label: err = %v, want a refusal", err)
	}
	if m := e.g.MutatingCommands(); len(m) != 0 {
		t.Errorf("a refused mutator still sent %v", m)
	}
}

func TestDefaultAliasIsTheAddressWithAProbeTag(t *testing.T) {
	if got := plusTag("you@example.com", "probe"); got != "you+probe@example.com" {
		t.Errorf("plusTag = %q", got)
	}
	if got := plusTag("nonsense", "probe"); got != "nonsense" {
		t.Errorf("plusTag(no @) = %q", got)
	}
}

// TestWriteRunBulk (Q9): with sizes the fake's All Mail can hold, the probe's
// label goes onto exactly the newest messages in one STORE, is read back on
// all of them, comes off all of them, and is gone afterwards. Nothing but the
// probe label is ever named, and every planted message ends with exactly the
// labels and flags it started with.
func TestWriteRunBulk(t *testing.T) {
	saved := BulkSizes
	BulkSizes = []int{2, 4}
	defer func() { BulkSizes = saved }()
	e := newEnv(t)
	before := map[uint64]string{}
	for _, m := range e.g.Messages(boxAll) {
		before[m.MsgID] = strings.Join(m.Labels, ",") + "|" + strings.Join(m.Flags, ",")
	}
	rep, err := Run(context.Background(), e.writeOpts())
	if err != nil {
		t.Fatal(err)
	}
	out := render(rep)
	if rep.Aborted != "" {
		t.Fatalf("aborted: %s\n%s", rep.Aborted, out)
	}
	for _, n := range []string{"2", "4"} {
		if got := rep.SummaryValue("gmail_probe.bulk." + n + ".carrying_after_add"); got != n {
			t.Errorf("size %s: carrying after add = %q, want %s\n%s", n, got, n, out)
		}
		if got := rep.SummaryValue("gmail_probe.bulk." + n + ".carrying_after_remove"); got != "0" {
			t.Errorf("size %s: carrying after remove = %q, want 0", n, got)
		}
	}
	var stores int
	for _, c := range e.g.MutatingCommands() {
		u := strings.ToUpper(c)
		if strings.Contains(u, "X-GM-LABELS") {
			if !strings.Contains(strings.ToLower(c), "mailroomprobe-") {
				t.Errorf("a label command names something that is not a probe label: %q", c)
			}
			if strings.Contains(c, ":") || strings.Contains(c, ",") {
				stores++ // a STORE over a set, not one UID
			}
		}
	}
	if stores < 4 {
		t.Errorf("set STOREs = %d, want at least 4 (add and remove for two sizes): %q", stores, e.g.MutatingCommands())
	}
	for _, m := range e.g.Messages(boxAll) {
		if was, ok := before[m.MsgID]; ok {
			if now := strings.Join(m.Labels, ",") + "|" + strings.Join(m.Flags, ","); now != was {
				t.Errorf("message %d changed: %q -> %q", m.MsgID, was, now)
			}
		}
	}
	if got := rep.SummaryValue("cleanup.probe_labels_remaining"); got != "0" {
		t.Errorf("probe labels remaining = %q", got)
	}
}
