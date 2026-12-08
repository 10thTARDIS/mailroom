// SPDX-License-Identifier: AGPL-3.0-only

package writeback

// GMAIL LABEL RENAME AND DELETE, AND THE LABEL RULES AROUND THEM (#37, #3,
// ADR-047 sections 3, 8 and 9), over the wire against the fake Gmail.
//
// As in gmail_test.go the assertions are on the FAKE's command log and state:
// a rename or delete is exactly one command, no message is touched or lost,
// and no EXPUNGE reaches any mailbox but Trash or Spam. Each guard here was
// removed by hand to see its test go red; the probe record is in the
// change's commit message.

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"mailroom/internal/store"
	"mailroom/internal/sync/gmailtest"
)

// labelIntent queues a message-less label intent for the rig's account.
func (r *gmailRig) labelIntent(op store.IntentOp, p intentPayload) store.Intent {
	r.t.Helper()
	body, err := json.Marshal(p)
	if err != nil {
		r.t.Fatal(err)
	}
	in := store.Intent{ID: store.NewULID(), AccountID: r.acct, Op: op, Payload: body,
		IdempotencyKey: "l-" + store.NewULID().String(), State: store.IntentPending, Source: store.IntentByUser}
	r.st.add(in)
	return in
}

// assertExpungeOnlyInTrashOrSpam is the negative control every Gmail op owes:
// across the whole run, every EXPUNGE or UID EXPUNGE command the server
// received arrived while Trash or Spam was selected, and nothing was destroyed
// anywhere else. ExpungeCommands records the command whether or not it removed
// anything, so a stray EXPUNGE in a mailbox with no \Deleted message (which
// destroys nothing, and so is invisible to Expunged) still fails here.
func assertExpungeOnlyInTrashOrSpam(t *testing.T, srv *gmailtest.Server) {
	t.Helper()
	for _, where := range srv.ExpungeCommands() {
		if where != gmTrash && where != gmSpam {
			t.Errorf("an EXPUNGE reached %q; Mailroom expunges only in Trash or Spam", where)
		}
	}
	for _, e := range srv.Expunged() {
		if !strings.HasPrefix(e, gmTrash+" ") && !strings.HasPrefix(e, gmSpam+" ") {
			t.Errorf("a message was destroyed outside Trash and Spam: %q", e)
		}
	}
}

func hasCommand(cmds []string, prefix string) bool {
	for _, c := range cmds {
		if strings.HasPrefix(strings.ToUpper(c), strings.ToUpper(prefix)) {
			return true
		}
	}
	return false
}

// A rename is ONE RENAME and no per-message work; the message survives, now
// carrying the new name; the baselines move.
func TestGmailLabelRenameIsOneCommand(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 201, `\Inbox`, "Work")
	in := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: "Jobs"})

	res := r.drain()

	if r.state(in) != store.IntentApplied || res.Applied != 1 {
		t.Fatalf("state = %s (%s), res %+v", r.state(in), r.st.intents[in.ID].DeadReason, res)
	}
	got := r.srv.MutatingCommands()
	if len(got) != 1 || !strings.HasPrefix(got[0], "RENAME") {
		t.Fatalf("mutating commands = %q, want exactly one RENAME", got)
	}
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`, "Jobs"}) {
		t.Errorf("message labels after the rename = %q", l)
	}
	if !r.srv.HasMailbox("Jobs") || r.srv.HasMailbox("Work") {
		t.Errorf("mailboxes = %q", r.srv.MailboxNames())
	}
	if !reflect.DeepEqual(r.st.labelRenamed, []string{"Work>Jobs"}) {
		t.Errorf("baseline renames = %q", r.st.labelRenamed)
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
	if len(r.srv.ExpungeCommands()) != 0 || len(r.srv.Touched()) != 0 {
		t.Errorf("a rename reached a message: expunges %q touched %+v", r.srv.ExpungeCommands(), r.srv.Touched())
	}
}

// A delete is ONE DELETE of the label; the message survives, minus the label.
func TestGmailLabelDeleteIsOneCommandAndTheMessageSurvives(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 202, `\Inbox`, "Receipts")
	other := r.put(gmAll, 203, `\Inbox`, "Work")
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Receipts"})

	res := r.drain()

	if r.state(in) != store.IntentApplied || res.Applied != 1 {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	got := r.srv.MutatingCommands()
	if len(got) != 1 || !strings.HasPrefix(got[0], "DELETE") {
		t.Fatalf("mutating commands = %q, want exactly one DELETE", got)
	}
	if r.srv.Message(gmAll, m.UID) == nil {
		t.Fatal("DELETE of a label deleted the message")
	}
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`}) {
		t.Errorf("the message's labels after the delete = %q", l)
	}
	// NO FOREIGN MESSAGE TOUCHED.
	if l := r.labels(gmAll, other.UID); !reflect.DeepEqual(l, []string{`\Inbox`, "Work"}) {
		t.Errorf("another message's labels changed: %q", l)
	}
	if !reflect.DeepEqual(r.st.labelDeleted, []string{"Receipts"}) {
		t.Errorf("baseline deletes = %q", r.st.labelDeleted)
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
	if len(r.srv.ExpungeCommands()) != 0 || len(r.srv.Expunged()) != 0 || len(r.srv.Touched()) != 0 {
		t.Errorf("a label delete reached a message: expunges %q touched %+v", r.srv.ExpungeCommands(), r.srv.Touched())
	}
}

