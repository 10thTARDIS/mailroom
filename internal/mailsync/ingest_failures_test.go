// SPDX-License-Identifier: AGPL-3.0-only

package mailsync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/ingest"
	"mailroom/internal/store"
	"mailroom/internal/sync"
)

// failLedger models store/ingest_failures.go (#228): one attempt per failure,
// set aside at the limit, cleared on success.
type failLedger struct {
	state    map[int64]string
	attempts map[int64]int
	records  int
}

func newFailLedger() *failLedger {
	return &failLedger{state: map[int64]string{}, attempts: map[int64]int{}}
}

func (s *failLedger) IngestFailureStates(_ context.Context, _, _ ulid.ULID, _, lo, hi int64) (map[int64]string, error) {
	out := map[int64]string{}
	for uid, st := range s.state {
		if uid >= lo && uid <= hi {
			out[uid] = st
		}
	}
	return out, nil
}

func (s *failLedger) RecordIngestFailures(_ context.Context, _, _, _ ulid.ULID, _ int64, failed []store.FailedUID) ([]int64, error) {
	s.records++
	var aside []int64
	for _, f := range failed {
		s.attempts[f.UID]++
		if s.state[f.UID] == "" {
			s.state[f.UID] = store.IngestFailureRetrying
		}
		if s.state[f.UID] == store.IngestFailureRetrying && s.attempts[f.UID] >= store.IngestFailureMaxAttempts {
			s.state[f.UID] = store.IngestFailureSetAside
		}
		if s.state[f.UID] == store.IngestFailureSetAside {
			aside = append(aside, f.UID)
		}
	}
	return aside, nil
}

func (s *failLedger) ClearIngestFailures(_ context.Context, _, _ ulid.ULID, _ int64, uids []int64) error {
	for _, u := range uids {
		delete(s.state, u)
		delete(s.attempts, u)
	}
	return nil
}

// skip drops set-aside and dismissed UIDs from a gap list, as MissingUIDs does.
func (s *failLedger) skip(gaps []int64) []int64 {
	var out []int64
	for _, u := range gaps {
		if st := s.state[u]; st != store.IngestFailureSetAside && st != store.IngestFailureDismissed {
			out = append(out, u)
		}
	}
	return out
}

// failStore is fakeStore plus the ledger.
type failStore struct {
	*fakeStore
	*failLedger
}

func newFailStore() *failStore {
	return &failStore{fakeStore: newFakeStore(), failLedger: newFailLedger()}
}

func (s *failStore) MissingUIDs(ctx context.Context, userID ulid.ULID, obs store.GapObservation) ([]int64, error) {
	gaps, err := s.fakeStore.MissingUIDs(ctx, userID, obs)
	return s.skip(gaps), err
}

// gmailFailStore is the Gmail rig's store plus the ledger.
type gmailFailStore struct {
	*gmailStore
	*failLedger
}

func (s *gmailFailStore) MissingUIDs(ctx context.Context, userID ulid.ULID, obs store.GapObservation) ([]int64, error) {
	gaps, err := s.gmailStore.MissingUIDs(ctx, userID, obs)
	return s.skip(gaps), err
}

