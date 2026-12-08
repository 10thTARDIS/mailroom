// SPDX-License-Identifier: AGPL-3.0-only

package sync_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

// A refused SELECT leaves the connection with nothing selected. The session used
// to remember the PREVIOUS write selection, so the next write to that mailbox
// skipped its SELECT and sent STORE/MOVE into the unselected state, which the
// server answered `BAD [CLIENTBUG] This command is only valid in the selected
// state`. After a failed SELECT no STORE, MOVE or COPY may follow on that
// connection until a SELECT succeeds.
//
// NEGATIVE CONTROL: remove `s.writeSelected = ""` from ensureWritableSelect and
// the last write is sent without its SELECT and fails.
func TestFailedSelectSendsNoWriteOnThatConnection(t *testing.T) {
	g := gmailtest.New(t)
	g.AddMailbox(&gmailtest.Mailbox{Name: "INBOX"})
	g.AddMailbox(&gmailtest.Mailbox{Name: "Broken"})
	g.AddMailbox(&gmailtest.Mailbox{Name: "Archive"})
	g.Append("INBOX", &gmailtest.Message{MsgID: 1, Body: []byte("Subject: x\r\n\r\nbody\r\n")})
	g.RefuseSelect = "Broken"

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := sync.Dial(ctx, g.Listen(sync.TLSInsecure))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = sess.Close() }()

	if err := sess.StoreFlags(ctx, "INBOX", 1, []sync.Flag{`\Seen`}, nil); err != nil {
		t.Fatalf("first store: %v", err)
	}
	g.ResetCounters()
	before := len(g.Commands())

	err = sess.StoreFlags(ctx, "Broken", 1, []sync.Flag{`\Seen`}, nil)
	if err == nil || !sync.IsSelectFailure(err) {
		t.Fatalf("store on a refused mailbox: err = %v, want a select failure", err)
	}
	// The write that follows targets the mailbox that WAS selected before.
	if err := sess.Move(ctx, "INBOX", sync.UIDSetNum(1), "Archive"); err != nil {
		t.Fatalf("move after the refusal: %v (a stale selection sent it into the unselected state)", err)
	}

	cmds := g.Commands()[before:]
	selected := false
	for _, c := range cmds {
		u := strings.ToUpper(c)
		switch {
		case strings.HasPrefix(u, "SELECT"):
			selected = !strings.Contains(u, "BROKEN")
		case strings.Contains(u, "STORE") || strings.Contains(u, "MOVE") || strings.Contains(u, "COPY"):
			if !selected {
				t.Errorf("%q was sent with no mailbox selected; commands: %q", c, cmds)
			}
		}
	}
}