// Gmail system labels and anything under [Gmail]/ are never deleted or renamed.
func TestGmailLabelDeleteAndRenameRefuseSystemLabels(t *testing.T) {
	for _, name := range []string{
		"INBOX", "Inbox", "inbox", "Trash", "Spam", "Sent Mail", "Drafts", "Starred", "Important", "All Mail",
		`\Inbox`, `\All`, "[Gmail]", "[Gmail]/All Mail", "[Gmail]/Trash", "[Gmail]/Sent Mail", "[Google Mail]/Spam",
	} {
		t.Run("delete "+name, func(t *testing.T) {
			r := newGmailRig(t)
			m := r.put(gmAll, 210, `\Inbox`)
			in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: name})
			r.drain()
			if r.state(in) != store.IntentDead {
				t.Fatalf("state = %s, want dead", r.state(in))
			}
			if got := r.srv.MutatingCommands(); len(got) != 0 {
				t.Errorf("a system label delete reached the server: %q", got)
			}
			if r.srv.Message(gmAll, m.UID) == nil || !r.srv.HasMailbox("INBOX") || !r.srv.HasMailbox(gmAll) {
				t.Error("a system mailbox or message went missing")
			}
			if r.st.intents[in.ID].DeadReason == "" {
				t.Error("a refusal with no reason the person can read")
			}
		})
		t.Run("rename "+name, func(t *testing.T) {
			r := newGmailRig(t)
			r.put(gmAll, 211, `\Inbox`)
			from := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: name, LabelTo: "Elsewhere"})
			to := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: name})
			r.drain()
			if r.state(from) != store.IntentDead || r.state(to) != store.IntentDead {
				t.Fatalf("states = %s, %s, want both dead", r.state(from), r.state(to))
			}
			if got := r.srv.MutatingCommands(); len(got) != 0 {
				t.Errorf("a system label rename reached the server: %q", got)
			}
		})
	}
}

// A label that Gmail LISTs with a special use is refused even under an
// innocent-looking name (the name check alone is not the only guard).
func TestGmailLabelDeleteRefusesAMailboxWithASpecialUse(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddMailbox(&gmailtest.Mailbox{Name: "Keepsakes", Attrs: []string{`\HasNoChildren`, `\Archive`}})
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Keepsakes"})
	r.drain()
	if r.state(in) != store.IntentDead || len(r.srv.MutatingCommands()) != 0 {
		t.Errorf("state = %s, commands = %q", r.state(in), r.srv.MutatingCommands())
	}
	if !r.srv.HasMailbox("Keepsakes") {
		t.Error("the mailbox was deleted")
	}
}

