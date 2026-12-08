// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Retry and Dismiss of stuck (dead) writeback intents (#216), and the row-level
// security boundary around them.

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
)

type stuckEnv struct {
	h      *harness
	a, b   fixtureUser
	s      *Store
	aID    ulid.ULID
	acctID ulid.ULID
	msgID  ulid.ULID
}

func newStuckEnv(t *testing.T) stuckEnv {
	t.Helper()
	h := newHarness(t)
	a, b := seedTwoUsers(t, h.super)
	return stuckEnv{h: h, a: a, b: b, s: h.appStore(), aID: mustULID(t, a.ID),
		acctID: mustULID(t, a.AccountID), msgID: mustULID(t, a.MessageID)}
}

// dead seeds a dead intent for user u's message, as the engine leaves one.
func (e stuckEnv) dead(t *testing.T, u fixtureUser, op, payload string) ulid.ULID {
	t.Helper()
	id := NewULID()
	if _, err := e.h.super.Exec(context.Background(), `
		INSERT INTO app.writeback_intents (id, user_id, message_id, account_id, op, payload,
		        idempotency_key, state, attempts, last_error, dead_reason, failed_at)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,'dead',5,'boom','gave up after 5 attempts: boom',
		        now() - interval '70 days')`,
		id.String(), u.ID, u.MessageID, u.AccountID, op, payload, "stuck-"+id.String()); err != nil {
		t.Fatalf("seed dead intent: %v", err)
	}
	return id
}

func intentStateOf(t *testing.T, super *pgxpool.Pool, id ulid.ULID) (state string, attempts int) {
	t.Helper()
	if err := super.QueryRow(context.Background(),
		`SELECT state::text, attempts FROM app.writeback_intents WHERE id = $1`, id.String()).
		Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	return
}

