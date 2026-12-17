// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"testing"
	"time"

	"mailroom/internal/store"
)

// RFC 8620 section 5.3 (#241): a /set call with a mismatched ifInState is
// refused whole with stateMismatch, and nothing is applied; a matching one goes
// through. Thread/set parsed the argument and ignored it, and ContactKey/set did
// not read it at all.
func TestThreadSetChecksIfInState(t *testing.T) {
	h := newAPIHarness(t)
	f := seedAPIUser(t, h.super, "ifstate-thread-"+store.NewULID().String())
	patch := map[string]any{f.ThreadID.String(): map[string]any{"isMuted": true}}
	if mErr := callErr(t, h.api.threadSet, f.UserID, map[string]any{"ifInState": "not-the-state", "update": patch}); mErr == nil || mErr.Type != errStateMismatch {
		t.Fatalf("a stale ifInState: %+v, want stateMismatch", mErr)
	}
	var muted bool
	if err := h.super.QueryRow(context.Background(), `SELECT muted_at IS NOT NULL FROM app.threads WHERE id = $1`, f.ThreadID.String()).Scan(&muted); err != nil {
		t.Fatal(err)
	}
	if muted {
		t.Fatal("a refused Thread/set changed the thread")
	}
	// The current state goes through.
	cur := call(t, h.api.threadSet, f.UserID, map[string]any{"update": map[string]any{}})["oldState"].(string)
	out := call(t, h.api.threadSet, f.UserID, map[string]any{"ifInState": cur, "update": patch})
	if _, ok := out["updated"].(map[string]any)[f.ThreadID.String()]; !ok {
		t.Errorf("a matching ifInState did not update: %v", out)
	}
}

func TestContactKeySetChecksIfInState(t *testing.T) {
	h := newEncHarness(t)
	const addr = "peer-state@example.com"
	now := time.Now().UTC()
	h.seedKey(t, addr, realOwnKey(t, addr, now.Add(-time.Hour), 30*24*time.Hour), store.ContactKeyWKD, false, now)
	list := call(t, h.api.contactKeyGet, h.a.UserID, map[string]any{})
	id := asArr(list["list"])[0].(map[string]any)["id"].(string)
	state := list["state"].(string)

	if mErr := callErr(t, h.api.contactKeySet, h.a.UserID, map[string]any{"ifInState": state + "x", "destroy": []string{id}}); mErr == nil || mErr.Type != errStateMismatch {
		t.Fatalf("a stale ifInState: %+v, want stateMismatch", mErr)
	}
	if n := len(asArr(call(t, h.api.contactKeyGet, h.a.UserID, map[string]any{})["list"])); n != 1 {
		t.Fatalf("a refused ContactKey/set removed the key (%d left)", n)
	}
	out := call(t, h.api.contactKeySet, h.a.UserID, map[string]any{"ifInState": state, "destroy": []string{id}})
	if d := asArr(out["destroyed"]); len(d) != 1 {
		t.Errorf("a matching ifInState did not destroy: %v", out)
	}
}
