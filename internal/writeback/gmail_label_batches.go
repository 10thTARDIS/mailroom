// SPDX-License-Identifier: AGPL-3.0-only

package writeback

// A GMAIL LABEL CHANGED MESSAGE BY MESSAGE, IN BATCHES (#37 follow-up).
//
// A label rename or delete is normally ONE command on the label's mailbox
// (gmail_labels.go). Two cases cannot be done that way:
//
//   - A LABEL GMAIL HIDES FROM IMAP ("Show in IMAP" off in Gmail's settings).
//     It is on messages (X-GM-LABELS) and takes a STORE, but it is not a
//     mailbox: LIST leaves it out and RENAME/DELETE answer that no such folder
//     exists. Read as "already done", that answer left the label on every
//     message, and the next sync brought it back.
//   - TWO MAILROOM LABELS THAT DIFFER ONLY IN CASE. Gmail has one label for
//     both. When the person deletes or renames one of them, the one left
//     should decide exactly which messages carry the Gmail label; deleting or
//     renaming the Gmail label would take it from the other's messages too.
//
// In both, the engine makes Gmail's label match Mailroom's: the store lists the
// account's live copies in All Mail where the two differ (GmailLabelCopies),
// and the engine adds the label to the copies that should have it, confirms,
// and only then removes it from those that should not, each as ONE UID STORE
// over a batch of UIDs (sync.GmailSetSession), confirmed by the STORE's echo
// or one FETCH. Each confirmed batch moves those copies' gm_labels baselines
// at once (echo suppression), so a retry after a dropped connection starts
// from what is still different and nothing is done twice.
//
// SAFETY. Only labels are written: no flag, no move, no expunge. A batch is
// sent only for the UIDVALIDITY its UIDs belong to (the session refuses
// otherwise), so a stored UID can be stale but never names another message.
// Adds always come before removes, so a rename never leaves a message with
// neither name.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	imapsync "mailroom/internal/sync"
)

// GmailLabelBatch is how many messages one STORE names. Measured with
// gmail-probe Q9 on a consumer account (one connection, 2026-12): one STORE
// over 10, 100, 500 and 1000 messages took about 0.4, 0.8, 3.4 and 6.8
// seconds, every message confirmed, no refusal and no cap up to 1000. Time
// grows with the count at about 7 ms a message after a fixed cost of a few
// hundred milliseconds per command, so batches larger than this buy little
// and make each command long; smaller ones pay the fixed cost more often.
var GmailLabelBatch = 500

// GmailLabelCopyStore is the store surface for message-by-message label work.
type GmailLabelCopyStore interface {
	GmailLabelCopies(ctx context.Context, accountID ulid.ULID, mailboxes []string, name string) ([]store.GmailLabelCopy, error)
	RecordGmailLabelDeltas(ctx context.Context, provenanceIDs []ulid.ULID, add, remove []string) error
}

// GmailBatchWriter is the session surface for it. *imapsync.Writer implements it.
type GmailBatchWriter interface {
	StoreGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []imapsync.UID, add bool, labels []string) (map[imapsync.UID][]string, error)
	FetchGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []imapsync.UID) (map[imapsync.UID][]string, error)
}

