// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package writeback

// THE GMAIL WRITEBACK SWITCH, THROUGH THE RUNNER AND THE REAL STORE (#52, #37,
// ADR-047 §3 and §9).
//
// store.GmailWritebackReady is TRUE as shipped (v1.108): a Gmail OAuth account
// whose writeback_enabled column is on bears its intents pending, the runner
// dials the fake Gmail and the label STORE lands, and the copy's gm_labels
// baseline moves by exactly that delta in PostgreSQL — after which a reading of
// the Gmail that Mailroom just wrote changes nothing (echo suppression, end to
// end). The hold's machinery still answers for the switch when it is injected
// (WithGmailWritebackHold): the injected-hold test proves the drain gate is
// still wired. Rows born suppressed while the hold stood stay suppressed.
// Label rename and delete run end to end against the fake.

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	imapsync "mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

type gmailLive struct {
	*liveFixture
	gmail, allMail ulid.ULID
	msg, prov      ulid.ULID
	srv            *gmailtest.Server
	fakeUID        uint32
}

func newGmailLive(t *testing.T) *gmailLive {
	t.Helper()
	f := newLiveFixture(t)
	g := &gmailLive{liveFixture: f, gmail: store.NewULID(), allMail: store.NewULID(), prov: store.NewULID()}
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.super.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	exec(`INSERT INTO app.accounts (id, user_id, name, provider_profile, auth_kind, imap_host, smtp_host,
	        credentials_ct, credentials_dek, writeback_enabled)
	      VALUES ($1, $2, 'gmail', 'gmail', 'oauth2', 'imap.gmail.com', 'smtp.gmail.com', '\x00', $3, true)`,
		g.gmail.String(), f.userID.String(), store.NewULID().String())
	// An active grant: without one the account is awaiting reconnect and the
	// runner holds its intents for that reason instead (ADR-046 §5).
	exec(`INSERT INTO app.oauth_grants (account_id, user_id, provider, subject, address)
	      VALUES ($1, $2, 'google', $3, 'you@example.com')`,
		g.gmail.String(), f.userID.String(), "sub-"+g.gmail.String())
	for _, m := range []struct{ id, name, su string }{
		{store.NewULID().String(), "INBOX", ""},
		{g.allMail.String(), "[Gmail]/All Mail", `\All`},
		{store.NewULID().String(), "[Gmail]/Trash", `\Trash`},
		{store.NewULID().String(), "[Gmail]/Spam", `\Junk`},
		{store.NewULID().String(), "[Gmail]/Drafts", `\Drafts`},
	} {
		exec(`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name, special_use)
		      VALUES ($1, $2, $3, $4, $4, NULLIF($5, ''))`, m.id, f.userID.String(), g.gmail.String(), m.name, m.su)
	}
	g.srv = gmailtest.New(t)
	g.srv.StandardMailboxes()
	fm := g.srv.Append("[Gmail]/All Mail", &gmailtest.Message{MsgID: 4242, Labels: []string{`\Inbox`}, Body: []byte("x")})
	g.fakeUID = fm.UID
	g.msg = f.seedMessage(t, "gmail writeback")
	exec(`INSERT INTO app.message_provenance (id, user_id, message_id, account_id, mailbox_id, uid, uidvalidity,
	        state, gm_msgid, gm_labels)
	      VALUES ($1, $2, $3, $4, $5, $6, 1, 'live', '4242', ARRAY['\Inbox'])`,
		g.prov.String(), f.userID.String(), g.msg.String(), g.gmail.String(), g.allMail.String(), int64(fm.UID))
	return g
}

