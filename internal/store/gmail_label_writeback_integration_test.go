// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// GMAIL LABEL RENAME AND DELETE, STORE HALF (#37, ADR-047 sections 3, 8, 9),
// against PostgreSQL: which intents a rename and a delete enqueue and for
// which accounts, that a delete spares the per-message removals, that the
// baselines follow a confirmed command, and that the held-period ledger is
// never replayed by lifting the hold.

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/oklog/ulid/v2"
)

// addGmailAccount adds another Gmail OAuth account for the fixture's user.
func (f *gmailFixture) addGmailAccount(t *testing.T, name string, writeback bool) ulid.ULID {
	t.Helper()
	id := NewULID()
	f.exec(t, `INSERT INTO app.accounts (id, user_id, name, provider_profile, auth_kind, imap_host, smtp_host,
	             credentials_ct, credentials_dek, writeback_enabled)
	           VALUES ($1, $2, $3, 'gmail', 'oauth2', 'imap.gmail.com', 'smtp.gmail.com', '\x00', $4, $5)`,
		id.String(), f.user.String(), name, NewULID().String(), writeback)
	return id
}

// intentsOf returns (op, state, payload) of an account's intents with this op.
func (f *gmailFixture) intentsOf(t *testing.T, account ulid.ULID, op string) (states []string, payloads []map[string]string) {
	t.Helper()
	rows, err := f.h.super.Query(context.Background(), `
		SELECT state::text, payload, message_id IS NULL FROM app.writeback_intents
		 WHERE account_id = $1 AND op = $2 ORDER BY created_at, id`, account.String(), op)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var raw []byte
		var noMsg bool
		if err := rows.Scan(&st, &raw, &noMsg); err != nil {
			t.Fatal(err)
		}
		if !noMsg {
			t.Errorf("a label intent addressed a message")
		}
		var p map[string]string
		_ = json.Unmarshal(raw, &p)
		states, payloads = append(states, st), append(payloads, p)
	}
	return states, payloads
}

func (f *gmailFixture) createLabel(t *testing.T, name string, mirror bool) ulid.ULID {
	t.Helper()
	var id ulid.ULID
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		var err error
		id, err = tx.CreateLabel(context.Background(), LabelRow{Name: name, MirrorToIMAP: mirror})
		return err
	}); err != nil {
		t.Fatalf("create label: %v", err)
	}
	return id
}

func (f *gmailFixture) rename(t *testing.T, id ulid.ULID, name string) {
	t.Helper()
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		found, err := tx.RenameLabel(context.Background(), id, name)
		if err == nil && !found {
			t.Fatal("label not found")
		}
		return err
	}); err != nil {
		t.Fatalf("rename: %v", err)
	}
}

func (f *gmailFixture) deleteLabel(t *testing.T, id ulid.ULID) {
	t.Helper()
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		found, err := tx.DeleteLabel(context.Background(), id)
		if err == nil && !found {
			t.Fatal("label not found")
		}
		return err
	}); err != nil {
		t.Fatalf("delete label: %v", err)
	}
}

