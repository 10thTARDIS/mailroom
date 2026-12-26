// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package webhook

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// fakeReceiver answers with result and remembers what it was sent.
type fakeReceiver struct {
	mu     sync.Mutex
	got    []Request
	result Result
	err    error
	during func(ctx context.Context)
}

func (r *fakeReceiver) Send(ctx context.Context, q Request) (Result, error) {
	r.mu.Lock()
	r.got = append(r.got, q)
	r.mu.Unlock()
	if r.during != nil {
		r.during(ctx)
	}
	return r.result, r.err
}

// said is one request, read.
type said struct {
	ID   string
	Type string `json:"type"`
	Time string `json:"timestamp"`
	Data struct {
		EmailIDs []string `json:"emailIds"`
		Emails   []struct {
			ID         string            `json:"id"`
			From       map[string]string `json:"from"`
			Subject    string            `json:"subject"`
			ReceivedAt string            `json:"receivedAt"`
		} `json:"emails"`
	} `json:"data"`
}

func (r *fakeReceiver) take(t *testing.T) []said {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []said
	for _, q := range r.got {
		s := said{ID: q.ID}
		if err := json.Unmarshal(q.Body, &s); err != nil {
			t.Fatalf("body %s: %v", q.Body, err)
		}
		out = append(out, s)
	}
	r.got = nil
	return out
}

