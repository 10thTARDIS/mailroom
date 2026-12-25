// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/oklog/ulid/v2"
)

// Junk evidence (ADR-064 section 2). The seeded fixture already holds one
// evidence row per user (the isolation suite needs a row in every table), so
// every assertion here is a DELTA on the rows for one message, never a table
// total: a total cannot tell "nothing recorded" from "the fixture row".

type junkEvFixture struct {
	h        *harness
	s        *Store
	user     fixtureUser
	uid, mid ulid.ULID
	junk     ulid.ULID
	archive  ulid.ULID
	inbox    ulid.ULID
}

func newJunkEvFixture(t *testing.T) junkEvFixture {
	t.Helper()
	h := newHarness(t)
	a, _ := seedTwoUsers(t, h.super)
	f := junkEvFixture{h: h, s: h.appStore(), user: a, uid: mustULID(t, a.ID), mid: mustULID(t, a.MessageID),
		junk: NewULID(), archive: NewULID(), inbox: mustULID(t, a.MailboxID)}
	for _, mb := range []struct {
		id        ulid.ULID
		name, use string
	}{{f.junk, "Junk", `\Junk`}, {f.archive, "Archive", `\Archive`}} {
		if _, err := h.super.Exec(context.Background(),
			`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name, special_use)
			 VALUES ($1,$2,$3,$4,$4,$5)`, mb.id.String(), a.ID, a.AccountID, mb.name, mb.use); err != nil {
			t.Fatalf("seed mailbox %s: %v", mb.name, err)
		}
	}
	// The shared fixture seeds one evidence row per user (so the RLS coverage
	// suites see the table). These tests count the rows a move records, so they
	// start from none.
	if _, err := h.super.Exec(context.Background(), `DELETE FROM app.junk_evidence WHERE user_id = $1`, a.ID); err != nil {
		t.Fatalf("clear seeded evidence: %v", err)
	}
	return f
}

