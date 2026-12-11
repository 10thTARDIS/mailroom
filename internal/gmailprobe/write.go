// SPDX-License-Identifier: AGPL-3.0-only

package gmailprobe

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"mailroom/internal/sync"
)

// snap is one reading of the probe message in one mailbox.
type snap struct {
	UID    sync.UID
	MsgID  uint64
	Labels []string
	ModSeq uint64
	HMS    uint64 // the mailbox's HIGHESTMODSEQ at the same SELECT
}

// ---- the guarded mutators: the ONLY code that writes ------------------------
//
// Everything below this line that changes the account goes through one of
// these. Each checks it is acting on the probe's own object before it sends
// anything: a label whose name starts with the probe's prefix, or the probe
// message, whose UID is resolved from its X-GM-MSGID and whose X-GM-MSGID is
// asserted by a FETCH immediately before.

// target resolves the probe message's UID in mailbox and ASSERTS its identity.
// It is the safety assertion for every STORE and MOVE: the UID is looked up by
// X-GM-MSGID the first time and remembered, and on EVERY use the message at
// that UID is read back and must still carry the probe's X-GM-MSGID. If it
// does not, the probe stops; it does not search again and carry on, because a
// UID that now names a different message is exactly the situation in which a
// STORE or MOVE would hit someone's mail.
func (r *run) target(ctx context.Context, mailbox string) (snap, error) {
	if r.msgID == 0 {
		return snap{}, fmt.Errorf("%w: the probe message's X-GM-MSGID is not known yet", errStopped)
	}
	uid, ok := r.uidIn[mailbox]
	if !ok {
		var found []sync.UID
		err := r.poll(ctx, func() (bool, error) {
			var err error
			found, err = r.sess.SearchGmailMsgID(ctx, mailbox, r.msgID)
			return len(found) > 0, err
		})
		if err != nil {
			return snap{}, err
		}
		if len(found) != 1 {
			return snap{}, fmt.Errorf("%w: UID SEARCH X-GM-MSGID %d in %q found %d messages, expected exactly 1", errStopped, r.msgID, mailbox, len(found))
		}
		uid = found[0]
	}
	s, found, err := r.read(ctx, mailbox, uid)
	if err != nil {
		return snap{}, err
	}
	if !found {
		delete(r.uidIn, mailbox)
		return snap{}, fmt.Errorf("%w: UID %d is no longer in %q", errStopped, uid, mailbox)
	}
	if s.MsgID != r.msgID { // THE ASSERTION
		delete(r.uidIn, mailbox)
		return snap{}, fmt.Errorf("%w: UID %d in %q now has X-GM-MSGID %d, not the probe message's %d; nothing was sent to it", errStopped, uid, mailbox, s.MsgID, r.msgID)
	}
	r.uidIn[mailbox] = uid
	return s, nil
}

// read selects mailbox (read-write, CONDSTORE) and reads uid's X-GM-MSGID,
// labels and MODSEQ, with the mailbox's HIGHESTMODSEQ from the same SELECT.
func (r *run) read(ctx context.Context, mailbox string, uid sync.UID) (snap, bool, error) {
	st, err := r.sess.Select(ctx, mailbox, sync.SelectOptions{CondStore: true})
	if err != nil {
		return snap{}, false, fmt.Errorf("select %q: %s", mailbox, reply(err))
	}
	out := snap{UID: uid, HMS: st.HighestModSeq}
	found := false
	err = r.sess.FetchByUID(ctx, sync.UIDSetNum(uid), sync.FetchItems{ModSeq: true, GmailExt: true}, func(m sync.Message) error {
		if m.UID != uid {
			return nil
		}
		found = true
		out.MsgID, out.Labels, out.ModSeq = m.GmailMsgID, m.GmailLabels, m.ModSeq
		return nil
	})
	if err != nil {
		return snap{}, false, fmt.Errorf("fetch %q uid %d: %s", mailbox, uid, reply(err))
	}
	return out, found, nil
}

func (r *run) store(ctx context.Context, mailbox, op, label string) (echo []string, echoed bool, err error) {
	if !r.ownsLabel(label) {
		return nil, false, fmt.Errorf("%w: refusing to STORE label %q: not a probe label", errStopped, label)
	}
	s, err := r.target(ctx, mailbox)
	if err != nil {
		return nil, false, err
	}
	var add, remove []string
	if op == "+" {
		add = []string{label}
	} else {
		remove = []string{label}
	}
	return r.sess.StoreGmailLabels(ctx, mailbox, s.UID, add, remove)
}

