// SPDX-License-Identifier: AGPL-3.0-only

package writeback

// A CHANGE MADE MOMENTS AFTER A MOVE (#252). Mailroom records a Gmail copy where
// the last sync saw it. After the person's own move (to Trash, out of it), the
// record is stale until the next sync, and a second change to the same message
// used to fail against a copy that was no longer there, retrying until a sync
// caught up and close to running out of attempts. The engine now finds the
// message by X-GM-MSGID in All Mail, Trash or Spam and writes where it is.

import (
	"reflect"
	"strings"
	"testing"

	"mailroom/internal/store"
)

// TestGmailRestoreRightAfterTrashAppliesAtOnce: trashed, then restored before
// any sync, with the restore addressing the copy in All Mail that no longer
// exists. It applies on its first attempt, from Trash, the standard untrash.
func TestGmailRestoreRightAfterTrashAppliesAtOnce(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 252, `\Sent`)
	inAll := copyOf(gmAll, m) // what Mailroom knows, before and after the trash
	trash := r.intent(store.IntentMove, intentPayload{Mailbox: gmTrash, TargetRole: "trash"}, inAll)
	if res := r.drain(); r.state(trash) != store.IntentApplied || res.Relocated != 0 {
		t.Fatalf("trash: state %s, relocated %d", r.state(trash), res.Relocated)
	}
	restore := r.intent(store.IntentMove, intentPayload{Mailbox: gmAll, TargetRole: "archive"}, inAll)
	res := r.drain()
	if r.state(restore) != store.IntentApplied {
		t.Fatalf("restore: state %s (%s), want applied on the first attempt", r.state(restore), r.st.intents[restore.ID].LastError)
	}
	if res.Relocated != 1 || res.Retried != 0 {
		t.Errorf("relocated %d, retried %d; want 1 and 0", res.Relocated, res.Retried)
	}
	back := r.srv.FindMsgID(gmAll, 252)
	if len(back) != 1 || len(r.srv.FindMsgID(gmTrash, 252)) != 0 {
		t.Fatalf("after restore: All Mail %v, Trash %v", back, r.srv.FindMsgID(gmTrash, 252))
	}
	if got := r.labels(gmAll, back[0]); !reflect.DeepEqual(got, []string{`\Sent`}) {
		t.Errorf("labels after the restore to the archive = %q", got)
	}
	r.noExpunge()
	// The relocated copy's provenance names its old place: no baseline is
	// recorded on it (the next sync records the copy where it is).
	if len(r.st.gmailRecorded) != 0 {
		t.Errorf("a label baseline was recorded on a relocated copy's old row: %+v", r.st.gmailRecorded)
	}
}

// TestGmailTwoRowsForOneMessageWriteOnce: a stale row (All Mail) and the row a
// sync added for where the message went (Trash), both live until the stale one
// is reaped. They are one Gmail message, and the restore is written once.
func TestGmailTwoRowsForOneMessageWriteOnce(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 253)
	stale := copyOf(gmAll, m)
	trashUID := r.srv.MoveMessage(gmAll, m.UID, gmTrash)
	fresh := copyOf(gmTrash, r.srv.Message(gmTrash, trashUID))
	in := r.intent(store.IntentMove, intentPayload{Mailbox: "INBOX", TargetRole: "inbox"}, stale, fresh)
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state %s (%s)", r.state(in), r.st.intents[in.ID].LastError)
	}
	r.mustOnly(`UID MOVE 1 INBOX`)
	if got := r.srv.FindMsgID(gmAll, 253); len(got) != 1 {
		t.Fatalf("All Mail holds %d copies, want 1", len(got))
	}
	r.noExpunge()
}

// TestGmailLabelOnAMessageNowInTrashFollowsTheTrashRule: recorded in All Mail,
// actually in Trash. A label add is refused as for any message in Trash (Gmail
// keeps no labels there); a removal is already true. Nothing is written.
func TestGmailLabelOnAMessageNowInTrashFollowsTheTrashRule(t *testing.T) {
	for _, tc := range []struct {
		op   store.IntentOp
		want store.IntentState
	}{
		{store.IntentAddKeyword, store.IntentDead},
		{store.IntentRemoveKeyword, store.IntentApplied},
	} {
		t.Run(string(tc.op), func(t *testing.T) {
			r := newGmailRig(t)
			m := r.put(gmAll, 254)
			stale := copyOf(gmAll, m)
			r.srv.MoveMessage(gmAll, m.UID, gmTrash)
			in := r.intent(tc.op, intentPayload{Keyword: "work", Label: "Work"}, stale)
			r.drain()
			if r.state(in) != tc.want {
				t.Fatalf("state %s, want %s (%s)", r.state(in), tc.want, r.st.intents[in.ID].DeadReason)
			}
			r.mustOnly()
		})
	}
}