// A MESSAGE THAT KEEPS FAILING NO LONGER DRAINS THE GMAIL BUDGET (#228). The
// import reached such a message, failed its whole chunk on every pass and
// re-downloaded the chunk each time, until the history share was gone and the
// import stopped. With the ledger the chunk is ingested around it, the import
// finishes, and the message costs one download per retry until it is set
// aside — then nothing. (TestGmailFailedIngestIsMeteredAndBounded is the
// control: without the ledger the same import stalls at the budget.)
func TestGmailPoisonMessageDoesNotDrainTheBudget(t *testing.T) {
	r := newGmailRig(t, 100000, 0)
	fs := &gmailFailStore{gmailStore: r.st, failLedger: newFailLedger()}
	r.e = New(fs, r.ing, sync.DialRead, WithClock(func() time.Time { return r.clock }), WithFetchChunk(4))
	r.add(10, 100, nil)
	r.primeAllMail()
	r.ing.poison[9] = true

	served := func() int64 { b, _ := r.g.BodyBytesServed(); return b }
	sum := r.pass()
	if got := served(); got != 1000 {
		t.Errorf("first pass downloaded %d bytes, want 1000 (every message once)", got)
	}
	if !sameSet(r.ing.order, 1, 2, 3, 4, 5, 6, 7, 8, 10) || sum.IngestFailed != 1 {
		t.Errorf("first pass imported %v with %d failed; want everything but 9, and 1", r.ing.order, sum.IngestFailed)
	}
	if fl := r.st.floors[r.ing.allMail]; fl != 1 {
		t.Errorf("floor = %d, want 1: the import must finish around the bad message", fl)
	}
	for pass := 2; pass <= 5; pass++ {
		r.clock = r.clock.Add(10 * time.Minute)
		r.pass()
	}
	if fs.state[9] != store.IngestFailureSetAside {
		t.Errorf("uid 9: state %q after %d attempts, want set_aside", fs.state[9], fs.attempts[9])
	}
	if got := served() - 1000; got > int64(store.IngestFailureMaxAttempts-1)*100 {
		t.Errorf("retries downloaded %d bytes, want at most %d (one message per retry)", got, (store.IngestFailureMaxAttempts-1)*100)
	}
}

// UpdateMailboxCursors also moves the stored row, so a second pass starts
// where the first stopped (the base fake only records the call).
func (s *failStore) UpdateMailboxCursors(ctx context.Context, userID, mailboxID ulid.ULID, c MailboxCursors) error {
	if err := s.fakeStore.UpdateMailboxCursors(ctx, userID, mailboxID, c); err != nil {
		return err
	}
	if r := s.rowByID(mailboxID); r != nil {
		r.uidValidity, r.lastSeenUID, r.highestModSeq = c.UIDValidity, c.LastSeenUID, c.HighestModSeq
	}
	return nil
}

func failingInbox(bodies ...string) *fakeSession {
	var msgs []sync.Message
	for i, b := range bodies {
		msgs = append(msgs, msg(sync.UID(i+1), 0, b))
	}
	return &fakeSession{
		mailboxes: []sync.Mailbox{inbox()},
		boxes: map[string]*fakeBox{"INBOX": {
			status: sync.MailboxStatus{UIDValidity: 10, UIDNext: sync.UID(len(bodies) + 1), NumMessages: uint32(len(bodies))},
			msgs:   msgs,
		}},
	}
}

// fetchedUIDs is the UIDs body fetches named since fetch number from, among
// the messages the INBOX fixture holds (an open "N:*" past the last one
// delivers nothing).
func fetchedUIDs(sess *fakeSession, from int) map[int64]bool {
	held := map[int64]bool{}
	for _, m := range sess.boxes["INBOX"].msgs {
		held[int64(m.UID)] = true
	}
	out := map[int64]bool{}
	for _, f := range sess.fetches[from:] {
		if !f.items.BodyFull {
			continue
		}
		for _, r := range f.uids {
			stop := r.Stop
			if stop == 0 {
				stop = 20 // the fixtures hold far fewer
			}
			for u := r.Start; u <= stop; u++ {
				if held[int64(u)] {
					out[int64(u)] = true
				}
			}
		}
	}
	return out
}

// ONE BAD MESSAGE IS STEPPED OVER (#228): the rest of the fetch is ingested,
// the cursor moves past it, it is recorded as one attempt, and the pass
// reports no mailbox error.
func TestIngestFailureIsSteppedOver(t *testing.T) {
	sess := failingInbox("a", "b", "bad", "d")
	st, ing := newFailStore(), newFakeIngester()
	ing.failBodies = map[string]bool{"bad": true}
	ing.st = st.fakeStore
	e := New(st, ing, factoryFor(sess))

	sum, err := e.SyncAccount(context.Background(), testReq())
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Errors) != 0 {
		t.Fatalf("a bad message failed the mailbox: %v", sum.Errors)
	}
	if sum.MessagesIngested != 3 || sum.IngestFailed != 1 {
		t.Errorf("ingested %d, failed %d; want 3 and 1", sum.MessagesIngested, sum.IngestFailed)
	}
	if c := st.cursorCalls[st.rows["INBOX"].id]; c.LastSeenUID != 4 {
		t.Errorf("cursor = %d, want 4 (past the bad message)", c.LastSeenUID)
	}
	if st.state[3] != store.IngestFailureRetrying || st.attempts[3] != 1 {
		t.Errorf("uid 3: state %q attempts %d, want retrying, 1", st.state[3], st.attempts[3])
	}
}