// queueLabel enqueues a label add the way Email/set does, and returns the id
// and the state it was born in.
func (g *gmailLive) queueLabel(t *testing.T) (ulid.ULID, string) {
	t.Helper()
	// A real mirrored label behind the intent: the engine resolves the name
	// by the label's keyword atom at apply time and refuses a write for a
	// label that does not exist.
	var atom string
	err := g.super.QueryRow(context.Background(), `
		SELECT k.keyword_atom FROM app.label_keyword_map k JOIN app.labels l ON l.id = k.label_id
		 WHERE l.user_id = $1 AND l.name = 'Work'`, g.userID.String()).Scan(&atom)
	if err != nil {
		if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
			_, err := tx.CreateLabel(context.Background(), store.LabelRow{Name: "Work", MirrorToIMAP: true})
			return err
		}); err != nil {
			t.Fatalf("create label: %v", err)
		}
		if err := g.super.QueryRow(context.Background(), `
			SELECT k.keyword_atom FROM app.label_keyword_map k JOIN app.labels l ON l.id = k.label_id
			 WHERE l.user_id = $1 AND l.name = 'Work'`, g.userID.String()).Scan(&atom); err != nil {
			t.Fatalf("label atom: %v", err)
		}
	}
	payload, _ := json.Marshal(map[string]string{"keyword": atom, "label": "Work"})
	var id ulid.ULID
	if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
		var err error
		id, err = tx.EnqueueIntent(context.Background(), store.IntentRow{
			MessageID: &g.msg, AccountID: g.gmail, Op: store.IntentAddKeyword,
			Payload: payload, IdempotencyKey: "gmail-label-" + store.NewULID().String(),
			Source: store.IntentByUser,
		})
		return err
	}); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	return id, g.intentState(t, id)
}

