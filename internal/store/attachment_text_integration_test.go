//go:build integration

// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// Search inside Office and OpenDocument attachments, the store half (ADR-058 §9).

const (
	tDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	tXlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

// seedTextMessage inserts a message received at `received` carrying rows.
func seedTextMessage(t *testing.T, h *harness, userID ulid.ULID, tag string, received time.Time, rows []AttachmentRow) ulid.ULID {
	t.Helper()
	ctx := context.Background()
	var id ulid.ULID
	if err := h.appStore().UserTx(ctx, userID, func(tx *UserTx) error {
		id = insertTestMessage(t, tx, tag, FunctionSignals{})
		return tx.ReplaceAttachments(ctx, id, rows)
	}); err != nil {
		t.Fatalf("seed message: %v", err)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.messages SET received_at = $2 WHERE id = $1`, id.String(), received); err != nil {
		t.Fatalf("set received_at: %v", err)
	}
	return id
}

func officeRows() []AttachmentRow {
	return []AttachmentRow{
		{PartPath: "2", Filename: "plan.docx", ContentType: tDocx, SizeBytes: 10},
		{PartPath: "3", Filename: "sheet.xlsx", ContentType: tXlsx, SizeBytes: 10},
		{PartPath: "4", Filename: "photo.png", ContentType: "image/png", SizeBytes: 10},
	}
}

func pendingParts(t *testing.T, h *harness, userID, msg ulid.ULID) []TextPart {
	t.Helper()
	var out []TextPart
	if err := h.appStore().UserTx(context.Background(), userID, func(tx *UserTx) error {
		var e error
		out, e = tx.PendingTextParts(context.Background(), msg)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func extracted(id ulid.ULID, text string) TextOutcome {
	sum := sha256.Sum256([]byte(text))
	return TextOutcome{AttachmentID: id, State: TextExtracted, Sealed: []byte("sealed:" + text), Chars: len(text), TextHash: sum[:]}
}

// THE LOAD-BEARING INVARIANT: a stored text and the change row that tells the
// indexer about it are one transaction. Probed by deleting the AppendChange in
// RecordTextOutcomes (this test goes red) and by failing the transaction after the
// write (nothing of either survives).
func TestRecordTextOutcomesAppendsOneChangeRow(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "rec", time.Now(), officeRows())

	parts := pendingParts(t, h, uid, msg)
	if len(parts) != 2 {
		t.Fatalf("pending parts = %d, want the docx and the xlsx and not the png", len(parts))
	}
	before := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, 0)

	// A failure after the write rolls BOTH back.
	boom := errors.New("boom")
	err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		if _, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(parts[0].AttachmentID, "alpha")}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if got := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, 0); got != before {
		t.Fatalf("a rolled-back write left %d change rows", got-before)
	}
	var hash []byte
	if err := h.super.QueryRow(ctx, `SELECT extracted_text_hash FROM app.attachments WHERE id = $1`, parts[0].AttachmentID.String()).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != nil {
		t.Fatal("a rolled-back write left extracted_text_hash set")
	}

	// A committed one: the text, the hash, the state and exactly ONE change row for two parts.
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		stored, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{
			extracted(parts[0].AttachmentID, "alpha"), extracted(parts[1].AttachmentID, "beta")})
		if !stored {
			t.Error("stored = false for stored text")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, 0) - before; got != 1 {
		t.Fatalf("two stored texts appended %d Email change rows, want exactly 1", got)
	}
	var op string
	var state string
	if err := h.super.QueryRow(ctx, `SELECT op::text FROM app.change_log WHERE user_id=$1 AND object_type='Email' AND object_id=$2 ORDER BY seq DESC LIMIT 1`,
		a.ID, msg.String()).Scan(&op); err != nil || op != "updated" {
		t.Fatalf("last change = %q, %v; want an Email updated row for this message", op, err)
	}
	want := sha256.Sum256([]byte("alpha"))
	if err := h.super.QueryRow(ctx, `SELECT extracted_text_hash, text_state FROM app.attachments WHERE id=$1`, parts[0].AttachmentID.String()).Scan(&hash, &state); err != nil {
		t.Fatal(err)
	}
	if string(hash) != string(want[:]) || state != TextExtracted {
		t.Errorf("hash %x state %q, want the SHA-256 of the text and 'extracted'", hash, state)
	}
	if left := pendingParts(t, h, uid, msg); len(left) != 0 {
		t.Errorf("%d parts still pending after both were recorded", len(left))
	}

	// A refusal changes nothing the index holds: no change row.
	msg2 := seedTextMessage(t, h, uid, "ref", time.Now(), officeRows()[:1])
	p2 := pendingParts(t, h, uid, msg2)
	n := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, 0)
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		stored, err := tx.RecordTextOutcomes(ctx, msg2, []TextOutcome{{AttachmentID: p2[0].AttachmentID, State: TextRefused, Reason: "quarantined"}})
		if stored {
			t.Error("a refusal reported stored text")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, 0); got != n {
		t.Errorf("a refusal appended %d change rows, want 0", got-n)
	}
	if len(pendingParts(t, h, uid, msg2)) != 0 {
		t.Error("a refused part is still pending: it would be retried for ever")
	}

	// A recorded state is final: a second write does not overwrite it.
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg2, []TextOutcome{extracted(p2[0].AttachmentID, "late")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.super.QueryRow(ctx, `SELECT text_state FROM app.attachments WHERE id=$1`, p2[0].AttachmentID.String()).Scan(&state); err != nil || state != TextRefused {
		t.Errorf("state = %q (%v), want the refusal to stand", state, err)
	}
}

// Transient faults are counted against the part and end as 'failed', which is a
// state and therefore not retried.
func TestTransientFaultsExhaustThenFail(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	msg := seedTextMessage(t, h, uid, "tr", time.Now(), officeRows()[:1])
	id := pendingParts(t, h, uid, msg)[0].AttachmentID
	for i := 1; i <= MaxTextAttempts; i++ {
		if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
			_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{{AttachmentID: id, Transient: true, Reason: "readError"}})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var state *string
		if err := h.super.QueryRow(ctx, `SELECT text_state FROM app.attachments WHERE id=$1`, id.String()).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if i < MaxTextAttempts && state != nil {
			t.Fatalf("attempt %d already recorded %q", i, *state)
		}
		if i == MaxTextAttempts && (state == nil || *state != TextFailed) {
			t.Fatalf("after %d faults state = %v, want failed", i, state)
		}
	}
	if len(pendingParts(t, h, uid, msg)) != 0 {
		t.Error("a failed part is still pending")
	}
}

// Newest FIRST by when the mail was received, whatever order it was stored in; the
// pre-filter leaves out what cannot be an Office file; and the work set shrinks as
// parts are visited, so no cursor is needed.
func TestPendingTextMessagesNewestFirst(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	now := time.Now().UTC().Truncate(time.Second)
	// Stored oldest-received LAST, so id order and received order disagree.
	mid := seedTextMessage(t, h, uid, "mid", now.Add(-48*time.Hour), officeRows()[:1])
	newest := seedTextMessage(t, h, uid, "new", now.Add(-time.Hour), officeRows()[:1])
	oldest := seedTextMessage(t, h, uid, "old", now.Add(-720*time.Hour), officeRows()[:1])
	_ = seedTextMessage(t, h, uid, "pdfonly", now, []AttachmentRow{{PartPath: "2", Filename: "a.pdf", ContentType: "application/pdf", SizeBytes: 1}})

	read := func(limit int) []ulid.ULID {
		var ids []ulid.ULID
		if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
			var e error
			ids, e = tx.PendingTextMessages(ctx, limit)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	got := read(10)
	if len(got) != 3 || got[0] != newest || got[1] != mid || got[2] != oldest {
		t.Fatalf("order %v, want newest, mid, oldest (and not the PDF-only message)", got)
	}
	if got := read(2); len(got) != 2 || got[0] != newest {
		t.Errorf("limit 2 returned %v", got)
	}
	// Visiting the newest removes it from the set.
	p := pendingParts(t, h, uid, newest)
	if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, newest, []TextOutcome{{AttachmentID: p[0].AttachmentID, State: TextRefused, Reason: "risky"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := read(10); len(got) != 2 || got[0] != mid {
		t.Errorf("after visiting the newest: %v, want mid first", got)
	}
}

// The partial index is only worth having if the planner can use it for the
// query the backfill runs. Seq scans are disabled so the answer is about
// whether the predicate matches, not about a tiny table's cost estimates.
func TestPendingQueueUsesThePartialIndex(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	seedTextMessage(t, h, mustULID(t, a.ID), "ix", time.Now(), officeRows())
	tx, err := h.super.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN SELECT DISTINCT message_id FROM app.attachments
		WHERE user_id = $1 AND text_attempts < 3 AND `+textCandidateSQL, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var l string
		_ = rows.Scan(&l)
		plan.WriteString(l + "\n")
	}
	rows.Close()
	if !strings.Contains(plan.String(), "attachments_user_text_pending") {
		t.Errorf("the pending-queue query does not use attachments_user_text_pending:\n%s", plan.String())
	}
}

// The switch: off deletes every stored text, resets the record, tells the indexer
// (one Email change row per message that had text) and stops new work; on queues
// the backfill again. All inside the transaction that changes the setting.
func TestSwitchingSearchOffRemovesTextAndOnRequeues(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "sw", time.Now(), officeRows())
	parts := pendingParts(t, h, uid, msg)
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{
			extracted(parts[0].AttachmentID, "alpha"),
			{AttachmentID: parts[1].AttachmentID, State: TextRefused, Reason: "encrypted"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	texts := func() int {
		var n int
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.attachment_text WHERE user_id=$1 AND message_id=$2`, a.ID, msg.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if texts() != 1 {
		t.Fatal("CONTROL FAILED: no text stored before switching off")
	}
	seq := stateOf(t, ctx, s, uid, ObjectEmail)
	// One change row per message that has text: this one, and the fixture user's own
	// seeded message (seedUser stores an opaque text for it).
	var withText int
	if err := h.super.QueryRow(ctx, `SELECT count(DISTINCT message_id) FROM app.attachment_text WHERE user_id=$1`, a.ID).Scan(&withText); err != nil || withText != 2 {
		t.Fatalf("messages with text = %d (%v), want 2", withText, err)
	}
	off := false
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{AttachmentSearchEnabled: &off})
	}); err != nil {
		t.Fatal(err)
	}
	if texts() != 0 {
		t.Error("switching off left stored text behind")
	}
	if got := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, seq); got != withText {
		t.Errorf("switching off appended %d Email change rows, want %d (one per message that had text)", got, withText)
	}
	var st *string
	var hash []byte
	if err := h.super.QueryRow(ctx, `SELECT text_state, extracted_text_hash FROM app.attachments WHERE id=$1`, parts[0].AttachmentID.String()).Scan(&st, &hash); err != nil {
		t.Fatal(err)
	}
	if st != nil || hash != nil {
		t.Errorf("the record survived switching off: state %v hash %x", st, hash)
	}
	if err := h.super.QueryRow(ctx, `SELECT text_state FROM app.attachments WHERE id=$1`, parts[1].AttachmentID.String()).Scan(&st); err != nil || st != nil {
		t.Errorf("a recorded refusal survived switching off (%v, %v): switching on would not start clean", st, err)
	}

	// Off means off: no new work, no new text.
	var queued bool
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		var e error
		queued, e = tx.EnqueueAttachmentExtract(ctx, msg, officeRows())
		if e != nil {
			return e
		}
		stored, e := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(parts[0].AttachmentID, "again")})
		if stored {
			t.Error("text was stored while the setting is off")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if queued {
		t.Error("an extraction job was queued while the setting is off")
	}
	if texts() != 0 {
		t.Error("text exists while the setting is off")
	}
	if jobsOfKind(t, h, a.ID, AttachmentBackfillJobKind) != 0 {
		t.Fatal("a backfill job exists before it was switched on")
	}

	// On again: a backfill is queued, and the whole mailbox is pending again.
	on := true
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{AttachmentSearchEnabled: &on})
	}); err != nil {
		t.Fatal(err)
	}
	if jobsOfKind(t, h, a.ID, AttachmentBackfillJobKind) != 1 {
		t.Error("switching on did not queue the backfill")
	}
	if len(pendingParts(t, h, uid, msg)) != 2 {
		t.Error("after switching on, the parts are not pending again")
	}
	// Idempotent: a second switch-on patch (no change) queues nothing more.
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{AttachmentSearchEnabled: &on})
	}); err != nil {
		t.Fatal(err)
	}
	if jobsOfKind(t, h, a.ID, AttachmentBackfillJobKind) != 1 {
		t.Error("a no-op patch queued another backfill")
	}
}

func jobsOfKind(t *testing.T, h *harness, userID, kind string) int {
	t.Helper()
	var n int
	if err := h.super.QueryRow(context.Background(),
		`SELECT count(*) FROM app.jobs WHERE user_id=$1 AND kind=$2 AND state IN ('pending','running')`, userID, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Arrival: one job per message with a candidate part, none for a PDF, none twice.
func TestEnqueueAttachmentExtractOnArrival(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "arr", time.Now(), officeRows())
	pdf := seedTextMessage(t, h, uid, "pdf", time.Now(), []AttachmentRow{{PartPath: "2", Filename: "a.pdf", ContentType: "application/pdf", SizeBytes: 1}})
	enq := func(id ulid.ULID, rows []AttachmentRow) bool {
		var q bool
		if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
			var e error
			q, e = tx.EnqueueAttachmentExtract(ctx, id, rows)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return q
	}
	if !enq(msg, officeRows()) {
		t.Fatal("CONTROL FAILED: a message with a .docx queued no job")
	}
	if enq(pdf, []AttachmentRow{{PartPath: "2", Filename: "a.pdf", ContentType: "application/pdf"}}) {
		t.Error("a PDF-only message queued a job")
	}
	if enq(msg, officeRows()) {
		t.Error("the same message queued a second live job")
	}
	if got := jobsOfKind(t, h, a.ID, AttachmentExtractJobKind); got != 1 {
		t.Errorf("%d extract jobs, want 1", got)
	}
	// The payload is an id and nothing else (jobPayloadKeys).
	var payload string
	if err := h.super.QueryRow(ctx, `SELECT payload::text FROM app.jobs WHERE user_id=$1 AND kind=$2`, a.ID, AttachmentExtractJobKind).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, msg.String()) || strings.Contains(payload, "docx") {
		t.Errorf("payload %s", payload)
	}
	if bad, known := PayloadKeysOutsideAllowlist(AttachmentExtractJobKind, []string{"message_id", "filename"}); !known || len(bad) != 1 {
		t.Errorf("the allowlist does not reject a filename in the payload: %v %v", bad, known)
	}
}

// RLS: another user cannot see, trigger or write against a user's attachments or
// their text.
func TestAttachmentTextIsolation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := seedTwoUsers(t, h.super)
	aID, bID := mustULID(t, a.ID), mustULID(t, b.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, aID, "iso", time.Now(), officeRows())
	parts := pendingParts(t, h, aID, msg)
	if err := s.UserTx(ctx, aID, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(parts[0].AttachmentID, "a-private-words")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// CONTROL: A sees its own.
	var ownTexts []SealedText
	if err := s.UserTx(ctx, aID, func(tx *UserTx) error {
		var e error
		ownTexts, e = tx.AttachmentTexts(ctx, []ulid.ULID{msg})
		return e
	}); err != nil || len(ownTexts) != 1 {
		t.Fatalf("CONTROL FAILED: A reads %d own texts (%v)", len(ownTexts), err)
	}

	if err := s.UserTx(ctx, bID, func(tx *UserTx) error {
		if got, err := tx.AttachmentTexts(ctx, []ulid.ULID{msg}); err != nil || len(got) != 0 {
			t.Errorf("B read A's texts: %d (%v)", len(got), err)
		}
		if got, err := tx.PendingTextParts(ctx, msg); err != nil || len(got) != 0 {
			t.Errorf("B listed A's pending parts: %d (%v)", len(got), err)
		}
		if ids, err := tx.PendingTextMessages(ctx, 100); err != nil {
			t.Error(err)
		} else {
			for _, id := range ids {
				if id == msg {
					t.Error("B's backfill batch contains A's message")
				}
			}
		}
		// B tries to record an outcome against A's attachment: nothing happens.
		stored, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(parts[1].AttachmentID, "planted-by-b")})
		if err != nil || stored {
			t.Errorf("B stored text against A's attachment: stored=%v err=%v", stored, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A forged row carrying A's user id is refused by WITH CHECK (its own
	// transaction: the refusal aborts it).
	if err := s.UserTx(ctx, bID, func(tx *UserTx) error {
		_, err := tx.tx.Exec(ctx, `INSERT INTO app.attachment_text (attachment_id, user_id, message_id, sealed, chars)
		                           VALUES ($1, $2, $3, '\x00', 0)`,
			parts[1].AttachmentID.String(), a.ID, msg.String())
		return err
	}); err == nil {
		t.Error("B inserted a text row under A's user id")
	}
	var state *string
	if err := h.super.QueryRow(ctx, `SELECT text_state FROM app.attachments WHERE id=$1`, parts[1].AttachmentID.String()).Scan(&state); err != nil || state != nil {
		t.Errorf("A's second part was changed by B: %v %v", state, err)
	}
	// B's census does not count A's attachments; A's does.
	count := func(id ulid.ULID) int64 {
		var c TextCensus
		if err := s.UserTx(ctx, id, func(tx *UserTx) error {
			var e error
			c, e = tx.TextCensus(ctx)
			return e
		}); err != nil {
			t.Fatal(err)
		}
		var n int64
		for _, r := range c.Rows {
			n += r.N
		}
		return n
	}
	if count(aID) < 2 || count(bID) != 0 {
		t.Errorf("census A=%d B=%d: B must count none of A's attachments, A its own", count(aID), count(bID))
	}
}

// The text goes with its message (the cascade), so a purge cannot leave it behind.
func TestAttachmentTextCascadesWithItsMessage(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	msg := seedTextMessage(t, h, uid, "cas", time.Now(), officeRows()[:1])
	p := pendingParts(t, h, uid, msg)
	if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(p[0].AttachmentID, "x")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `DELETE FROM app.messages WHERE id=$1`, msg.String()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.attachment_text WHERE message_id=$1`, msg.String()).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d text rows outlived their message (%v)", n, err)
	}
}

// The census the report and Settings read: counts by claims and state, the
// position of the newest-first walk, and whether a backfill is queued.
func TestTextCensus(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	now := time.Now().UTC().Truncate(time.Second)
	newer := seedTextMessage(t, h, uid, "c1", now.Add(-time.Hour), officeRows()[:1])
	older := seedTextMessage(t, h, uid, "c2", now.Add(-100*time.Hour), officeRows()[:2])
	p := pendingParts(t, h, uid, newer)
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, newer, []TextOutcome{extracted(p[0].AttachmentID, "w")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var c TextCensus
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		var e error
		c, e = tx.TextCensus(ctx)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, r := range c.Rows {
		got[r.Ext+"/"+r.State] += r.N
	}
	if got["docx/extracted"] != 1 || got["docx/"] != 1 || got["xlsx/"] != 1 || len(got) != 3 {
		t.Errorf("census rows %v", got)
	}
	if c.PendingMessages != 1 || c.NewestPending == nil || !c.NewestPending.Equal(now.Add(-100*time.Hour)) {
		t.Errorf("position: %d messages, newest pending %v; want 1 message received 100h ago (%v)", c.PendingMessages, c.NewestPending, older)
	}
	if !c.Enabled {
		t.Error("enabled = false for a user who never touched the setting: the default is on")
	}
}

// A release re-queues exactly the parts that were refused as held, for that
// content, and only while the setting is on; other refusals stand.
func TestReleaseRequeuesOnlyHeldRefusals(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "rel", time.Now(), officeRows()[:2])
	p := pendingParts(t, h, uid, msg)
	hash1, hash2 := sha256.Sum256([]byte("c1")), sha256.Sum256([]byte("c2"))
	for i, hh := range [][32]byte{hash1, hash2} {
		if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET part_hash=$2 WHERE id=$1`, p[i].AttachmentID.String(), hh[:]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{
			{AttachmentID: p[0].AttachmentID, State: TextRefused, Reason: "quarantined"},
			{AttachmentID: p[1].AttachmentID, State: TextRefused, Reason: "quarantined"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, _, err := tx.ReleaseAttachment(ctx, msg, p[0].PartPath)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	state := func(i int) *string {
		var st *string
		if err := h.super.QueryRow(ctx, `SELECT text_state FROM app.attachments WHERE id=$1`, p[i].AttachmentID.String()).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	if state(0) != nil {
		t.Error("the released part is not pending again")
	}
	if st := state(1); st == nil || *st != TextRefused {
		t.Error("a part with different content was reset by the release")
	}
	if jobsOfKind(t, h, a.ID, AttachmentExtractJobKind) != 1 {
		t.Error("the release did not queue one extraction job")
	}
}

// The report's clipped count: only text over the per-attachment index cap.
func TestCensusCountsAttachmentsClippedByTheIndex(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	msg := seedTextMessage(t, h, uid, "clip", time.Now(), officeRows()[:2])
	p := pendingParts(t, h, uid, msg)
	if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
		small, big := extracted(p[0].AttachmentID, "x"), extracted(p[1].AttachmentID, "y")
		small.Bytes, big.Bytes = IndexClipBytes, IndexClipBytes+1
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{small, big})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var c TextCensus
	if err := h.appStore().UserTx(ctx, uid, func(tx *UserTx) error {
		var e error
		c, e = tx.TextCensus(ctx)
		return e
	}); err != nil || c.ClippedByIndex != 1 {
		t.Errorf("clipped = %d (%v), want 1: exactly at the cap is not clipped", c.ClippedByIndex, err)
	}
}

// A part that BECOMES held after it was read stops being searchable: a flagging
// verdict (a re-scan) and a revoked release both take the text away, with a change
// row so the indexer drops the words. Controls: a clean verdict leaves the text; a
// part that is still released keeps it.
func TestHeldAfterIndexingRemovesTheText(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "held", time.Now(), officeRows()[:2])
	p := pendingParts(t, h, uid, msg)
	ph := [][]byte{[]byte("0123456789abcdef0123456789abcdef"), []byte("fedcba9876543210fedcba9876543210")}
	for i := range p {
		if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET part_hash=$2, scan_status='clean' WHERE id=$1`, p[i].AttachmentID.String(), ph[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(p[0].AttachmentID, "one"), extracted(p[1].AttachmentID, "two")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	texts := func() map[string]bool {
		out := map[string]bool{}
		rows, err := h.super.Query(ctx, `SELECT attachment_id FROM app.attachment_text WHERE message_id=$1`, msg.String())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			_ = rows.Scan(&id)
			out[id] = true
		}
		return out
	}
	verdict := func(i int, status string) {
		if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
			return tx.SetScanVerdicts(ctx, msg, []ScanVerdict{{PartPath: p[i].PartPath, Status: status, PartHash: ph[i]}}, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	// CONTROL: a clean re-scan changes nothing.
	verdict(0, "clean")
	if len(texts()) != 2 {
		t.Fatal("CONTROL FAILED: a clean verdict removed text")
	}
	seq := stateOf(t, ctx, s, uid, ObjectEmail)
	verdict(0, "flagged")
	got := texts()
	if got[p[0].AttachmentID.String()] || !got[p[1].AttachmentID.String()] {
		t.Errorf("after flagging part 0 the texts are %v: only part 0's should be gone", got)
	}
	var st, why string
	var hash []byte
	if err := h.super.QueryRow(ctx, `SELECT text_state, text_reason, extracted_text_hash FROM app.attachments WHERE id=$1`, p[0].AttachmentID.String()).Scan(&st, &why, &hash); err != nil || st != TextRefused || why != "quarantined" || hash != nil {
		t.Errorf("flagged part recorded %q/%q hash %x (%v)", st, why, hash, err)
	}
	if changeRowsSince(t, ctx, h, a.ID, ObjectEmail, seq) < 1 {
		t.Error("no change row told the indexer to drop the words")
	}

	// Revoked release: part 1 is released while held, read, then the release is revoked.
	verdict(1, "flagged") // held (and its text dropped)
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, _, err := tx.ReleaseAttachment(ctx, msg, p[1].PartPath)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(p[1].AttachmentID, "two again")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !texts()[p[1].AttachmentID.String()] {
		t.Fatal("CONTROL FAILED: a released part's text was not stored")
	}
	seq = stateOf(t, ctx, s, uid, ObjectEmail)
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RevokeAttachmentRelease(ctx, ph[1])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if texts()[p[1].AttachmentID.String()] {
		t.Error("revoking the release left the text searchable")
	}
	if changeRowsSince(t, ctx, h, a.ID, ObjectEmail, seq) < 1 {
		t.Error("revoke appended no change row")
	}
}

// The switch-off race when the user has NO desk_preferences row: FOR SHARE on a
// missing row locks nothing, so the write must materialise the row first. Two
// connections: an extraction holds its transaction open while a switch-off starts;
// the switch-off must wait for it, and its purge must then remove what was written.
func TestSwitchOffWaitsForAnInFlightExtractionEvenWithNoPreferencesRow(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "race", time.Now(), officeRows()[:1])
	p := pendingParts(t, h, uid, msg)
	if _, err := h.super.Exec(ctx, `DELETE FROM app.desk_preferences WHERE user_id=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	recorded, release := make(chan struct{}), make(chan struct{})
	extractDone := make(chan error, 1)
	go func() {
		extractDone <- s.UserTx(ctx, uid, func(tx *UserTx) error {
			if _, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(p[0].AttachmentID, "raced")}); err != nil {
				return err
			}
			close(recorded)
			<-release
			return nil
		})
	}()
	<-recorded
	off := false
	offDone := make(chan error, 1)
	go func() {
		offDone <- s.UserTx(ctx, uid, func(tx *UserTx) error {
			return tx.UpdateDeskPreferences(ctx, DeskPreferencesPatch{AttachmentSearchEnabled: &off})
		})
	}()
	select {
	case err := <-offDone:
		t.Fatalf("the switch-off did not wait for the extraction in flight (%v): its purge could run before the text exists", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	if err := <-extractDone; err != nil {
		t.Fatal(err)
	}
	if err := <-offDone; err != nil {
		t.Fatal(err)
	}
	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.attachment_text WHERE message_id=$1`, msg.String()).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d texts survive the switch-off (%v)", n, err)
	}
}

// The verdict flips to flagged AFTER the gate passed and BEFORE the text is
// written (the extraction takes seconds): the write itself must refuse. Mirror: a
// release is revoked in that window. Controls: with the verdict still clean, the
// same write stores the text.
func TestHeldBetweenTheGateAndTheWriteStoresNoText(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	uid := mustULID(t, a.ID)
	s := h.appStore()
	msg := seedTextMessage(t, h, uid, "toctou", time.Now(), officeRows()[:2])
	p := pendingParts(t, h, uid, msg)
	ph := [][]byte{[]byte("0123456789abcdef0123456789abcdef"), []byte("fedcba9876543210fedcba9876543210")}
	for i := range p {
		if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET part_hash=$2, scan_status='clean' WHERE id=$1`, p[i].AttachmentID.String(), ph[i]); err != nil {
			t.Fatal(err)
		}
	}
	record := func(i int) {
		if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
			_, err := tx.RecordTextOutcomes(ctx, msg, []TextOutcome{extracted(p[i].AttachmentID, "words")})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	state := func(i int) (string, string, int) {
		var st, why *string
		var n int
		if err := h.super.QueryRow(ctx, `SELECT text_state, text_reason, (SELECT count(*) FROM app.attachment_text WHERE attachment_id=$1) FROM app.attachments WHERE id=$1`,
			p[i].AttachmentID.String()).Scan(&st, &why, &n); err != nil {
			t.Fatal(err)
		}
		g := func(x *string) string {
			if x == nil {
				return ""
			}
			return *x
		}
		return g(st), g(why), n
	}
	// CONTROL: still clean at the write, the text is stored.
	record(0)
	if st, _, n := state(0); st != TextExtracted || n != 1 {
		t.Fatalf("CONTROL FAILED: a clean part's text was not stored (%q, %d)", st, n)
	}
	// The verdict flips after the gate (nothing recorded yet), then the write lands.
	if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET scan_status='flagged' WHERE id=$1`, p[1].AttachmentID.String()); err != nil {
		t.Fatal(err)
	}
	seq := stateOf(t, ctx, s, uid, ObjectEmail)
	record(1)
	if st, why, n := state(1); st != TextRefused || why != "quarantined" || n != 0 {
		t.Errorf("a part flagged before the write: state %q/%q with %d text rows, want refused/quarantined and none", st, why, n)
	}
	if got := changeRowsSince(t, ctx, h, a.ID, ObjectEmail, seq); got != 0 {
		t.Errorf("a refused write appended %d change rows", got)
	}
	// And the indexer's read would not return held text even if a row existed.
	if _, err := h.super.Exec(ctx, `INSERT INTO app.attachment_text (attachment_id, user_id, message_id, sealed, chars) VALUES ($1,$2,$3,'\x00',0)`,
		p[1].AttachmentID.String(), a.ID, msg.String()); err != nil {
		t.Fatal(err)
	}
	var got []SealedText
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		var e error
		got, e = tx.AttachmentTexts(ctx, []ulid.ULID{msg})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if g.AttachmentID == p[1].AttachmentID {
			t.Error("the indexer's read returned the text of a held part")
		}
	}

	// Mirror: released, then the release is revoked between the gate and the write.
	if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET text_state=NULL, text_reason=NULL WHERE id=$1`, p[1].AttachmentID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `DELETE FROM app.attachment_text WHERE attachment_id=$1`, p[1].AttachmentID.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, _, err := tx.ReleaseAttachment(ctx, msg, p[1].PartPath)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	record(1) // CONTROL: released, so a flagged part's text is stored
	if st, _, n := state(1); st != TextExtracted || n != 1 {
		t.Fatalf("CONTROL FAILED: a released part's text was not stored (%q, %d)", st, n)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.attachments SET text_state=NULL, extracted_text_hash=NULL WHERE id=$1`, p[1].AttachmentID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `DELETE FROM app.attachment_text WHERE attachment_id=$1`, p[1].AttachmentID.String()); err != nil {
		t.Fatal(err)
	}
	if err := s.UserTx(ctx, uid, func(tx *UserTx) error {
		_, err := tx.RevokeAttachmentRelease(ctx, ph[1])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	record(1)
	if st, why, n := state(1); st != TextRefused || why != "quarantined" || n != 0 {
		t.Errorf("a release revoked before the write: state %q/%q with %d text rows, want refused/quarantined and none", st, why, n)
	}
}
