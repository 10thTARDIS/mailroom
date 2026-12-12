// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"context"
	"fmt"
	"sort"

	"github.com/emersion/go-imap/v2"
)

// ProbeSession is the session the Gmail probe (mailroom-admin gmail-probe,
// internal/gmailprobe) drives: everything a SyncSession and a
// GmailWriteSession can do, plus the four operations only the probe needs and
// the sync engine must never have — RENAME and DELETE of a mailbox (a Gmail
// label), a LIST with a caller's pattern, and the capability list as the
// server advertised it after authentication.
//
// It is a separate interface, dialled by DialProbe, so that adding these four
// does not widen SyncSession for every fake in the tree and so that "which code
// can rename or delete a label" is one grep.
type ProbeSession interface {
	SyncSession
	GmailWriteSession
	GmailSetSession

	// Capabilities returns the server's capability names, upper-case and
	// sorted, as advertised now (after authentication).
	Capabilities() []string
	// ListPattern issues LIST "" pattern with SPECIAL-USE and no STATUS.
	ListPattern(ctx context.Context, pattern string) ([]Mailbox, error)
	// RenameMailbox issues RENAME. On Gmail that renames a label.
	RenameMailbox(ctx context.Context, from, to string) error
	// DeleteMailbox issues DELETE. On Gmail that deletes a label; the mail
	// that carried it stays in All Mail.
	DeleteMailbox(ctx context.Context, name string) error
}

var _ ProbeSession = (*session)(nil)

// DialProbe is Dial, narrowed to nothing: it opens the same authenticated
// connection and returns it as a ProbeSession.
func DialProbe(ctx context.Context, cfg Config) (ProbeSession, error) {
	s, err := Dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	ps, ok := s.(*session)
	if !ok {
		_ = s.Close()
		return nil, &Error{Kind: ErrorKindProtocol, Op: "dial", Err: fmt.Errorf("sync: unexpected session type %T", s)}
	}
	return ps, nil
}

func (s *session) Capabilities() []string {
	caps := s.client.Caps()
	out := make([]string, 0, len(caps))
	for c := range caps {
		out = append(out, string(c))
	}
	sort.Strings(out)
	return out
}

func (s *session) ListPattern(ctx context.Context, pattern string) ([]Mailbox, error) {
	var mailboxes []Mailbox
	err := s.withContext(ctx, "list", func() error {
		data, err := s.client.List("", pattern, &imap.ListOptions{ReturnSpecialUse: true}).Collect()
		if err != nil {
			return err
		}
		mailboxes = make([]Mailbox, 0, len(data))
		for _, d := range data {
			mailboxes = append(mailboxes, mapListData(d))
		}
		return nil
	})
	return mailboxes, err
}

func (s *session) RenameMailbox(ctx context.Context, from, to string) error {
	return s.withContext(ctx, "rename", func() error {
		return s.client.Rename(from, to, nil).Wait()
	})
}

func (s *session) DeleteMailbox(ctx context.Context, name string) error {
	return s.withContext(ctx, "delete", func() error {
		return s.client.Delete(name).Wait()
	})
}