// IT IS RETRIED ALONE, THEN SET ASIDE: each later pass's gap check fetches
// just that message; the third failure sets it aside, and after that nothing
// asks for it.
func TestIngestFailureRetriedAloneThenSetAside(t *testing.T) {
	sess := failingInbox("a", "b", "bad", "d")
	st, ing := newFailStore(), newFakeIngester()
	ing.failBodies = map[string]bool{"bad": true}
	ing.st = st.fakeStore
	e := New(st, ing, factoryFor(sess))
	ctx := context.Background()

	if _, err := e.SyncAccount(ctx, testReq()); err != nil {
		t.Fatal(err)
	}
	for pass := 2; pass <= 3; pass++ {
		before := len(sess.fetches)
		sum, err := e.SyncAccount(ctx, testReq())
		if err != nil {
			t.Fatal(err)
		}
		got := fetchedUIDs(sess, before)
		if len(got) != 1 || !got[3] {
			t.Errorf("pass %d fetched bodies %v, want only uid 3", pass, got)
		}
		if sum.IngestFailed != 1 {
			t.Errorf("pass %d: IngestFailed = %d", pass, sum.IngestFailed)
		}
	}
	if st.state[3] != store.IngestFailureSetAside {
		t.Fatalf("after three failures: state %q attempts %d, want set_aside", st.state[3], st.attempts[3])
	}
	before := len(sess.fetches)
	if _, err := e.SyncAccount(ctx, testReq()); err != nil {
		t.Fatal(err)
	}
	if got := fetchedUIDs(sess, before); len(got) != 0 {
		t.Errorf("a set-aside message was fetched again: %v", got)
	}
}

// A message that ingests on retry is forgotten.
func TestIngestFailureClearedWhenTheRetrySucceeds(t *testing.T) {
	sess := failingInbox("a", "bad", "c")
	st, ing := newFailStore(), newFakeIngester()
	ing.failBodies = map[string]bool{"bad": true}
	ing.st = st.fakeStore
	e := New(st, ing, factoryFor(sess))
	ctx := context.Background()
	if _, err := e.SyncAccount(ctx, testReq()); err != nil {
		t.Fatal(err)
	}
	ing.failBodies = nil // the fix shipped
	sum, err := e.SyncAccount(ctx, testReq())
	if err != nil {
		t.Fatal(err)
	}
	if _, still := st.state[2]; still || sum.MessagesIngested != 1 {
		t.Errorf("after a good retry: state %q, ingested %d; want no row and 1", st.state[2], sum.MessagesIngested)
	}
}

// MOST OF A FETCH FAILING IS A BROKEN COMPONENT, NOT BAD MAIL: the fetch
// fails as before, nothing is recorded, and the cursor does not move.
func TestIngestFailuresSystemicSetNothingAside(t *testing.T) {
	sess := failingInbox("a", "b", "c", "d", "e", "f")
	st, ing := newFailStore(), newFakeIngester()
	ing.failBodies = map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true, "f": true}
	ing.st = st.fakeStore
	e := New(st, ing, factoryFor(sess))
	sum, err := e.SyncAccount(context.Background(), testReq())
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Errors) == 0 {
		t.Error("a fetch where everything failed reported no error")
	}
	if st.records != 0 || len(st.state) != 0 {
		t.Errorf("a systemic failure recorded %d batches, %d messages; want none", st.records, len(st.state))
	}
	if c, ok := st.cursorCalls[st.rows["INBOX"].id]; ok && c.LastSeenUID != 0 {
		t.Errorf("cursor moved to %d on a systemic failure", c.LastSeenUID)
	}
}