// rows returns "direction/source" for each evidence row of the fixture message.
func (f junkEvFixture) rows(t *testing.T) []string {
	t.Helper()
	r, err := f.h.super.Query(context.Background(),
		`SELECT direction || '/' || source FROM app.junk_evidence
		  WHERE user_id = $1 AND message_id = $2 ORDER BY created_at, id`, f.user.ID, f.user.MessageID)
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

func (f junkEvFixture) apply(t *testing.T, up EmailUpdate) {
	t.Helper()
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		found, _, err := tx.ApplyEmailUpdate(context.Background(), f.mid, up)
		if err == nil && !found {
			t.Fatal("message not found")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func (f junkEvFixture) moveTo(id ulid.ULID, role string) EmailUpdate {
	return EmailUpdate{MoveToRole: role, MoveToMailboxID: &id, RecordJunkEvidence: true}
}

func (f junkEvFixture) emailChanges(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.h.super.QueryRow(context.Background(),
		// Email rows only: a move also writes Mailbox count rows (counts_only),
		// which are the mailboxes' own changes, not the message's.
		`SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_type = 'Email'`, f.user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestJunkEvidenceRecordedForTheUsersOwnMoves(t *testing.T) {
	f := newJunkEvFixture(t)
	if got := f.rows(t); len(got) != 0 {
		t.Fatalf("precondition: message already has evidence %v", got)
	}

	changes := f.emailChanges(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	if got := f.rows(t); len(got) != 1 || got[0] != "junk/move" {
		t.Fatalf("after move into Junk: %v, want [junk/move]", got)
	}
	// NOT JMAP-visible: the move owes exactly one Email change row and the
	// evidence adds none.
	if d := f.emailChanges(t) - changes; d != 1 {
		t.Errorf("change_log rows for the move = %d, want exactly 1 (evidence appends none)", d)
	}
	var sender string
	if err := f.h.super.QueryRow(context.Background(),
		`SELECT sender FROM app.junk_evidence WHERE user_id = $1 AND message_id = $2`,
		f.user.ID, f.user.MessageID).Scan(&sender); err != nil || sender != "friend@example.com" {
		t.Errorf("sender = %q (%v), want the normalised From address", sender, err)
	}

	// Re-asserting the same move is a no-op and records nothing more.
	f.apply(t, f.moveTo(f.junk, "junk"))
	if got := f.rows(t); len(got) != 1 {
		t.Errorf("a no-op move recorded evidence: %v", got)
	}

	// Out of Junk to Archive.
	f.apply(t, f.moveTo(f.archive, "archive"))
	if got := f.rows(t); len(got) != 2 || got[1] != "notJunk/move" {
		t.Errorf("after move out of Junk: %v, want [junk/move notJunk/move]", got)
	}

	// A move between two ordinary folders is not a Junk decision.
	f.apply(t, f.moveTo(f.inbox, "inbox"))
	if got := f.rows(t); len(got) != 2 {
		t.Errorf("a move between ordinary folders recorded evidence: %v", got)
	}
}

func TestJunkEvidenceNotJunkActionAndTrashDismissal(t *testing.T) {
	f := newJunkEvFixture(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	up := f.moveTo(f.inbox, "inbox")
	no := false
	up.Junk = &no
	f.apply(t, up)
	if got := f.rows(t); len(got) != 2 || got[1] != "notJunk/notJunk" {
		t.Errorf("Not junk action: %v, want the notJunk source", got)
	}

	// Out of Junk to Trash is a dismissal, not a verdict.
	f.apply(t, f.moveTo(f.junk, "junk"))
	before := len(f.rows(t))
	f.apply(t, EmailUpdate{Trash: true, RecordJunkEvidence: true})
	if got := f.rows(t); len(got) != before {
		t.Errorf("Junk to Trash recorded evidence: %v", got)
	}
}

// Negative controls: the same move, from every path that is not the user.
func TestJunkEvidenceNeverFromAutomation(t *testing.T) {
	f := newJunkEvFixture(t)
	ruleID := NewULID()

	// The default (what a rule, sync, ingest, a sweep or an admin tool passes):
	// no opt-in, no evidence.
	f.apply(t, EmailUpdate{MoveToRole: "junk", MoveToMailboxID: &f.junk})
	f.apply(t, EmailUpdate{MoveToRole: "archive", MoveToMailboxID: &f.archive})
	// A rule's and an agent's source are refused even if some caller opts in.
	for name, src := range map[string]LabelSource{"rule": RuleLabelSource(ruleID), "agent": AgentLabelSource(), "setup": SetupLabelSource()} {
		up := f.moveTo(f.junk, "junk")
		up.LabelSource = src
		f.apply(t, up)
		up = f.moveTo(f.archive, "archive")
		up.LabelSource = src
		f.apply(t, up)
		if got := f.rows(t); len(got) != 0 {
			t.Fatalf("%s source recorded evidence: %v", name, got)
		}
	}

	// A block: the real function, which uses the ordinary move.
	if _, err := f.h.super.Exec(context.Background(),
		`UPDATE app.messages SET moved_mailbox_id = NULL WHERE user_id = $1`, f.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		moved, err := tx.MoveBlockedArrival(context.Background(), f.mid, mustULID(t, f.user.AccountID), f.inbox, BlockToJunk)
		if err == nil && !moved {
			t.Error("positive control: the block did not move the message to Junk")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var placed string
	if err := f.h.super.QueryRow(context.Background(),
		`SELECT COALESCE(moved_mailbox_id, '') FROM app.messages WHERE user_id = $1 AND id = $2`,
		f.user.ID, f.user.MessageID).Scan(&placed); err != nil || placed != f.junk.String() {
		t.Fatalf("block placement = %q (%v), want Junk %s", placed, err, f.junk)
	}
	if got := f.rows(t); len(got) != 0 {
		t.Errorf("a block's move into Junk recorded evidence: %v", got)
	}

	// Sync: the provider filing the message in Junk changes provenance only.
	if _, err := f.h.super.Exec(context.Background(),
		`UPDATE app.message_provenance SET mailbox_id = $3 WHERE user_id = $1 AND message_id = $2`,
		f.user.ID, f.user.MessageID, f.junk.String()); err != nil {
		t.Fatal(err)
	}
	if got := f.rows(t); len(got) != 0 {
		t.Errorf("a sync-side change recorded evidence: %v", got)
	}
}

// A failed move records nothing: the evidence rides the move's transaction.
func TestJunkEvidenceRollsBackWithTheMove(t *testing.T) {
	f := newJunkEvFixture(t)
	boom := errors.New("later step failed")
	err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		if _, _, e := tx.ApplyEmailUpdate(context.Background(), f.mid, f.moveTo(f.junk, "junk")); e != nil {
			return e
		}
		var n int
		if e := tx.tx.QueryRow(context.Background(),
			`SELECT count(*) FROM app.junk_evidence WHERE message_id = $1`, f.mid.String()).Scan(&n); e != nil || n != 1 {
			t.Errorf("positive control: evidence not visible inside the transaction (%d, %v)", n, e)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("tx error = %v", err)
	}
	if got := f.rows(t); len(got) != 0 {
		t.Errorf("a rolled-back move left evidence: %v", got)
	}
}

// Another user's session cannot read or write these rows (the generic suite
// covers the table too; this names the property).
func TestJunkEvidenceIsolation(t *testing.T) {
	h := newHarness(t)
	a, b := seedTwoUsers(t, h.super)
	s := h.appStore()
	if err := s.UserTx(context.Background(), mustULID(t, a.ID), func(tx *UserTx) error {
		var mine, theirs int
		if err := tx.tx.QueryRow(context.Background(), `SELECT count(*) FROM app.junk_evidence`).Scan(&mine); err != nil {
			return err
		}
		if err := tx.tx.QueryRow(context.Background(),
			`SELECT count(*) FROM app.junk_evidence WHERE user_id = $1`, b.ID).Scan(&theirs); err != nil {
			return err
		}
		if mine != 1 {
			t.Errorf("control: A sees %d rows, want its own 1", mine)
		}
		if theirs != 0 {
			t.Errorf("A reads %d of B's evidence rows", theirs)
		}
		tag, err := tx.tx.Exec(context.Background(), `DELETE FROM app.junk_evidence WHERE user_id = $1`, b.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			t.Errorf("A deleted %d of B's rows", tag.RowsAffected())
		}
		_, err = tx.tx.Exec(context.Background(),
			`INSERT INTO app.junk_evidence (id, user_id, account_id, message_id, direction, source)
			 VALUES ($1, $2, $3, $4, 'junk', 'move')`, NewULID().String(), b.ID, b.AccountID, b.MessageID)
		if err == nil {
			t.Error("A inserted evidence for B")
		}
		return nil
	}); err != nil {
		// The failed insert aborts the transaction; that is the expected shape.
		t.Logf("tx ended: %v", err)
	}
}