type fixture struct {
	t       *testing.T
	super   *pgxpool.Pool
	st      *store.Store
	d       *Dispatcher
	rec     *fakeReceiver
	user    ulid.ULID
	account ulid.ULID
	inbox   ulid.ULID
	key     ulid.ULID
	hook    ulid.ULID
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	superURL, appURL := os.Getenv("MAILROOM_TEST_SUPER_URL"), os.Getenv("MAILROOM_TEST_APP_URL")
	if superURL == "" || appURL == "" {
		t.Skip("integration database not configured")
	}
	ctx := context.Background()
	super, err := pgxpool.New(ctx, superURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(super.Close)
	st, err := store.Open(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	f := &fixture{t: t, super: super, st: st, rec: &fakeReceiver{result: Result{Status: 200}}, user: ulid.Make(),
		account: ulid.Make(), inbox: ulid.Make(), now: time.Now()}
	f.exec(`INSERT INTO app.users (id, oidc_subject, email) VALUES ($1, $2, $3)`, f.user.String(), "sub-"+f.user.String(), f.user.String()+"@example.com")
	f.addAccount(f.account, f.inbox)
	f.d = f.dispatcher()
	f.tx(func(tx *store.UserTx) error {
		k, err := tx.CreateAPIKey(ctx, store.NewAPIKey{Name: "key", TokenHash: sha256.Sum256([]byte(f.user.String())), Scopes: []string{"mail:read"}, RatePerMin: 60, DailyBudget: 500})
		f.key = k.ID
		return err
	})
	f.hook = f.addHook("hook", store.WebhookEvents, false)
	return f
}

func (f *fixture) dispatcher() *Dispatcher {
	d := newDispatcher(f.st, Sealer{Keys: fixedKey{}}, f.rec, slog.New(slog.DiscardHandler))
	d.later = func(d time.Duration) time.Duration { return d }
	return d
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.super.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("exec: %v", err)
	}
}

func (f *fixture) tx(fn func(tx *store.UserTx) error) {
	f.t.Helper()
	if err := f.st.UserTx(context.Background(), f.user, fn); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) addAccount(account, mailbox ulid.ULID) {
	f.exec(`INSERT INTO app.accounts (id, user_id, name, imap_host, smtp_host, credentials_ct, credentials_dek)
		VALUES ($1, $2, $3, 'imap.example.com', 'smtp.example.com', '\x00', $4)`, account.String(), f.user.String(), account.String(), ulid.Make().String())
	f.exec(`INSERT INTO app.mailboxes (id, user_id, account_id, display_name, imap_name) VALUES ($1, $2, $3, 'INBOX', 'INBOX')`,
		mailbox.String(), f.user.String(), account.String())
}

// addHook makes a webhook that is on.
func (f *fixture) addHook(name string, events []string, details bool) ulid.ULID {
	f.t.Helper()
	ctx, id := context.Background(), ulid.Make()
	s := Sealer{Keys: fixedKey{}}
	secret, err := NewSecret()
	if err != nil {
		f.t.Fatal(err)
	}
	sct, err := s.SealSecret(ctx, f.user, id, secret)
	if err != nil {
		f.t.Fatal(err)
	}
	act, err := s.SealAddress(ctx, f.user, id, "https://hooks.example.com/"+name)
	if err != nil {
		f.t.Fatal(err)
	}
	f.tx(func(tx *store.UserTx) error {
		if err := tx.CreateWebhook(ctx, store.Webhook{ID: id, KeyID: f.key, Name: name, AddressCT: act, Host: "hooks.example.com",
			Events: events, IncludeDetails: details, SecretCT: sct}); err != nil {
			return err
		}
		w, _, err := tx.LockWebhook(ctx, id)
		if err != nil {
			return err
		}
		pos, err := tx.WebhookPosition(ctx)
		if err != nil {
			return err
		}
		w.SwitchOn(pos)
		w.Resync = false
		return tx.UpdateWebhook(ctx, w)
	})
	return id
}

type mail struct {
	from    string
	subject string
	age     time.Duration
	draft   bool
	mailbox ulid.ULID
}

// add puts a message in and logs it.
func (f *fixture) add(m mail) string {
	f.t.Helper()
	id := ulid.Make()
	h := sha256.Sum256([]byte(id.String()))
	if m.from == "" {
		m.from = "ann@example.org"
	}
	if m.mailbox == (ulid.ULID{}) {
		m.mailbox = f.inbox
	}
	f.exec(`INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id) VALUES ($1, $2, 1, 1, $3)`, f.user.String(), h[:], ulid.Make().String())
	f.exec(`INSERT INTO app.messages (id, user_id, content_hash, from_name, from_address, subject, received_at, size_bytes, is_draft, local_mailbox_id)
		VALUES ($1, $2, $3, 'Ann', $4, $5, now() - $6::float8 * interval '1 second', 1, $7, $8)`,
		id.String(), f.user.String(), h[:], m.from, m.subject, m.age.Seconds(), m.draft, m.mailbox.String())
	f.log(id.String(), store.OpCreated)
	return id.String()
}

func (f *fixture) log(id string, op store.ChangeOp) {
	f.t.Helper()
	f.tx(func(tx *store.UserTx) error {
		_, err := tx.AppendChange(context.Background(), store.ObjectEmail, ulid.MustParse(id), op)
		return err
	})
}

func (f *fixture) remove(id string) {
	f.exec(`DELETE FROM app.messages WHERE id = $1`, id)
	f.log(id, store.OpDestroyed)
}

// pass makes one pass, later than the one before by the wait between deliveries.
func (f *fixture) pass() []said {
	f.t.Helper()
	f.now = f.now.Add(betweenDeliveries)
	if err := f.d.Pass(context.Background(), f.user, f.now); err != nil {
		f.t.Fatalf("pass: %v", err)
	}
	return f.rec.take(f.t)
}

func (f *fixture) get(id ulid.ULID) store.Webhook {
	f.t.Helper()
	var w store.Webhook
	f.tx(func(tx *store.UserTx) (err error) { w, _, err = tx.LockWebhook(context.Background(), id); return err })
	return w
}

func (f *fixture) setKey(change func(k *store.APIKey)) {
	f.t.Helper()
	f.tx(func(tx *store.UserTx) error {
		k, _, err := tx.LockAPIKey(context.Background(), f.key)
		if err != nil {
			return err
		}
		change(&k)
		return tx.UpdateAPIKey(context.Background(), k)
	})
}

func (f *fixture) want(got []said, event string, ids ...string) said {
	f.t.Helper()
	if len(got) != 1 || got[0].Type != event {
		f.t.Fatalf("got %+v, want one %s", got, event)
	}
	a, b := slices.Clone(got[0].Data.EmailIDs), slices.Clone(ids)
	slices.Sort(a)
	slices.Sort(b)
	if !slices.Equal(a, b) {
		f.t.Fatalf("%s names %v, want %v", event, a, b)
	}
	return got[0]
}

func (f *fixture) nothing(got []said) {
	f.t.Helper()
	if len(got) != 0 {
		f.t.Fatalf("got %+v, want nothing", got)
	}
}

func TestDispatchTellsWhatHappened(t *testing.T) {
	f := newFixture(t)
	f.nothing(f.pass())
	old := f.add(mail{age: 72 * time.Hour})
	f.want(f.pass(), "mail.changed", old) // an import is not new mail

	f.exec(`INSERT INTO app.identities (id, user_id, account_id, address) VALUES ($1, $2, $3, 'me@example.com')`,
		ulid.Make().String(), f.user.String(), f.account.String())
	sent := ulid.Make()
	f.exec(`INSERT INTO app.mailboxes (id, user_id, account_id, display_name, imap_name, special_use) VALUES ($1, $2, $3, 'Sent', 'Sent', '\Sent')`,
		sent.String(), f.user.String(), f.account.String())
	fresh, barely := f.add(mail{subject: "secret subject"}), f.add(mail{age: 47 * time.Hour})
	f.add(mail{draft: true})
	f.add(mail{from: "me@example.com", mailbox: sent})
	// Anyone can write the user's own address as the sender. That must not hide it.
	forged := f.add(mail{from: "me@example.com"})
	gone := f.add(mail{})
	f.remove(gone) // came and went in between: nobody needs to know
	f.log(old, store.OpUpdated)
	f.log(old, store.OpUpdated)

	// One request for each event, in this order, apart in time.
	s := f.want(f.pass(), "mail.received", fresh, barely, forged)
	if len(s.Data.Emails) != 0 {
		t.Errorf("details without being asked: %+v", s.Data.Emails)
	}
	if at, err := time.Parse(time.RFC3339, s.Time); err != nil || time.Since(at).Abs() > time.Minute {
		t.Errorf("timestamp %q", s.Time)
	}
	// Not before the wait is over.
	if err := f.d.Pass(context.Background(), f.user, f.now.Add(betweenDeliveries-time.Second)); err != nil {
		t.Fatal(err)
	}
	f.nothing(f.rec.take(t))
	f.want(f.pass(), "mail.changed", old)
	f.nothing(f.pass())

	f.remove(old)
	f.want(f.pass(), "mail.deleted", old)
	f.nothing(f.pass())
	if w := f.get(f.hook); w.DeliveryTo != nil || w.DeliveryEvent != "" || w.DeliveryID != nil || w.Attempts != 0 {
		t.Errorf("at rest: %+v", w)
	}
}

func TestDispatchOnlyTheEventsAskedFor(t *testing.T) {
	f := newFixture(t)
	f.exec(`UPDATE app.webhooks SET events = ARRAY['mail.changed'] WHERE id = $1`, f.hook.String())
	a := f.add(mail{})
	f.nothing(f.pass())
	if w, pos := f.get(f.hook), int64(1); w.Position != pos {
		t.Errorf("position %d, want %d: what was not asked for is behind it", w.Position, pos)
	}
	f.log(a, store.OpUpdated)
	f.want(f.pass(), "mail.changed", a)
}

func TestDispatchCollects(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for range 205 {
		ids = append(ids, f.add(mail{}))
	}
	var got []string
	var sizes []int
	for range 5 {
		for _, s := range f.pass() {
			got = append(got, s.Data.EmailIDs...)
			sizes = append(sizes, len(s.Data.EmailIDs))
		}
	}
	slices.Sort(ids)
	slices.Sort(got)
	if fmt.Sprint(sizes) != "[100 100 5]" || !slices.Equal(got, ids) {
		t.Errorf("sizes %v, every message once: %v", sizes, slices.Equal(got, ids))
	}
}

// A retry has the same id and names the same messages, whatever happened since, and what
// happened since comes after it.
func TestDispatchRetriesTheSame(t *testing.T) {
	f := newFixture(t)
	a := f.add(mail{})
	f.rec.result = Result{Reason: ReasonStatus, Status: 503}
	first := f.want(f.pass(), "mail.received", a)
	b := f.add(mail{})
	f.log(a, store.OpUpdated)
	f.nothing(f.d2(4 * time.Second))
	f.rec.result = Result{Status: 200}
	again := f.want(f.pass(), "mail.received", a)
	if again.ID != first.ID || again.Time != first.Time {
		t.Errorf("the retry is %s at %s, the first %s at %s", again.ID, again.Time, first.ID, first.Time)
	}
	if s := f.want(f.pass(), "mail.received", b); s.ID == first.ID {
		t.Error("the next delivery has the same id")
	}
	f.want(f.pass(), "mail.changed", a)
}

// d2 passes a given time after the last one, without moving the clock.
func (f *fixture) d2(after time.Duration) []said {
	f.t.Helper()
	if err := f.d.Pass(context.Background(), f.user, f.now.Add(after)); err != nil {
		f.t.Fatal(err)
	}
	return f.rec.take(f.t)
}

// The server stops while a request is open: whether it arrived is not known, so it is
// made again, by a dispatcher that knows nothing but the database.
func TestDispatchSurvivesARestart(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(mail{}), ""
	ctx, stop := context.WithCancel(context.Background())
	f.rec.during = func(context.Context) { stop() }
	f.now = f.now.Add(betweenDeliveries)
	if err := f.d.Pass(ctx, f.user, f.now); !errors.Is(err, context.Canceled) {
		t.Fatalf("pass: %v", err)
	}
	first := f.want(f.rec.take(t), "mail.received", a)
	if w := f.get(f.hook); w.Attempts != 0 || w.Position != 0 {
		t.Errorf("stopping counted as a failure or as success: %+v", w)
	}
	b = f.add(mail{})
	f.rec.during, f.d = nil, f.dispatcher()
	if again := f.want(f.pass(), "mail.received", a); again.ID != first.ID {
		t.Errorf("after the restart it is %s, before %s", again.ID, first.ID)
	}
	f.want(f.pass(), "mail.received", b)
	f.nothing(f.pass())
}

func TestDispatchGivesUp(t *testing.T) {
	f := newFixture(t)
	a := f.add(mail{})
	f.rec.result = Result{Reason: ReasonSlow}
	var waits []time.Duration
	at := f.now.Add(betweenDeliveries)
	for i := range 10 {
		if got := f.d2(at.Sub(f.now)); len(got) != 1 || got[0].Data.EmailIDs[0] != a {
			t.Fatalf("attempt %d: %+v", i+1, got)
		}
		w := f.get(f.hook)
		if w.State != store.WebhookOn {
			break
		}
		waits = append(waits, w.NextAttemptAt.Sub(at).Round(time.Second))
		f.nothing(f.d2(w.NextAttemptAt.Add(-time.Second).Sub(f.now)))
		at = *w.NextAttemptAt
	}
	if fmt.Sprint(waits) != "[5s 5m0s 30m0s 2h0m0s 5h0m0s 10h0m0s 14h0m0s 20h0m0s 24h0m0s]" {
		t.Errorf("waits %v", waits)
	}
	if w := f.get(f.hook); w.State != "off" || w.OffReason != "failures" || w.DeliveryID != nil {
		t.Errorf("after the last: %+v", w)
	}
	var audit string
	if err := f.super.QueryRow(context.Background(), `SELECT actor || ' ' || action || ' ' || (detail->>'offReason') FROM app.audit_log WHERE user_id = $1`, f.user.String()).Scan(&audit); err != nil || audit != "system api_key.webhook_off failures" {
		t.Errorf("Activity has %q, %v", audit, err)
	}
	f.nothing(f.d2(1000 * time.Hour))
}

func TestDispatchListensToTheReceiver(t *testing.T) {
	f := newFixture(t)
	f.add(mail{})
	f.rec.result = Result{Reason: ReasonStatus, Status: 429, RetryAfter: time.Hour}
	f.pass()
	if w := f.get(f.hook); w.NextAttemptAt.Sub(f.now).Round(time.Second) != time.Hour {
		t.Errorf("next attempt in %v, want the hour it asked for", w.NextAttemptAt.Sub(f.now))
	}
	f.now = f.now.Add(time.Hour)
	f.rec.result = Result{Reason: ReasonGone, Status: 410}
	f.pass()
	if w := f.get(f.hook); w.State != "off" || w.OffReason != "gone" {
		t.Errorf("after 410: %s %s", w.State, w.OffReason)
	}
}

// What the key may read is asked again each time.
func TestDispatchAsksTheKeyEachTime(t *testing.T) {
	f := newFixture(t)
	f.setKey(func(k *store.APIKey) { k.Scopes = []string{"contacts:read"} })
	f.add(mail{})
	f.nothing(f.pass())
	f.setKey(func(k *store.APIKey) { k.Scopes = []string{"mail:read"} })
	b := f.add(mail{})
	f.want(f.pass(), "mail.received", b)

	// Narrowed to one account, also between two attempts of one delivery.
	other, otherBox := ulid.Make(), ulid.Make()
	f.addAccount(other, otherBox)
	here, there := f.add(mail{}), f.add(mail{mailbox: otherBox})
	f.rec.result = Result{Reason: ReasonStatus, Status: 500}
	first := f.want(f.pass(), "mail.received", here, there)
	f.setKey(func(k *store.APIKey) { k.AccountIDs = []ulid.ULID{f.account} })
	f.rec.result = Result{Status: 200}
	if again := f.want(f.pass(), "mail.received", here); again.ID != first.ID {
		t.Error("the narrowed retry has another id")
	}
	f.log(there, store.OpUpdated)
	f.remove(here)
	f.nothing(f.pass()) // not its account, and nobody knows whose the deleted one was
	f.setKey(func(k *store.APIKey) { k.AccountIDs = nil })
	f.remove(there)
	f.want(f.pass(), "mail.deleted", there)

	// Narrowed to nothing while a retry waits: it goes on with what comes after.
	c := f.add(mail{mailbox: otherBox})
	f.rec.result = Result{Reason: ReasonStatus, Status: 500}
	f.want(f.pass(), "mail.received", c)
	f.setKey(func(k *store.APIKey) { k.AccountIDs = []ulid.ULID{f.account} })
	f.rec.result = Result{Status: 200}
	d := f.add(mail{})
	f.want(f.pass(), "mail.received", d)

	// The same with another event in the stretch: that is a delivery of its own.
	f.setKey(func(k *store.APIKey) { k.AccountIDs = nil })
	e := f.add(mail{mailbox: otherBox})
	f.log(d, store.OpUpdated)
	f.rec.result = Result{Reason: ReasonStatus, Status: 500}
	first = f.want(f.pass(), "mail.received", e)
	f.setKey(func(k *store.APIKey) { k.AccountIDs = []ulid.ULID{f.account} })
	f.rec.result = Result{Status: 200}
	if next := f.want(f.pass(), "mail.changed", d); next.ID == first.ID {
		t.Error("another event goes out under the id of the one before")
	}
}

func TestDispatchPausesWithTheKey(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	f.setKey(func(k *store.APIKey) { k.SuspendedAt, k.SuspendedReason = &now, "x" })
	a := f.add(mail{})
	f.nothing(f.pass())
	f.setKey(func(k *store.APIKey) { k.SuspendedAt, k.SuspendedReason = nil, "" })
	f.want(f.pass(), "mail.received", a) // nothing was lost

	// Revoked while a request is open.
	f.add(mail{})
	f.rec.during = func(context.Context) {
		f.tx(func(tx *store.UserTx) error { _, err := tx.RevokeAPIKey(context.Background(), f.key); return err })
	}
	f.pass()
	f.rec.during = nil
	f.nothing(f.pass())
}

func TestDispatchDetailsCostTheKey(t *testing.T) {
	f := newFixture(t)
	f.exec(`UPDATE app.webhooks SET include_details = true WHERE id = $1`, f.hook.String())
	f.setKey(func(k *store.APIKey) { k.DailyBudget = 6 })
	for range 51 {
		f.add(mail{subject: "hello there"})
	}
	s := f.pass()[0]
	if len(s.Data.Emails) != 51 || s.Data.Emails[0].Subject != "hello there" || s.Data.Emails[0].From["name"] != "Ann" ||
		s.Data.Emails[0].From["address"] != "ann@example.org" || s.Data.Emails[0].ID == "" || !strings.HasSuffix(s.Data.Emails[0].ReceivedAt, "Z") {
		t.Fatalf("details: %d, %+v", len(s.Data.Emails), s.Data.Emails[:1])
	}
	spent := func() (n int) {
		_ = f.super.QueryRow(context.Background(), `SELECT COALESCE(sum(cost), 0) FROM app.api_key_events WHERE key_id = $1`, f.key.String()).Scan(&n)
		return n
	}
	if n := spent(); n != 2 {
		t.Errorf("51 messages cost %d, want 2", n)
	}
	f.add(mail{})
	if s := f.pass()[0]; len(s.Data.Emails) != 1 || spent() != 3 {
		t.Errorf("the last unit: %d with details, %d spent", len(s.Data.Emails), spent())
	}
	last := f.add(mail{})
	if s := f.want(f.pass(), "mail.received", last); len(s.Data.Emails) != 0 || spent() != 3 {
		t.Errorf("over budget it is ids alone: %d with details, %d spent", len(s.Data.Emails), spent())
	}
	// A deleted message has no details, and ids are free.
	f.remove(last)
	if s := f.want(f.pass(), "mail.deleted", last); len(s.Data.Emails) != 0 || spent() != 3 {
		t.Errorf("a deletion: %+v, %d spent", s, spent())
	}
	// The key's own calls count too.
	f.setKey(func(k *store.APIKey) { k.DailyBudget = 20 })
	own := func(cost int) {
		f.tx(func(tx *store.UserTx) error {
			_, err := tx.InsertAPIKeyEvent(context.Background(), store.APIKeyEvent{KeyID: f.key, Method: "Email/get", Outcome: store.KeyOutcomeOK, Cost: cost})
			return err
		})
	}
	own(16)
	f.add(mail{})
	if s := f.pass()[0]; len(s.Data.Emails) != 1 || spent() != 20 {
		t.Errorf("the last unit of the day: %d with details, %d spent", len(s.Data.Emails), spent())
	}
	f.add(mail{})
	if s := f.pass()[0]; len(s.Data.Emails) != 0 || spent() != 20 {
		t.Errorf("a day that is used up: %d with details, %d spent", len(s.Data.Emails), spent())
	}
}

// A long stretch there is nothing to say about is read a piece at a time, so that no one
// waits for it.
func TestDispatchReadsALongLogInPieces(t *testing.T) {
	f := newFixture(t)
	a := f.add(mail{age: 100 * time.Hour})
	f.exec(`UPDATE app.webhooks SET events = ARRAY['mail.received'] WHERE id = $1`, f.hook.String())
	const rows = 25000
	f.exec(`INSERT INTO app.change_log (user_id, object_type, seq, object_id, op)
		SELECT $1, 'Email', 1 + g, $2, 'updated' FROM generate_series(1, $3::int) g`, f.user.String(), a, rows)
	f.exec(`UPDATE app.change_seq SET last_seq = $2 WHERE user_id = $1 AND object_type = 'Email'`, f.user.String(), 1+rows)
	b := f.add(mail{})
	f.nothing(f.pass())
	if w := f.get(f.hook); w.Position != 20000 || w.DeliveryTo != nil {
		t.Errorf("after one pass it is at %d, want 20000", w.Position)
	}
	f.want(f.pass(), "mail.received", b)
}

// A receiver that always answers late is asked less often, and leaves the places to others.
func TestDispatchWaitsLongerForASlowReceiver(t *testing.T) {
	f := newFixture(t)
	f.add(mail{})
	f.rec.during = func(context.Context) { time.Sleep(1500 * time.Millisecond) }
	f.pass()
	if d := f.get(f.hook).NextAttemptAt.Sub(f.now); d < 7*time.Second || d > 12*time.Second {
		t.Errorf("next after %v, want 5 times what the answer took", d)
	}
}

func TestDispatchSaysWhenItMissedSomething(t *testing.T) {
	f := newFixture(t)
	f.add(mail{})
	b := f.add(mail{})
	// The log was shortened past this webhook's position.
	f.exec(`INSERT INTO app.change_floor (user_id, object_type, floor_seq) VALUES ($1, 'Email', 1)`, f.user.String())
	f.exec(`DELETE FROM app.change_log WHERE user_id = $1 AND object_type = 'Email' AND seq <= 1`, f.user.String())
	f.rec.result = Result{Reason: ReasonStatus, Status: 500}
	first := f.want(f.pass(), "mail.resync")
	f.log(b, store.OpUpdated)
	f.rec.result = Result{Status: 200}
	if again := f.want(f.pass(), "mail.resync"); again.ID != first.ID {
		t.Error("the retry has another id")
	}
	f.want(f.pass(), "mail.changed", b)
	f.nothing(f.pass())
}

// What the person does while a request is open stands.
func TestDispatchDoesNotUndoAChange(t *testing.T) {
	for name, result := range map[string]Result{"accepted": {Status: 200}, "refused": {Reason: ReasonStatus, Status: 500}, "gone": {Reason: ReasonGone, Status: 410}} {
		f := newFixture(t)
		f.add(mail{})
		f.rec.result = result
		f.rec.during = func(context.Context) {
			f.tx(func(tx *store.UserTx) error {
				w, _, err := tx.LockWebhook(context.Background(), f.hook)
				if err != nil {
					return err
				}
				w.SwitchOff(store.WebhookOffUser)
				return tx.UpdateWebhook(context.Background(), w)
			})
		}
		f.pass()
		if w := f.get(f.hook); w.State != "off" || w.OffReason != "user" || w.NextAttemptAt != nil {
			t.Errorf("%s: %s %s", name, w.State, w.OffReason)
		}
		var n int
		_ = f.super.QueryRow(context.Background(), `SELECT count(*) FROM app.webhook_attempts WHERE webhook_id = $1`, f.hook.String()).Scan(&n)
		if n != 1 {
			t.Errorf("%s: the attempt is not listed", name)
		}
	}
}

// One webhook's trouble stays its own, and each has its own position.
func TestDispatchKeepsWebhooksApart(t *testing.T) {
	f := newFixture(t)
	a := f.add(mail{})
	second := f.addHook("second", []string{"mail.received"}, false)
	f.exec(`UPDATE app.webhooks SET secret_ct = '\x00' WHERE id = $1`, f.hook.String()) // cannot be opened
	b := f.add(mail{})
	f.now = f.now.Add(betweenDeliveries)
	if err := f.d.Pass(context.Background(), f.user, f.now); err == nil {
		t.Error("a webhook that cannot be opened passes for a success")
	}
	got := f.rec.take(t)
	f.want(got, "mail.received", b)
	if slices.Contains(got[0].Data.EmailIDs, a) {
		t.Error("a webhook is told what happened before it was there")
	}
	if w := f.get(second); w.Position != 2 && w.DeliveryTo == nil {
		t.Errorf("the second is at %d", w.Position)
	}
	// Another user's dispatcher sees none of them.
	if err := f.d.Pass(context.Background(), ulid.Make(), f.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.nothing(f.rec.take(t))
}

func TestDispatchLimitsOpenRequests(t *testing.T) {
	f := newFixture(t)
	f.add(mail{})
	for range maxAtOnce {
		f.d.slots <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := f.d.Pass(ctx, f.user, f.now.Add(time.Minute)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("with every place taken: %v", err)
	}
	f.nothing(f.rec.take(t))

	// A key that loses the scope while its request waits for a place is not told.
	go func() {
		time.Sleep(200 * time.Millisecond)
		f.setKey(func(k *store.APIKey) { k.Scopes = []string{"contacts:read"} })
		<-f.d.slots
	}()
	f.nothing(f.pass())
	f.setKey(func(k *store.APIKey) { k.Scopes = []string{"mail:read"} })
	f.add(mail{})
	if n := len(f.pass()); n != 1 || len(f.d.slots) != maxAtOnce-1 {
		t.Errorf("with a place free: %d requests, %d places taken after", n, len(f.d.slots))
	}
}