// The scanner being unreachable is an outage: nothing is recorded.
func TestScannerOutageIsNotAnIngestFailure(t *testing.T) {
	sess := failingInbox("a", "b")
	st, ing := newFailStore(), newFakeIngester()
	ing.err = ingest.ErrScannerUnavailable
	ing.st = st.fakeStore
	sum, err := New(st, ing, factoryFor(sess)).SyncAccount(context.Background(), testReq())
	if err == nil && len(sum.Errors) == 0 {
		t.Error("a scanner outage reported nothing")
	}
	if st.records != 0 || len(st.state) != 0 {
		t.Errorf("a scanner outage recorded %d messages as failed; want none", len(st.state))
	}
}

// Control: a store without the ledger keeps the old rule.
func TestWithoutTheLedgerTheFirstFailureFailsTheFetch(t *testing.T) {
	sess := failingInbox("a", "bad", "c")
	st, ing := newFakeStore(), newFakeIngester()
	ing.failBodies = map[string]bool{"bad": true}
	sum, err := newEngine(sess, st, ing).SyncAccount(context.Background(), testReq())
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Errors) == 0 {
		t.Error("without the ledger a failed ingest must fail the mailbox")
	}

}

// THE QUOTA PAUSE AND ANY UNCLASSIFIED ERROR ARE OUTAGES (#228 review): only
// PostgreSQL refusing the row's data is a per-message failure. Neither records
// anything nor moves the cursor; set-aside would otherwise swallow every
// arriving message while the account is over quota.
func TestOnlyDataErrorsAreSteppedOver(t *testing.T) {
	for name, cause := range map[string]error{
		"quota":        &ingest.QuotaExhaustedError{},
		"unclassified": errors.New("blob store: connection refused"),
	} {
		t.Run(name, func(t *testing.T) {
			sess := failingInbox("a", "b")
			st, ing := newFailStore(), newFakeIngester()
			ing.err = cause
			ing.st = st.fakeStore
			sum, err := New(st, ing, factoryFor(sess)).SyncAccount(context.Background(), testReq())
			if err == nil && len(sum.Errors) == 0 {
				t.Error("an outage reported nothing")
			}
			if st.records != 0 || len(st.state) != 0 {
				t.Errorf("an outage recorded %d messages as failed", len(st.state))
			}
			if c, ok := st.cursorCalls[st.rows["INBOX"].id]; ok && c.LastSeenUID != 0 {
				t.Errorf("cursor moved to %d on an outage", c.LastSeenUID)
			}
		})
	}
}

// A GMAIL FETCH THAT DIES AFTER STEPPING OVER A MESSAGE DOES NOT MOVE THE
// CURSOR PAST IT (#228 review): the stepped-over message was not recorded
// (the command did not finish), so the cursor must stay below it.
func TestGmailFailedFetchKeepsTheCursorBelowASteppedOverMessage(t *testing.T) {
	r := newGmailRig(t, 100000, 0)
	fs := &gmailFailStore{gmailStore: r.st, failLedger: newFailLedger()}
	r.e = New(fs, r.ing, sync.DialRead, WithClock(func() time.Time { return r.clock }), WithFetchChunk(10))
	r.add(2, 100, nil)
	r.primeAllMail()
	r.pass()           // the first two arrive; the cursor is at 2
	r.add(4, 100, nil) // uids 3-6
	r.ing.poison[3] = true
	r.ing.outage[5] = true
	_, _ = r.passErr()
	row := r.st.rows[allMail]
	if row.lastSeenUID > 2 {
		t.Errorf("cursor = %d after a failed fetch that stepped over uid 3, want 2", row.lastSeenUID)
	}
	if len(fs.state) != 0 {
		t.Errorf("a failed fetch recorded %v", fs.state)
	}
}
