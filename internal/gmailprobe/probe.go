// SPDX-License-Identifier: AGPL-3.0-only

// Package gmailprobe answers, against a REAL throwaway Gmail account, the
// questions ADR-047 marks UNVERIFIED and that block live Gmail sync and label
// rename/delete: does a label change bump MODSEQ, what does STORE of an unknown
// label do, what do CREATE/RENAME/DELETE answer, what does MOVE to Trash keep,
// what does SMTP do with a From that is not an alias.
//
// It is the REPORT-FIRST tool for that decision (CLAUDE.md, "build the report
// before the fix"): a direct IMAP and SMTP session, not the sync engine, so it
// runs while the Gmail sync and writeback holds stand, and it prints for each
// question its ANSWER, the EVIDENCE that justifies it and the BOUND on what it
// proves.
//
// # Safety design
//
//   - Read-only by default. Without Write it issues LIST, EXAMINE, FETCH and
//     SEARCH only.
//   - Write needs ConfirmThrowaway as well, and then touches only objects the
//     probe created itself: one message it APPENDs to INBOX and labels whose
//     names start with "MailroomProbe-<id>". It never STOREs on, moves, deletes
//     or expunges any message it did not APPEND.
//   - Every STORE and MOVE is addressed by UID, and that UID is checked
//     against the probe message's X-GM-MSGID by a FETCH in the same mailbox
//     immediately before (run.target). A mismatch stops the probe.
//   - It never issues EXPUNGE at all. The probe message ends in Trash, which
//     Gmail empties after 30 days; the report says so.
//   - Cleanup runs on every exit, success or failure, and prints what it
//     removed and what it left.
package gmailprobe

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/sync"
)

// Options configures a run.
type Options struct {
	// Dial opens an authenticated session. It is called once, and once more if
	// cleanup finds the connection dead.
	Dial func(ctx context.Context) (sync.ProbeSession, error)
	// Address is the account's own address (printed; the SMTP recipient).
	Address string
	// Alias is the From address for the SMTP question. Empty means the account
	// address with a +probe tag.
	Alias string

	// Write enables the write path. It is refused unless ConfirmThrowaway is
	// also set: the command line's --i-own-this-throwaway-account.
	Write            bool
	ConfirmThrowaway bool
	// SkipSMTP leaves Q7 out of a write run.
	SkipSMTP bool

	// Send submits one message by SMTP (envelope sender from, recipient to).
	// Nil means Q7 cannot be asked.
	Send func(ctx context.Context, from, to string, msg []byte) error

	// WireBytes reports the bytes the connection has downloaded; nil means
	// not counted.
	WireBytes func() int64

	// NewID returns the probe's id (a ULID). Nil uses a fresh one.
	NewID func() string
	// Now is the clock for the probe message's Date. Nil is time.Now.
	Now func() time.Time

	// PollAttempts and PollInterval bound how long the probe waits for Gmail
	// to show a message it just created (APPEND, SMTP delivery). Zero values
	// take defaults.
	PollAttempts int
	PollInterval time.Duration
	// Sample is how many of the newest Sent and Drafts messages Q6 checks for
	// presence in All Mail. Zero takes the default.
	Sample int
}

const (
	defaultPollAttempts = 8
	defaultPollInterval = 3 * time.Second
	defaultSample       = 5
	// sampleWindow bounds the UID range the Sent/Drafts sample looks at.
	sampleWindow = 60
)

// ErrNeedsConfirmation is returned for a write run without the second flag.
var ErrNeedsConfirmation = errors.New("gmailprobe: the write path sends mail and changes labels; it needs --i-own-this-throwaway-account as well as --write")

// errStopped marks a deliberate stop (the probe message's identity changed,
// a precondition failed): the write path ends and cleanup runs.
var errStopped = errors.New("gmailprobe: stopped")

