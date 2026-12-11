// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package mailsync

// GMAIL SYNC GOES LIVE, AGAINST THE REAL STORE (#3, ADR-047 §8): what Gmail's
// Trash does to a message, and what Mailroom must NOT conclude from it. The
// real engine, ingest and store over PostgreSQL sync the scripted fake Gmail,
// which models the live finding: while a message is in Trash it carries no
// labels and is not in All Mail; moving it back restores both.

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/ingest"
	"mailroom/internal/store"
	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

type liveRig struct {
	t              *testing.T
	ctx            context.Context
	super          *pgxpool.Pool
	g              *gmailtest.Server
	e              *Engine
	req            AccountSync
	clock          time.Time
	userID, acctID ulid.ULID
}

func newLiveRig(t *testing.T) *liveRig {
	t.Helper()
	ctx := context.Background()
	super, err := pgxpool.New(ctx, envOrSkip(t, "MAILROOM_TEST_SUPER_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(super.Close)
	st, err := store.Open(ctx, envOrSkip(t, "MAILROOM_TEST_APP_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	r := &liveRig{t: t, ctx: ctx, super: super, userID: ulid.Make(), acctID: ulid.Make(), clock: time.Now()}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO app.users (id, oidc_subject, email) VALUES ($1, $2, $3)`,
			[]any{r.userID.String(), "sub-" + r.userID.String(), r.userID.String() + "@example.com"}},
		{`INSERT INTO app.accounts (id, user_id, name, provider_profile, auth_kind, imap_host, smtp_host,
		     credentials_ct, credentials_dek, writeback_enabled)
		  VALUES ($1, $2, 'gmail', 'gmail', 'oauth2', 'imap.gmail.com', 'smtp.gmail.com', '\x00', $3, false)`,
			[]any{r.acctID.String(), r.userID.String(), ulid.Make().String()}},
	} {
		if _, err := super.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	r.g = gmailtest.New(t)
	r.g.StandardMailboxes()
	r.e = New(NewStoreAdapter(st), ingest.New(st, mustBlobs(t)), sync.DialRead,
		WithClock(func() time.Time { return r.clock }), WithReapInterval(time.Nanosecond))
	r.req = AccountSync{UserID: r.userID, AccountID: r.acctID, Config: r.g.Listen(sync.TLSInsecure), DEK: randomKey(t), DEKID: ulid.Make(),
		Gmail: &GmailSync{DailyBudgetBytes: 10_000_000, LabelSweepInterval: time.Hour}}
	return r
}

// pass runs one sync, past the observation cadence (the store stamps it in
// real time, so the clock jumps a day ahead of the previous pass).
func (r *liveRig) pass() Summary {
	r.t.Helper()
	r.clock = r.clock.Add(48 * time.Hour)
	sum, err := r.e.SyncAccount(r.ctx, r.req)
	if err != nil {
		r.t.Fatalf("sync: %v", err)
	}
	for _, e := range sum.Errors {
		r.t.Errorf("mailbox error: %v", e)
	}
	return sum
}

func (r *liveRig) msg(subject, mid string) []byte {
	return []byte("From: a@example.com\r\nTo: you@example.com\r\nSubject: " + subject + "\r\nMessage-ID: <" + mid +
		">\r\nDate: Mon, 26 Oct 2026 10:00:00 +0000\r\n\r\nbody of " + subject + "\r\n")
}

// where lists the mailbox names the message shows in, by the JMAP derivation.
func (r *liveRig) where(subject string) []string {
	r.t.Helper()
	rows, err := r.super.Query(r.ctx, `
		SELECT mb.imap_name FROM app.messages m
		  JOIN app.mailboxes mb ON mb.id = COALESCE(m.moved_mailbox_id,
		       (SELECT p.mailbox_id FROM app.message_provenance p WHERE p.message_id = m.id AND p.state = 'live' LIMIT 1))
		 WHERE m.user_id = $1 AND m.subject = $2`, r.userID.String(), subject)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		out = append(out, n)
	}
	return out
}

func (r *liveRig) labels(subject string) []string {
	r.t.Helper()
	rows, err := r.super.Query(r.ctx, `
		SELECT l.name FROM app.message_labels ml
		  JOIN app.labels l ON l.id = ml.label_id JOIN app.messages m ON m.id = ml.message_id
		 WHERE m.user_id = $1 AND m.subject = $2`, r.userID.String(), subject)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (r *liveRig) vanished(subject string) bool {
	r.t.Helper()
	var v bool
	if err := r.super.QueryRow(r.ctx, `SELECT vanished_at IS NOT NULL FROM app.messages WHERE user_id = $1 AND subject = $2`,
		r.userID.String(), subject).Scan(&v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

// liveCopies counts the message's live provenance rows in the named mailbox.
func (r *liveRig) liveCopies(subject, mailbox string) int {
	r.t.Helper()
	var n int
	if err := r.super.QueryRow(r.ctx, `
		SELECT count(*) FROM app.message_provenance p
		  JOIN app.messages m ON m.id = p.message_id JOIN app.mailboxes mb ON mb.id = p.mailbox_id
		 WHERE m.user_id = $1 AND m.subject = $2 AND mb.imap_name = $3 AND p.state = 'live'`,
		r.userID.String(), subject, mailbox).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const trashBox = "[Gmail]/Trash"

// TRASH ROUND TRIP (ADR-047 §8). Gmail strips a message's labels and takes it
// out of All Mail while it is in Trash, and restores both when it comes back.
// Mailroom must not read that as "the user removed these labels", must not read
// All Mail's loss of the message as a deletion, and must put the message back
// where it was when it returns.
func TestLiveGmailTrashRoundTripKeepsLabelsAndMessage(t *testing.T) {
	r := newLiveRig(t)
	r.g.Append(allMail, &gmailtest.Message{Body: r.msg("kept", "k@example.com"), Labels: []string{`\Inbox`, "Work", "Receipts"}, MsgID: 201, ThrID: 9})
	r.g.Append(allMail, &gmailtest.Message{Body: r.msg("other", "o@example.com"), Labels: []string{"Work"}, MsgID: 202, ThrID: 10})
	r.pass()
	if got := r.where("kept"); !equalStrings(got, []string{"INBOX"}) {
		t.Fatalf("before the trash: kept is in %v, want INBOX", got)
	}
	if got := r.labels("kept"); !equalStrings(got, []string{"Receipts", "Work"}) {
		t.Fatalf("before the trash: labels = %v", got)
	}

	// The person trashes it in Gmail.
	r.g.MoveMessage(allMail, 1, trashBox)
	trashed := r.g.Message(trashBox, 1)
	if trashed == nil || len(trashed.Labels) != 0 {
		t.Fatalf("the fake did not model Gmail's Trash (labels stripped): %+v", trashed)
	}
	r.pass()
	if r.vanished("kept") {
		t.Error("a message moved to Trash was concluded vanished (deleted)")
	}
	if got := r.labels("kept"); !equalStrings(got, []string{"Receipts", "Work"}) {
		t.Errorf("in Trash: labels = %v; Gmail hiding them in Trash was read as the user removing them", got)
	}
	if got := r.where("kept"); !equalStrings(got, []string{trashBox}) {
		t.Errorf("in Trash: kept shows in %v, want [%s]", got, trashBox)
	}
	// The control for the two assertions above: All Mail's copy WAS retired, so
	// the reaper really did see the message leave All Mail.
	if n := r.liveCopies("kept", allMail); n != 0 {
		t.Errorf("All Mail still holds %d live copies of a message that left it; the pass did not observe the move", n)
	}
	if r.vanished("other") || len(r.labels("other")) != 1 {
		t.Error("the untouched message changed")
	}

	// Restored: both come back, and the message is where it was.
	r.g.MoveMessage(trashBox, 1, allMail)
	r.pass()
	if r.vanished("kept") {
		t.Error("a restored message is vanished")
	}
	if got := r.labels("kept"); !equalStrings(got, []string{"Receipts", "Work"}) {
		t.Errorf("after the restore: labels = %v", got)
	}
	if got := r.where("kept"); !equalStrings(got, []string{"INBOX"}) {
		t.Errorf("after the restore: kept shows in %v, want INBOX", got)
	}
	if n := r.liveCopies("kept", trashBox); n != 0 {
		t.Errorf("the Trash copy of a restored message is still live (%d)", n)
	}

	// Every change a pass made to the message appended its change_log row, and
	// nothing was queued to write back to Gmail.
	var intents int
	_ = r.super.QueryRow(r.ctx, `SELECT count(*) FROM app.writeback_intents WHERE user_id = $1`, r.userID.String()).Scan(&intents)
	if intents != 0 {
		t.Errorf("%d writeback intents were queued by a sync", intents)
	}
}

// A Trash copy that was read WITH labels and is then read without them (a
// Gmail that kept them, then stripped them) does not remove the message's
// labels: a Trash copy's labels are never the user's removals. The explicit
// guard in store.applyGmailObservation; the round trip above reaches it only
// when a Trash copy has a prior reading.
func TestLiveGmailTrashCopyLosingLabelsRemovesNothing(t *testing.T) {
	r := newLiveRig(t)
	r.g.Append(trashBox, &gmailtest.Message{Body: r.msg("binned", "b@example.com"), Labels: []string{"Work"}, MsgID: 301})
	r.pass()
	if got := r.labels("binned"); !equalStrings(got, []string{"Work"}) {
		t.Fatalf("a message first read in Trash with a label: labels = %v", got)
	}
	r.g.SetLabels(trashBox, 1) // Gmail now reports it with none
	r.pass()
	if got := r.labels("binned"); !equalStrings(got, []string{"Work"}) {
		t.Errorf("a Trash copy losing its labels removed them from the message: %v", got)
	}

	// Control: the same loss on an ALL MAIL copy IS a removal (that is what the
	// label sync is for), so the line above is the Trash guard and not a store
	// that never removes labels.
	r.g.Append(allMail, &gmailtest.Message{Body: r.msg("filed", "f@example.com"), Labels: []string{"Work"}, MsgID: 302})
	r.pass()
	r.g.SetLabels(allMail, 1)
	r.pass()
	if got := r.labels("filed"); len(got) != 0 {
		t.Errorf("control: a label Gmail removed from an All Mail copy was kept: %v", got)
	}
}

// "Show in IMAP" turned OFF for Trash after it was synced: the mailbox stops
// being listed, which is hiding it, not deleting it. What lives only there
// stays; and an expunge from All Mail with no QRESYNC is still found.
func TestLiveGmailHiddenTrashKeepsItsMessagesAndExpungeIsFound(t *testing.T) {
	r := newLiveRig(t)
	r.g.Append(trashBox, &gmailtest.Message{Body: r.msg("binned", "b@example.com"), MsgID: 401})
	r.g.Append(allMail, &gmailtest.Message{Body: r.msg("gone", "g@example.com"), Labels: []string{"Work"}, MsgID: 402})
	r.pass()
	if n := r.liveCopies("binned", trashBox); n != 1 {
		t.Fatalf("setup: %d live Trash copies", n)
	}

	r.g.RemoveMailbox(trashBox)
	r.g.Expunge(allMail, 1) // no QRESYNC: found by comparing UIDs
	r.pass()
	if r.vanished("binned") || r.liveCopies("binned", trashBox) != 1 {
		t.Errorf("a message in a Trash that stopped being listed was dropped (vanished=%v, live copies=%d)",
			r.vanished("binned"), r.liveCopies("binned", trashBox))
	}
	if !r.vanished("gone") {
		t.Error("an expunged message was not found by the UID comparison (control for the line above)")
	}
	var codes []string
	if err := r.super.QueryRow(r.ctx, `SELECT gmail_setup FROM app.account_sync_status WHERE account_id = $1`, r.acctID.String()).Scan(&codes); err != nil {
		t.Fatal(err)
	}
	if !equalStrings(codes, []string{"gmail_trash_hidden"}) {
		t.Errorf("recorded gmail_setup = %v, want [gmail_trash_hidden]", codes)
	}

	// Listed again: the warning clears by itself.
	r.g.AddMailbox(&gmailtest.Mailbox{Name: trashBox, Attrs: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 1, UIDNext: 2})
	r.g.Append(trashBox, &gmailtest.Message{UID: 1, Body: r.msg("binned", "b@example.com"), MsgID: 401})
	r.pass()
	if err := r.super.QueryRow(r.ctx, `SELECT gmail_setup FROM app.account_sync_status WHERE account_id = $1`, r.acctID.String()).Scan(&codes); err != nil {
		t.Fatal(err)
	}
	if len(codes) != 0 {
		t.Errorf("gmail_setup after Trash was listed again = %v, want it cleared", codes)
	}
}

// CENSUS FIRST over the real store: the first pass of a newly enabled account
// downloads no body and leaves the size where Account/getHealth reads it; the
// second pass imports.
func TestLiveGmailCensusFirstThenImport(t *testing.T) {
	r := newLiveRig(t)
	r.req.Gmail.CensusFirst = true
	for i, subj := range []string{"one", "two", "three"} {
		r.g.Append(allMail, &gmailtest.Message{Body: r.msg(subj, subj+"@example.com"), Labels: []string{`\Inbox`}, MsgID: uint64(500 + i)})
	}
	sum := r.pass()
	if sum.GmailCensus == nil || sum.MessagesIngested != 0 {
		t.Fatalf("first pass: census=%v ingested=%d", sum.GmailCensus, sum.MessagesIngested)
	}
	if served, bodies := r.g.BodyBytesServed(); served != 0 || bodies != 0 {
		t.Errorf("the census pass downloaded %d bytes (%d bodies)", served, bodies)
	}
	var msgs int
	var raw []byte
	if err := r.super.QueryRow(r.ctx, `SELECT count(*) FROM app.messages WHERE user_id = $1`, r.userID.String()).Scan(&msgs); err != nil || msgs != 0 {
		t.Errorf("messages after the census pass = %d (%v)", msgs, err)
	}
	if err := r.super.QueryRow(r.ctx, `SELECT gmail_census FROM app.account_sync_status WHERE account_id = $1`, r.acctID.String()).Scan(&raw); err != nil || len(raw) == 0 {
		t.Fatalf("no census stored: %v", err)
	}
	sum = r.pass()
	if sum.GmailCensus != nil || sum.MessagesIngested != 3 {
		t.Errorf("second pass: census=%v ingested=%d, want the import of 3", sum.GmailCensus, sum.MessagesIngested)
	}
}
