// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// Junk evidence through Email/set (ADR-064 section 2): recorded for the person
// (browser session or signed-in app device), never for an API key. The seeded
// message has no evidence of its own, so counts are per message.

func evidenceFor(t *testing.T, h *apiHarness, f apiFixture) []string {
	t.Helper()
	rows, err := h.super.Query(context.Background(),
		`SELECT direction || '/' || source FROM app.junk_evidence
		  WHERE user_id = $1 AND message_id = $2 ORDER BY created_at, id`,
		f.UserID.String(), f.MessageID.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func moveEmail(t *testing.T, ctx context.Context, h *apiHarness, f apiFixture, patch map[string]any) {
	t.Helper()
	res := callCtx(t, ctx, h.api.emailSet, f.UserID, map[string]any{
		"update": map[string]any{f.MessageID.String(): patch}})
	if nu, _ := res["notUpdated"].(map[string]any); len(nu) != 0 {
		t.Fatalf("notUpdated = %v", nu)
	}
}

func keyCtx(user ulid.ULID) context.Context {
	keyID := ulid.Make()
	return withPrincipal(auth.ContextWithKeyForTest(context.Background(), user, keyID),
		newPrincipal(store.APIKey{ID: keyID}, ""))
}

func TestSessionMoveIntoAndOutOfJunkRecordsEvidence(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	junkID, archiveID := fileAsJunkLikeMigadu(t, h, a)
	// fileAsJunk puts it IN Junk; move it out first (one notJunk), then back in (one junk).
	ctx := context.Background()

	moveEmail(t, ctx, h, a, map[string]any{"mailboxIds/" + archiveID: true})
	if got := evidenceFor(t, h, a); len(got) != 1 || got[0] != "notJunk/move" {
		t.Fatalf("after moving out of Junk: %v, want [notJunk/move]", got)
	}
	moveEmail(t, ctx, h, a, map[string]any{"mailboxIds/" + junkID: true})
	if got := evidenceFor(t, h, a); len(got) != 2 || got[1] != "junk/move" {
		t.Fatalf("after moving into Junk: %v, want a junk/move row", got)
	}
	// No-op: already in Junk.
	moveEmail(t, ctx, h, a, map[string]any{"mailboxIds/" + junkID: true})
	if got := evidenceFor(t, h, a); len(got) != 2 {
		t.Errorf("a no-op patch recorded evidence: %v", got)
	}
}

func TestNotJunkPatchRecordsTheNotJunkSource(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	fileAsJunkLikeMigadu(t, h, a)
	moveEmail(t, context.Background(), h, a, map[string]any{
		"keywords/" + store.KeywordJunk:    nil,
		"mailboxIds/" + a.InboxID.String(): true,
	})
	if got := evidenceFor(t, h, a); len(got) != 1 || got[0] != "notJunk/notJunk" {
		t.Errorf("Not junk: %v, want [notJunk/notJunk]", got)
	}
}

func TestSignedInDeviceMoveRecordsEvidence(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	_, archiveID := fileAsJunkLikeMigadu(t, h, a)
	_, dctx := makeDevice(t, h, a.UserID, "Test phone")
	moveEmail(t, dctx, h, a, map[string]any{"mailboxIds/" + archiveID: true})
	if got := evidenceFor(t, h, a); len(got) != 1 {
		t.Errorf("device move out of Junk: %v, want one row", got)
	}
}

// NEGATIVE CONTROL: the very same move with an API key records nothing, and the
// move itself still happened (so the empty result is not "nothing moved").
func TestAPIKeyMoveRecordsNoEvidence(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	_, archiveID := fileAsJunkLikeMigadu(t, h, a)
	moveEmail(t, keyCtx(a.UserID), h, a, map[string]any{"mailboxIds/" + archiveID: true})
	if ids := mailboxIDsOf(t, h, a); len(ids) != 1 || ids[archiveID] == nil {
		t.Fatalf("positive control: the key's move did not happen: %v", ids)
	}
	if got := evidenceFor(t, h, a); len(got) != 0 {
		t.Errorf("an API key's move recorded evidence: %v", got)
	}
}