// TestGmailAMessageGoneEverywhereStillWaits: not in its recorded mailbox and in
// none of the others (deleted in Gmail, or not synced yet): nothing is written,
// and the intent waits for the next sync as before.
func TestGmailAMessageGoneEverywhereStillWaits(t *testing.T) {
	r := newGmailRig(t)
	other := r.put(gmAll, 1, `\Inbox`)
	ghost := copyOf(gmAll, other)
	ghost.GmMsgID = 998
	in := r.intent(store.IntentMove, intentPayload{Mailbox: gmTrash, TargetRole: "trash"}, ghost)
	res := r.drain()
	if r.state(in) != store.IntentPending || res.Relocated != 0 {
		t.Fatalf("state %s, relocated %d; want pending and 0", r.state(in), res.Relocated)
	}
	r.mustOnly()
}

// TestGmailNeverGuessesBetweenTwoPlaces: the message's X-GM-MSGID found in two
// mailboxes (which Gmail should never show) is not a location; nothing is
// written.
func TestGmailNeverGuessesBetweenTwoPlaces(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 255)
	stale := copyOf(gmAll, m)
	r.srv.MoveMessage(gmAll, m.UID, gmTrash)
	r.put(gmSpam, 255)
	in := r.intent(store.IntentAddFlag, intentPayload{Flag: `\Seen`}, stale)
	r.drain()
	if r.state(in) != store.IntentPending {
		t.Fatalf("state %s, want pending", r.state(in))
	}
	r.mustOnly()
}

// TestGmailAppliedIntentHasNoLastError: an intent that failed once and then
// applied carries no error from the failed attempt.
func TestGmailAppliedIntentHasNoLastError(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 256, `\Inbox`)
	ghost := copyOf(gmAll, m)
	ghost.GmMsgID = 997 // first pass: cannot be found
	in := r.intent(store.IntentMove, intentPayload{Mailbox: gmAll, TargetRole: "archive"}, ghost)
	r.drain()
	if r.state(in) != store.IntentPending || r.st.intents[in.ID].LastError == "" {
		t.Fatalf("fixture: state %s, last error %q", r.state(in), r.st.intents[in.ID].LastError)
	}
	ghost.GmMsgID = 256 // a sync recorded the right message
	r.st.prov[provKey(*r.st.intents[in.ID].MessageID, r.acct)] = []store.ProvenanceTarget{ghost}
	r.drain()
	if r.state(in) != store.IntentApplied || r.st.intents[in.ID].LastError != "" {
		t.Fatalf("state %s, last error %q; want applied with none", r.state(in), r.st.intents[in.ID].LastError)
	}
}

// TestGmailLabelOnARelocatedCopyRecordsNoBaseline: recorded in Trash, restored
// in Gmail since (back in All Mail). The label is written where the message is,
// and no baseline goes on the Trash row, which no longer describes a copy.
func TestGmailLabelOnARelocatedCopyRecordsNoBaseline(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmTrash, 257)
	stale := copyOf(gmTrash, m)
	back := r.srv.MoveMessage(gmTrash, m.UID, gmAll)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "work", Label: "Work"}, stale)
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.Relocated != 1 {
		t.Fatalf("state %s, relocated %d (%s)", r.state(in), res.Relocated, r.st.intents[in.ID].LastError)
	}
	if got := r.labels(gmAll, back); !reflect.DeepEqual(got, []string{"Work"}) {
		t.Errorf("labels = %q", got)
	}
	if len(r.st.gmailRecorded) != 0 {
		t.Errorf("a baseline was recorded on the stale Trash row: %+v", r.st.gmailRecorded)
	}
}