// Run runs the probe and returns its report. A non-nil report comes back
// whenever the probe got far enough to say anything; the error is for a probe
// that could not start (refused options, no connection).
func Run(ctx context.Context, o Options) (*Report, error) {
	if o.Write && !o.ConfirmThrowaway {
		return nil, ErrNeedsConfirmation
	}
	if o.Dial == nil {
		return nil, errors.New("gmailprobe: no Dial")
	}
	if o.NewID == nil {
		o.NewID = func() string { return ulid.Make().String() }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.PollAttempts <= 0 {
		o.PollAttempts = defaultPollAttempts
	}
	if o.PollInterval <= 0 {
		o.PollInterval = defaultPollInterval
	}
	if o.Sample <= 0 {
		o.Sample = defaultSample
	}
	if o.Alias == "" {
		o.Alias = plusTag(o.Address, "probe")
	}

	sess, err := o.Dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("gmailprobe: dial: %w", err)
	}
	r := &run{o: &o, sess: sess, rep: &Report{Address: o.Address, WriteMode: o.Write, BytesRead: -1},
		uidIn: map[string]sync.UID{}, madeLabels: map[string]bool{}}
	defer func() {
		_ = r.sess.Logout(context.Background())
		_ = r.sess.Close()
		if o.WireBytes != nil {
			r.rep.BytesRead = o.WireBytes()
		}
		r.q8()
	}()

	r.readOnly(ctx)
	if o.Write {
		r.id = o.NewID()
		r.rep.ProbeID = r.id
		r.prefix = "MailroomProbe-" + r.id
		r.writePath(ctx)
	} else {
		r.needWrite()
	}
	return r.rep, nil
}

type run struct {
	o    *Options
	sess sync.ProbeSession
	rep  *Report

	// Names of the account's special mailboxes, from LIST.
	allMail, trash, inbox, sent, drafts string

	// The write path's objects.
	id         string
	prefix     string              // "MailroomProbe-<id>": every label the probe touches starts with it
	headerID   string              // the probe message's Message-ID header value
	msgID      uint64              // its X-GM-MSGID: the identity every STORE and MOVE asserts
	uidIn      map[string]sync.UID // the probe message's UID per mailbox, as last resolved
	madeLabels map[string]bool
}

// ---- helpers ---------------------------------------------------------------

func plusTag(addr, tag string) string {
	local, host, ok := strings.Cut(addr, "@")
	if !ok {
		return addr
	}
	return local + "+" + tag + "@" + host
}

// reply renders an operation's outcome the way the evidence quotes it: "OK",
// or the server's refusal text.
func reply(err error) string {
	if err == nil {
		return "OK"
	}
	var se *sync.Error
	msg := err.Error()
	if errors.As(err, &se) && se.Err != nil {
		msg = se.Err.Error()
	}
	if len(msg) > 240 {
		msg = msg[:240] + "..."
	}
	return strings.Join(strings.Fields(msg), " ")
}