// A mirrored label's rename enqueues ONE label-rename intent per Gmail account
// whose writeback is on, with no message and the two names; a local-only label,
// a Gmail account with writeback off and a generic account get none.
func TestGmailLabelRenameEnqueuesOnePerLiveGmailAccount(t *testing.T) {
	f := newGmailFixture(t)
	second := f.addGmailAccount(t, "second", true)
	off := f.addGmailAccount(t, "off", false)
	work := f.createLabel(t, "Work", true)

	f.rename(t, work, "Jobs")

	for _, acct := range []ulid.ULID{f.gmail, second} {
		states, payloads := f.intentsOf(t, acct, "label-rename")
		if !reflect.DeepEqual(states, []string{"pending"}) ||
			!reflect.DeepEqual(payloads, []map[string]string{{"label_from": "Work", "label_to": "Jobs"}}) {
			t.Errorf("account %s: states %v payloads %v", acct, states, payloads)
		}
	}
	for name, acct := range map[string]ulid.ULID{"writeback off": off, "generic": f.generic} {
		if states, _ := f.intentsOf(t, acct, "label-rename"); len(states) != 0 {
			t.Errorf("%s account got a rename intent: %v", name, states)
		}
	}

	// A second rename is a second intent (A to B then B to C must both run).
	f.rename(t, work, "Careers")
	if states, _ := f.intentsOf(t, f.gmail, "label-rename"); len(states) != 2 {
		t.Errorf("a later rename collapsed into the first: %v", states)
	}
	// Not a name change: nothing. Local-only: nothing.
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		_, err := tx.UpdateLabel(context.Background(), work, LabelPatch{SetColor: true, Color: "#112233"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	local := f.createLabel(t, "Mine Only", false)
	f.rename(t, local, "Still Mine")
	if states, _ := f.intentsOf(t, f.gmail, "label-rename"); len(states) != 2 {
		t.Errorf("a colour change or a local-only rename enqueued something: %v", states)
	}
}

// A delete enqueues ONE label-delete per live Gmail account and SPARES that
// account the per-message removals; a generic account's messages still get
// their keyword removals (the control); no message is deleted.
func TestGmailLabelDeleteIsOneIntentAndSparesPerMessageWork(t *testing.T) {
	f := newGmailFixture(t)
	off := f.addGmailAccount(t, "off", false)
	var gmailMsgs []ulid.ULID
	for i := 0; i < 3; i++ {
		m := f.message(t, "gmail msg", "")
		f.prov(t, m, f.gmail, f.allMail, int64(10+i))
		f.observe(t, m, f.allMail, int64(10+i), `\Inbox`)
		gmailMsgs = append(gmailMsgs, m)
	}
	genericMsg := f.message(t, "generic msg", "")
	f.prov(t, genericMsg, f.generic, f.genericInbox, 1)
	lid := f.labelMessage(t, genericMsg, "Receipts")
	for _, m := range gmailMsgs {
		f.labelMessage(t, m, "Receipts")
	}
	kwBefore := f.count(t, `SELECT count(*) FROM app.writeback_intents WHERE account_id = $1 AND op = '-kw'`, f.gmail.String())

	f.deleteLabel(t, lid)

	states, payloads := f.intentsOf(t, f.gmail, "label-delete")
	if !reflect.DeepEqual(states, []string{"pending"}) || !reflect.DeepEqual(payloads, []map[string]string{{"label": "Receipts"}}) {
		t.Errorf("gmail account: states %v payloads %v", states, payloads)
	}
	if n := f.count(t, `SELECT count(*) FROM app.writeback_intents WHERE account_id = $1 AND op = '-kw'`, f.gmail.String()); n != kwBefore {
		t.Errorf("the Gmail account got %d per-message removals beside the one DELETE", n-kwBefore)
	}
	if n := f.count(t, `SELECT count(*) FROM app.writeback_intents WHERE account_id = $1 AND op = '-kw'`, f.generic.String()); n != 1 {
		t.Errorf("the generic account's keyword removals = %d, want 1 (control)", n)
	}
	for name, acct := range map[string]ulid.ULID{"writeback off": off, "generic": f.generic} {
		if states, _ := f.intentsOf(t, acct, "label-delete"); len(states) != 0 {
			t.Errorf("%s account got a delete intent: %v", name, states)
		}
	}
	// The messages are all still there, minus the label.
	for _, m := range append(gmailMsgs, genericMsg) {
		if n := f.count(t, `SELECT count(*) FROM app.messages WHERE id = $1`, m.String()); n != 1 {
			t.Errorf("message %s is gone", m)
		}
		if _, has := f.labelsOf(t, m)["Receipts"]; has {
			t.Errorf("message %s still carries the deleted label", m)
		}
	}
	// A local-only label's delete writes nothing to Gmail.
	local := f.createLabel(t, "Mine Only", false)
	f.deleteLabel(t, local)
	if states, _ := f.intentsOf(t, f.gmail, "label-delete"); len(states) != 1 {
		t.Errorf("a local-only delete enqueued a Gmail delete: %v", states)
	}
}

// NEGATIVE CONTROL for the baseline move after a DELETE: a label created again
// under the same name is not stripped by the next reading, because the
// confirmed delete took the old label out of the baselines. Without
// RecordGmailLabelDeleted the very same reading removes it.
func TestGmailLabelDeleteBaseline(t *testing.T) {
	for _, record := range []bool{true, false} {
		name := "with the baseline move"
		if !record {
			name = "negative control: baseline not moved"
		}
		t.Run(name, func(t *testing.T) {
			f := newGmailFixture(t)
			m := f.message(t, "again", "")
			f.prov(t, m, f.gmail, f.allMail, 20)
			f.observe(t, m, f.allMail, 20, `\Inbox`, "Work")
			prov := f.provID(t, m, f.allMail)
			if record {
				if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
					n, err := tx.RecordGmailLabelDeleted(context.Background(), f.gmail, "work") // any case
					if err == nil && n != 1 {
						t.Errorf("copies changed = %d, want 1", n)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if got := f.baseline(t, prov); !reflect.DeepEqual(got, []string{`\Inbox`}) {
					t.Fatalf("baseline = %q", got)
				}
			}
			// Mailroom's label "Work" is on the message (Gmail's own label of
			// that name was deleted by Mailroom's DELETE, so the next reading
			// has none). A baseline still naming Work would read as "Gmail
			// removed Work" and strip the person's label.
			if _, has := f.labelsOf(t, m)["Work"]; !has {
				t.Fatalf("fixture: labels %v", f.labelsOf(t, m))
			}
			f.observe(t, m, f.allMail, 20, `\Inbox`)
			_, has := f.labelsOf(t, m)["Work"]
			if record && !has {
				t.Error("the reading stripped the label although the baseline had moved")
			}
			if !record && has {
				t.Error("control: without the baseline move the reading should strip Work (the fight this prevents); the test would prove nothing")
			}
		})
	}
}

// A confirmed RENAME moves the baselines, case-insensitively and for the one
// account only.
func TestGmailLabelRenameBaseline(t *testing.T) {
	f := newGmailFixture(t)
	other := f.addGmailAccount(t, "second-gmail", true)
	otherBox := NewULID()
	f.exec(t, `INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name, special_use)
	           VALUES ($1, $2, $3, '[Gmail]/All Mail', '[Gmail]/All Mail', '\All')`, otherBox.String(), f.user.String(), other.String())
	a, b := f.message(t, "a", ""), f.message(t, "b", "")
	f.prov(t, a, f.gmail, f.allMail, 30)
	f.observe(t, a, f.allMail, 30, `\Inbox`, "WORK", "Keep")
	f.prov(t, b, other, otherBox, 31)
	f.observe(t, b, otherBox, 31, `\Inbox`, "Work")

	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		n, err := tx.RecordGmailLabelRenamed(context.Background(), f.gmail, "work", "Jobs")
		if err == nil && n != 1 {
			t.Errorf("copies changed = %d, want 1 (only the named account)", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.baseline(t, f.provID(t, a, f.allMail)); !reflect.DeepEqual(got, []string{`\Inbox`, "Jobs", "Keep"}) {
		t.Errorf("renamed baseline = %q (order and the other labels must be kept)", got)
	}
	if got := f.baseline(t, f.provID(t, b, otherBox)); !reflect.DeepEqual(got, []string{`\Inbox`, "Work"}) {
		t.Errorf("another account's baseline moved: %q", got)
	}
}

func TestLabelNameFoldCountCountsLabelsWithAnAtom(t *testing.T) {
	f := newGmailFixture(t)
	f.createLabel(t, "Work", true)
	f.createLabel(t, "work", true)
	f.createLabel(t, "WORK", false) // never mirrored: no atom, never written to Gmail
	// Mirrored once, then switched off: it keeps its atom and its adds and
	// removes are still written by name, so it still shares Gmail's label.
	toggled := f.createLabel(t, "wORK", true)
	off := false
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		_, err := tx.UpdateLabel(context.Background(), toggled, LabelPatch{MirrorToIMAP: &off})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		n, err := tx.LabelNameFoldCount(context.Background(), "wOrK")
		if err == nil && n != 3 {
			t.Errorf("count = %d, want 3", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// THE HELD-PERIOD LEDGER STAYS SUPPRESSED (ADR-047 section 9). Rows born
// suppressed while Gmail writeback was held are not promoted by the account's
// writeback being on, nor by new intents for other changes, and not by the
// bulk replay for the two label ops.
func TestGmailSuppressedIntentsStaySuppressed(t *testing.T) {
	f := newGmailFixture(t)
	ctx := context.Background()
	m := f.message(t, "old", "")
	f.prov(t, m, f.gmail, f.allMail, 40)
	old := NewULID()
	delID := NewULID()
	for _, row := range []struct {
		id         ulid.ULID
		msg        *ulid.ULID
		op, key, p string
	}{
		{old, &m, "+flag", "held-period-flag", `{"flag":"\\Seen"}`},
		{delID, nil, "label-delete", "held-period-delete", `{"label":"Old"}`},
	} {
		var msg any
		if row.msg != nil {
			msg = row.msg.String()
		}
		f.exec(t, `INSERT INTO app.writeback_intents (id, user_id, message_id, account_id, op, payload, idempotency_key, state)
		           VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, 'suppressed')`,
			row.id.String(), f.user.String(), msg, f.gmail.String(), row.op, row.p, row.key)
	}
	state := func(id ulid.ULID) string {
		var s string
		if err := f.h.super.QueryRow(ctx, `SELECT state::text FROM app.writeback_intents WHERE id = $1`, id.String()).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Switching writeback on for the account (it already is) and enqueueing
	// something new promotes nothing old.
	f.exec(t, `UPDATE app.accounts SET writeback_enabled = false WHERE id = $1`, f.gmail.String())
	f.exec(t, `UPDATE app.accounts SET writeback_enabled = true WHERE id = $1`, f.gmail.String())
	var fresh ulid.ULID
	if err := f.st.UserTx(ctx, f.user, func(tx *UserTx) error {
		var err error
		fresh, err = tx.EnqueueIntent(ctx, IntentRow{MessageID: &m, AccountID: f.gmail, Op: IntentAddFlag,
			Payload: []byte(`{"flag":"\\Flagged"}`), IdempotencyKey: "fresh", Source: IntentByUser})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if state(fresh) != "pending" {
		t.Errorf("a new intent is %q, want pending", state(fresh))
	}
	if state(old) != "suppressed" || state(delID) != "suppressed" {
		t.Errorf("held-period rows = %q, %q, want both still suppressed", state(old), state(delID))
	}

	// The explicit replay moves the flag row (control: the replay works) and
	// leaves the label-delete alone however stale or fresh it is.
	var res ReplayResult
	if err := f.st.UserTx(ctx, f.user, func(tx *UserTx) error {
		var err error
		res, err = tx.ReplaySuppressedIntents(ctx, f.gmail)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if res.Replayed != 1 || state(old) != "pending" {
		t.Errorf("replay result %+v, flag row %q: the control (a flag row is replayed) failed", res, state(old))
	}
	if state(delID) != "suppressed" {
		t.Errorf("a suppressed label-delete was replayed: %q", state(delID))
	}
}

// A QUEUED LABEL WRITE FOLLOWS LATER RENAMES AND DELETES THAT REACHED GMAIL
// (review finding: a re-pended or retried write replayed the old name and
// re-created a label the user had renamed or deleted). It stops at the first
// later op not yet applied, because that op runs after the write and carries
// the label with it.
func TestGmailLabelNameNowFollowsAppliedRenamesAndDeletes(t *testing.T) {
	f := newGmailFixture(t)
	ctx := context.Background()
	lid := f.createLabel(t, "Receipts", true)
	var atom string
	if err := f.h.super.QueryRow(ctx, `SELECT keyword_atom FROM app.label_keyword_map WHERE label_id = $1`, lid.String()).Scan(&atom); err != nil {
		t.Fatal(err)
	}
	queued := NewULID() // the write, queued before any of what follows
	now := func(carried string) (string, bool) {
		t.Helper()
		var name string
		var gone bool
		if err := f.st.UserTx(ctx, f.user, func(tx *UserTx) error {
			var err error
			name, gone, err = tx.GmailLabelNameNow(ctx, f.gmail, queued, atom, carried)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return name, gone
	}
	superseded := func(to string) bool {
		t.Helper()
		var yes bool
		if err := f.st.UserTx(ctx, f.user, func(tx *UserTx) error {
			var err error
			yes, err = tx.GmailLabelRenameSuperseded(ctx, f.gmail, queued, to)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return yes
	}
	apply := func(op string) {
		f.exec(t, `UPDATE app.writeback_intents SET state = 'applied' WHERE account_id = $1 AND op = $2 AND state = 'pending'`, f.gmail.String(), op)
	}

	if n, gone := now("Receipts"); n != "Receipts" || gone {
		t.Errorf("nothing later: %q gone=%v", n, gone)
	}
	f.rename(t, lid, "Bills")
	if n, gone := now("Receipts"); n != "Receipts" || gone {
		t.Errorf("a pending rename: %q gone=%v, want the carried name (the rename runs after)", n, gone)
	}
	apply("label-rename")
	if n, _ := now("receipts"); n != "Bills" {
		t.Errorf("an applied rename: %q, want Bills", n)
	}
	f.rename(t, lid, "Taxes")
	if n, _ := now("Receipts"); n != "Bills" {
		t.Errorf("applied then pending: %q, want Bills", n)
	}
	if superseded("Bills") {
		t.Error("a pending later rename counted as superseding")
	}
	apply("label-rename")
	if n, _ := now("Receipts"); n != "Taxes" {
		t.Errorf("two applied renames: %q, want Taxes", n)
	}
	if !superseded("Bills") || superseded("Taxes") {
		t.Errorf("superseded(Bills)=%v superseded(Taxes)=%v, want true, false", superseded("Bills"), superseded("Taxes"))
	}
	// A dead later op stops the walk: Gmail still has the name it failed on.
	f.rename(t, lid, "Expenses")
	f.exec(t, `UPDATE app.writeback_intents SET state = 'dead' WHERE account_id = $1 AND op = 'label-rename' AND state = 'pending'`, f.gmail.String())
	if n, _ := now("Receipts"); n != "Taxes" {
		t.Errorf("a dead later rename: %q, want Taxes", n)
	}
	// Another account's ops are not this account's history.
	other := f.addGmailAccount(t, "second gmail", true)
	f.exec(t, `UPDATE app.writeback_intents SET state = 'applied' WHERE account_id = $1`, other.String())
	if n, _ := now("Receipts"); n != "Taxes" {
		t.Errorf("another account's rename leaked in: %q", n)
	}
	// Deleted: gone, whether or not the delete has reached Gmail.
	f.deleteLabel(t, lid)
	if _, gone := now("Receipts"); !gone {
		t.Error("a deleted label is not gone")
	}
}

// UNDER THE INSTANCE SWITCH A LABEL DELETE LEAVES A REPLAYABLE TRAIL (review
// finding): the label op would be born suppressed and the ledger replay never
// replays label ops, so the per-message removals go to the ledger instead.
func TestGmailLabelDeleteUnderTheInstanceSwitchKeepsPerMessageRemovals(t *testing.T) {
	f := newGmailFixture(t)
	m := f.message(t, "gmail msg", "")
	f.prov(t, m, f.gmail, f.allMail, 10)
	f.observe(t, m, f.allMail, 10, `\Inbox`)
	lid := f.labelMessage(t, m, "Receipts")
	before := f.count(t, `SELECT count(*) FROM app.writeback_intents WHERE account_id = $1 AND op = '-kw'`, f.gmail.String())

	f.st.SetWritebackDisabled(true)
	defer f.st.SetWritebackDisabled(false)
	f.deleteLabel(t, lid)

	if states, _ := f.intentsOf(t, f.gmail, "label-delete"); len(states) != 0 {
		t.Errorf("a label delete was enqueued under the switch: %v", states)
	}
	if n := f.count(t, `SELECT count(*) FROM app.writeback_intents WHERE account_id = $1 AND op = '-kw' AND state = 'suppressed'`, f.gmail.String()); n != before+1 {
		t.Errorf("suppressed per-message removals = %d, want %d", n, before+1)
	}
}
