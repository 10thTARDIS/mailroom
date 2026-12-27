// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"
)

// Junk feedback through learning folders (#414). Every count is a DELTA or a
// per-op count of this fixture's own rows, never a table total.

type learnFixture struct {
	junkEvFixture
	learnJunk, learnNot, trash ulid.ULID
	acct                       ulid.ULID
}

func newLearnFixture(t *testing.T) learnFixture {
	t.Helper()
	f := learnFixture{junkEvFixture: newJunkEvFixture(t)}
	f.learnJunk, f.learnNot, f.trash = NewULID(), NewULID(), NewULID()
	f.acct = mustULID(t, f.user.AccountID)
	for _, mb := range []struct {
		id        ulid.ULID
		name, use string
	}{{f.learnJunk, "learn as spam", ""}, {f.learnNot, "learn as not spam", ""}, {f.trash, "Trash", `\Trash`}} {
		if _, err := f.h.super.Exec(context.Background(),
			`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name, special_use)
			 VALUES ($1,$2,$3,$4,$4,NULLIF($5,''))`, mb.id.String(), f.user.ID, f.user.AccountID, mb.name, mb.use); err != nil {
			t.Fatalf("seed mailbox %s: %v", mb.name, err)
		}
	}
	return f
}

func (f learnFixture) patch(t *testing.T, p AccountPatch) error {
	t.Helper()
	var uerr error
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		found, err := tx.UpdateAccount(context.Background(), f.acct, p)
		if err == nil && !found {
			t.Fatal("account not found")
		}
		uerr = err
		return nil // a refusal reads only; the transaction stays usable
	}); err != nil {
		t.Fatal(err)
	}
	return uerr
}

// turnOn sets both learning folders.
func (f learnFixture) turnOn(t *testing.T) {
	t.Helper()
	if err := f.patch(t, AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &f.learnJunk,
		SetLearnNotJunk: true, LearnNotJunkMailboxID: &f.learnNot}); err != nil {
		t.Fatalf("set learning folders: %v", err)
	}
}