// reconcileGmailLabel makes the account's Gmail label name (compared ignoring
// case) sit on exactly the copies, in All Mail and Spam, whose messages carry a
// mirrored Mailroom label of that name. preferred is the spelling a new add
// uses when no copy carries the label yet. It returns the number of copies
// changed; an error is a retry (deadError a refusal).
func (e *Engine) reconcileGmailLabel(ctx context.Context, in store.Intent, name, preferred string, w IMAPWriter, st *pass) (int, error) {
	cs, ok := e.store.(GmailLabelCopyStore)
	if !ok {
		return 0, fmt.Errorf("gmail: the store cannot list label copies; nothing was written")
	}
	bw, ok := w.(GmailBatchWriter)
	if !ok {
		return 0, fmt.Errorf("gmail: the session cannot write labels in batches; nothing was written")
	}
	if e.folders.All == "" {
		return 0, deadError{"gmail: the account lists no All Mail, so its labels cannot be changed message by message"}
	}
	// A message in Spam is not in All Mail and keeps its labels (only Trash
	// strips them): both are reconciled, or marking it "not spam" later would
	// bring a deleted label back.
	mailboxes := []string{e.folders.All}
	if e.folders.Spam != "" && e.folders.Spam != e.folders.All {
		mailboxes = append(mailboxes, e.folders.Spam)
	}
	copies, err := cs.GmailLabelCopies(ctx, in.AccountID, mailboxes, name)
	if err != nil {
		return 0, err
	}
	// A copy never read has no baseline, so whether it carries the label is
	// asked of Gmail now, in batches; one no longer there is left out.
	copies, err = e.readUnknownGmailLabels(ctx, bw, copies, name)
	if err != nil {
		return 0, err
	}
	// The spelling Gmail already uses wins: one Gmail label, one name.
	spelling := preferred
	for _, c := range copies {
		if c.Has && c.GmailName != "" {
			spelling = c.GmailName
			break
		}
	}
	var adds, removes []store.GmailLabelCopy
	for _, c := range copies {
		if c.Want && !c.Has {
			adds = append(adds, c)
		} else if c.Has && !c.Want {
			removes = append(removes, c)
		}
	}
	changed := 0
	if len(adds) > 0 {
		if g, ok := w.(GmailWriter); ok {
			// Whether a STORE creates a missing label is UNVERIFIED (ADR-047):
			// make sure it exists. A label that exists, hidden or not, answers
			// ALREADYEXISTS, which is what we want.
			if err := g.CreateMailbox(ctx, spelling); err != nil && !imapsync.IsAlreadyExists(err) {
				return changed, fmt.Errorf("gmail: create label %q: %w", spelling, err)
			}
		}
		n, err := e.gmailLabelBatches(ctx, bw, cs, adds, true, func(store.GmailLabelCopy) string { return spelling }, st)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	if len(removes) > 0 {
		n, err := e.gmailLabelBatches(ctx, bw, cs, removes, false, func(c store.GmailLabelCopy) string { return c.GmailName }, st)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// readUnknownGmailLabels settles the never-read copies by one FETCH per batch:
// Has and GmailName from Gmail's reading. Copies Gmail no longer holds, and
// those that already agree with Mailroom, are dropped.
func (e *Engine) readUnknownGmailLabels(ctx context.Context, bw GmailBatchWriter, copies []store.GmailLabelCopy, name string) ([]store.GmailLabelCopy, error) {
	type key struct {
		mailbox string
		uv      int64
	}
	idx := map[key][]int{}
	var order []key
	for i, c := range copies {
		if !c.Unread {
			continue
		}
		k := key{c.Mailbox, c.UIDValidity}
		if _, ok := idx[k]; !ok {
			order = append(order, k)
		}
		idx[k] = append(idx[k], i)
	}
	if len(order) == 0 {
		return copies, nil
	}
	drop := map[int]bool{}
	for _, k := range order {
		if k.uv <= 0 || k.uv > int64(^uint32(0)) {
			return nil, fmt.Errorf("gmail: a copy with UIDVALIDITY %d cannot be read", k.uv)
		}
		is := idx[k]
		for start := 0; start < len(is); start += max(GmailLabelBatch, 1) {
			part := is[start:min(start+max(GmailLabelBatch, 1), len(is))]
			uids := make([]imapsync.UID, len(part))
			for j, i := range part {
				uids[j] = imapsync.UID(copies[i].UID)
			}
			got, err := bw.FetchGmailLabelsSet(ctx, k.mailbox, uint32(k.uv), uids)
			if err != nil {
				return nil, fmt.Errorf("gmail: read labels of never-read copies in %q: %w", k.mailbox, err)
			}
			for _, i := range part {
				ls, there := got[imapsync.UID(copies[i].UID)]
				if !there || ls == nil {
					drop[i] = true // gone, or no reading: the next sync settles it
					continue
				}
				c := &copies[i]
				c.Has, c.GmailName = false, ""
				for _, l := range ls {
					if strings.EqualFold(l, name) {
						c.Has, c.GmailName = true, l
						break
					}
				}
				if c.Has == c.Want {
					drop[i] = true
				}
			}
		}
	}
	out := copies[:0:0]
	for i, c := range copies {
		if !drop[i] {
			out = append(out, c)
		}
	}
	return out, nil
}

// gmailLabelBatches writes one label change to copies, grouped by mailbox,
// UIDVALIDITY and the label's spelling, GmailLabelBatch UIDs per STORE. Each
// batch's confirmed copies are recorded before the next, with the spelling
// GMAIL ECHOED for an add (the baseline is compared byte for byte by the next
// reading). A copy that does not confirm does not stop the others; the call
// fails at the end, after recording everything that did.
func (e *Engine) gmailLabelBatches(ctx context.Context, bw GmailBatchWriter, cs GmailLabelCopyStore,
	copies []store.GmailLabelCopy, add bool, labelOf func(store.GmailLabelCopy) string, st *pass) (int, error) {
	type key struct {
		mailbox string
		uv      int64
		label   string
	}
	groups := map[key][]store.GmailLabelCopy{}
	var order []key
	for _, c := range copies {
		k := key{c.Mailbox, c.UIDValidity, labelOf(c)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], c)
	}
	size := max(GmailLabelBatch, 1)
	done, missed := 0, 0
	var lastLabel string
	for _, k := range order {
		if k.mailbox == "" || k.uv <= 0 || k.uv > int64(^uint32(0)) || k.label == "" {
			return done, fmt.Errorf("gmail: a copy in %q with UIDVALIDITY %d and label %q cannot be written", k.mailbox, k.uv, k.label)
		}
		g := groups[k]
		for start := 0; start < len(g); start += size {
			batch := g[start:min(start+size, len(g))]
			uids := make([]imapsync.UID, len(batch))
			for i, c := range batch {
				uids[i] = imapsync.UID(c.UID)
			}
			echoes, err := bw.StoreGmailLabelsSet(ctx, k.mailbox, uint32(k.uv), uids, add, []string{k.label})
			if err != nil {
				if errors.Is(err, imapsync.ErrUIDValidityChanged) {
					return done, fmt.Errorf("gmail: %w; the next sync re-reads %q", err, k.mailbox)
				}
				return done, fmt.Errorf("gmail: %s label %q on %d messages in %q: %w", verb(add), k.label, len(uids), k.mailbox, err)
			}
			// Confirm: the echo where Gmail sent one, one FETCH for the rest.
			var unechoed []imapsync.UID
			for _, u := range uids {
				if _, ok := echoes[u]; !ok {
					unechoed = append(unechoed, u)
				}
			}
			if len(unechoed) > 0 {
				got, err := bw.FetchGmailLabelsSet(ctx, k.mailbox, uint32(k.uv), unechoed)
				if err != nil {
					return done, fmt.Errorf("gmail: confirm label %q: %w", k.label, err)
				}
				for u, ls := range got {
					if ls != nil {
						echoes[u] = ls
					}
				}
			}
			// Group the confirmed copies by the spelling to record: Gmail's own
			// for an add, any for a removal (removal is compared ignoring case).
			bySpelling := map[string][]ulid.ULID{}
			var spellings []string
			for _, c := range batch {
				ls, read := echoes[imapsync.UID(c.UID)]
				if !read {
					continue
				}
				as, has := foldMatch(ls, k.label)
				if has != add {
					continue
				}
				if !add {
					as = k.label
				}
				if _, ok := bySpelling[as]; !ok {
					spellings = append(spellings, as)
				}
				bySpelling[as] = append(bySpelling[as], c.ProvenanceID)
			}
			confirmed := 0
			for _, sp := range spellings {
				ids := bySpelling[sp]
				a, r := []string{sp}, []string(nil)
				if !add {
					a, r = nil, []string{sp}
				}
				if err := cs.RecordGmailLabelDeltas(ctx, ids, a, r); err != nil {
					return done, fmt.Errorf("gmail: record label %q on %d copies: %w", sp, len(ids), err)
				}
				confirmed += len(ids)
			}
			done += confirmed
			st.res.LabelCopiesWritten += confirmed
			if confirmed < len(batch) {
				missed += len(batch) - confirmed
				lastLabel = k.label
			}
		}
	}
	if missed > 0 {
		return done, fmt.Errorf("gmail: %s label %q: %d messages did not confirm; they are retried after the next sync",
			verb(add), lastLabel, missed)
	}
	return done, nil
}

func verb(add bool) string {
	if add {
		return "add"
	}
	return "remove"
}

// foldMatch returns the element of list equal to s ignoring case, as Gmail
// spells it.
func foldMatch(list []string, s string) (string, bool) {
	for _, l := range list {
		if strings.EqualFold(l, s) {
			return l, true
		}
	}
	return "", false
}

func hasFold(list []string, s string) bool {
	_, ok := foldMatch(list, s)
	return ok
}
