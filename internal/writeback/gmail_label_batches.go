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

// GmailLabelBatch is how many messages one STORE names. It is set from the
// gmail-probe's measurement (Q9) of how Gmail answers one STORE over many
// messages.
var GmailLabelBatch = 500

// GmailLabelCopyStore is the store surface for message-by-message label work.
type GmailLabelCopyStore interface {
	GmailLabelCopies(ctx context.Context, accountID ulid.ULID, allMail, name string) ([]store.GmailLabelCopy, error)
	RecordGmailLabelDeltas(ctx context.Context, provenanceIDs []ulid.ULID, add, remove []string) error
}

// GmailBatchWriter is the session surface for it. *imapsync.Writer implements it.
type GmailBatchWriter interface {
	StoreGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []imapsync.UID, add bool, labels []string) (map[imapsync.UID][]string, error)
	FetchGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []imapsync.UID) (map[imapsync.UID][]string, error)
}

// reconcileGmailLabel makes the account's Gmail label name (compared ignoring
// case) sit on exactly the copies whose messages carry a mirrored Mailroom
// label of that name. preferred is the spelling a new add uses when no copy
// carries the label yet. It returns the number of copies changed; an error is
// a retry (deadError a refusal).
func (e *Engine) reconcileGmailLabel(ctx context.Context, in store.Intent, name, preferred string, w IMAPWriter, st *pass) (int, error) {
	cs, ok := e.store.(GmailLabelCopyStore)
	if !ok {
		return 0, fmt.Errorf("gmail: the store cannot list label copies; nothing was written")
	}
	bw, ok := w.(GmailBatchWriter)
	if !ok {
		return 0, fmt.Errorf("gmail: the session cannot write labels in batches; nothing was written")
	}
	all := e.folders.All
	if all == "" {
		return 0, deadError{"gmail: the account lists no All Mail, so its labels cannot be changed message by message"}
	}
	copies, err := cs.GmailLabelCopies(ctx, in.AccountID, all, name)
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
		n, err := e.gmailLabelBatches(ctx, bw, cs, all, adds, true, func(store.GmailLabelCopy) string { return spelling }, st)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	if len(removes) > 0 {
		n, err := e.gmailLabelBatches(ctx, bw, cs, all, removes, false, func(c store.GmailLabelCopy) string { return c.GmailName }, st)
		changed += n
		if err != nil {
			return changed, err
		}
	}
	return changed, nil
}

// gmailLabelBatches writes one label change to copies, grouped by UIDVALIDITY
// and by the label's spelling, GmailLabelBatch UIDs per STORE, and records each
// batch's confirmed copies before the next. It stops at the first batch that
// errors or does not fully confirm, after recording what did.
func (e *Engine) gmailLabelBatches(ctx context.Context, bw GmailBatchWriter, cs GmailLabelCopyStore, mailbox string,
	copies []store.GmailLabelCopy, add bool, labelOf func(store.GmailLabelCopy) string, st *pass) (int, error) {
	type key struct {
		uv    int64
		label string
	}
	groups := map[key][]store.GmailLabelCopy{}
	var order []key
	for _, c := range copies {
		k := key{c.UIDValidity, labelOf(c)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], c)
	}
	size := GmailLabelBatch
	if size < 1 {
		size = 1
	}
	done := 0
	for _, k := range order {
		if k.uv <= 0 || k.uv > int64(^uint32(0)) || k.label == "" {
			return done, fmt.Errorf("gmail: a copy with UIDVALIDITY %d and label %q cannot be written", k.uv, k.label)
		}
		g := groups[k]
		for start := 0; start < len(g); start += size {
			batch := g[start:min(start+size, len(g))]
			uids := make([]imapsync.UID, len(batch))
			for i, c := range batch {
				uids[i] = imapsync.UID(c.UID)
			}
			echoes, err := bw.StoreGmailLabelsSet(ctx, mailbox, uint32(k.uv), uids, add, []string{k.label})
			if err != nil {
				if errors.Is(err, imapsync.ErrUIDValidityChanged) {
					return done, fmt.Errorf("gmail: %w; the next sync re-reads %q", err, mailbox)
				}
				return done, fmt.Errorf("gmail: %s label %q on %d messages: %w", verb(add), k.label, len(uids), err)
			}
			// Confirm: the echo where Gmail sent one, one FETCH for the rest.
			var unechoed []imapsync.UID
			for _, u := range uids {
				if _, ok := echoes[u]; !ok {
					unechoed = append(unechoed, u)
				}
			}
			if len(unechoed) > 0 {
				got, err := bw.FetchGmailLabelsSet(ctx, mailbox, uint32(k.uv), unechoed)
				if err != nil {
					return done, fmt.Errorf("gmail: confirm label %q: %w", k.label, err)
				}
				for u, ls := range got {
					if ls != nil {
						echoes[u] = ls
					}
				}
			}
			var ok []ulid.ULID
			for _, c := range batch {
				ls, read := echoes[imapsync.UID(c.UID)]
				if read && hasFold(ls, k.label) == add {
					ok = append(ok, c.ProvenanceID)
				}
			}
			if len(ok) > 0 {
				a, r := []string{k.label}, []string(nil)
				if !add {
					a, r = nil, []string{k.label}
				}
				if err := cs.RecordGmailLabelDeltas(ctx, ok, a, r); err != nil {
					return done, fmt.Errorf("gmail: record label %q on %d copies: %w", k.label, len(ok), err)
				}
				done += len(ok)
				st.res.LabelCopiesWritten += len(ok)
			}
			if len(ok) < len(batch) {
				return done, fmt.Errorf("gmail: %s label %q: %d of %d messages confirmed; the rest are retried after the next sync",
					verb(add), k.label, len(ok), len(batch))
			}
		}
	}
	return done, nil
}

func verb(add bool) string {
	if add {
		return "add"
	}
	return "remove"
}

func hasFold(list []string, s string) bool {
	for _, l := range list {
		if strings.EqualFold(l, s) {
			return true
		}
	}
	return false
}
