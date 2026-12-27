// SPDX-License-Identifier: AGPL-3.0-only

package writeback

import (
	"context"
	"errors"
	"testing"

	"mailroom/internal/store"
)

// The junk learning folder copy (#414): a UID COPY and nothing else.

// A copy is exactly one UID COPY from where the message is to the learning
// folder: no flag store, no expunge, no move, so the message's own place is
// unchanged.
func TestCopyIntentIsOnlyACopy(t *testing.T) {
	s := newFakeStore()
	tg := liveTarget()
	in := seedIntent(s, store.IntentCopy, mustPayload(t, intentPayload{Mailbox: "learn as spam"}), &tg)
	for _, supportsMove := range []bool{true, false} {
		w := &fakeWriter{supportsMove: supportsMove}
		res, err := NewEngine(s).ApplyPending(context.Background(), in.AccountID, w)
		if err != nil || res.Applied != 1 {
			t.Fatalf("move=%v: res %+v err %v, want 1 applied", supportsMove, res, err)
		}
		if got := w.kinds(); !equalStrings(got, []string{"copy"}) {
			t.Errorf("move=%v: writer calls %v, want only a copy", supportsMove, got)
		}
		if c := w.calls[0]; c.mailbox != tg.IMAPName || c.dest != "learn as spam" || int64(c.uid) != tg.UID {
			t.Errorf("copy call = %+v, want %s uid %d to the learning folder", c, tg.IMAPName, tg.UID)
		}
		// Re-seed for the second server shape.
		s = newFakeStore()
		in = seedIntent(s, store.IntentCopy, mustPayload(t, intentPayload{Mailbox: "learn as spam"}), &tg)
	}
}

// A failed copy retries, then becomes a stuck change (dead, with a reason the
// user reads), like any other writeback.
func TestFailedCopyBecomesAStuckChange(t *testing.T) {
	s := newFakeStore()
	tg := liveTarget()
	in := seedIntent(s, store.IntentCopy, mustPayload(t, intentPayload{Mailbox: "learn as spam"}), &tg)
	w := &fakeWriter{failKinds: map[string]error{"copy": errors.New("folder is read-only")}}
	e := NewEngine(s, WithMaxAttempts(2))
	for pass := 1; pass <= 2; pass++ {
		if _, err := e.ApplyPending(context.Background(), in.AccountID, w); err != nil {
			t.Fatal(err)
		}
	}
	got := s.intents[in.ID]
	if got.State != store.IntentDead || got.DeadReason == "" {
		t.Fatalf("state=%q dead_reason=%q, want a dead (stuck) copy with a reason", got.State, got.DeadReason)
	}
}

// A copy with no destination can never succeed: it dead-letters at once with
// no server call.
func TestCopyWithoutDestinationDeadLetters(t *testing.T) {
	s := newFakeStore()
	tg := liveTarget()
	in := seedIntent(s, store.IntentCopy, mustPayload(t, intentPayload{}), &tg)
	w := &fakeWriter{}
	res, err := NewEngine(s).ApplyPending(context.Background(), in.AccountID, w)
	if err != nil || res.DeadLettered != 1 || len(w.calls) != 0 {
		t.Fatalf("res %+v err %v calls %v, want dead-lettered with no server call", res, err, w.kinds())
	}
}