func (e stuckEnv) retry(t *testing.T, user ulid.ULID, acct ulid.ULID, ids []ulid.ULID) []StuckResult {
	t.Helper()
	var res []StuckResult
	if err := e.s.UserTx(context.Background(), user, func(tx *UserTx) error {
		var err error
		res, err = tx.RetryStuckIntents(context.Background(), acct, ids)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return res
}

func (e stuckEnv) dismiss(t *testing.T, user ulid.ULID, acct ulid.ULID, ids []ulid.ULID) []StuckResult {
	t.Helper()
	var res []StuckResult
	if err := e.s.UserTx(context.Background(), user, func(tx *UserTx) error {
		var err error
		res, err = tx.DismissStuckIntents(context.Background(), acct, ids)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return res
}

func (e stuckEnv) deadCount(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.s.UserTx(context.Background(), e.aID, func(tx *UserTx) error {
		d, err := tx.ListDeadIntents(context.Background(), e.acctID)
		n = len(d)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

// A retried intent goes back to pending with its attempts reset and its reason
// cleared, and the next claim picks it up; it leaves the dead list.
func TestRetryStuckIntentRequeues(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)
	if got := e.deadCount(t); got != 1 {
		t.Fatalf("dead before = %d, want 1", got)
	}

	res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id})
	if len(res) != 1 || res[0].Outcome != StuckRequeued {
		t.Fatalf("retry = %+v, want requeued", res)
	}
	state, attempts := intentStateOf(t, e.h.super, id)
	if state != "pending" || attempts != 0 {
		t.Errorf("after retry state=%s attempts=%d, want pending/0", state, attempts)
	}
	if got := e.deadCount(t); got != 0 {
		t.Errorf("dead after retry = %d, want 0", got)
	}
	var claimed []Intent
	if err := e.s.UserTx(context.Background(), e.aID, func(tx *UserTx) error {
		var err error
		claimed, err = tx.ClaimPendingIntents(context.Background(), e.acctID, 10)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	findIntent(t, claimed, id)
}

// A dismissed intent is discarded with who and when, keeps its reason, and
// leaves the dead list (which is what "Needs attention" reads).
func TestDismissStuckIntent(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "move", `{"mailbox":"Archive"}`)
	keep := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)

	res := e.dismiss(t, e.aID, e.acctID, []ulid.ULID{id})
	if len(res) != 1 || res[0].Outcome != StuckDismissed {
		t.Fatalf("dismiss = %+v", res)
	}
	var state, by, reason string
	var atSet bool
	if err := e.h.super.QueryRow(context.Background(), `
		SELECT state::text, COALESCE(discarded_by,''), discarded_at IS NOT NULL, COALESCE(dead_reason,'')
		  FROM app.writeback_intents WHERE id = $1`, id.String()).Scan(&state, &by, &atSet, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "discarded" || by != "user" || !atSet || reason == "" {
		t.Errorf("state=%s by=%q at-set=%v reason=%q, want discarded/user/true/kept", state, by, atSet, reason)
	}
	if got := e.deadCount(t); got != 1 {
		t.Errorf("dead after dismissing one of two = %d, want 1", got)
	}
	// Dismiss all (ids == nil) takes the rest, and an already-dismissed id is notFound.
	if res := e.dismiss(t, e.aID, e.acctID, nil); len(res) != 1 || res[0].ID != keep {
		t.Errorf("dismiss all = %+v, want just %s", res, keep)
	}
	if res := e.dismiss(t, e.aID, e.acctID, []ulid.ULID{id}); res[0].Outcome != StuckNotFound {
		t.Errorf("dismissing it twice = %+v, want notFound", res)
	}
	if got := e.deadCount(t); got != 0 {
		t.Errorf("dead after dismiss all = %d, want 0", got)
	}
}

// A retry whose message is gone from the account is refused, with a reason, and
// the intent stays stuck.
func TestRetryStuckIntentRefusesVanishedMessage(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)
	if _, err := e.h.super.Exec(context.Background(),
		`DELETE FROM app.message_provenance WHERE message_id = $1`, e.a.MessageID); err != nil {
		t.Fatal(err)
	}
	res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id})
	if res[0].Outcome != StuckRefused || !strings.Contains(res[0].Reason, "no longer in this mail account") {
		t.Fatalf("retry = %+v, want refused with the vanished-message reason", res)
	}
	if state, _ := intentStateOf(t, e.h.super, id); state != "dead" {
		t.Errorf("refused intent state = %s, want still dead", state)
	}
}

// A move whose target already holds the message is satisfied: closed, not queued.
func TestRetryStuckMoveAlreadyDone(t *testing.T) {
	e := newStuckEnv(t)
	done := e.dead(t, e.a, "move", `{"mailbox":"INBOX"}`) // the fixture message IS in INBOX
	todo := e.dead(t, e.a, "move", `{"mailbox":"Archive"}`)
	res := e.retry(t, e.aID, e.acctID, []ulid.ULID{done, todo})
	out := map[ulid.ULID]string{}
	for _, r := range res {
		out[r.ID] = r.Outcome
	}
	if out[done] != StuckResolved || out[todo] != StuckRequeued {
		t.Fatalf("outcomes = %v, want %s resolved and %s requeued", out, done, todo)
	}
	var by string
	if err := e.h.super.QueryRow(context.Background(),
		`SELECT state::text || '/' || COALESCE(discarded_by,'') FROM app.writeback_intents WHERE id = $1`,
		done.String()).Scan(&by); err != nil {
		t.Fatal(err)
	}
	if by != "discarded/retry_check" {
		t.Errorf("resolved intent = %s, want discarded/retry_check", by)
	}
}

// Retry must not bypass the writeback switches: a held account's changes stay
// stuck (not queued, not moved into the ingest-only ledger).
func TestRetryStuckHonoursWritebackSwitch(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)
	if _, err := e.h.super.Exec(context.Background(),
		`UPDATE app.accounts SET writeback_enabled = false WHERE id = $1`, e.a.AccountID); err != nil {
		t.Fatal(err)
	}
	res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id})
	if res[0].Outcome != StuckRefused || !strings.Contains(res[0].Reason, "switched off") {
		t.Fatalf("retry on a held account = %+v, want refused", res)
	}
	if state, _ := intentStateOf(t, e.h.super, id); state != "dead" {
		t.Errorf("state = %s, want still dead", state)
	}
	// The instance-wide switch holds too.
	if _, err := e.h.super.Exec(context.Background(),
		`UPDATE app.accounts SET writeback_enabled = true WHERE id = $1`, e.a.AccountID); err != nil {
		t.Fatal(err)
	}
	e.s.SetWritebackDisabled(true)
	defer e.s.SetWritebackDisabled(false)
	if res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id}); res[0].Outcome != StuckRefused {
		t.Errorf("retry with the instance switch off = %+v, want refused", res)
	}
	e.s.SetWritebackDisabled(false)
	if res := e.retry(t, e.aID, e.acctID, []ulid.ULID{id}); res[0].Outcome != StuckRequeued {
		t.Errorf("retry with both switches on = %+v, want requeued (positive control)", res)
	}
}