func (r *run) move(ctx context.Context, from, to string) error {
	s, err := r.target(ctx, from)
	if err != nil {
		return err
	}
	err = r.sess.Move(ctx, from, sync.UIDSetNum(s.UID), to)
	if err == nil {
		delete(r.uidIn, from)
		delete(r.uidIn, to)
	}
	return err
}

func (r *run) createLabel(ctx context.Context, name string) error {
	if !r.ownsLabel(name) {
		return fmt.Errorf("%w: refusing to CREATE %q: not a probe label", errStopped, name)
	}
	r.madeLabels[name] = true
	return r.sess.CreateMailbox(ctx, name)
}

func (r *run) renameLabel(ctx context.Context, from, to string) error {
	if !r.ownsLabel(from) || !r.ownsLabel(to) {
		return fmt.Errorf("%w: refusing to RENAME %q to %q: not probe labels", errStopped, from, to)
	}
	r.madeLabels[to] = true
	return r.sess.RenameMailbox(ctx, from, to)
}

func (r *run) deleteLabel(ctx context.Context, name string) error {
	if !r.ownsLabel(name) {
		return fmt.Errorf("%w: refusing to DELETE %q: not a probe label", errStopped, name)
	}
	err := r.sess.DeleteMailbox(ctx, name)
	if err == nil {
		r.rep.Cleaned = append(r.rep.Cleaned, "deleted label "+name)
	}
	return err
}

// poll retries fn until it reports done, or the attempts run out (then the
// last result stands and done is false without an error).
func (r *run) poll(ctx context.Context, fn func() (bool, error)) error {
	for i := 0; ; i++ {
		done, err := fn()
		if err != nil {
			return err
		}
		if done || i+1 >= r.o.PollAttempts {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.o.PollInterval):
		}
	}
}

// ownLabels lists the account's mailboxes whose names start with the probe's
// prefix (case-insensitively), exactly as LIST spells them. It is the only
// LIST whose names the report prints.
func (r *run) ownLabels(ctx context.Context) ([]sync.Mailbox, error) {
	all, err := r.sess.ListPattern(ctx, "*")
	if err != nil {
		return nil, err
	}
	var out []sync.Mailbox
	for _, b := range all {
		if r.ownsLabel(b.Name) {
			out = append(out, b)
		}
	}
	return out, nil
}

func names(bs []sync.Mailbox) []string {
	out := []string{}
	for _, b := range bs {
		out = append(out, b.Name)
	}
	return out
}

func attrsOf(b sync.Mailbox) string {
	var a []string
	for _, x := range b.Attrs {
		a = append(a, string(x))
	}
	return strings.Join(a, " ")
}

// ---- the write path ---------------------------------------------------------

func (r *run) probeMessage() []byte {
	now := r.o.Now().UTC()
	return []byte("From: Mailroom probe <" + r.o.Address + ">\r\n" +
		"To: " + r.o.Address + "\r\n" +
		"Subject: Mailroom probe " + r.id + "\r\n" +
		"Message-ID: <" + r.headerID + ">\r\n" +
		"Date: " + now.Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"This is a synthetic message created by mailroom-admin gmail-probe.\r\n" +
		"It is safe to delete.\r\n")
}

func (r *run) writePath(ctx context.Context) {
	for _, q := range []int{2, 3, 4, 6, 7, 9} {
		r.rep.finding(q).State = StateNotReached
	}
	defer r.cleanup()
	if err := r.writeSteps(ctx); err != nil {
		r.rep.Aborted = reply(err)
		if !errors.Is(err, errStopped) {
			r.rep.Aborted = "error: " + reply(err)
		}
	}
}

