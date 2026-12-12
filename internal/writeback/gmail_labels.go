// SPDX-License-Identifier: AGPL-3.0-only

package writeback

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	imapsync "mailroom/internal/sync"
)

// GMAIL LABEL RENAME AND DELETE (#37, ADR-047 sections 3, 8 and 9).
//
//	intent          what Gmail gets
//	--------------- ------------------------------------------------------------
//	label-rename    LIST (children check), then ONE RENAME "from" "to"
//	label-delete    LIST (children check), then ONE DELETE "name"
//
// Gmail updates every message that carries the label at once on RENAME, and
// DELETE removes the label from its messages and NEVER deletes a message
// (verified live, section 8): neither is per-message work, and neither sends
// EXPUNGE, SELECT, STORE or MOVE. That is asserted on the wire in
// gmail_labels_test.go.
//
// THE RULES THAT MAKE IT SAFE:
//
//   - ONLY A USER LABEL. The name must be a valid user label, must not be a
//     Gmail system name (Inbox, Trash, All Mail ... in any case), must not sit
//     under [Gmail]/ or [Google Mail]/, and must not be a mailbox the account
//     lists with a special use. Anything else is dead-lettered before a
//     command is sent. A system label DELETE is the one thing here that could
//     harm more than the label, so the check is both on the name and on what
//     Gmail lists.
//   - NO NESTED LABELS ARE SWEPT ALONG. RFC 3501 moves a mailbox's inferiors
//     with it on RENAME, and what DELETE does to them is not measured. If
//     Gmail lists a label under "name/", the intent is dead-lettered with
//     that reason instead of acting on labels the person did not name.
//   - TWO MAILROOM LABELS THAT DIFFER ONLY IN CASE ARE ONE GMAIL LABEL
//     (Gmail's names are case-insensitive). Rather than merge them, which
//     would let removing one strip the other from Gmail, no write is made for
//     either (see gmailNameCollision), and this applies to message label
//     writes as well as to rename and delete.
//   - ALREADY DONE IS DONE. RENAME or DELETE of a label Gmail does not have
//     answers NONEXISTENT, which is success: the label is already gone (or was
//     never created, because no message carried it). A RENAME onto a name Gmail
//     already has answers ALREADYEXISTS and is dead-lettered: merging labels is
//     not something Mailroom decides.
//   - A "/" IN A NAME is Gmail's hierarchy, and is written as it is: Gmail's
//     own nested labels arrive in Mailroom with their slashes, and refusing
//     them would stop writing the person's existing labels back. The cost is
//     the nesting rule above and that a new label "a/b" in Mailroom is a
//     nested label "b" under "a" in Gmail.
//   - AFTER THE COMMAND, the copies' gm_labels baselines move with it (echo
//     suppression), so the next reading of Gmail does not report Mailroom's
//     own rename or delete as a label change made in Gmail.

// GmailLabelWriter is the label-as-mailbox surface the engine needs on top of
// GmailWriter. *imapsync.Writer implements it.
type GmailLabelWriter interface {
	// ListLabels returns every mailbox Gmail shows over IMAP.
	ListLabels(ctx context.Context) ([]imapsync.Mailbox, error)
	// RenameLabel issues RENAME.
	RenameLabel(ctx context.Context, from, to string) error
	// DeleteLabel issues DELETE.
	DeleteLabel(ctx context.Context, name string) error
}

// GmailLabelStore is the store surface the label operations and the case
// rule need. It is separate from IntentStore so a store without it still
// satisfies the engine; the engine then fails closed (nothing is written).
type GmailLabelStore interface {
	// LabelNameFoldCount counts the user's labels with a keyword atom whose
	// name equals name ignoring case.
	LabelNameFoldCount(ctx context.Context, name string) (int, error)
	// GmailLabelNameNow resolves the name a queued label write must use now,
	// following later label renames and deletes on the account that already
	// reached Gmail; gone means the label no longer exists.
	GmailLabelNameNow(ctx context.Context, accountID, after ulid.ULID, atom, carried string) (name string, gone bool, err error)
	// GmailLabelRenameSuperseded reports whether a later rename or delete of
	// the rename's target name has already been applied on the account.
	GmailLabelRenameSuperseded(ctx context.Context, accountID, after ulid.ULID, to string) (bool, error)
	// RecordGmailLabelRenamed and RecordGmailLabelDeleted move the account's
	// copies' gm_labels baselines after a confirmed RENAME or DELETE.
	RecordGmailLabelRenamed(ctx context.Context, accountID ulid.ULID, from, to string) error
	RecordGmailLabelDeleted(ctx context.Context, accountID ulid.ULID, name string) error
}