// TestGmailFlagOnARelocatedCopyIsRecordedOnItsRow (review F1): the stale row is
// live until reaped, and ingest ORs remote_flags across live rows, so the flag
// delta must be recorded on it or the next sync puts the old flag back.
func TestGmailFlagOnARelocatedCopyIsRecordedOnItsRow(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 258)
	stale := copyOf(gmAll, m)
	r.srv.MoveMessage(gmAll, m.UID, gmTrash)
	in := r.intent(store.IntentRemoveFlag, intentPayload{Flag: `\Seen`}, stale)
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.Relocated != 1 {
		t.Fatalf("state %s, relocated %d (%s)", r.state(in), res.Relocated, r.st.intents[in.ID].LastError)
	}
	if len(r.st.recorded) != 1 || r.st.recorded[0].prov != stale.ProvenanceID || !reflect.DeepEqual(r.st.recorded[0].remove, []string{`\Seen`}) {
		t.Errorf("recorded flags = %+v, want -\\Seen on the stale row", r.st.recorded)
	}
}

// TestGmailPermanentDeleteNeverFollowsACopy (review F2): the purge decided on
// the copy in Trash. Moved to Spam since, it is not destroyed there; it waits
// for the next sync, which withdraws the delete.
func TestGmailPermanentDeleteNeverFollowsACopy(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmTrash, 259)
	recorded := copyOf(gmTrash, m)
	r.srv.MoveMessage(gmTrash, m.UID, gmSpam)
	in := r.intent(store.IntentExpunge, intentPayload{}, recorded)
	res := r.drain()
	if r.state(in) != store.IntentPending || res.Relocated != 0 {
		t.Fatalf("state %s, relocated %d; want pending and 0", r.state(in), res.Relocated)
	}
	r.noExpunge()
	if len(r.srv.FindMsgID(gmSpam, 259)) != 1 {
		t.Error("the message is gone from Spam")
	}
}

// TestGmailNeverRelocatesARowOutsideTheSyncedMailboxes (review F3): a row in a
// mailbox this model does not sync keeps failing closed, whatever Gmail holds.
func TestGmailNeverRelocatesARowOutsideTheSyncedMailboxes(t *testing.T) {
	r := newGmailRig(t)
	inAll := r.put(gmAll, 260, "Work")
	odd := copyOf("Work", r.put("Work", 260, "Work")) // a row in a label view
	r.srv.MoveMessage(gmAll, inAll.UID, gmTrash)      // out of All Mail and every view
	if len(r.srv.FindMsgID("Work", 260)) != 0 || len(r.srv.FindMsgID(gmTrash, 260)) != 1 {
		t.Fatalf("fixture: Work %v, Trash %v", r.srv.FindMsgID("Work", 260), r.srv.FindMsgID(gmTrash, 260))
	}
	in := r.intent(store.IntentAddFlag, intentPayload{Flag: `\Flagged`}, odd)
	r.drain()
	if r.state(in) != store.IntentDead {
		t.Fatalf("state %s, want dead (refused): %q %q", r.state(in), r.st.intents[in.ID].DeadReason, r.st.intents[in.ID].LastError)
	}
	r.mustOnly()
}

// TestGmailTheRowThatIsWhereTheMessageIsWins (review F4): a stale row listed
// before the row for where the message is now. One write, and the baseline
// lands on the row that describes the copy.
func TestGmailTheRowThatIsWhereTheMessageIsWins(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 261)
	stale := copyOf(gmAll, m)
	trashUID := r.srv.MoveMessage(gmAll, m.UID, gmTrash)
	fresh := copyOf(gmTrash, r.srv.Message(gmTrash, trashUID))
	in := r.intent(store.IntentAddFlag, intentPayload{Flag: `\Seen`}, stale, fresh)
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.Relocated != 0 {
		t.Fatalf("state %s, relocated %d; want applied and 0", r.state(in), res.Relocated)
	}
	stores := 0
	for _, c := range r.srv.MutatingCommands() {
		if strings.Contains(c, "STORE") {
			stores++
		}
	}
	if stores != 1 {
		t.Errorf("STOREs = %d, want 1: %q", stores, r.srv.MutatingCommands())
	}
	if len(r.st.recorded) != 1 || r.st.recorded[0].prov != fresh.ProvenanceID {
		t.Errorf("recorded = %+v, want one delta on the fresh row", r.st.recorded)
	}
}