func (r *run) writeSteps(ctx context.Context) error {
	if r.allMail == "" || r.trash == "" || r.inbox == "" {
		return fmt.Errorf("%w: LIST shows no %s; the write path needs INBOX, All Mail and Trash", errStopped, missingBox(r))
	}
	// The probe never lets go-imap fall back to COPY + STORE \Deleted + EXPUNGE
	// (what Move does without MOVE), and never issues a bare EXPUNGE, which
	// would remove EVERY message flagged \Deleted in the mailbox, whoever's.
	caps := r.sess.Capabilities()
	if !hasFold(caps, "MOVE") || !hasFold(caps, "UIDPLUS") {
		return fmt.Errorf("%w: the server does not advertise both MOVE and UIDPLUS; without them a move would fall back to an EXPUNGE", errStopped)
	}
	r.headerID = "probe-" + strings.ToLower(r.id) + "@mailroom-probe.invalid"

	// 1. APPEND the probe message to INBOX and learn its X-GM-MSGID.
	uid, err := r.sess.Append(ctx, r.inbox, []sync.Flag{sync.FlagSeen}, r.o.Now(), r.probeMessage())
	if err != nil {
		return fmt.Errorf("APPEND to %q: %s", r.inbox, reply(err))
	}
	var found []sync.UID
	if err := r.poll(ctx, func() (bool, error) {
		if _, serr := r.sess.Select(ctx, r.inbox, sync.SelectOptions{ReadOnly: true}); serr != nil {
			return false, serr
		}
		var e error
		found, e = r.sess.SearchMessageID(ctx, r.inbox, r.headerID)
		return len(found) > 0, e
	}); err != nil {
		return err
	}
	if len(found) != 1 || (uid != 0 && found[0] != uid) {
		return fmt.Errorf("%w: the appended message was not found exactly once in %q by its Message-ID (APPENDUID %d, search %v)", errStopped, r.inbox, uid, found)
	}
	uid = found[0]
	s, ok, err := r.read(ctx, r.inbox, uid)
	if err != nil {
		return err
	}
	if !ok || s.MsgID == 0 {
		return fmt.Errorf("%w: could not read the appended message's X-GM-MSGID", errStopped)
	}
	r.msgID = s.MsgID
	r.uidIn[r.inbox] = uid
	r.rep.sum("probe_message.appended", "yes")

	if err := r.steps2to4(ctx); err != nil {
		return err
	}
	if err := r.q6Trash(ctx); err != nil {
		return err
	}
	if err := r.q4Delete(ctx); err != nil {
		return err
	}
	if err := r.q7(ctx); err != nil {
		return err
	}
	return r.q9Bulk(ctx)
}

func missingBox(r *run) string {
	switch {
	case r.allMail == "":
		return `\All (All Mail)`
	case r.trash == "":
		return `\Trash`
	}
	return "INBOX"
}