// Replaying an old delta over a newer change to the same flag would undo it.
func TestRetryStuckRefusesSupersededChange(t *testing.T) {
	e := newStuckEnv(t)
	old := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)
	newer := NewULID()
	if _, err := e.h.super.Exec(context.Background(), `
		INSERT INTO app.writeback_intents (id, user_id, message_id, account_id, op, payload,
		        idempotency_key, state)
		VALUES ($1,$2,$3,$4,'-flag','{"flag":"\\Seen"}'::jsonb,$5,'applied')`,
		newer.String(), e.a.ID, e.a.MessageID, e.a.AccountID, "newer-"+newer.String()); err != nil {
		t.Fatal(err)
	}
	if res := e.retry(t, e.aID, e.acctID, []ulid.ULID{old}); res[0].Outcome != StuckRefused ||
		!strings.Contains(res[0].Reason, "newer change") {
		t.Fatalf("retry = %+v, want refused as superseded", res)
	}
	// A different flag is not superseded (control).
	other := e.dead(t, e.a, "+flag", `{"flag":"\\Flagged"}`)
	if res := e.retry(t, e.aID, e.acctID, []ulid.ULID{other}); res[0].Outcome != StuckRequeued {
		t.Errorf("retry of an unrelated flag = %+v, want requeued", res)
	}
}

// ⚠ THE RLS NEGATIVE TEST. User B names user A's stuck changes (by id, by "all",
// and under A's account id): nothing is seen, retried or dismissed, and A's rows
// are exactly as they were.
func TestStuckChangesAreIsolatedPerUser(t *testing.T) {
	e := newStuckEnv(t)
	id := e.dead(t, e.a, "+flag", `{"flag":"\\Seen"}`)
	bID := mustULID(t, e.b.ID)

	// B cannot list them.
	if err := e.s.UserTx(context.Background(), bID, func(tx *UserTx) error {
		d, err := tx.ListDeadIntents(context.Background(), e.acctID)
		if err != nil {
			return err
		}
		if len(d) != 0 {
			t.Errorf("B lists %d of A's dead intents", len(d))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, ids := range map[string][]ulid.ULID{"by id": {id}, "all": nil} {
		if res := e.retry(t, bID, e.acctID, ids); name == "by id" && (len(res) != 1 || res[0].Outcome != StuckNotFound) {
			t.Errorf("B retry %s = %+v, want notFound", name, res)
		} else if name == "all" && len(res) != 0 {
			t.Errorf("B retry %s = %+v, want nothing", name, res)
		}
		if res := e.dismiss(t, bID, e.acctID, ids); name == "by id" && (len(res) != 1 || res[0].Outcome != StuckNotFound) {
			t.Errorf("B dismiss %s = %+v, want notFound", name, res)
		} else if name == "all" && len(res) != 0 {
			t.Errorf("B dismiss %s = %+v, want nothing", name, res)
		}
	}
	if state, attempts := intentStateOf(t, e.h.super, id); state != "dead" || attempts != 5 {
		t.Errorf("A's intent after B's attempts: state=%s attempts=%d, want dead/5 untouched", state, attempts)
	}
	// Positive control: the same calls as A do act (so the above is isolation,
	// not an inert method).
	if res := e.dismiss(t, e.aID, e.acctID, []ulid.ULID{id}); res[0].Outcome != StuckDismissed {
		t.Errorf("A dismiss = %+v, want dismissed", res)
	}
}