// A label already gone on Gmail is done: nothing to delete, the baseline is
// still cleaned, and no error is raised.
func TestGmailLabelDeleteOfAnAlreadyGoneLabelIsDone(t *testing.T) {
	r := newGmailRig(t)
	r.put(gmAll, 220, `\Inbox`)
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Never Existed"})
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.Applied != 1 {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	// One DELETE was tried and answered NONEXISTENT; nothing else happened.
	if got := r.srv.MutatingCommands(); len(got) != 1 || !strings.HasPrefix(got[0], "DELETE") {
		t.Errorf("commands = %q", got)
	}
	if !reflect.DeepEqual(r.st.labelDeleted, []string{"Never Existed"}) {
		t.Errorf("baseline deletes = %q", r.st.labelDeleted)
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
}

// A rename of a label Gmail does not have is done too (no message carried it).
func TestGmailLabelRenameOfAnAbsentLabelIsDone(t *testing.T) {
	r := newGmailRig(t)
	in := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Never Existed", LabelTo: "Still Nothing"})
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	if r.srv.HasMailbox("Still Nothing") {
		t.Error("a rename of nothing created a label")
	}
}

// A rename onto a label Gmail already has is not a merge: it is refused.
func TestGmailLabelRenameOntoAnExistingLabelIsRefused(t *testing.T) {
	r := newGmailRig(t)
	r.put(gmAll, 221, `\Inbox`, "Work")
	in := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: "Receipts"})
	r.drain()
	if r.state(in) != store.IntentDead || !strings.Contains(r.st.intents[in.ID].DeadReason, "already has a label") {
		t.Fatalf("state = %s, reason = %q", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	if !r.srv.HasMailbox("Work") || !r.srv.HasMailbox("Receipts") {
		t.Error("a refused rename changed the mailboxes")
	}
	if len(r.st.labelRenamed) != 0 {
		t.Errorf("baseline moved for a rename that did not happen: %q", r.st.labelRenamed)
	}
}

// A label with nested labels is not renamed or deleted: both could reach the
// children, and what Gmail does to them was not measured.
func TestGmailLabelWithNestedLabelsIsLeftAlone(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddMailbox(&gmailtest.Mailbox{Name: "Work/Invoices", Attrs: []string{`\HasNoChildren`}})
	del := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Work"})
	ren := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: "Jobs"})
	r.drain()
	if r.state(del) != store.IntentDead || r.state(ren) != store.IntentDead {
		t.Fatalf("states = %s, %s", r.state(del), r.state(ren))
	}
	if got := r.srv.MutatingCommands(); len(got) != 0 {
		t.Errorf("commands = %q", got)
	}
	if !strings.Contains(r.st.intents[del.ID].DeadReason, "nested") {
		t.Errorf("reason = %q", r.st.intents[del.ID].DeadReason)
	}
	// The child itself has no children and is renamed as one label.
	child := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work/Invoices", LabelTo: "Work/Bills"})
	r.drain()
	if r.state(child) != store.IntentApplied || !r.srv.HasMailbox("Work/Bills") {
		t.Errorf("a slash label was not renamed: state %s, mailboxes %q", r.state(child), r.srv.MailboxNames())
	}
}

// Two Mailroom labels that differ only in case are one Gmail label: nothing is
// written for either, whatever the op.
func TestGmailCaseCollisionRefusesEveryLabelWrite(t *testing.T) {
	r := newGmailRig(t)
	r.st.foldCounts = map[string]int{"work": 2} // "Work" and "work" both exist in Mailroom
	m := r.put(gmAll, 230, `\Inbox`, "Work")
	cp := copyOf(gmAll, m)
	add := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "work", Label: "work"}, cp)
	rm := r.intent(store.IntentRemoveKeyword, intentPayload{Keyword: "work", Label: "Work"}, cp)
	del := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Work"})
	ren := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: "Jobs"})
	into := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Receipts", LabelTo: "work"})

	r.drain()

	for name, in := range map[string]store.Intent{"add": add, "remove": rm, "delete": del, "rename": ren, "rename onto": into} {
		if r.state(in) != store.IntentDead {
			t.Errorf("%s: state = %s, want dead", name, r.state(in))
		} else if !strings.Contains(r.st.intents[in.ID].DeadReason, "capitalisation") {
			t.Errorf("%s: reason = %q", name, r.st.intents[in.ID].DeadReason)
		}
	}
	if got := r.srv.MutatingCommands(); len(got) != 0 {
		t.Errorf("a colliding label reached the server: %q", got)
	}
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`, "Work"}) {
		t.Errorf("labels = %q", l)
	}
}

// Control for the collision rule: with one label of that name, the same writes go.
func TestGmailNoCollisionWritesNormally(t *testing.T) {
	r := newGmailRig(t)
	r.st.foldCounts = map[string]int{"work": 1}
	m := r.put(gmAll, 231, `\Inbox`)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "work", Label: "work"}, copyOf(gmAll, m))
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	// Gmail spells it as its own existing label: ONE label, not two.
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`, "Work"}) {
		t.Errorf("labels = %q", l)
	}
}