// steps2to4 runs Q2 and Q3 and the CREATE/RENAME part of Q4, all on All Mail's
// copy of the probe message.
func (r *run) steps2to4(ctx context.Context) error {
	f2, f3, f4 := r.rep.finding(2), r.rep.finding(3), r.rep.finding(4)
	label := r.prefix
	lower := strings.ToLower(label)
	child := label + "/Child"

	s0, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	before, err := r.ownLabels(ctx)
	if err != nil {
		return fmt.Errorf("LIST: %s", reply(err))
	}
	f3.evidence("before: LIST finds %d labels named like the probe label", len(before))

	// STORE +X-GM-LABELS (new label).
	echo, _, storeErr := r.store(ctx, r.allMail, "+", label)
	f3.evidence("UID STORE +X-GM-LABELS (%s) -> %s; echoed labels: %v", label, reply(storeErr), r.shown(echo))
	if storeErr != nil {
		// The refusal is itself the answer to Q3; make the label by CREATE and
		// go on, so the rest can still be measured.
		f3.answer("STORE +X-GM-LABELS naming a label that did not exist was REFUSED: %s", reply(storeErr))
		r.rep.sum("label_store.creates_label", "no")
		cerr := r.createLabel(ctx, label)
		f3.evidence("CREATE %s (fallback) -> %s", label, reply(cerr))
		if cerr != nil {
			return fmt.Errorf("CREATE %s: %s", label, reply(cerr))
		}
		if _, _, err := r.store(ctx, r.allMail, "+", label); err != nil {
			return fmt.Errorf("UID STORE +X-GM-LABELS on an existing label: %s", reply(err))
		}
	}
	s1, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	after, err := r.ownLabels(ctx)
	if err != nil {
		return fmt.Errorf("LIST: %s", reply(err))
	}
	if storeErr == nil {
		created := len(before) == 0 && hasExact(names(after), label)
		f3.answer("STORE +X-GM-LABELS naming a label that did not exist: accepted; label created: %s", yn(created))
		r.rep.sum("label_store.creates_label", yn(created))
	}
	f3.evidence("after: LIST finds %v", describe(after))
	f3.answer("listed as: %q (exactly as LIST spells it; the probe asked for %q)", pickName(after, label), label)
	r.rep.sum("label_store.listed_as", pickName(after, label))
	r.rep.sum("label_store.listed_exactly_as_stored", yn(hasExact(names(after), label)))

	// Q2: add (s0 -> s1), remove (s2), add again (s3).
	_, _, err = r.store(ctx, r.allMail, "-", label)
	if err != nil {
		return fmt.Errorf("UID STORE -X-GM-LABELS: %s", reply(err))
	}
	s2, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	if _, _, err = r.store(ctx, r.allMail, "+", label); err != nil {
		return fmt.Errorf("UID STORE +X-GM-LABELS: %s", reply(err))
	}
	s3, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	addMsg, addMbx := s1.ModSeq > s0.ModSeq, s1.HMS > s0.HMS
	delMsg, delMbx := s2.ModSeq > s1.ModSeq, s2.HMS > s1.HMS
	f2.State = StateAnswered
	f2.answer("adding a label bumps the message's MODSEQ: %s; the mailbox's HIGHESTMODSEQ: %s", yn(addMsg), yn(addMbx))
	f2.answer("removing a label bumps the message's MODSEQ: %s; the mailbox's HIGHESTMODSEQ: %s", yn(delMsg), yn(delMbx))
	f2.evidence("message MODSEQ: before add %d, after add %d, after remove %d, after re-add %d", s0.ModSeq, s1.ModSeq, s2.ModSeq, s3.ModSeq)
	f2.evidence("All Mail HIGHESTMODSEQ (from SELECT (CONDSTORE)): %d, %d, %d, %d", s0.HMS, s1.HMS, s2.HMS, s3.HMS)
	f2.bound("The mailbox HIGHESTMODSEQ is mailbox-wide: mail arriving or changing during the run would raise it too, so a bump there is evidence only together with the message's own MODSEQ; no bump there is conclusive.")
	f2.bound("Each reading is one SELECT and one FETCH after the STORE returned; a server that bumps asynchronously could show the bump later than this reads it.")
	f2.bound("One message, one label: other kinds of change (flags, trashing) are not measured here.")
	r.rep.sum("label_store.bumps_message_modseq", yn(addMsg && delMsg))
	r.rep.sum("label_store.add_bumps_message_modseq", yn(addMsg))
	r.rep.sum("label_store.remove_bumps_message_modseq", yn(delMsg))
	r.rep.sum("label_store.bumps_mailbox_highestmodseq", yn(addMbx && delMbx))
	r.rep.sum("label_store.add_bumps_mailbox_highestmodseq", yn(addMbx))
	r.rep.sum("label_store.remove_bumps_mailbox_highestmodseq", yn(delMbx))

	// Q3: case, then slash.
	if _, _, err := r.store(ctx, r.allMail, "+", lower); err != nil {
		f3.evidence("UID STORE +X-GM-LABELS (%s) -> %s", lower, reply(err))
		f3.answer("a differently-cased name was refused: %s", reply(err))
		r.rep.sum("label_store.case_normalised", "refused")
	} else {
		sc, err := r.target(ctx, r.allMail)
		if err != nil {
			return err
		}
		lst, err := r.ownLabels(ctx)
		if err != nil {
			return fmt.Errorf("LIST: %s", reply(err))
		}
		distinct := 0
		for _, n := range names(lst) {
			if strings.EqualFold(n, label) {
				distinct++
			}
		}
		onMsg := 0
		for _, l := range sc.Labels {
			if strings.EqualFold(l, label) {
				onMsg++
			}
		}
		f3.evidence("UID STORE +X-GM-LABELS (%s) -> OK; LIST now shows %v; the message carries %v", lower, describe(lst), r.shown(sc.Labels))
		switch {
		case distinct == 1 && onMsg == 1:
			f3.answer("case is NORMALISED: a differently-cased name is the same label (one label listed as %q, one on the message)", pickName(lst, label))
			r.rep.sum("label_store.case_normalised", "yes")
		default:
			f3.answer("case is NOT normalised: %d labels listed and %d spellings on the message for names differing only in case", distinct, onMsg)
			r.rep.sum("label_store.case_normalised", "no")
		}
		// Put the message back to one spelling.
		if _, _, err := r.store(ctx, r.allMail, "-", lower); err != nil {
			return fmt.Errorf("UID STORE -X-GM-LABELS: %s", reply(err))
		}
		if _, _, err := r.store(ctx, r.allMail, "+", label); err != nil {
			return fmt.Errorf("UID STORE +X-GM-LABELS: %s", reply(err))
		}
		// A separate lower-case label (case not normalised) is deleted now; if
		// it is the same label, it is deleted with the others at cleanup.
		if distinct > 1 {
			derr := r.deleteLabel(ctx, lower)
			f3.evidence("DELETE %s (the case-variant label) -> %s", lower, reply(derr))
		}
	}
	if _, _, err := r.store(ctx, r.allMail, "+", child); err != nil {
		f3.evidence("UID STORE +X-GM-LABELS (%s) -> %s", child, reply(err))
		f3.answer("a name containing a slash was refused: %s", reply(err))
		r.rep.sum("label_store.slash_hierarchy", "refused")
	} else {
		lst, err := r.ownLabels(ctx)
		if err != nil {
			return fmt.Errorf("LIST: %s", reply(err))
		}
		var parentAttrs, childAttrs string
		for _, b := range lst {
			switch {
			case strings.EqualFold(b.Name, label):
				parentAttrs = attrsOf(b)
			case strings.EqualFold(b.Name, child):
				childAttrs = attrsOf(b)
			}
		}
		hier := strings.Contains(strings.ToLower(parentAttrs), `\haschildren`)
		f3.evidence("UID STORE +X-GM-LABELS (%s) -> OK; LIST: %v; parent attributes (%s), child attributes (%s)", child, describe(lst), parentAttrs, childAttrs)
		f3.answer("a slash is hierarchy: %s (the parent is listed with \\HasChildren: %s)", yn(hier), yn(hier))
		r.rep.sum("label_store.slash_hierarchy", yn(hier))
		if _, _, err := r.store(ctx, r.allMail, "-", child); err != nil {
			return fmt.Errorf("UID STORE -X-GM-LABELS: %s", reply(err))
		}
		derr := r.deleteLabel(ctx, child)
		f3.evidence("DELETE %s -> %s", child, reply(derr))
	}
	f3.State = StateAnswered
	f3.bound("Names are the probe's own (MailroomProbe-<id>); a user label that already existed under a name Gmail treats as equal could behave differently, and the probe cannot test that without touching one.")
	f3.bound("Normalisation is tested for case and for '/' only; other characters (leading or trailing spaces, non-ASCII, dots) are not tested.")

	// Q4: CREATE (existing, then new), RENAME.
	cerr := r.createLabel(ctx, label)
	f4.evidence("CREATE %s (exists now) -> %s", label, reply(cerr))
	r.rep.sum("create.existing_reply", reply(cerr))
	created := label + "-created"
	cerr2 := r.createLabel(ctx, created)
	f4.evidence("CREATE %s (new) -> %s", created, reply(cerr2))
	r.rep.sum("create.reply", reply(cerr2))
	f4.answer("CREATE of a new label answers: %s; of an existing one: %s", reply(cerr2), reply(cerr))
	if cerr2 == nil {
		derr := r.deleteLabel(ctx, created)
		f4.evidence("DELETE %s (empty label) -> %s", created, reply(derr))
		r.rep.sum("delete.empty_label_reply", reply(derr))
	}

	renamed := label + "-renamed"
	rerr := r.renameLabel(ctx, label, renamed)
	f4.evidence("RENAME %s %s -> %s", label, renamed, reply(rerr))
	f4.answer("RENAME of a label that is on a message answers: %s", reply(rerr))
	r.rep.sum("rename.reply", reply(rerr))
	if rerr == nil {
		lst, err := r.ownLabels(ctx)
		if err != nil {
			return fmt.Errorf("LIST: %s", reply(err))
		}
		sr, err := r.target(ctx, r.allMail)
		if err != nil {
			return err
		}
		hasNew, hasOld := hasFold(sr.Labels, renamed), hasFold(sr.Labels, label)
		f4.evidence("after RENAME: LIST %v; the message's labels %v", describe(lst), r.shown(sr.Labels))
		f4.answer("after RENAME the message's X-GM-LABELS shows the new name: %s; still shows the old name: %s", yn(hasNew), yn(hasOld))
		r.rep.sum("rename.updates_message_labels", yn(hasNew && !hasOld))
	} else {
		r.rep.sum("rename.updates_message_labels", "not reached: RENAME refused")
	}
	return nil
}