// intents returns "op:mailbox" for every intent of the fixture message, in
// enqueue order, excluding keyword and flag intents (not this feature's).
func (f learnFixture) intents(t *testing.T) []string {
	t.Helper()
	r, err := f.h.super.Query(context.Background(),
		`SELECT op || ':' || COALESCE(payload->>'mailbox', '') FROM app.writeback_intents
		  WHERE user_id = $1 AND message_id = $2 AND op IN ('move', 'copy')
		  ORDER BY created_at, id COLLATE "C"`, f.user.ID, f.user.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out []string
	for r.Next() {
		var s string
		if err := r.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func equal(a, b []string) bool {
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

func (f learnFixture) accountChanges(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.h.super.QueryRow(context.Background(),
		`SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_type = 'Account'`, f.user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The positive case: with both folders set, Mark as junk is one move plus one
// copy into "learn as spam", and Not junk is one move plus one copy into
// "learn as not spam". The copy comes BEFORE the move, so it copies from the
// folder the message is leaving. The evidence is the same as without the
// option, and the message's place is the move's, never the learning folder.
func TestLearningFoldersCopyOnMarkJunkAndNotJunk(t *testing.T) {
	f := newLearnFixture(t)
	f.turnOn(t)

	changes := f.emailChanges(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	if got, want := f.intents(t), []string{"copy:learn as spam", "move:Junk"}; !equal(got, want) {
		t.Fatalf("after Mark as junk: intents %v, want %v", got, want)
	}
	if d := f.emailChanges(t) - changes; d != 1 {
		t.Errorf("Email change rows = %d, want exactly 1: the copy is provider-side only", d)
	}

	no := false
	up := f.moveTo(f.inbox, "inbox")
	up.Junk = &no
	f.apply(t, up)
	if got, want := f.intents(t), []string{"copy:learn as spam", "move:Junk", "copy:learn as not spam", "move:INBOX"}; !equal(got, want) {
		t.Fatalf("after Not junk: intents %v, want %v", got, want)
	}

	// Evidence is unchanged by the option: one row per decision, not two.
	if got := f.rows(t); len(got) != 2 || got[0] != "junk/move" || got[1] != "notJunk/notJunk" {
		t.Errorf("evidence = %v, want [junk/move notJunk/notJunk]", got)
	}
	// The message's own place is the move's destination, never a learning folder.
	var placed string
	if err := f.h.super.QueryRow(context.Background(),
		`SELECT COALESCE(moved_mailbox_id, '') FROM app.messages WHERE user_id = $1 AND id = $2`,
		f.user.ID, f.user.MessageID).Scan(&placed); err != nil || placed != f.inbox.String() {
		t.Errorf("placement = %q (%v), want the Inbox %s", placed, err, f.inbox)
	}
}

// Negative control: an account without the option, or with only one folder set,
// sees only the move.
func TestLearningFoldersNoOptionNoCopy(t *testing.T) {
	f := newLearnFixture(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	if got, want := f.intents(t), []string{"move:Junk"}; !equal(got, want) {
		t.Fatalf("no option: intents %v, want only the move %v", got, want)
	}

	// Only one folder set is still off.
	if err := f.patch(t, AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &f.learnJunk}); err != nil {
		t.Fatal(err)
	}
	no := false
	up := f.moveTo(f.inbox, "inbox")
	up.Junk = &no
	f.apply(t, up)
	if got, want := f.intents(t), []string{"move:Junk", "move:INBOX"}; !equal(got, want) {
		t.Fatalf("one folder set: intents %v, want only the moves %v", got, want)
	}

	// Positive control for the fixture: with both set, the same action copies.
	f.turnOn(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	if got := f.intents(t); len(got) != 4 || got[2] != "copy:learn as spam" {
		t.Errorf("positive control: intents %v, want a copy before the third move", got)
	}
}

// Rules, assistants, setup and blocks never copy, exactly as they never record
// evidence; neither does a move that is not the user's opt-in.
func TestLearningFoldersNeverCopyForAutomation(t *testing.T) {
	f := newLearnFixture(t)
	f.turnOn(t)
	ruleID := NewULID()

	f.apply(t, EmailUpdate{MoveToRole: "junk", MoveToMailboxID: &f.junk}) // no opt-in
	f.apply(t, EmailUpdate{MoveToRole: "archive", MoveToMailboxID: &f.archive})
	for name, src := range map[string]LabelSource{"rule": RuleLabelSource(ruleID), "agent": AgentLabelSource(), "setup": SetupLabelSource()} {
		up := f.moveTo(f.junk, "junk")
		up.LabelSource = src
		f.apply(t, up)
		up = f.moveTo(f.archive, "archive")
		up.LabelSource = src
		f.apply(t, up)
		for _, in := range f.intents(t) {
			if len(in) >= 4 && in[:4] == "copy" {
				t.Fatalf("%s source enqueued %q", name, in)
			}
		}
	}

	// A block's move into Junk.
	if _, err := f.h.super.Exec(context.Background(),
		`UPDATE app.messages SET moved_mailbox_id = NULL WHERE user_id = $1`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		_, err := tx.MoveBlockedArrival(context.Background(), f.mid, f.acct, f.inbox, BlockToJunk)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, in := range f.intents(t) {
		if len(in) >= 4 && in[:4] == "copy" {
			t.Fatalf("a block enqueued %q", in)
		}
	}

	// Positive control: the user's own action, same fixture, does copy. The block
	// above left the message IN Junk, so a user move into Junk would be a no-op
	// (no evidence, rightly no copy); the user's move OUT of Junk is Not junk
	// evidence and must copy to the learn-as-not-junk folder.
	f.apply(t, f.moveTo(f.archive, "archive"))
	found := false
	for _, in := range f.intents(t) {
		if in == "copy:learn as not spam" {
			found = true
		}
	}
	if !found {
		t.Error("positive control: the user's Not junk did not copy")
	}
}

// Validation: each folder must be a folder of this account, not Inbox, Junk or
// Trash, and the two must differ; a refusal changes nothing and appends nothing.
func TestLearningFoldersValidation(t *testing.T) {
	f := newLearnFixture(t)
	other := mustULID(t, f.user.MailboxID) // the Inbox, a role

	// A second account of the same user, with a folder of its own.
	var otherAcct ulid.ULID
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		var err error
		otherAcct, err = tx.CreateAccount(context.Background(), AccountRow{Name: "second", IMAPHost: "imap.example.com",
			SMTPHost: "smtp.example.com", CredentialsCT: []byte{1}, CredentialsDEK: NewULID(), SyncEnabled: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	foreign := NewULID()
	if _, err := f.h.super.Exec(context.Background(),
		`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name) VALUES ($1,$2,$3,'Learn',$4)`,
		foreign.String(), f.user.ID, otherAcct.String(), "Learn"); err != nil {
		t.Fatal(err)
	}
	missing := NewULID()

	cases := []struct {
		name string
		p    AccountPatch
		prop string
	}{
		{"another account's folder", AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &foreign}, "learnAsJunkMailboxId"},
		{"Inbox", AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &other}, "learnAsJunkMailboxId"},
		{"Junk", AccountPatch{SetLearnNotJunk: true, LearnNotJunkMailboxID: &f.junk}, "learnAsNotJunkMailboxId"},
		{"Trash", AccountPatch{SetLearnNotJunk: true, LearnNotJunkMailboxID: &f.trash}, "learnAsNotJunkMailboxId"},
		{"no such folder", AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &missing}, "learnAsJunkMailboxId"},
		{"the same folder twice", AccountPatch{SetLearnJunk: true, LearnJunkMailboxID: &f.learnJunk,
			SetLearnNotJunk: true, LearnNotJunkMailboxID: &f.learnJunk}, "learnAsNotJunkMailboxId"},
	}
	changes := f.accountChanges(t)
	for _, c := range cases {
		err := f.patch(t, c.p)
		var lerr *LearningFolderError
		if !errors.As(err, &lerr) || !errors.Is(err, ErrLearningFolder) || lerr.Property != c.prop {
			t.Errorf("%s: err = %v, want a LearningFolderError for %s", c.name, err, c.prop)
		}
	}
	if got := f.accountChanges(t); got != changes {
		t.Errorf("refusals appended %d Account change rows, want 0", got-changes)
	}
	var set int
	if err := f.h.super.QueryRow(context.Background(),
		`SELECT count(*) FROM app.accounts WHERE id = $1 AND (learn_junk_mailbox_id IS NOT NULL OR learn_not_junk_mailbox_id IS NOT NULL)`,
		f.user.AccountID).Scan(&set); err != nil || set != 0 {
		t.Errorf("a refusal stored a folder (%d, %v)", set, err)
	}
}

// The setting is an ordinary account change: exactly one Account change row,
// none for a no-op, and a deleted folder turns the option off.
func TestLearningFoldersAccountChangeRows(t *testing.T) {
	f := newLearnFixture(t)
	before := f.accountChanges(t)
	f.turnOn(t)
	if d := f.accountChanges(t) - before; d != 1 {
		t.Errorf("setting both folders appended %d Account change rows, want 1", d)
	}
	f.turnOn(t) // a no-op
	if d := f.accountChanges(t) - before; d != 1 {
		t.Errorf("re-setting the same folders appended a row (%d total), want a true no-op", d)
	}
	var on bool
	read := func() {
		if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
			a, err := tx.GetAccount(context.Background(), f.acct)
			on = JunkFeedbackOn(a)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if !on {
		t.Fatal("option not on after setting both folders")
	}
	if _, err := f.h.super.Exec(context.Background(),
		`DELETE FROM app.mailboxes WHERE id = $1`, f.learnNot.String()); err != nil {
		t.Fatal(err)
	}
	read()
	if on {
		t.Error("option still on after one learning folder was deleted")
	}
	// A cleared folder means no copy.
	f.apply(t, f.moveTo(f.junk, "junk"))
	for _, in := range f.intents(t) {
		if len(in) >= 4 && in[:4] == "copy" {
			t.Errorf("copy enqueued with a folder gone: %q", in)
		}
	}
}

// A failed copy is an ordinary stuck change: listed, Retry requeues it, Dismiss
// discards it.
func TestLearningFoldersFailedCopyIsAStuckChange(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "copy", `{"mailbox":"learn as spam","learn":"junk"}`)
	if got := e.deadCount(t); got != 1 {
		t.Fatalf("dead copies listed = %d, want 1", got)
	}
	res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id})
	if len(res) != 1 || res[0].Outcome != StuckRequeued {
		t.Fatalf("retry = %+v, want requeued", res)
	}
	if state, _ := intentStateOf(t, e.h.super, id); state != "pending" {
		t.Errorf("after Retry state = %s, want pending", state)
	}
	id2 := e.dead(t, e.a, "copy", `{"mailbox":"learn as not spam","learn":"notJunk"}`)
	res = e.dismiss(t, e.aID, e.acctID, []ulid.ULID{id2})
	if len(res) != 1 || res[0].Outcome != StuckDismissed {
		t.Fatalf("dismiss = %+v, want dismissed", res)
	}
	if state, _ := intentStateOf(t, e.h.super, id2); state != "discarded" {
		t.Errorf("after Dismiss state = %s, want discarded", state)
	}
}

// RLS: the columns live on app.accounts (FORCE ROW LEVEL SECURITY, user_id
// policy, no new table), so another user can neither read nor change them.
func TestLearningFoldersAreIsolatedPerUser(t *testing.T) {
	e := newStuckEnv(t)
	ctx := context.Background()
	mb := NewULID()
	if _, err := e.h.super.Exec(ctx,
		`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name) VALUES ($1,$2,$3,'Learn','Learn')`,
		mb.String(), e.a.ID, e.a.AccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.h.super.Exec(ctx,
		`UPDATE app.accounts SET learn_junk_mailbox_id = $2 WHERE id = $1`, e.a.AccountID, mb.String()); err != nil {
		t.Fatal(err)
	}
	bID := mustULID(t, e.b.ID)
	if err := e.s.UserTx(ctx, bID, func(tx *UserTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx,
			`SELECT count(*) FROM app.accounts WHERE id = $1`, e.a.AccountID).Scan(&n); err != nil || n != 0 {
			t.Errorf("user B reads user A's account (%d rows, %v)", n, err)
		}
		found, err := tx.UpdateAccount(ctx, e.acctID, AccountPatch{SetLearnJunk: true})
		if err != nil || found {
			t.Errorf("user B updated user A's account: found=%v err=%v", found, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var still *string
	if err := e.h.super.QueryRow(ctx,
		`SELECT learn_junk_mailbox_id FROM app.accounts WHERE id = $1`, e.a.AccountID).Scan(&still); err != nil || still == nil {
		t.Errorf("user A's learning folder was cleared by user B (%v, %v)", still, err)
	}
}