func yn(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func hasFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// shown filters a message's labels down to what a report may print for the
// PROBE message: system labels and the probe's own. (The probe message carries
// no others; the filter makes that structural.)
func (r *run) shown(labels []string) []string {
	out := []string{}
	for _, l := range labels {
		if strings.HasPrefix(l, `\`) || r.ownsLabel(l) {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

func (r *run) ownsLabel(name string) bool {
	return r.prefix != "" && strings.HasPrefix(strings.ToLower(name), strings.ToLower(r.prefix))
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if !strings.EqualFold(x[i], y[i]) {
			return false
		}
	}
	return true
}

// ---- the read-only part: Q1, Q5 and the read-only half of Q6 ---------------

func (r *run) readOnly(ctx context.Context) {
	f1 := r.rep.finding(1)
	caps := r.sess.Capabilities()
	cond := hasFold(caps, "CONDSTORE")
	qres := hasFold(caps, "QRESYNC")
	f1.evidence("CAPABILITY after authentication: %s", strings.Join(caps, " "))
	r.rep.sum("capability.condstore", yn(cond))
	r.rep.sum("capability.qresync", yn(qres))
	r.rep.sum("capability.x_gm_ext_1", yn(hasFold(caps, "X-GM-EXT-1")))
	r.rep.sum("capability.move", yn(hasFold(caps, "MOVE")))
	r.rep.sum("capability.uidplus", yn(hasFold(caps, "UIDPLUS")))
	r.rep.sum("capability.special_use", yn(hasFold(caps, "SPECIAL-USE")))
	f1.answer("CONDSTORE advertised after authentication: %s", yn(cond))
	f1.answer("QRESYNC advertised after authentication: %s", yn(qres))

	boxes, err := r.sess.ListPattern(ctx, "*")
	if err != nil {
		f1.State = StateFailed
		f1.evidence("LIST \"\" \"*\" -> %s", reply(err))
		r.rep.finding(5).State = StateFailed
		r.rep.finding(5).evidence("LIST \"\" \"*\" -> %s", reply(err))
		return
	}
	r.q5(boxes)

	if r.allMail == "" {
		f1.State = StatePartial
		f1.answer("All Mail HIGHESTMODSEQ: not read, because LIST shows no \\All mailbox (see Q5)")
		r.rep.sum("all_mail.highestmodseq", "unknown")
	} else if !cond {
		f1.State = StateAnswered
		f1.answer("All Mail HIGHESTMODSEQ: not available without CONDSTORE")
		r.rep.sum("all_mail.highestmodseq", "unavailable")
	} else {
		st, err := r.sess.Select(ctx, r.allMail, sync.SelectOptions{ReadOnly: true, CondStore: true})
		f1.evidence("EXAMINE %q (CONDSTORE) -> %s", r.allMail, reply(err))
		if err != nil {
			f1.State = StatePartial
		} else {
			f1.State = StateAnswered
			f1.answer("All Mail HIGHESTMODSEQ: %d", st.HighestModSeq)
			f1.evidence("* OK [HIGHESTMODSEQ %d] (EXISTS %d, UIDVALIDITY %d, UIDNEXT %d)", st.HighestModSeq, st.NumMessages, st.UIDValidity, st.UIDNext)
			r.rep.sum("all_mail.highestmodseq", fmt.Sprint(st.HighestModSeq))
			r.rep.sum("all_mail.exists", fmt.Sprint(st.NumMessages))
			if st.HighestModSeq == 0 {
				f1.answer("note: the server reported HIGHESTMODSEQ 0, which means it is not tracking one")
			}
		}
	}
	f1.bound("HIGHESTMODSEQ is read once, at one instant; it moves whenever any message in All Mail changes, so the number alone says nothing about label changes (that is Q2).")
	f1.bound("Capabilities are the list the server advertised on this connection after AUTHENTICATE; a different connection or account type may differ.")

	r.q6ReadOnly(ctx)
}

// q5 reports which system labels LIST shows and counts the rest. It prints
// system names only; user label names never leave this function.
func (r *run) q5(boxes []sync.Mailbox) {
	f := r.rep.finding(5)
	f.State = StateAnswered
	type sys struct{ name, role string }
	var system []sys
	userCount := 0
	roles := map[sync.MailboxAttr]string{}
	for _, b := range boxes {
		isSystem := strings.EqualFold(b.Name, "INBOX") || strings.HasPrefix(b.Name, "[Gmail]")
		role, hasRole := b.SpecialUse()
		if hasRole {
			isSystem = true
			roles[role] = b.Name
		}
		if !isSystem {
			userCount++
			continue
		}
		var attrs []string
		for _, a := range b.Attrs {
			attrs = append(attrs, string(a))
		}
		system = append(system, sys{b.Name, strings.Join(attrs, " ")})
	}
	r.allMail = roles[sync.MailboxAttrAll]
	r.trash = roles[sync.MailboxAttrTrash]
	r.sent = roles[sync.MailboxAttrSent]
	r.drafts = roles[sync.MailboxAttrDrafts]
	for _, b := range boxes {
		if strings.EqualFold(b.Name, "INBOX") {
			r.inbox = b.Name
		}
	}
	f.answer("LIST shows %d system mailboxes and %d user labels", len(system), userCount)
	for _, s := range system {
		f.evidence("* LIST (%s) %q", s.role, s.name)
	}
	f.evidence("user labels: %d (names withheld by design)", userCount)
	var hidden []string
	want := []struct {
		attr sync.MailboxAttr
		name string
	}{
		{sync.MailboxAttrAll, `\All (All Mail)`}, {sync.MailboxAttrDrafts, `\Drafts`}, {sync.MailboxAttrSent, `\Sent`},
		{sync.MailboxAttrJunk, `\Junk (Spam)`}, {sync.MailboxAttrTrash, `\Trash`},
		{sync.MailboxAttrFlagged, `\Flagged (Starred)`}, {sync.MailboxAttrImportant, `\Important`},
	}
	var shownRoles []string
	for _, w := range want {
		if _, ok := roles[w.attr]; ok {
			shownRoles = append(shownRoles, string(w.attr))
		} else {
			hidden = append(hidden, w.name)
		}
	}
	if r.inbox == "" {
		hidden = append(hidden, "INBOX")
	}
	if len(hidden) == 0 {
		f.answer("every expected system label is listed (INBOX and the seven SPECIAL-USE roles)")
	} else {
		f.answer("system labels NOT listed (hidden from IMAP, or absent): %s", strings.Join(hidden, ", "))
	}
	f.bound("The user-label count is every LIST entry that is neither INBOX, under [Gmail]/, nor carries a SPECIAL-USE role; a label Gmail hides from IMAP (\"Show in IMAP\" off) is not in LIST and so is not counted.")
	f.bound("Gmail categories (Promotions, Social, ...) are not mailboxes and do not appear in LIST at all.")
	r.rep.sum("list.system_mailboxes", fmt.Sprint(len(system)))
	r.rep.sum("list.user_labels", fmt.Sprint(userCount))
	r.rep.sum("list.special_use_present", strings.Join(shownRoles, ","))
	r.rep.sum("list.special_use_hidden", strings.Join(hidden, ","))
	var names []string
	for _, s := range system {
		names = append(names, s.name)
	}
	r.rep.sum("list.system_names", strings.Join(names, "|"))

	// Collisions: user labels whose name equals a system label's display name
	// (case-insensitively). Counted, never named.
	reserved := []string{"inbox", "sent", "sent mail", "drafts", "draft", "trash", "spam", "starred", "important", "all mail", "chats", "scheduled", "bin"}
	collisions := 0
	for _, b := range boxes {
		if _, ok := b.SpecialUse(); ok || strings.EqualFold(b.Name, "INBOX") || strings.HasPrefix(b.Name, "[Gmail]") {
			continue
		}
		for _, n := range reserved {
			if strings.EqualFold(b.Name, n) {
				collisions++
				break
			}
		}
	}
	r.rep.sum("list.name_collisions", fmt.Sprint(collisions))
	f6 := r.rep.finding(6)
	f6.answer("user labels whose name equals a system label's name (case-insensitive): %d (count only)", collisions)
	f6.evidence("compared %d user labels against: %s", userCount, strings.Join(reserved, ", "))
	f6.bound("Collisions are checked against that fixed list of English names; a localised account's system labels have other names and are not checked.")
}

// q6ReadOnly checks that Sent and Drafts mail also appears in All Mail, on a
// bounded sample of their newest messages: it reads X-GM-MSGID only, and
// searches All Mail for each.
func (r *run) q6ReadOnly(ctx context.Context) {
	f := r.rep.finding(6)
	if r.allMail == "" || (r.sent == "" && r.drafts == "") {
		f.evidence("Sent/Drafts-in-All-Mail check skipped: LIST shows no All Mail or neither Sent nor Drafts")
		return
	}
	check := func(label, box string) {
		if box == "" {
			f.evidence("%s: not listed, not checked", label)
			return
		}
		st, err := r.sess.Select(ctx, box, sync.SelectOptions{ReadOnly: true})
		if err != nil {
			f.evidence("EXAMINE %s -> %s", label, reply(err))
			return
		}
		if st.NumMessages == 0 || st.UIDNext < 2 {
			f.evidence("%s: empty, nothing to sample", label)
			r.rep.sum("merged."+strings.ToLower(label), "empty")
			return
		}
		lo := sync.UID(1)
		if uint32(st.UIDNext) > sampleWindow {
			lo = sync.UID(uint32(st.UIDNext) - sampleWindow)
		}
		var ids []uint64
		var uids []sync.UID
		err = r.sess.FetchByUID(ctx, sync.UIDSetRange(lo, st.UIDNext-1), sync.FetchItems{GmailExt: true}, func(m sync.Message) error {
			uids = append(uids, m.UID)
			ids = append(ids, m.GmailMsgID)
			return nil
		})
		if err != nil {
			f.evidence("UID FETCH X-GM-MSGID in %s -> %s", label, reply(err))
			return
		}
		// newest first, capped at the sample size
		idx := make([]int, len(uids))
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool { return uids[idx[a]] > uids[idx[b]] })
		if len(idx) > r.o.Sample {
			idx = idx[:r.o.Sample]
		}
		inAll, checked := 0, 0
		for _, i := range idx {
			if ids[i] == 0 {
				continue
			}
			found, err := r.sess.SearchGmailMsgID(ctx, r.allMail, ids[i])
			if err != nil {
				f.evidence("UID SEARCH X-GM-MSGID in All Mail -> %s", reply(err))
				break
			}
			checked++
			if len(found) > 0 {
				inAll++
			}
		}
		f.evidence("%s: %d of the %d newest sampled messages also found in All Mail by X-GM-MSGID (window: newest %d UIDs, %d messages in the mailbox)",
			label, inAll, checked, sampleWindow, st.NumMessages)
		f.bound("%s sample is the newest %d messages of a %d-message mailbox, not all of it.", label, checked, st.NumMessages)
		r.rep.sum("merged."+strings.ToLower(label), fmt.Sprintf("%d/%d", inAll, checked))
	}
	check("Sent", r.sent)
	check("Drafts", r.drafts)
	if f.State == StateNotReached {
		f.State = StatePartial
	}
}

// needWrite marks every question the read-only run cannot answer.
func (r *run) needWrite() {
	for _, q := range []int{2, 3, 4, 7, 9} {
		f := r.rep.finding(q)
		f.State = StateNeedsWrite
		f.answer("not answered in a read-only run; rerun with --write --i-own-this-throwaway-account against a throwaway account")
	}
	f6 := r.rep.finding(6)
	f6.State = StatePartial
	f6.answer("MOVE to Trash and back: not answered in a read-only run (needs --write --i-own-this-throwaway-account)")
	f6.bound("Only the name-collision count and the Sent/Drafts-in-All-Mail sample were read.")
	r.rep.sum("move.trash", "needs-write")
	for _, k := range []string{"label_store.bumps_message_modseq", "label_store.bumps_mailbox_highestmodseq", "label_store.creates_label",
		"label_store.listed_as", "label_store.case_normalised", "label_store.slash_hierarchy", "create.reply", "rename.reply",
		"rename.updates_message_labels", "delete.reply", "delete.message_survives", "smtp.from_rewritten", "smtp.received_from"} {
		r.rep.sum(k, "needs-write")
	}
}

func (r *run) q8() {
	f := r.rep.finding(8)
	f.State = StateNotMeasure
	f.answer("consumer download limit: not measured")
	f.bound("The limit cannot be measured safely: finding it means downloading until Gmail suspends IMAP for the account, which is the harm this tool exists to avoid. The figure in ADR-047 (2,500 MB/day, verified for Workspace) stands.")
	r.rep.sum("download_limit", "not measured")
	if r.rep.BytesRead >= 0 {
		f.answer("bytes the probe itself downloaded: %d", r.rep.BytesRead)
		f.evidence("counted at the socket under TLS: includes TLS and IMAP framing, excludes SMTP and the bytes the probe uploaded")
		r.rep.sum("bytes_downloaded", fmt.Sprint(r.rep.BytesRead))
	} else {
		f.answer("bytes the probe itself downloaded: not counted")
		r.rep.sum("bytes_downloaded", "not counted")
	}
}
