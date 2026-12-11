// SPDX-License-Identifier: AGPL-3.0-only

package writeback

// LABELS CHANGED MESSAGE BY MESSAGE, IN BATCHES (#37 follow-up): a label Gmail
// hides from IMAP, and one of two labels that differ only in case. Against the
// Gmail IMAP fake, whose hidden labels are not in LIST and whose STORE adding a
// hidden label answers OK without applying it (the hardest case).

import (
	"reflect"
	"strings"
	"testing"

	"mailroom/internal/store"
	"mailroom/internal/sync/gmailtest"
)

// labelCopy is the store's view of one copy for a label name.
func labelCopy(m *gmailtest.Message, want, has bool, gmailName string) store.GmailLabelCopy {
	return store.GmailLabelCopy{ProvenanceID: store.NewULID(), UID: int64(m.UID), UIDValidity: 1,
		Want: want, Has: has, GmailName: gmailName}
}

func setStores(r *gmailRig) []string {
	var out []string
	for _, c := range r.srv.MutatingCommands() {
		if strings.Contains(c, "X-GM-LABELS") {
			out = append(out, c)
		}
	}
	return out
}

// TestGmailHiddenLabelDeleteTakesItOffEveryMessage: "RSS" is hidden from IMAP,
// so there is no folder to DELETE. It comes off each message carrying it, in
// one STORE, and no other label or message is touched.
func TestGmailHiddenLabelDeleteTakesItOffEveryMessage(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("RSS")
	a := r.put(gmAll, 301, `\Inbox`, "RSS")
	b := r.put(gmAll, 302, "RSS", "Work")
	other := r.put(gmAll, 303, "Work")
	r.st.labelCopies = map[string][]store.GmailLabelCopy{"rss": {
		labelCopy(a, false, true, "RSS"), labelCopy(b, false, true, "RSS"),
	}}
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "RSS"})
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.LabelCopiesWritten != 2 {
		t.Fatalf("state %s, copies written %d (%s)", r.state(in), res.LabelCopiesWritten, r.st.intents[in.ID].LastError)
	}
	if got := setStores(r); len(got) != 1 || !strings.Contains(got[0], "-X-GM-LABELS") {
		t.Errorf("label STOREs = %q, want one -X-GM-LABELS over the set", got)
	}
	for _, c := range r.srv.MutatingCommands() {
		if strings.HasPrefix(c, "DELETE") || strings.Contains(c, "EXPUNGE") || strings.Contains(c, "FLAGS") {
			t.Errorf("unexpected command %q", c)
		}
	}
	if l := r.labels(gmAll, a.UID); !reflect.DeepEqual(l, []string{`\Inbox`}) {
		t.Errorf("a: labels %q", l)
	}
	if l := r.labels(gmAll, b.UID); !reflect.DeepEqual(l, []string{"Work"}) {
		t.Errorf("b: labels %q", l)
	}
	if l := r.labels(gmAll, other.UID); !reflect.DeepEqual(l, []string{"Work"}) {
		t.Errorf("an unrelated message changed: %q", l)
	}
}

// TestGmailHiddenLabelRenameAddsBeforeRemoving: "Garfield" (hidden) renamed to
// "Garfield Comics". The new label goes on first, confirmed, then the old one
// comes off; every message ends with the new name and never with neither.
func TestGmailHiddenLabelRenameAddsBeforeRemoving(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("Garfield")
	a := r.put(gmAll, 311, "Garfield")
	b := r.put(gmAll, 312, `\Inbox`, "Garfield")
	r.st.foldCounts = map[string]int{"garfield comics": 1}
	r.st.labelCopies = map[string][]store.GmailLabelCopy{
		"garfield comics": {labelCopy(a, true, false, ""), labelCopy(b, true, false, "")},
		"garfield":        {labelCopy(a, false, true, "Garfield"), labelCopy(b, false, true, "Garfield")},
	}
	in := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Garfield", LabelTo: "Garfield Comics"})
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state %s (%s)", r.state(in), r.st.intents[in.ID].LastError)
	}
	got := setStores(r)
	if len(got) != 2 || !strings.Contains(got[0], "+X-GM-LABELS") || !strings.Contains(got[1], "-X-GM-LABELS") {
		t.Fatalf("label STOREs = %q, want the add then the remove", got)
	}
	for _, m := range []*gmailtest.Message{a, b} {
		l := r.labels(gmAll, m.UID)
		if !hasFold(l, "Garfield Comics") || hasFold(l, "Garfield") {
			t.Errorf("uid %d: labels %q", m.UID, l)
		}
	}
	for _, c := range r.srv.MutatingCommands() {
		if strings.HasPrefix(c, "RENAME") {
			t.Errorf("a RENAME was sent for a hidden label: %q", c)
		}
	}
}

// TestGmailRenameNeverRemovesWhatItCouldNotAdd: if the new name does not stick
// (the fake's hidden-label case), the old one stays on every message and the
// rename waits; nothing is left with neither.
func TestGmailRenameNeverRemovesWhatItCouldNotAdd(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("Garfield")
	r.srv.AddHiddenLabel("Comics") // the target is hidden too: the fake will not apply it
	a := r.put(gmAll, 321, "Garfield")
	r.st.foldCounts = map[string]int{"comics": 1}
	r.st.labelCopies = map[string][]store.GmailLabelCopy{
		"comics":   {labelCopy(a, true, false, "")},
		"garfield": {labelCopy(a, false, true, "Garfield")},
	}
	in := r.labelIntent(store.IntentRenameLabel, intentPayload{LabelFrom: "Garfield", LabelTo: "Comics"})
	r.drain()
	if r.state(in) != store.IntentPending {
		t.Fatalf("state %s, want pending", r.state(in))
	}
	for _, c := range setStores(r) {
		if strings.Contains(c, "-X-GM-LABELS") {
			t.Errorf("the old label was removed although the new one did not stick: %q", c)
		}
	}
	if l := r.labels(gmAll, a.UID); !reflect.DeepEqual(l, []string{"Garfield"}) {
		t.Errorf("labels %q", l)
	}
}