// gmailNameCollision reports whether the Mailroom label name shares its Gmail
// label with ANOTHER Mailroom label (same name ignoring case), and so must not
// be written. wantAtMost is how many Mailroom labels of that name are expected
// to exist (1 for a name in use, 0 for a name that is gone). The count is
// cached for the pass.
func (e *Engine) gmailNameCollision(ctx context.Context, name string, wantAtMost int, st *pass) (bool, error) {
	ls, ok := e.store.(GmailLabelStore)
	if !ok {
		return false, fmt.Errorf("gmail: the store cannot check label names; nothing was written")
	}
	key := labelKey(name)
	n, cached := st.foldCounts[key]
	if !cached {
		var err error
		if n, err = ls.LabelNameFoldCount(ctx, name); err != nil {
			return false, fmt.Errorf("gmail: check label name %q: %w", name, err)
		}
		if st.foldCounts == nil {
			st.foldCounts = map[string]int{}
		}
		st.foldCounts[key] = n
	}
	return n > wantAtMost, nil
}

func collisionReason(name string) string {
	return fmt.Sprintf("gmail: the label %q differs only in capitalisation from another of your labels, and Gmail treats them as one label; nothing was written for either. Rename one of them in Mailroom", name)
}

// gmailLabelRefusal says why a label name may not be renamed or deleted on
// Gmail, or "" when it may. It is the guard in front of every RENAME and
// DELETE.
func (e *Engine) gmailLabelRefusal(name string) string {
	switch {
	case name == "":
		return "the label has no name"
	case strings.HasPrefix(name, `\`) || !imapsync.ValidGmailLabel(name):
		return fmt.Sprintf("%q cannot be a Gmail user label", name)
	case gmailReservedLabelName(name):
		return fmt.Sprintf("%q is the name of a Gmail system folder; Mailroom never renames or deletes those", name)
	case strings.ContainsAny(name, "*%"):
		return fmt.Sprintf("%q contains a wildcard character, which Mailroom will not send in a mailbox command", name)
	}
	if e.gmailKindOf(name) != gmailLabel {
		return fmt.Sprintf("%q is not a user label on this account; Mailroom never renames or deletes anything else", name)
	}
	return ""
}

// gmailLabelListed finds name in a LIST ignoring case.
func gmailLabelListed(list []imapsync.Mailbox, name string) (imapsync.Mailbox, bool) {
	for _, m := range list {
		if strings.EqualFold(m.Name, name) {
			return m, true
		}
	}
	return imapsync.Mailbox{}, false
}

// gmailSpecialUse reports whether a LIST entry carries a SPECIAL-USE role.
func gmailSpecialUse(m imapsync.Mailbox) bool {
	for _, a := range m.Attrs {
		switch strings.ToLower(string(a)) {
		case `\all`, `\archive`, `\drafts`, `\flagged`, `\junk`, `\sent`, `\trash`, `\important`:
			return true
		}
	}
	return false
}

// gmailHasChildren reports whether the LIST shows a label nested under name.
func gmailHasChildren(list []imapsync.Mailbox, name string) (string, bool) {
	prefix := strings.ToLower(name) + "/"
	for _, m := range list {
		if strings.HasPrefix(strings.ToLower(m.Name), prefix) {
			return m.Name, true
		}
	}
	return "", false
}

// applyGmailLabelOp applies a label-rename or label-delete intent.
func (e *Engine) applyGmailLabelOp(ctx context.Context, in store.Intent, p intentPayload, w IMAPWriter, st *pass) error {
	if !e.gmail {
		return e.deadLetter(ctx, in, st, "", fmt.Sprintf("op %q is written to Gmail accounts only", in.Op))
	}
	lw, ok := w.(GmailLabelWriter)
	if !ok {
		return e.failTransient(ctx, in, st, fmt.Errorf("gmail: the session cannot rename or delete labels; nothing was written"))
	}
	ls, ok := e.store.(GmailLabelStore)
	if !ok {
		return e.failTransient(ctx, in, st, fmt.Errorf("gmail: the store cannot record label changes; nothing was written"))
	}
	if in.Op == store.IntentRenameLabel {
		return e.applyGmailRename(ctx, in, p, w, lw, ls, st)
	}
	return e.applyGmailDelete(ctx, in, p, w, lw, ls, st)
}

// listForLabelOp LISTs the account once per pass and checks that name is not
// a role-bearing mailbox. refusal is a dead-letter reason, err a retry.
func (e *Engine) listForLabelOp(ctx context.Context, lw GmailLabelWriter, name string, st *pass) (list []imapsync.Mailbox, refusal string, err error) {
	if st.gmailList == nil {
		l, lerr := lw.ListLabels(ctx)
		if lerr != nil {
			return nil, "", fmt.Errorf("gmail: list labels: %w", lerr)
		}
		st.gmailList = l
	}
	list = st.gmailList
	if m, ok := gmailLabelListed(list, name); ok && gmailSpecialUse(m) {
		return list, fmt.Sprintf("%q is a Gmail system mailbox (it carries a special use); Mailroom never renames or deletes those", name), nil
	}
	if child, has := gmailHasChildren(list, name); has {
		return list, fmt.Sprintf("the Gmail label %q has nested labels (such as %q); renaming or deleting it in Gmail would also affect them, so Mailroom leaves it for you to do in Gmail", name, child), nil
	}
	return list, "", nil
}

func (e *Engine) applyGmailRename(ctx context.Context, in store.Intent, p intentPayload, w IMAPWriter, lw GmailLabelWriter, ls GmailLabelStore, st *pass) error {
	from, to := p.LabelFrom, p.LabelTo
	for _, n := range []string{from, to} {
		if r := e.gmailLabelRefusal(n); r != "" {
			return e.deadLetter(ctx, in, st, "", "gmail: label rename refused: "+r)
		}
	}
	if from == to {
		return e.markApplied(ctx, in, st)
	}
	// A RENAME OVERTAKEN BY A LATER ONE IS NOT REPLAYED. A dead A to B
	// retried after B to C reached Gmail would leave Gmail at B while
	// Mailroom says C.
	if sup, err := ls.GmailLabelRenameSuperseded(ctx, in.AccountID, in.ID, to); err != nil {
		return e.failTransient(ctx, in, st, err)
	} else if sup {
		return e.deadLetter(ctx, in, st, "", fmt.Sprintf(
			"gmail: the label was renamed or deleted again after %q, and that later change already reached Gmail; this older rename was not replayed", to))
	}
	// A name that is in use must belong to ONE Mailroom label: to may be held
	// by the label this rename is for, and from must not be held by another.
	checks := []struct {
		name string
		max  int
	}{{to, 1}}
	if !strings.EqualFold(from, to) {
		// A rename that only changes capitalisation has the same name on both
		// sides, held by the one label.
		checks = append(checks, struct {
			name string
			max  int
		}{from, 0})
	}
	// The NEW name must not be shared with another Mailroom label: that would
	// make a new pair. The OLD name still held by another (a pair the person
	// is resolving by renaming one of them) is done message by message below.
	fromShared := false
	for _, c := range checks {
		coll, err := e.gmailNameCollision(ctx, c.name, c.max, st)
		if err != nil {
			return e.failTransient(ctx, in, st, err)
		}
		if coll && c.name == to {
			return e.deadLetter(ctx, in, st, "", collisionReason(c.name))
		}
		fromShared = fromShared || coll
	}
	list, refusal, err := e.listForLabelOp(ctx, lw, from, st)
	if err != nil {
		return e.failTransient(ctx, in, st, err)
	}
	if refusal != "" {
		return e.deadLetter(ctx, in, st, "", "gmail: label rename refused: "+refusal)
	}
	if _, listed := gmailLabelListed(list, from); fromShared || !listed {
		// Hidden from IMAP, or shared with another capitalisation: the new
		// name goes onto the renamed label's messages first, then the old
		// one comes off the messages no remaining label wants.
		for _, n := range []string{to, from} {
			if _, err := e.reconcileGmailLabel(ctx, in, n, n, w, st); err != nil {
				var dead deadError
				if errors.As(err, &dead) {
					return e.deadLetter(ctx, in, st, "", dead.reason)
				}
				return e.failTransient(ctx, in, st, err)
			}
		}
		return e.markApplied(ctx, in, st)
	}
	switch err := lw.RenameLabel(ctx, from, to); {
	case err == nil:
		st.gmailList = nil // the account's labels changed
		if err := ls.RecordGmailLabelRenamed(ctx, in.AccountID, from, to); err != nil {
			return e.failTransient(ctx, in, st, fmt.Errorf("gmail: record the rename: %w", err))
		}
	case imapsync.IsNonExistent(err):
		// Gmail has no label of that name: nothing to rename, and the new
		// name is created by the first message written under it.
	case imapsync.IsAlreadyExists(err):
		return e.deadLetter(ctx, in, st, err.Error(), fmt.Sprintf(
			"gmail: Gmail already has a label named %q, so %q was not renamed to it; Mailroom does not merge labels. Rename or delete one of them in Gmail", to, from))
	default:
		return e.failTransient(ctx, in, st, fmt.Errorf("gmail: rename label %q to %q: %w", from, to, err))
	}
	return e.markApplied(ctx, in, st)
}

func (e *Engine) applyGmailDelete(ctx context.Context, in store.Intent, p intentPayload, w IMAPWriter, lw GmailLabelWriter, ls GmailLabelStore, st *pass) error {
	name := p.Label
	if r := e.gmailLabelRefusal(name); r != "" {
		return e.deadLetter(ctx, in, st, "", "gmail: label delete refused: "+r)
	}
	// The label is gone from Mailroom. A Mailroom label of this name that
	// remains (another capitalisation) is now the ONE label behind the Gmail
	// label: deleting the Gmail label would take it from that label's
	// messages too, so the Gmail label is made to match it message by message.
	coll, err := e.gmailNameCollision(ctx, name, 0, st)
	if err != nil {
		return e.failTransient(ctx, in, st, err)
	}
	list, refusal, err := e.listForLabelOp(ctx, lw, name, st)
	if err != nil {
		return e.failTransient(ctx, in, st, err)
	}
	if refusal != "" {
		return e.deadLetter(ctx, in, st, "", "gmail: label delete refused: "+refusal)
	}
	if _, listed := gmailLabelListed(list, name); coll || !listed {
		// A survivor of another capitalisation, or a label Gmail hides from
		// IMAP (or that no longer exists): message by message. With nothing
		// left to change, it was already done.
		if _, err := e.reconcileGmailLabel(ctx, in, name, name, w, st); err != nil {
			var dead deadError
			if errors.As(err, &dead) {
				return e.deadLetter(ctx, in, st, "", dead.reason)
			}
			return e.failTransient(ctx, in, st, err)
		}
		return e.markApplied(ctx, in, st)
	}
	switch err := lw.DeleteLabel(ctx, name); {
	case err == nil:
		st.gmailList = nil
	case imapsync.IsNonExistent(err):
		// Already gone on Gmail: the wanted end state.
	default:
		return e.failTransient(ctx, in, st, fmt.Errorf("gmail: delete label %q: %w", name, err))
	}
	if err := ls.RecordGmailLabelDeleted(ctx, in.AccountID, name); err != nil {
		return e.failTransient(ctx, in, st, fmt.Errorf("gmail: record the delete: %w", err))
	}
	return e.markApplied(ctx, in, st)
}
