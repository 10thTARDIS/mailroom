// SPDX-License-Identifier: AGPL-3.0-only

package oauthmail

import (
	"testing"

	"mailroom/internal/store"
)

// THE TWO HALVES OF THE GMAIL WRITEBACK SWITCH AGREE (#52, increment 5b).
// oauthmail.GmailWritebackReady gates Account/set and getHealth; its mirror
// store.GmailWritebackReady gates EnqueueIntent and the writeback runner's
// drain (store cannot import oauthmail). Flipping one without the other would
// leave the settings and the queue disagreeing about whether Mailroom writes
// to Gmail, so the flip is two lines, and this test says so.
func TestGmailWritebackSwitchesAgree(t *testing.T) {
	if GmailWritebackReady != store.GmailWritebackReady {
		t.Fatalf("oauthmail.GmailWritebackReady = %v but store.GmailWritebackReady = %v: flip both",
			GmailWritebackReady, store.GmailWritebackReady)
	}
	for _, tc := range []struct{ kind, profile string }{
		{"oauth2", "gmail"}, {"oauth2", "microsoft"}, {"password", "gmail"}, {"password", "generic"},
	} {
		_, _, held := WritebackHold(tc.kind, tc.profile)
		if held != store.GmailWritebackHeld(tc.kind, tc.profile) {
			t.Errorf("WritebackHold(%s, %s) = %v, store.GmailWritebackHeld = %v", tc.kind, tc.profile,
				held, store.GmailWritebackHeld(tc.kind, tc.profile))
		}
	}
}

// THE SHIPPED SWITCHES (#3, v1.108): Gmail SYNC is on, Gmail WRITEBACK is
// still held. Pinned together so lifting one cannot lift the other by accident.
func TestGmailSwitchesAsShipped(t *testing.T) {
	if !GmailSyncReady {
		t.Error("GmailSyncReady is false; v1.108 ships Gmail sync")
	}
	if GmailWritebackReady {
		t.Error("GmailWritebackReady is true; Gmail writeback stays held until its own release")
	}
	if code, _, held := WritebackHold("oauth2", "gmail"); !held || code != WritebackHoldGmailPending {
		t.Errorf("the writeback hold is not in force for a Gmail OAuth account: %q held=%v", code, held)
	}
}

// The sync hold answers from the switch: with Gmail sync ready nothing is held;
// the reasons it would give are unchanged (they are what an injected hold uses).
func TestSyncHold(t *testing.T) {
	for _, tc := range []struct{ kind, profile string }{
		{"oauth2", "gmail"}, {"oauth2", "microsoft"}, {"password", "gmail"}, {"password", "generic"},
	} {
		code, msg, held := SyncHold(tc.kind, tc.profile)
		wantHeld := !GmailSyncReady && tc.kind == "oauth2" && tc.profile == "gmail"
		if held != wantHeld || (held && (code != SyncHoldGmailPending || msg != SyncHoldGmailPendingMessage)) ||
			(!held && (code != "" || msg != "")) {
			t.Errorf("SyncHold(%s, %s) = %q, %q, %v; want held=%v", tc.kind, tc.profile, code, msg, held, wantHeld)
		}
	}
}