// TestGmailDeletingOneOfACasePairLeavesTheOther: Gmail has one label
// "Mailroom-Test" for Mailroom's "mailroom-test" (deleted) and "Mailroom-Test"
// (kept). The Gmail label ends on exactly the kept label's messages: off the
// message only the deleted one had, onto the one only the kept one had, and the
// message both had is not touched. No label-wide DELETE.
func TestGmailDeletingOneOfACasePairLeavesTheOther(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddMailbox(&gmailtest.Mailbox{Name: "Mailroom-Test", Attrs: []string{`\HasNoChildren`}})
	onlyGone := r.put(gmAll, 331, "Mailroom-Test")
	both := r.put(gmAll, 332, "Mailroom-Test")
	onlyKept := r.put(gmAll, 333)
	r.st.foldCounts = map[string]int{"mailroom-test": 1} // the kept one
	r.st.labelCopies = map[string][]store.GmailLabelCopy{"mailroom-test": {
		labelCopy(onlyGone, false, true, "Mailroom-Test"), labelCopy(onlyKept, true, false, ""),
	}}
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "mailroom-test"})
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state %s (%s %s)", r.state(in), r.st.intents[in.ID].DeadReason, r.st.intents[in.ID].LastError)
	}
	if hasFold(r.labels(gmAll, onlyGone.UID), "Mailroom-Test") {
		t.Error("the deleted label's own message kept the Gmail label")
	}
	if !hasFold(r.labels(gmAll, both.UID), "Mailroom-Test") || !hasFold(r.labels(gmAll, onlyKept.UID), "Mailroom-Test") {
		t.Errorf("the kept label's messages: %q, %q", r.labels(gmAll, both.UID), r.labels(gmAll, onlyKept.UID))
	}
	for _, c := range r.srv.MutatingCommands() {
		if strings.HasPrefix(c, "DELETE") || strings.HasPrefix(c, "RENAME") {
			t.Errorf("a label-wide %q was sent for a shared label", c)
		}
		if strings.Contains(c, "+X-GM-LABELS") && !strings.Contains(c, "Mailroom-Test") {
			t.Errorf("the add did not use Gmail's own spelling: %q", c)
		}
	}
}

// TestGmailLabelBatchesSplitAndRecordAsTheyGo: GmailLabelBatch messages per
// STORE, and each confirmed batch recorded before the next.
func TestGmailLabelBatchesSplitAndRecordAsTheyGo(t *testing.T) {
	saved := GmailLabelBatch
	GmailLabelBatch = 2
	defer func() { GmailLabelBatch = saved }()
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("Old")
	var cs []store.GmailLabelCopy
	for i := 0; i < 5; i++ {
		cs = append(cs, labelCopy(r.put(gmAll, uint64(340+i), "Old"), false, true, "Old"))
	}
	r.st.labelCopies = map[string][]store.GmailLabelCopy{"old": cs}
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Old"})
	res := r.drain()
	if r.state(in) != store.IntentApplied || res.LabelCopiesWritten != 5 {
		t.Fatalf("state %s, written %d", r.state(in), res.LabelCopiesWritten)
	}
	if got := setStores(r); len(got) != 3 {
		t.Errorf("STOREs = %d, want 3 (2+2+1): %q", len(got), got)
	}
	if len(r.st.labelDeltas) != 3 {
		t.Errorf("recorded batches = %v, want 3", r.st.labelDeltas)
	}
}

// TestGmailLabelBatchRefusesAnotherUIDValidity: a copy recorded under another
// UIDVALIDITY is not sent (its UID may name another message now); the intent
// waits for the next sync.
func TestGmailLabelBatchRefusesAnotherUIDValidity(t *testing.T) {
	r := newGmailRig(t)
	r.srv.AddHiddenLabel("Old")
	c := labelCopy(r.put(gmAll, 350, "Old"), false, true, "Old")
	c.UIDValidity = 99
	r.st.labelCopies = map[string][]store.GmailLabelCopy{"old": {c}}
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Old"})
	r.drain()
	if r.state(in) != store.IntentPending {
		t.Fatalf("state %s, want pending", r.state(in))
	}
	if got := setStores(r); len(got) != 0 {
		t.Errorf("a STORE was sent under the wrong UIDVALIDITY: %q", got)
	}
}

// TestGmailVisibleLabelStillOneCommand: a label Gmail lists, with no case pair,
// is still deleted with ONE DELETE, not message by message.
func TestGmailVisibleLabelStillOneCommand(t *testing.T) {
	r := newGmailRig(t)
	m := r.put(gmAll, 360, "Work")
	r.st.labelCopies = map[string][]store.GmailLabelCopy{"work": {labelCopy(m, false, true, "Work")}}
	in := r.labelIntent(store.IntentDeleteLabel, intentPayload{Label: "Work"})
	r.drain()
	if r.state(in) != store.IntentApplied {
		t.Fatalf("state %s", r.state(in))
	}
	got := r.srv.MutatingCommands()
	if len(got) != 1 || !strings.HasPrefix(got[0], "DELETE") {
		t.Errorf("commands = %q, want one DELETE", got)
	}
}