func hasExact(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func describe(bs []sync.Mailbox) []string {
	out := []string{}
	for _, b := range bs {
		out = append(out, fmt.Sprintf("%s (%s)", b.Name, attrsOf(b)))
	}
	return out
}

// pickName returns the listed name that equals want case-insensitively, as
// LIST spelled it ("" when none).
func pickName(bs []sync.Mailbox, want string) string {
	for _, b := range bs {
		if strings.EqualFold(b.Name, want) {
			return b.Name
		}
	}
	return ""
}

// q6Trash moves the probe message to Trash and back out, and reports what each
// move kept.
func (r *run) q6Trash(ctx context.Context) error {
	f := r.rep.finding(6)
	before, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	if err := r.move(ctx, r.allMail, r.trash); err != nil {
		f.evidence("UID MOVE (probe message) All Mail -> Trash: %s", reply(err))
		f.answer("MOVE to Trash failed: %s", reply(err))
		r.rep.sum("move.to_trash", reply(err))
		return nil
	}
	inTrash, err := r.target(ctx, r.trash)
	if err != nil {
		return err
	}
	inAll, _ := r.sess.SearchGmailMsgID(ctx, r.allMail, r.msgID)
	keptMsgID := inTrash.MsgID == before.MsgID
	keptLabels := sameSet(r.shown(before.Labels), r.shown(inTrash.Labels))
	f.evidence("UID MOVE All Mail -> Trash: OK. X-GM-MSGID %d -> %d. labels before %v, in Trash %v. still found in All Mail: %s",
		before.MsgID, inTrash.MsgID, r.shown(before.Labels), r.shown(inTrash.Labels), yn(len(inAll) > 0))
	r.rep.sum("move.to_trash.keeps_msgid", yn(keptMsgID))
	r.rep.sum("move.to_trash.keeps_labels", yn(keptLabels))
	r.rep.sum("move.to_trash.still_in_all_mail", yn(len(inAll) > 0))

	if err := r.move(ctx, r.trash, r.inbox); err != nil {
		f.evidence("UID MOVE (probe message) Trash -> %s: %s", r.inbox, reply(err))
		f.answer("MOVE out of Trash failed: %s", reply(err))
		r.rep.sum("move.from_trash", reply(err))
		return nil
	}
	back, err := r.target(ctx, r.allMail)
	if err != nil {
		return err
	}
	f.evidence("UID MOVE Trash -> INBOX: OK. back in All Mail with X-GM-MSGID %d; labels %v", back.MsgID, r.shown(back.Labels))
	r.rep.sum("move.from_trash.keeps_msgid", yn(back.MsgID == before.MsgID))
	r.rep.sum("move.from_trash.labels", strings.Join(r.shown(back.Labels), ","))
	r.rep.sum("move.from_trash.keeps_labels", yn(sameSet(r.shown(before.Labels), r.shown(back.Labels))))
	f.answer("MOVE to Trash keeps X-GM-MSGID: %s; keeps labels: %s; leaves a copy in All Mail: %s",
		yn(keptMsgID), yn(keptLabels), yn(len(inAll) > 0))
	f.answer("MOVE out of Trash (to INBOX) keeps X-GM-MSGID: %s; labels afterwards: %v (INBOX adds \\Inbox)",
		yn(back.MsgID == before.MsgID), r.shown(back.Labels))
	if f.State != StateAnswered {
		f.State = StateAnswered
	}
	f.bound("One message, one round trip. UIDs change at every move (the probe re-resolves them by X-GM-MSGID and checks the id each time).")
	f.bound("Only the probe's own message was moved; Gmail's behaviour for a message in several user labels at once is not exercised.")
	return nil
}

// q4Delete deletes the renamed label and checks the message survives.
func (r *run) q4Delete(ctx context.Context) error {
	f := r.rep.finding(4)
	renamed := r.prefix + "-renamed"
	if !hasExact(names(mustOwn(r, ctx)), renamed) {
		f.evidence("DELETE not tried: the renamed label does not exist")
		f.State = StatePartial
		r.rep.sum("delete.reply", "not reached")
		r.rep.sum("delete.message_survives", "not reached")
		return nil
	}
	derr := r.deleteLabel(ctx, renamed)
	f.evidence("DELETE %s (a label on the probe message) -> %s", renamed, reply(derr))
	r.rep.sum("delete.reply", reply(derr))
	f.answer("DELETE of a label that is on a message answers: %s", reply(derr))
	// The message must still be in All Mail: the probe reads it back by X-GM-MSGID.
	found, serr := r.sess.SearchGmailMsgID(ctx, r.allMail, r.msgID)
	survives := serr == nil && len(found) == 1
	var labels []string
	if survives {
		delete(r.uidIn, r.allMail)
		if s, err := r.target(ctx, r.allMail); err == nil {
			labels = s.Labels
		} else {
			return err
		}
	}
	f.evidence("after DELETE: UID SEARCH X-GM-MSGID %d in All Mail -> %d found (%s); labels %v", r.msgID, len(found), reply(serr), r.shown(labels))
	f.answer("after DELETE the message still exists in All Mail (never expunged): %s; it still carries the deleted label: %s", yn(survives), yn(hasFold(labels, renamed)))
	r.rep.sum("delete.message_survives", yn(survives))
	r.rep.sum("delete.removes_label_from_message", yn(survives && !hasFold(labels, renamed)))
	f.State = StateAnswered
	f.bound("The label held one message; Gmail's treatment of a label holding thousands (a slow, asynchronous delete) is not measured.")
	f.bound("Only a label the probe created was renamed and deleted; a label with sub-labels (RENAME and DELETE of a parent) was not renamed here.")
	return nil
}

func mustOwn(r *run, ctx context.Context) []sync.Mailbox {
	l, _ := r.ownLabels(ctx)
	return l
}

// q7 sends the SMTP message and reads the From of the copy that arrives.
func (r *run) q7(ctx context.Context) error {
	f := r.rep.finding(7)
	if r.o.SkipSMTP || r.o.Send == nil {
		f.State = StateNeedsWrite
		f.answer("not asked: --skip-smtp (or no SMTP route) for this run")
		r.rep.sum("smtp.from_rewritten", "not asked")
		return nil
	}
	smtpID := "probe-" + strings.ToLower(r.id) + "-smtp@mailroom-probe.invalid"
	msg := []byte("From: " + r.o.Alias + "\r\n" +
		"To: " + r.o.Address + "\r\n" +
		"Subject: Mailroom probe " + r.id + " smtp\r\n" +
		"Message-ID: <" + smtpID + ">\r\n" +
		"Date: " + r.o.Now().UTC().Format(time.RFC1123Z) + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		"Synthetic message from mailroom-admin gmail-probe.\r\n")
	serr := r.o.Send(ctx, r.o.Address, r.o.Address, msg)
	f.evidence("SMTP submission, header From %s, envelope From and To %s -> %s", r.o.Alias, r.o.Address, reply(serr))
	if serr != nil {
		f.State = StateAnswered
		f.answer("Gmail REFUSED the submission: %s", reply(serr))
		r.rep.sum("smtp.from_rewritten", "refused")
		r.rep.sum("smtp.received_from", "not delivered")
		f.bound("A refusal answers whether this From is accepted, not what Gmail does with a From that is accepted; use an address Gmail accepts to see that.")
		return nil
	}
	r.rep.LeftBehind = append(r.rep.LeftBehind,
		fmt.Sprintf("the SMTP test message \"Mailroom probe %s smtp\": one copy in INBOX and one in Sent (the probe did not APPEND them, so it does not touch them; delete by hand)", r.id))
	var got []sync.UID
	err := r.poll(ctx, func() (bool, error) {
		if _, e := r.sess.Select(ctx, r.inbox, sync.SelectOptions{ReadOnly: true}); e != nil {
			return false, e
		}
		var e error
		got, e = r.sess.SearchMessageID(ctx, r.inbox, smtpID)
		return len(got) > 0, e
	})
	if err != nil {
		return fmt.Errorf("looking for the SMTP copy: %s", reply(err))
	}
	if len(got) != 1 {
		f.State = StatePartial
		f.answer("the submission was accepted but no copy arrived in INBOX within %d tries %s apart (found %d)", r.o.PollAttempts, r.o.PollInterval, len(got))
		f.bound("A copy may arrive later, or Gmail may file mail to yourself outside INBOX.")
		r.rep.sum("smtp.from_rewritten", "no copy seen")
		return nil
	}
	var from string
	err = r.sess.FetchByUID(ctx, sync.UIDSetNum(got[0]), sync.FetchItems{Envelope: true}, func(m sync.Message) error {
		if m.Envelope != nil && len(m.Envelope.From) > 0 {
			from = m.Envelope.From[0].Addr()
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("ENVELOPE of the SMTP copy: %s", reply(err))
	}
	rewritten := !strings.EqualFold(from, r.o.Alias)
	f.State = StateAnswered
	f.answer("the received copy's From is %s; the header From sent was %s: rewritten: %s", from, r.o.Alias, yn(rewritten))
	f.evidence("INBOX copy found by Message-ID; ENVELOPE From = %s", from)
	f.bound("One message to the account's own address. The default alias is the account address with a +probe tag, which Gmail delivers to the same mailbox but does not list as a send-as alias; a configured alias would show the opposite.")
	f.bound("Only the address of the From is compared; a display name Gmail rewrites is not examined.")
	r.rep.sum("smtp.from_rewritten", yn(rewritten))
	r.rep.sum("smtp.received_from", from)
	return nil
}

// ---- cleanup -----------------------------------------------------------------

// cleanup removes what the probe made, on every exit. It runs on a fresh
// context (the run's may be cancelled, which also closes the connection) and
// redials once if the connection is dead.
func (r *run) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := r.sess.Noop(ctx); err != nil {
		sess, derr := r.o.Dial(ctx)
		if derr != nil {
			r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("everything the probe made (labels %s*, message \"Mailroom probe %s\"): the connection was lost and could not be reopened (%s); delete by hand", r.prefix, r.id, reply(derr)))
			return
		}
		_ = r.sess.Close()
		r.sess = sess
		r.uidIn = map[string]sync.UID{}
	}
	r.cleanLabels(ctx)
	r.cleanMessage(ctx)
}

func (r *run) cleanLabels(ctx context.Context) {
	own, err := r.ownLabels(ctx)
	if err != nil {
		r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("labels named %s*: could not list them (%s); delete any by hand", r.prefix, reply(err)))
		return
	}
	// Longest name first, so a sub-label goes before its parent.
	sort.Slice(own, func(i, j int) bool { return len(own[i].Name) > len(own[j].Name) })
	for _, b := range own {
		if derr := r.deleteLabel(ctx, b.Name); derr != nil {
			r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("label %s: DELETE answered %s", b.Name, reply(derr)))
			continue
		}
	}
	// Check, rather than assume: LIST again.
	left, err := r.ownLabels(ctx)
	if err != nil {
		r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("labels named %s*: could not re-list to confirm (%s)", r.prefix, reply(err)))
		return
	}
	for _, b := range left {
		if !containsLine(r.rep.LeftBehind, "label "+b.Name+":") {
			r.rep.LeftBehind = append(r.rep.LeftBehind, "label "+b.Name+" still listed after DELETE")
		}
	}
	r.rep.sum("cleanup.probe_labels_remaining", fmt.Sprint(len(left)))
}

