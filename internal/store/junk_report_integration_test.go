// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"testing"
)

// The junk report's data (#312), against a real database. CI only.

func (f junkEvFixture) report(t *testing.T) JunkReportData {
	t.Helper()
	var d JunkReportData
	if err := f.s.UserTx(context.Background(), f.uid, func(tx *UserTx) error {
		var e error
		d, e = tx.JunkReport(context.Background())
		return e
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

// snapshot is a fingerprint of every table the report could conceivably write.
func (f junkEvFixture) snapshot(t *testing.T) string {
	t.Helper()
	var s string
	if err := f.h.super.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM app.change_log)::text || '/' ||
		       (SELECT count(*) FROM app.junk_evidence)::text || '/' ||
		       (SELECT md5(COALESCE(string_agg(m::text, ',' ORDER BY m.id), '')) FROM app.messages m) || '/' ||
		       (SELECT md5(COALESCE(string_agg(b::text, ',' ORDER BY b.id), '')) FROM app.mailboxes b) || '/' ||
		       (SELECT count(*) FROM app.jobs)::text`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestJunkReportReadsOnlyTheUsersOwnCorrections(t *testing.T) {
	f := newJunkEvFixture(t)

	// The user's own moves: into Junk, then out to Archive.
	f.apply(t, f.moveTo(f.junk, "junk"))
	f.apply(t, f.moveTo(f.archive, "archive"))
	// A move a rule or an assistant made reaches applyEmailUpdate without
	// RecordJunkEvidence, exactly like every non-user path. It must not appear.
	f.apply(t, EmailUpdate{MoveToRole: "junk", MoveToMailboxID: &f.junk})

	d := f.report(t)
	if len(d.Corrections) != 2 {
		t.Fatalf("corrections = %d, want 2 (the user's two moves; the unrecorded move to Junk is not one): %+v", len(d.Corrections), d.Corrections)
	}
	if d.Corrections[0].Direction != JunkEvidenceJunk || d.Corrections[1].Direction != JunkEvidenceNotJunk {
		t.Errorf("directions = %s, %s; want junk then notJunk", d.Corrections[0].Direction, d.Corrections[1].Direction)
	}
	for _, c := range d.Corrections {
		if c.Sender != "friend@example.com" {
			t.Errorf("sender key = %q, want the lowercased From address", c.Sender)
		}
		if c.AccountID.String() != f.user.AccountID {
			t.Errorf("a correction belongs to another user's account %s", c.AccountID)
		}
	}
	if len(d.Accounts) == 0 {
		t.Error("the user's accounts are missing")
	}
}

func TestJunkReportWritesNothing(t *testing.T) {
	f := newJunkEvFixture(t)
	f.apply(t, f.moveTo(f.junk, "junk"))
	before := f.snapshot(t)
	_ = f.report(t)
	_ = f.report(t)
	if after := f.snapshot(t); after != before {
		t.Errorf("the report changed the database:\n before %s\n after  %s", before, after)
	}
}

func TestJunkReportEmptyUserHasNoCorrections(t *testing.T) {
	f := newJunkEvFixture(t) // the fixture clears the seeded evidence row
	d := f.report(t)
	if len(d.Corrections) != 0 || len(d.Arrivals) != 0 {
		t.Errorf("a user with no evidence got corrections %d, arrivals %d", len(d.Corrections), len(d.Arrivals))
	}
}