func (g *gmailLive) baseline(t *testing.T) []string {
	t.Helper()
	var got []string
	if err := g.super.QueryRow(context.Background(),
		`SELECT gm_labels FROM app.message_provenance WHERE id = $1`, g.prov.String()).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

// drainLive runs one drain with the SHIPPED hold (no injection) against the fake.
func (g *gmailLive) drainLive(t *testing.T) (res Result, dialed int) {
	t.Helper()
	cfg := g.srv.Listen(imapsync.TLSInsecure)
	dial := func(ctx context.Context, _ imapsync.Config) (imapsync.SyncSession, error) {
		dialed++
		return imapsync.Dial(ctx, cfg)
	}
	res, err := NewRunner(g.st, dial, nil, nil).DrainAccount(context.Background(), g.userID, g.gmail, imapsync.Config{})
	if err != nil {
		t.Fatalf("DrainAccount: %v", err)
	}
	return res, dialed
}

// TestGmailHoldInjectedNeverDials: the hold's machinery is still wired. With
// the hold injected ON (as the shipped switch was before v1.108) a row that is
// somehow pending is never dialled and falls into the ledger.
func TestGmailHoldInjectedNeverDials(t *testing.T) {
	g := newGmailLive(t)
	id, _ := g.queueLabel(t)
	r := NewRunner(g.st, exploderDial(t), nil, nil,
		WithGmailWritebackHold(func(string, string) bool { return true }))
	res, err := r.DrainAccount(context.Background(), g.userID, g.gmail, imapsync.Config{})
	if err != nil {
		t.Fatalf("DrainAccount: %v", err)
	}
	if res.Claimed != 0 || res.Applied != 0 {
		t.Errorf("held drain did work: %+v", res)
	}
	if got := g.intentState(t, id); got != "suppressed" {
		t.Errorf("state after the held drain = %q, want suppressed (the ledger)", got)
	}
	if c := g.srv.Commands(); len(c) != 0 {
		t.Errorf("commands reached the Gmail server with the hold on: %q", c)
	}
}

// TestGmailSwitchOnWritesAndMovesTheBaseline is the shipped behaviour: born
// pending, applied by the default runner, baseline moved, and the next reading
// of what Mailroom wrote changes nothing.
func TestGmailSwitchOnWritesAndMovesTheBaseline(t *testing.T) {
	g := newGmailLive(t)
	id, born := g.queueLabel(t)
	if born != "pending" {
		t.Fatalf("a Gmail intent was born %q with the switch on, want pending", born)
	}
	res, dialed := g.drainLive(t)
	if dialed != 1 || res.Applied != 1 || g.intentState(t, id) != "applied" {
		t.Fatalf("dialed %d, result %+v, state %s", dialed, res, g.intentState(t, id))
	}
	if got := g.srv.MutatingCommands(); !reflect.DeepEqual(got, []string{`UID STORE 1 +X-GM-LABELS ("Work")`}) {
		t.Errorf("mutating commands = %q", got)
	}
	if got := g.baseline(t); !reflect.DeepEqual(got, []string{`\Inbox`, "Work"}) {
		t.Errorf("baseline = %q, want [\\Inbox Work]", got)
	}
	if r2 := g.observeFake(t); r2.Changed || r2.LabelsAdded != 0 {
		t.Errorf("the reading of Mailroom's own write was applied as a Gmail change: %+v", r2)
	}
}

// observeFake reads the fake's message as the sync would and applies it.
func (g *gmailLive) observeFake(t *testing.T) store.GmailApplyResult {
	t.Helper()
	labels := g.srv.Message("[Gmail]/All Mail", g.fakeUID).Labels
	var r store.GmailApplyResult
	if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
		var err error
		r, err = tx.ApplyGmailObservation(context.Background(), g.msg, store.GmailObservation{
			MailboxID: g.allMail, UIDValidity: 1, UID: int64(g.fakeUID), MsgID: 4242, Labels: labels})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

// TestGmailHeldPeriodRowsAreNeverDrained: intents born suppressed while the
// hold stood stay suppressed when the switch is on. The drain neither claims
// nor applies them, and sends the server nothing for them; a NEW intent beside
// them is applied (the control: the account does write).
func TestGmailHeldPeriodRowsAreNeverDrained(t *testing.T) {
	g := newGmailLive(t)
	stale := g.queueLabelAs(t, "suppressed")
	if got := g.intentState(t, stale); got != "suppressed" {
		t.Fatalf("fixture: stale row is %q", got)
	}
	res, dialed := g.drainLive(t)
	if dialed != 0 || res.Claimed != 0 {
		t.Fatalf("the drain of a ledger-only account dialled %d times and claimed %d", dialed, res.Claimed)
	}
	if got := g.srv.Commands(); len(got) != 0 {
		t.Errorf("commands for held-period rows: %q", got)
	}

	fresh, _ := g.queueLabel(t)
	res, dialed = g.drainLive(t)
	if dialed != 1 || res.Applied != 1 || g.intentState(t, fresh) != "applied" {
		t.Fatalf("control: dialed %d, %+v, fresh %s", dialed, res, g.intentState(t, fresh))
	}
	if got := g.intentState(t, stale); got != "suppressed" {
		t.Errorf("the held-period row was %q after the drain, want suppressed", got)
	}
	if got := g.srv.MutatingCommands(); len(got) != 1 {
		t.Errorf("mutating commands = %q, want only the fresh intent's one STORE", got)
	}
}

// queueLabelAs inserts a label intent directly in the given state (the
// held-period ledger as it stands in a database that ran with the hold on).
func (g *gmailLive) queueLabelAs(t *testing.T, state string) ulid.ULID {
	t.Helper()
	id := store.NewULID()
	if _, err := g.super.Exec(context.Background(), `
		INSERT INTO app.writeback_intents (id, user_id, message_id, account_id, op, payload, idempotency_key, state)
		VALUES ($1, $2, $3, $4, '+kw', '{"keyword":"old","label":"Stale"}'::jsonb, $5, $6::app.intent_state)`,
		id.String(), g.userID.String(), g.msg.String(), g.gmail.String(), "held-"+id.String(), state); err != nil {
		t.Fatal(err)
	}
	return id
}

// applyMailroomLabel creates the mirrored Mailroom label and puts it on the
// message, as the person does; it returns the label id.
func (g *gmailLive) applyMailroomLabel(t *testing.T, name string) ulid.ULID {
	t.Helper()
	var lid ulid.ULID
	if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
		var err error
		if lid, err = tx.CreateLabel(context.Background(), store.LabelRow{Name: name, MirrorToIMAP: true}); err != nil {
			return err
		}
		_, _, err = tx.ApplyEmailUpdate(context.Background(), g.msg, store.EmailUpdate{AddLabelIDs: []ulid.ULID{lid}})
		return err
	}); err != nil {
		t.Fatalf("label: %v", err)
	}
	return lid
}