// A "/" in a label name is Gmail's hierarchy and is written as it is, in one
// command, creating the nested label.
func TestGmailSlashLabelIsWrittenAsANestedLabel(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 232, `\Inbox`)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "x", Label: "Projects/Alpha"}, copyOf(gmAll, m))
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].LastError)
	}
	r.mustOnly(`UID STORE 1 +X-GM-LABELS ("Projects/Alpha")`)
	if !r.srv.HasMailbox("Projects/Alpha") {
		t.Errorf("the nested label was not created: %q", r.srv.MailboxNames())
	}
}

// CREATE answering ALREADYEXISTS is success when the label is the one wanted:
// another client created it between the failed STORE and our CREATE.
func TestGmailAlreadyExistsOnCreateIsSuccess(t *testing.T) {
	r := newGmailRig(t)
	r.srv.LabelCreate = gmailtest.LabelStoreNO // STORE of a missing label is refused, so the engine CREATEs
	raced := false
	r.srv.OnCommand = func(cmd string) {
		if strings.HasPrefix(cmd, "CREATE") && !raced {
			raced = true
			r.srv.AddMailbox(&gmailtest.Mailbox{Name: "Newly Made", Attrs: []string{`\HasNoChildren`}})
		}
	}
	m := r.put(gmAll, 233, `\Inbox`)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "x", Label: "Newly Made"}, copyOf(gmAll, m))
	res := r.drain()
	if !raced {
		t.Fatal("the race was not staged: no CREATE reached the server")
	}
	if r.state(in) != store.IntentApplied {
		t.Fatalf("ALREADYEXISTS was treated as a failure: state = %s (%s)", r.state(in), r.st.intents[in.ID].LastError)
	}
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`, "Newly Made"}) {
		t.Errorf("labels = %q", l)
	}
	if res.LabelsCreated != 0 {
		t.Errorf("LabelsCreated = %d: Mailroom did not create it", res.LabelsCreated)
	}
}

// A label hidden from IMAP fails VISIBLY, with the reason, and no second label
// is created.
func TestGmailHiddenLabelFailsVisiblyAndCreatesNoDuplicate(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("Secret Project")
	m := r.put(gmAll, 240, `\Inbox`)
	// Mailroom's spelling differs in case: a duplicate would be easy to make.
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "x", Label: "secret project"}, copyOf(gmAll, m))

	res := r.drain()

	if r.state(in) != store.IntentDead || res.DeadLettered != 1 {
		t.Fatalf("state = %s, want dead (a stuck change)", r.state(in))
	}
	if reason := r.st.intents[in.ID].DeadReason; !strings.Contains(reason, "Show in IMAP") || !strings.Contains(reason, "second label") {
		t.Errorf("reason = %q", reason)
	}
	n := 0
	for _, name := range r.srv.MailboxNames() {
		if strings.EqualFold(name, "Secret Project") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d mailboxes named like the hidden label, want the one that was there: %q", n, r.srv.MailboxNames())
	}
	if l := r.labels(gmAll, m.UID); !reflect.DeepEqual(l, []string{`\Inbox`}) {
		t.Errorf("labels = %q", l)
	}
	if len(r.st.gmailRecorded) != 0 {
		t.Errorf("baseline moved for a write that did not happen: %+v", r.st.gmailRecorded)
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
}

// A message in Trash has no user labels: a label add is refused visibly and
// never sent; a removal is already true and sends nothing.
func TestGmailTrashCopyIsNotRelabelled(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmTrash, 250)
	cp := copyOf(gmTrash, m)
	add := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "work", Label: "Work"}, cp)
	rm := r.intent(store.IntentRemoveKeyword, intentPayload{Keyword: "work", Label: "Work"}, cp)

	r.drain()

	if r.state(add) != store.IntentDead || !strings.Contains(r.st.intents[add.ID].DeadReason, "Trash") {
		t.Errorf("add: state = %s, reason = %q", r.state(add), r.st.intents[add.ID].DeadReason)
	}
	if r.state(rm) != store.IntentApplied {
		t.Errorf("remove: state = %s, want applied (nothing to remove)", r.state(rm))
	}
	if hasCommand(r.srv.Commands(), "UID STORE") || len(r.srv.MutatingCommands()) != 0 {
		t.Errorf("a label write reached a message in Trash: %q", r.srv.Commands())
	}
	if len(r.st.gmailRecorded) != 0 {
		t.Errorf("baseline moved for Trash: %+v", r.st.gmailRecorded)
	}
}

// Control for the Trash rule: the same label add on a copy in All Mail goes.
func TestGmailTrashRuleLeavesAllMailAlone(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 251, `\Inbox`)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "work", Label: "Work"}, copyOf(gmAll, m))
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state = %s", r.state(in))
	}
	r.mustOnly(`UID STORE 1 +X-GM-LABELS ("Work")`)
}

// EVERY OP, ONE ACCOUNT, ONE NEGATIVE CONTROL: the whole Gmail write surface
// run against the fake, and at the end no EXPUNGE reached any mailbox but Trash
// or Spam, and no message was destroyed.
func TestGmailEveryOpNeverExpungesOutsideTrashOrSpam(t *testing.T) {
	r := newGmailRig(t)
	flagged := r.put(gmAll, 301, `\Inbox`)
	labelled := r.put(gmAll, 302, `\Inbox`)
	archived := r.put(gmAll, 303, `\Inbox`)
	trashed := r.put(gmAll, 304, `\Inbox`, "Work")
	spammed := r.put(gmAll, 305, `\Inbox`)
	inTrash := r.put(gmTrash, 306)
	notSpam := r.put(gmSpam, 307)

	steps := []store.Intent{
		r.intent(store.IntentAddFlag, intentPayload{Flag: `\Flagged`}, copyOf(gmAll, flagged)),
		r.intent(store.IntentAddFlag, intentPayload{Flag: `\Seen`}, copyOf(gmAll, flagged)),
		r.intent(store.IntentRemoveFlag, intentPayload{Flag: `\Flagged`}, copyOf(gmAll, flagged)),
		r.intent(store.IntentAddKeyword, intentPayload{Keyword: "r", Label: "Receipts"}, copyOf(gmAll, labelled)),
		r.intent(store.IntentRemoveKeyword, intentPayload{Keyword: "r", Label: "Receipts"}, copyOf(gmAll, labelled)),
		r.intent(store.IntentMove, intentPayload{Mailbox: gmAll, TargetRole: "archive"}, copyOf(gmAll, archived)),
		r.intent(store.IntentMove, intentPayload{Mailbox: "INBOX", TargetRole: "inbox"}, copyOf(gmAll, archived)),
		r.intent(store.IntentMove, intentPayload{Mailbox: gmTrash, TargetRole: "trash"}, copyOf(gmAll, trashed)),
		r.intent(store.IntentMove, intentPayload{Mailbox: gmSpam, TargetRole: "junk"}, copyOf(gmAll, spammed)),
		r.intent(store.IntentMove, intentPayload{Mailbox: "INBOX", TargetRole: "inbox"}, copyOf(gmTrash, inTrash)),
		r.intent(store.IntentMove, intentPayload{Mailbox: gmAll, TargetRole: "archive"}, copyOf(gmSpam, notSpam)),
		r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Work", LabelTo: "Jobs"}),
		r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Receipts"}),
	}
	// One intent per pass keeps the engine's per-pass caches from hiding an
	// ordering effect, as a real queue drains over several passes.
	for range steps {
		r.drain()
	}
	for i, in := range steps {
		if r.state(in) != store.IntentApplied {
			t.Errorf("step %d (%s): state = %s (%s%s)", i, in.Op, r.state(in),
				r.st.intents[in.ID].LastError, r.st.intents[in.ID].DeadReason)
		}
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
	if x := r.srv.Expunged(); len(x) != 0 {
		t.Errorf("a message was destroyed: %q", x)
	}
	if len(r.srv.ExpungeCommands()) != 0 {
		t.Errorf("EXPUNGE commands reached the server: %q", r.srv.ExpungeCommands())
	}
	r.noExpunge()
	// Every message still exists somewhere (by X-GM-MSGID), none was lost.
	for _, id := range []uint64{301, 302, 303, 304, 305, 306, 307} {
		found := false
		for _, mb := range []string{gmAll, gmTrash, gmSpam, "INBOX"} {
			if len(r.srv.FindMsgID(mb, id)) > 0 {
				found = true
			}
		}
		if !found {
			t.Errorf("message %d is nowhere on the server", id)
		}
	}
}

// POSITIVE CONTROL for assertExpungeOnlyInTrashOrSpam: a permanent delete of a
// copy in Trash does EXPUNGE, in Trash, and the helper sees exactly that. A
// helper that could not see an EXPUNGE would pass the test above for nothing.
func TestGmailExpungeHelperSeesATrashExpunge(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmTrash, 310)
	r.intent(store.IntentExpunge, intentPayload{}, copyOf(gmTrash, m))
	r.drain()
	if got := r.srv.ExpungeCommands(); !reflect.DeepEqual(got, []string{gmTrash}) {
		t.Fatalf("ExpungeCommands = %q, want [%s]", got, gmTrash)
	}
	assertExpungeOnlyInTrashOrSpam(t, r.srv)
}

// A queued label write uses the label's name NOW: a rename that reached Gmail
// after the write was queued moves the write onto the new name (review
// finding: a re-pended write replayed the old name and re-created it).
func TestGmailLabelWriteUsesTheCurrentName(t *testing.T) {
	r := newGmailRig(t)
	r.st.labelNow = map[string]string{"Receipts": "Bills"}
	m := r.put(gmAll, 240, `\Inbox`)
	in := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "rc", Label: "Receipts"}, copyOf(gmAll, m))
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state = %s (%s)", r.state(in), r.st.intents[in.ID].DeadReason)
	}
	r.mustOnly(`UID STORE 1 +X-GM-LABELS ("Bills")`)
}

// A label deleted since the write was queued is never re-created: an add
// dead-letters and a removal is already true, and neither reaches the server.
func TestGmailLabelWriteForADeletedLabelWritesNothing(t *testing.T) {
	r := newGmailRig(t)
	r.st.labelNow = map[string]string{"Receipts": ""}
	m := r.put(gmAll, 241, `\Inbox`, "Receipts")
	cp := copyOf(gmAll, m)
	add := r.intent(store.IntentAddKeyword, intentPayload{Keyword: "rc", Label: "Receipts"}, cp)
	rm := r.intent(store.IntentRemoveKeyword, intentPayload{Keyword: "rc", Label: "Receipts"}, cp)
	r.drain()
	if r.state(add) != store.IntentDead || !strings.Contains(r.st.intents[add.ID].DeadReason, "no longer exists") {
		t.Errorf("add: state %s, reason %q", r.state(add), r.st.intents[add.ID].DeadReason)
	}
	if r.state(rm) != store.IntentApplied {
		t.Errorf("remove: state = %s", r.state(rm))
	}
	if got := r.srv.MutatingCommands(); len(got) != 0 {
		t.Errorf("a deleted label reached the server: %q", got)
	}
}

// A rename overtaken by a later one that already reached Gmail is not replayed.
func TestGmailSupersededRenameIsNotReplayed(t *testing.T) {
	r := newGmailRig(t)
	r.st.renameSuperseded = map[string]bool{"Bills": true}
	r.put(gmAll, 242, `\Inbox`, "Receipts")
	ren := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Receipts", LabelTo: "Bills"})
	r.drain()
	if r.state(ren) != store.IntentDead || !strings.Contains(r.st.intents[ren.ID].DeadReason, "not replayed") {
		t.Errorf("state %s, reason %q", r.state(ren), r.st.intents[ren.ID].DeadReason)
	}
	if got := r.srv.MutatingCommands(); len(got) != 0 {
		t.Errorf("a superseded rename reached the server: %q", got)
	}
}