func containsLine(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// cleanMessage moves the probe message to Trash (it is never expunged: Gmail
// purges Trash after 30 days). It acts only through target(), so it too
// asserts the message's identity first.
func (r *run) cleanMessage(ctx context.Context) {
	if r.headerID == "" {
		return // never got as far as appending
	}
	if r.msgID == 0 {
		// Stopped between APPEND and learning its id: find it by the Message-ID
		// header the probe wrote, which is unique to it.
		if _, err := r.sess.Select(ctx, r.inbox, sync.SelectOptions{ReadOnly: true}); err == nil {
			found, err := r.sess.SearchMessageID(ctx, r.inbox, r.headerID)
			if err == nil && len(found) == 1 {
				if s, ok, err := r.read(ctx, r.inbox, found[0]); err == nil && ok {
					r.msgID = s.MsgID
				}
			}
		}
		if r.msgID == 0 {
			r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("the probe message \"Mailroom probe %s\" may exist in INBOX: it was not found by its Message-ID; delete by hand if present", r.id))
			return
		}
	}
	for _, box := range []string{r.trash, r.allMail} {
		inBox, err := r.sess.SearchGmailMsgID(ctx, box, r.msgID)
		if err != nil {
			r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("the probe message \"Mailroom probe %s\": could not look in %s (%s)", r.id, box, reply(err)))
			return
		}
		if len(inBox) == 0 {
			continue
		}
		if box == r.trash {
			r.rep.Cleaned = append(r.rep.Cleaned, fmt.Sprintf("the probe message \"Mailroom probe %s\" is in Trash (Gmail empties Trash after 30 days; the probe never expunges)", r.id))
			return
		}
		delete(r.uidIn, box) // resolve afresh and assert
		if err := r.move(ctx, box, r.trash); err != nil {
			r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("the probe message \"Mailroom probe %s\" is still in %s: %s", r.id, box, reply(err)))
			return
		}
		r.rep.Cleaned = append(r.rep.Cleaned, fmt.Sprintf("moved the probe message \"Mailroom probe %s\" to Trash (never expunged; Gmail empties Trash after 30 days)", r.id))
		return
	}
	r.rep.LeftBehind = append(r.rep.LeftBehind, fmt.Sprintf("the probe message \"Mailroom probe %s\" was not found in All Mail or Trash by X-GM-MSGID %d; check by hand", r.id, r.msgID))
}