// TestGmailLabelRenameEndToEnd: rename a Mailroom label that is on a message
// in Gmail. The store enqueues one intent, the runner sends one RENAME, the
// message in Gmail carries the new name, the baseline follows, and the next
// reading changes nothing.
func TestGmailLabelRenameEndToEnd(t *testing.T) {
	g := newGmailLive(t)
	lid := g.applyMailroomLabel(t, "Work")
	if _, dialed := g.drainLive(t); dialed != 1 {
		t.Fatalf("setup drain dialled %d", dialed)
	}
	if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
		_, err := tx.RenameLabel(context.Background(), lid, "Jobs")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, _ := g.drainLive(t)
	if res.Applied != 1 {
		t.Fatalf("rename drain: %+v", res)
	}
	got := g.srv.MutatingCommands()
	if len(got) != 2 || got[0] != `UID STORE 1 +X-GM-LABELS ("Work")` || !strings.HasPrefix(got[1], "RENAME") {
		t.Errorf("mutating commands = %q, want the setup STORE then exactly one RENAME", got)
	}
	if l := g.srv.Message("[Gmail]/All Mail", g.fakeUID).Labels; !reflect.DeepEqual(l, []string{`\Inbox`, "Jobs"}) {
		t.Errorf("message labels in Gmail = %q", l)
	}
	if got := g.baseline(t); !reflect.DeepEqual(got, []string{`\Inbox`, "Jobs"}) {
		t.Errorf("baseline = %q", got)
	}
	if r := g.observeFake(t); r.Changed || r.LabelsAdded != 0 {
		t.Errorf("the next reading reported Mailroom's own rename as a Gmail change: %+v", r)
	}
	if len(g.srv.ExpungeCommands()) != 0 || len(g.srv.Expunged()) != 0 {
		t.Error("an EXPUNGE reached the server")
	}
}

// TestGmailLabelDeleteEndToEnd: delete a Mailroom label that is on a message in
// Gmail. One DELETE, no per-message STORE for the removal, the message
// survives in All Mail minus the label, and nothing is expunged.
func TestGmailLabelDeleteEndToEnd(t *testing.T) {
	g := newGmailLive(t)
	lid := g.applyMailroomLabel(t, "Work")
	g.drainLive(t)
	if err := g.st.UserTx(context.Background(), g.userID, func(tx *store.UserTx) error {
		_, err := tx.DeleteLabel(context.Background(), lid)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var kw int
	if err := g.super.QueryRow(context.Background(),
		`SELECT count(*) FROM app.writeback_intents WHERE op = '-kw' AND state = 'pending' AND account_id = $1`,
		g.gmail.String()).Scan(&kw); err != nil {
		t.Fatal(err)
	}
	if kw != 0 {
		t.Errorf("%d per-message removals were queued beside the label delete", kw)
	}
	res, _ := g.drainLive(t)
	if res.Applied != 1 {
		t.Fatalf("delete drain: %+v", res)
	}
	got := g.srv.MutatingCommands()
	if len(got) != 2 || !strings.HasPrefix(got[1], "DELETE") {
		t.Errorf("mutating commands = %q, want the setup STORE then exactly one DELETE", got)
	}
	m := g.srv.Message("[Gmail]/All Mail", g.fakeUID)
	if m == nil {
		t.Fatal("the message is gone from All Mail")
	}
	if !reflect.DeepEqual(m.Labels, []string{`\Inbox`}) {
		t.Errorf("message labels in Gmail = %q", m.Labels)
	}
	if got := g.baseline(t); !reflect.DeepEqual(got, []string{`\Inbox`}) {
		t.Errorf("baseline = %q", got)
	}
	if len(g.srv.ExpungeCommands()) != 0 || len(g.srv.Expunged()) != 0 {
		t.Error("an EXPUNGE reached the server")
	}
	if g.srv.HasMailbox("Work") {
		t.Error("the Gmail label still exists")
	}
}
