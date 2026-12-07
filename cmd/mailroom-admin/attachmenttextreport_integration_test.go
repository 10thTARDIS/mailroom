// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/attachtext"
	"mailroom/internal/store"
)

// attachment-text-report against a real Postgres: a seeded mailbox whose counts
// are known exactly, read through the RLS-scoped store, printed, and checked for
// what it must NOT say (a file name, a subject). Every number is derived by hand
// from the corpus below.
//
//	message 1 (newest)  plan.docx extracted, sheet.xlsx extracted
//	message 2           old.docx pending, macros.docm refused (macroEnabled)
//	message 3 (oldest)  report.odt pending, legacy.doc refused (legacyFormat), holiday.png (not Office)
//
// Eligible: docx 2 (plan extracted, old pending), xlsx 1 (extracted), odt 1 (pending),
// macro-enabled 1 (refused), older binary format 1 (refused); the PNG is not Office
// and is not counted. So 6 eligible: 2 extracted, 2 refused, 2 pending.
func TestAttachmentTextReportAgainstASeededMailbox(t *testing.T) {
	h := newUntangleHarness(t)
	ctx := context.Background()
	uid := seedUntangleUser(t, h.super, "atr-"+store.NewULID().String())
	other := seedUntangleUser(t, h.super, "atr-other-"+store.NewULID().String())
	now := time.Now().UTC().Truncate(time.Second)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.super.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	msg := func(user ulid.ULID, tag string, received time.Time) string {
		id := store.NewULID().String()
		hash := sha256.Sum256([]byte("blob-" + tag))
		thread := store.NewULID().String()
		exec(`INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id) VALUES ($1,$2,10,40,$3)`,
			user.String(), hash[:], store.NewULID().String())
		exec(`INSERT INTO app.threads (id, user_id) VALUES ($1,$2)`, thread, user.String())
		exec(`INSERT INTO app.messages (id, user_id, content_hash, thread_id, subject, from_address, received_at, size_bytes, has_attachments)
		      VALUES ($1,$2,$3,$4,'SECRET-SUBJECT-'||$5,'a@example.com',$6,10,true)`,
			id, user.String(), hash[:], thread, tag, received)
		return id
	}
	att := func(user ulid.ULID, msgID, path, name, ctype, state, reason string) {
		var st, why any
		if state != "" {
			st = state
		}
		if reason != "" {
			why = reason
		}
		exec(`INSERT INTO app.attachments (id, user_id, message_id, part_path, filename, content_type, size_bytes, text_state, text_reason)
		      VALUES ($1,$2,$3,$4,$5,$6,10,$7,$8)`,
			store.NewULID().String(), user.String(), msgID, path, name, ctype, st, why)
	}
	const docx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	m1 := msg(uid, "1", now.Add(-time.Hour))
	m2 := msg(uid, "2", now.Add(-48*time.Hour))
	m3 := msg(uid, "3", now.Add(-500*time.Hour))
	att(uid, m1, "2", "SECRET-plan.docx", docx, "extracted", "")
	att(uid, m1, "3", "SECRET-sheet.xlsx", xlsx, "extracted", "")
	att(uid, m2, "2", "SECRET-old.docx", docx, "", "")
	att(uid, m2, "3", "SECRET-macros.docm", "application/vnd.ms-word.document.macroEnabled.12", "refused", "macroEnabled")
	att(uid, m3, "2", "SECRET-report.odt", "application/vnd.oasis.opendocument.text", "", "")
	att(uid, m3, "3", "SECRET-legacy.doc", "application/msword", "refused", "legacyFormat")
	att(uid, m3, "4", "SECRET-holiday.png", "image/png", "", "")
	// Another user's attachments must not be counted.
	om := msg(other, "other", now)
	att(other, om, "2", "OTHER-secret.docx", docx, "", "")

	st, err := attachtext.ReadStatus(ctx, h.store, uid, attachtext.DefaultPerMinute)
	if err != nil {
		t.Fatal(err)
	}
	if st.Candidates != 6 || st.Extracted != 2 || st.Refused != 2 || st.Pending != 2 || st.Failed != 0 || st.Searched != 4 {
		t.Fatalf("totals %+v, want 6 candidates: 2 extracted, 2 refused, 2 pending", st)
	}
	if st.PendingMessages != 2 || st.NewestPending == nil || !st.NewestPending.Equal(now.Add(-48*time.Hour)) {
		t.Errorf("position: %d messages, newest pending %v; want 2 messages, the newest received 48h ago", st.PendingMessages, st.NewestPending)
	}
	if !st.Enabled {
		t.Error("a user who never touched the setting reads as off: the default is on")
	}
	if st.RefusedByReason["macroEnabled"] != 1 || st.RefusedByReason["legacyFormat"] != 1 {
		t.Errorf("by reason: %v", st.RefusedByReason)
	}

	var b bytes.Buffer
	printAttachmentTextReport(&b, st)
	out := b.String()
	for _, want := range []string{"docx", "xlsx", "odt", "macro-enabled", "older binary format", "searched so far:   4 of 6 attachments", "2 messages still waiting"} {
		if !strings.Contains(out, want) {
			t.Errorf("report lacks %q:\n%s", want, out)
		}
	}
	// Counts and format names only: nothing a person wrote or named.
	for _, leak := range []string{"SECRET", "OTHER", "example.com"} {
		if strings.Contains(out, leak) {
			t.Errorf("the report names %q:\n%s", leak, out)
		}
	}
	// The other user sees only their own one pending attachment.
	ost, err := attachtext.ReadStatus(ctx, h.store, other, attachtext.DefaultPerMinute)
	if err != nil || ost.Candidates != 1 || ost.Pending != 1 {
		t.Errorf("the other user's report: %+v %v", ost, err)
	}
}
