// SPDX-License-Identifier: AGPL-3.0-only

package sync_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"mailroom/internal/sync"
	"mailroom/internal/sync/gmailtest"
)

// TestGmailSetCallsRefuseAnotherUIDValidity: the set-wide label calls act only
// under the UIDVALIDITY the caller's UIDs belong to, however the mailbox was
// last selected. Here a write SELECT records 1, the server renumbers the
// mailbox to 7, and a plain read-write Select picks that up: a STORE for UIDs
// of generation 1 must then be refused, not sent.
func TestGmailSetCallsRefuseAnotherUIDValidity(t *testing.T) {
	g := gmailtest.New(t)
	g.StandardMailboxes()
	m := g.Append("[Gmail]/All Mail", &gmailtest.Message{MsgID: 1, Labels: []string{}, Body: []byte("x")})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := sync.Dial(ctx, g.Listen(sync.TLSInsecure))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	set, ok := s.(sync.GmailSetSession)
	if !ok {
		t.Fatal("the session is not a GmailSetSession")
	}
	uids := []sync.UID{sync.UID(m.UID)}
	if _, err := set.FetchGmailLabelsSet(ctx, "[Gmail]/All Mail", 1, uids); err != nil {
		t.Fatalf("fetch under the right UIDVALIDITY: %v", err)
	}
	g.SetUIDValidity("[Gmail]/All Mail", 7)
	if _, err := s.Select(ctx, "[Gmail]/All Mail", sync.SelectOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err = set.StoreGmailLabelsSet(ctx, "[Gmail]/All Mail", 1, uids, true, []string{"Work"})
	if !errors.Is(err, sync.ErrUIDValidityChanged) {
		t.Fatalf("STORE under a stale UIDVALIDITY: err = %v, want ErrUIDValidityChanged", err)
	}
	for _, c := range g.MutatingCommands() {
		t.Errorf("a command reached the server: %q", c)
	}
	// And the generation the Select reported is the one a STORE may use.
	if _, err := set.StoreGmailLabelsSet(ctx, "[Gmail]/All Mail", 7, uids, true, []string{"Work"}); err != nil {
		t.Fatalf("STORE under the UIDVALIDITY the Select reported: %v", err)
	}
}
