// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"context"
	"fmt"
	"sort"

	"github.com/emersion/go-imap/v2"
)

// GmailSetSession is the Gmail label surface over MANY messages at once: one
// UID STORE or UID FETCH naming a set of UIDs, sent as ranges. It exists for
// label changes that touch every message carrying a label (a label Gmail hides
// from IMAP cannot be renamed or deleted as a folder), where one command per
// message would be a round trip each. The probe measures how Gmail answers it
// before the writeback relies on a batch size.
type GmailSetSession interface {
	// StoreGmailLabelsSet adds (add=true) or removes the labels on every UID
	// in uids with ONE UID STORE (not silent). echoes holds the X-GM-LABELS
	// Gmail echoed per UID; a UID with no echo is one the mailbox no longer
	// holds (or whose echo Gmail left out), so the caller confirms by FETCH.
	//
	// uidValidity, when non-zero, is the UIDVALIDITY the UIDs belong to: if
	// the mailbox's is now another, nothing is sent and the error is
	// ErrUIDValidityChanged (a UID is only a message's name within one
	// UIDVALIDITY; outside it the same number can name another message).
	StoreGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []UID, add bool, labels []string) (echoes map[UID][]string, err error)
	// FetchGmailLabelsSet reads X-GM-LABELS for every UID in uids with ONE UID
	// FETCH. A UID absent from the answer is not in the mailbox; a UID mapped
	// to nil had no X-GM-LABELS reading (never "no labels").
	FetchGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []UID) (map[UID][]string, error)
}

// ErrUIDValidityChanged is the set-wide calls' refusal when the mailbox's
// UIDVALIDITY is not the one the caller's UIDs belong to.
var ErrUIDValidityChanged = fmt.Errorf("sync: the mailbox's UIDVALIDITY changed; its UIDs name other messages now")

func (s *session) checkUIDValidity(mailbox string, want uint32) error {
	if want != 0 && s.writeUIDValidity != want {
		return &Error{Kind: ErrorKindProtocol, Op: "store", Err: fmt.Errorf("%w (%q: %d, expected %d)", ErrUIDValidityChanged, mailbox, s.writeUIDValidity, want)}
	}
	return nil
}

var _ GmailSetSession = (*session)(nil)

// compactUIDs turns uids into the fewest ranges (sorted, duplicates dropped),
// so a set of consecutive UIDs costs a few bytes on the wire, not one number
// each.
func compactUIDs(uids []UID) UIDSet {
	if len(uids) == 0 {
		return nil
	}
	u := append([]UID(nil), uids...)
	sort.Slice(u, func(i, j int) bool { return u[i] < u[j] })
	out := UIDSet{{Start: u[0], Stop: u[0]}}
	for _, x := range u[1:] {
		last := &out[len(out)-1]
		switch x {
		case last.Stop:
		case last.Stop + 1:
			last.Stop = x
		default:
			out = append(out, UIDRange{Start: x, Stop: x})
		}
	}
	return out
}

func (s *session) StoreGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []UID, add bool, labels []string) (map[UID][]string, error) {
	if len(uids) == 0 || len(labels) == 0 {
		return map[UID][]string{}, nil
	}
	if err := validGmailLabels(labels); err != nil {
		return nil, &Error{Kind: ErrorKindProtocol, Op: "store", Err: err}
	}
	op := imap.StoreFlagsDel
	if add {
		op = imap.StoreFlagsAdd
	}
	echoes := map[UID][]string{}
	err := s.withContext(ctx, "store", func() error {
		if err := s.ensureWritableSelect(mailbox); err != nil {
			return err
		}
		if err := s.checkUIDValidity(mailbox, uidValidity); err != nil {
			return err
		}
		msgs, err := s.client.StoreGmailLabels(uidSetToIMAP(compactUIDs(uids)), &imap.StoreGmailLabels{
			Op: op, Labels: labels,
		}, nil).Collect()
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.UID != 0 && m.GmailLabels != nil {
				echoes[UID(m.UID)] = m.GmailLabels
			}
		}
		return nil
	})
	return echoes, err
}

func (s *session) FetchGmailLabelsSet(ctx context.Context, mailbox string, uidValidity uint32, uids []UID) (map[UID][]string, error) {
	out := map[UID][]string{}
	if len(uids) == 0 {
		return out, nil
	}
	err := s.withContext(ctx, "fetch", func() error {
		if err := s.ensureWritableSelect(mailbox); err != nil {
			return err
		}
		if err := s.checkUIDValidity(mailbox, uidValidity); err != nil {
			return err
		}
		msgs, err := s.client.Fetch(uidSetToIMAP(compactUIDs(uids)), &imap.FetchOptions{
			UID: true, GmailLabels: true,
		}).Collect()
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.UID != 0 {
				out[UID(m.UID)] = m.GmailLabels
			}
		}
		return nil
	})
	return out, err
}
