// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/disposable"
	"mailroom/internal/store"
)

// fakeService stands for all four services: it counts, remembers and fails when told to.
type fakeService struct {
	key     string // what it accepts
	canSend bool
	fail    error
	opened  []disposable.Settings
	made    []string
	state   map[string]string // email to on, off, deleted
	n       int
}

func (f *fakeService) open(s disposable.Settings) (disposable.Service, error) {
	if s.Kind == "nope" {
		return nil, &disposable.ErrSettings{Property: "kind", Why: "unknown"}
	}
	f.opened = append(f.opened, s)
	return fakeSession{f, s}, nil
}

type fakeSession struct {
	f *fakeService
	s disposable.Settings
}

func (s fakeSession) err() error {
	if s.s.Key != s.f.key {
		return disposable.ErrKey
	}
	return s.f.fail
}
func (s fakeSession) Check(context.Context) error { return s.err() }
func (s fakeSession) Create(_ context.Context, r disposable.Request) (disposable.Address, error) {
	if err := s.err(); err != nil {
		return disposable.Address{}, err
	}
	s.f.n++
	a := disposable.Address{ID: fmt.Sprint("ref", s.f.n), Email: fmt.Sprintf("a%d.%s@masked.example", s.f.n, strings.ToLower(store.NewULID().String())), CanSend: s.f.canSend}
	s.f.made = append(s.f.made, a.Email)
	s.f.state[a.Email] = "on"
	return a, nil
}
func (s fakeSession) SetEnabled(_ context.Context, a disposable.Address, on bool) error {
	if err := s.err(); err != nil {
		return err
	}
	s.f.state[a.Email] = map[bool]string{true: "on", false: "off"}[on]
	return nil
}
func (s fakeSession) Delete(_ context.Context, a disposable.Address) error {
	if err := s.err(); err != nil {
		return err
	}
	s.f.state[a.Email] = "deleted"
	return nil
}
func (s fakeSession) Relay(_ context.Context, a disposable.Address, to string) (string, error) {
	if s.s.Kind == disposable.Fastmail {
		return "", disposable.ErrNoRelay
	}
	return "relay+" + strings.Replace(to, "@", "=", 1) + "@masked.example", s.err()
}

type dispHarness struct {
	*apiHarness
	svc            *fakeService
	user           ulid.ULID
	account        ulid.ULID
	fixed, domain  string // identity ids
	fixedAt, whole string // you@…, and the domain
}

func (h *apiHarness) withDisposable(t *testing.T, user ulid.ULID, account ulid.ULID) *dispHarness {
	t.Helper()
	f := &fakeService{key: "s3cret-key", state: map[string]string{}}
	WithDisposableAddresses(disposable.Sealer{Keys: fakeMasterKeys{}}, f.open)(h.api)
	d := &dispHarness{apiHarness: h, svc: f, user: user, account: account}
	tag := strings.ToLower(store.NewULID().String())
	d.fixedAt, d.whole = "me@f"+tag+".example", "w"+tag+".example"
	if err := h.store.UserTx(context.Background(), user, func(tx *store.UserTx) error {
		a, err := tx.CreateIdentity(context.Background(), store.IdentityRow{AccountID: account, Kind: store.IdentityFixed, Address: d.fixedAt, Enabled: true})
		if err != nil {
			return err
		}
		b, err := tx.CreateIdentity(context.Background(), store.IdentityRow{AccountID: account, Kind: store.IdentityWildcard, Domain: d.whole, Enabled: true})
		d.fixed, d.domain = a.String(), b.String()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return d
}

func newDispHarness(t *testing.T) *dispHarness {
	t.Helper()
	h := newAPIHarness(t)
	u := seedAPIUser(t, h.super, "disp"+store.NewULID().String())
	return h.withDisposable(t, u.UserID, u.AccountID)
}

// sendsThrough sets the SMTP server of the account.
func (h *dispHarness) sendsThrough(t *testing.T, host string) {
	t.Helper()
	if _, err := h.super.Exec(context.Background(), `UPDATE app.accounts SET smtp_host = $2 WHERE id = $1`, h.account.String(), host); err != nil {
		t.Fatal(err)
	}
}

func (h *dispHarness) set(t *testing.T, method string, args map[string]any) map[string]any {
	t.Helper()
	return call(t, h.api.methods[method+"/set"], h.user, args)
}

func (h *dispHarness) list(t *testing.T, method string) []any {
	t.Helper()
	l, _ := call(t, h.api.methods[method+"/get"], h.user, map[string]any{"ids": nil})["list"].([]any)
	return l
}

func (h *dispHarness) connect(t *testing.T, kind string, more map[string]any) string {
	t.Helper()
	s := map[string]any{"kind": kind, "key": h.svc.key, "identityId": h.fixed}
	for k, v := range more {
		s[k] = v
	}
	res := h.set(t, "DisposableService", map[string]any{"create": map[string]any{"s": s}})
	made := mapOf(mapOf(res["created"])["s"])
	if made["id"] == nil {
		t.Fatalf("not connected: %v", res)
	}
	return made["id"].(string)
}

func (h *dispHarness) make(t *testing.T, args map[string]any) map[string]any {
	t.Helper()
	res := h.set(t, "DisposableAddress", map[string]any{"create": map[string]any{"a": args}})
	made := mapOf(mapOf(res["created"])["a"])
	if made["id"] == nil {
		t.Fatalf("not made: %v", res)
	}
	return made
}

func (h *dispHarness) sendable(t *testing.T, address string) (ok bool) {
	t.Helper()
	if err := h.store.UserTx(context.Background(), h.user, func(tx *store.UserTx) error {
		_, err := tx.ResolveSendIdentity(context.Background(), address)
		ok = err == nil
		if errors.Is(err, store.ErrFromNotVerified) {
			return nil
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ok
}

func problem(res map[string]any, where, id string) map[string]any {
	return mapOf(mapOf(res[where])[id])
}

func TestDisposableServiceIsCheckedAndItsKeyStaysIn(t *testing.T) {
	h := newDispHarness(t)
	// A wrong key is not saved.
	res := h.set(t, "DisposableService", map[string]any{"create": map[string]any{"s": map[string]any{"kind": "addy", "key": "wrong", "identityId": h.fixed}}})
	if p := problem(res, "notCreated", "s"); p["type"] != "serviceKey" || strings.Contains(fmt.Sprint(res), "wrong") {
		t.Errorf("%v", res)
	}
	for _, bad := range []map[string]any{
		{"kind": "nope", "key": h.svc.key, "identityId": h.fixed},
		{"kind": "addy", "key": h.svc.key},
		{"kind": "addy", "key": h.svc.key, "identityId": h.domain}, // mail goes to one address
		{"kind": "addy", "key": h.svc.key, "identityId": h.fixed, "mailbox": "x@y.example"},
	} {
		if p := problem(h.set(t, "DisposableService", map[string]any{"create": map[string]any{"s": bad}}), "notCreated", "s"); p["type"] != setInvalidProps {
			t.Errorf("%v: %v", bad, p)
		}
	}
	if l := h.list(t, "DisposableService"); len(l) != 0 {
		t.Fatalf("saved: %v", l)
	}

	id := h.connect(t, "addy", map[string]any{"url": "https://own.example/"})
	got := mustJSON(t, h.list(t, "DisposableService"))
	if strings.Contains(string(got), h.svc.key) || !strings.Contains(string(got), `"url":"https://own.example"`) || !strings.Contains(string(got), h.fixedAt) {
		t.Errorf("%s", got)
	}
	var leaked int
	if err := h.super.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM app.disposable_services WHERE user_id = $1 AND position($2::bytea IN key_ct) > 0)
		+ (SELECT count(*) FROM app.audit_log WHERE user_id = $1 AND detail::text LIKE '%' || $3 || '%')`, h.user.String(), []byte(h.svc.key), h.svc.key).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("the key is readable in %d rows, %v", leaked, err)
	}

	// A new key is checked like the first one, and used from then on.
	h.svc.key = "n3w"
	up := func(key string) map[string]any {
		return h.set(t, "DisposableService", map[string]any{"update": map[string]any{id: map[string]any{"key": key}}})
	}
	if p := problem(up("other"), "notUpdated", id); p["type"] != "serviceKey" {
		t.Errorf("%v", p)
	}
	if res := up("n3w"); !mapHasKey(res, "updated", id) {
		t.Errorf("%v", res)
	}
	h.make(t, map[string]any{"serviceId": id})
}

// The security boundary: who can say that a person may send as an address.
func TestOnlyAFixedHostGrantsSending(t *testing.T) {
	h := newDispHarness(t)
	h.svc.canSend = true // they all claim it
	for kind, want := range map[string]string{"fastmail": "itself", "migadu": "itself", "addy": "relay", "simplelogin": "relay"} {
		h.sendsThrough(t, "smtp."+kind+".com")
		more := map[string]any{"username": "u"}
		a := h.make(t, map[string]any{"serviceId": h.connect(t, kind, more), "note": kind})
		if a["writeFrom"] != want || h.sendable(t, a["email"].(string)) != (want == "itself") {
			t.Errorf("%s: writeFrom %v, sendable %v", kind, a["writeFrom"], h.sendable(t, a["email"].(string)))
		}
	}
	// Not for an account that sends through somebody else, and not when the service says no.
	for _, c := range []struct {
		smtp string
		says bool
	}{{"smtp.elsewhere.example", true}, {"smtp.fastmail.com.elsewhere.example", true}, {"smtp.migadu.com", true}, {"smtp.fastmail.com", false}} {
		h.sendsThrough(t, c.smtp)
		h.svc.canSend = c.says
		for _, s := range h.list(t, "DisposableService") {
			if m := mapOf(s); m["kind"] == "fastmail" {
				if a := h.make(t, map[string]any{"serviceId": m["id"]}); a["writeFrom"] != "no" || h.sendable(t, a["email"].(string)) {
					t.Errorf("%+v: %v", c, a)
				}
			}
		}
	}
}

// move is Account/set with a new connection.
func (h *dispHarness) move(t *testing.T, host string) {
	t.Helper()
	if err := h.store.UserTx(context.Background(), h.user, func(tx *store.UserTx) error {
		acct, err := tx.GetAccount(context.Background(), h.account)
		if err != nil {
			return err
		}
		_, err = tx.UpdateAccount(context.Background(), h.account, store.AccountPatch{Connection: &store.AccountConnection{
			IMAPHost: acct.IMAPHost, IMAPPort: acct.IMAPPort, SMTPHost: host, SMTPPort: acct.SMTPPort,
			CredentialsCT: []byte(host + store.NewULID().String()), CredentialsDEK: acct.CredentialsDEK}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The right ends with its reason: an account that moves to another SMTP server can't go on
// sending as addresses the old provider allowed.
func TestSendingEndsWhenTheAccountChangesItsServer(t *testing.T) {
	h := newDispHarness(t)
	h.svc.canSend = true
	h.sendsThrough(t, "smtp.fastmail.com")
	a := h.make(t, map[string]any{"serviceId": h.connect(t, "fastmail", nil)})
	own := h.make(t, map[string]any{"identityId": h.domain})
	email := a["email"].(string)
	h.move(t, "smtp.fastmail.com") // a new password only
	if !h.sendable(t, email) {
		t.Fatal("a new password took the right away")
	}
	h.move(t, "smtp.elsewhere.example")
	if h.sendable(t, email) || !h.sendable(t, own["email"].(string)) {
		t.Errorf("sendable %v; at the own domain %v", h.sendable(t, email), h.sendable(t, own["email"].(string)))
	}
	for _, m := range h.list(t, "DisposableAddress") {
		if m := mapOf(m); m["email"] == email && m["writeFrom"] != "no" {
			t.Errorf("%v", m)
		}
	}
}

func TestDisposableAddressLife(t *testing.T) {
	h := newDispHarness(t)
	h.svc.canSend = true
	h.sendsThrough(t, "smtp.fastmail.com")
	svc := h.connect(t, "fastmail", nil)
	a := h.make(t, map[string]any{"serviceId": svc, "note": "Garden shop"})
	id, email := a["id"].(string), a["email"].(string)
	if a["note"] != "Garden shop" || a["enabled"] != true || a["mailAccountId"] != h.account.String() {
		t.Errorf("%v", a)
	}
	set := func(patch map[string]any) map[string]any {
		return h.set(t, "DisposableAddress", map[string]any{"update": map[string]any{id: patch}})
	}
	if res := set(map[string]any{"enabled": false}); !mapHasKey(res, "updated", id) || h.svc.state[email] != "off" {
		t.Errorf("%v, there: %s", res, h.svc.state[email])
	}
	// What the service did not do is not shown as done.
	h.svc.fail = disposable.ErrBusy
	if p := problem(set(map[string]any{"enabled": true}), "notUpdated", id); p["type"] != "serviceBusy" {
		t.Errorf("%v", p)
	}
	if l := h.list(t, "DisposableAddress"); mapOf(l[0])["enabled"] != false {
		t.Errorf("shown as on: %v", l)
	}
	if p := problem(h.set(t, "DisposableAddress", map[string]any{"destroy": []string{id}}), "notDestroyed", id); p["type"] != "serviceBusy" || len(h.list(t, "DisposableAddress")) != 1 {
		t.Errorf("%v", p)
	}
	// A note is Mailroom's own and needs no service.
	if res := set(map[string]any{"note": "Tools"}); !mapHasKey(res, "updated", id) {
		t.Errorf("%v", res)
	}
	h.svc.fail = nil
	h.set(t, "DisposableAddress", map[string]any{"destroy": []string{id}})
	if h.svc.state[email] != "deleted" || len(h.list(t, "DisposableAddress")) != 0 || h.sendable(t, email) {
		t.Errorf("there: %s, sendable %v", h.svc.state[email], h.sendable(t, email))
	}

	// Disconnecting takes the right to send back, and leaves the addresses at the service.
	b := h.make(t, map[string]any{"serviceId": svc})["email"].(string)
	if !h.sendable(t, b) {
		t.Fatal("not an identity")
	}
	h.set(t, "DisposableService", map[string]any{"destroy": []string{svc}})
	if len(h.list(t, "DisposableService"))+len(h.list(t, "DisposableAddress")) != 0 || h.sendable(t, b) || h.svc.state[b] != "on" {
		t.Errorf("sendable %v, there %s", h.sendable(t, b), h.svc.state[b])
	}
}

// An address nobody would know about is not left behind at the service.
// A right that ended can't be taken back by whoever had it: not by turning the identity on
// again, and not through an address that followed from it.
func TestARightThatEndedStaysEnded(t *testing.T) {
	h := newDispHarness(t)
	h.svc.canSend = true
	h.sendsThrough(t, "smtp.fastmail.com")
	service := h.connect(t, "fastmail", nil)
	identity := func(args map[string]any) map[string]any {
		t.Helper()
		return call(t, h.api.methods["Identity/set"], h.user, args)
	}
	create := func(address string) string {
		t.Helper()
		id, _ := mapOf(mapOf(identity(map[string]any{"create": map[string]any{"i": map[string]any{"email": address}}})["created"])["i"])["id"].(string)
		if id == "" {
			t.Fatalf("no identity for %s", address)
		}
		return id
	}
	idOf := func(address string) (id string) {
		t.Helper()
		if err := h.super.QueryRow(context.Background(), `SELECT id FROM app.identities WHERE user_id = $1 AND address = $2`, h.user.String(), address).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	sentFrom := func(address string) { // so that the identity can't be deleted
		t.Helper()
		if _, err := h.super.Exec(context.Background(), `INSERT INTO app.submissions
			(id, user_id, account_id, identity_id, message_id, from_address, envelope_to, state)
			SELECT $1::text, $2::text, $3::text, $4::text, id, $5::text, ARRAY['friend@example.net']::citext[], 'sent' FROM app.messages WHERE user_id = $2::text LIMIT 1`,
			store.NewULID().String(), h.user.String(), h.account.String(), idOf(address), address); err != nil {
			t.Fatal(err)
		}
	}
	plus := func(address, tag string) string { return strings.Replace(address, "@", "+"+tag+"@", 1) }

	used := h.make(t, map[string]any{"serviceId": service})["email"].(string)
	create(plus(used, "shop"))
	create(plus(used, "sent"))
	sentFrom(used)
	sentFrom(plus(used, "sent"))
	// Here the person deleted the identity, and kept the one that followed from it.
	gone := h.make(t, map[string]any{"serviceId": service})["email"].(string)
	create(plus(gone, "shop"))
	identity(map[string]any{"destroy": []string{idOf(gone)}})
	// These have nothing to do with it.
	mine := plus(h.fixedAt, "shop")
	create(mine)
	// Ended by deleting the address.
	dropped := h.make(t, map[string]any{"serviceId": service})
	create(plus(dropped["email"].(string), "shop"))
	sentFrom(dropped["email"].(string))
	h.set(t, "DisposableAddress", map[string]any{"destroy": []string{dropped["id"].(string)}})

	h.move(t, "smtp.elsewhere.example")
	for _, address := range []string{used, plus(used, "shop"), plus(used, "sent"), plus(used, "new"), plus(gone, "shop"),
		dropped["email"].(string), plus(dropped["email"].(string), "shop")} {
		if h.sendable(t, address) {
			t.Errorf("%s can still be sent from", address)
		}
	}
	if !h.sendable(t, h.fixedAt) || !h.sendable(t, mine) {
		t.Error("the person's own addresses were taken away")
	}
	for _, address := range []string{used, plus(used, "sent"), dropped["email"].(string)} {
		id := idOf(address)
		res := identity(map[string]any{"update": map[string]any{id: map[string]any{"enabled": true}}})
		if problem(res, "notUpdated", id)["type"] != setForbidden || h.sendable(t, address) {
			t.Errorf("%s was turned on again: %v", address, res)
		}
		if res := identity(map[string]any{"update": map[string]any{id: map[string]any{"name": "Old"}}}); problem(res, "notUpdated", id) != nil {
			t.Errorf("no new name: %v", res)
		}
	}
	// The database holds it too.
	if _, err := h.super.Exec(context.Background(), `UPDATE app.identities SET enabled = true WHERE id = $1`, idOf(used)); err == nil {
		t.Error("the database let a revoked identity be turned on")
	}
	// One that the person turned off themselves can be turned on again.
	for _, on := range []bool{false, true} {
		identity(map[string]any{"update": map[string]any{h.fixed: map[string]any{"enabled": on}}})
		if h.sendable(t, h.fixedAt) != on {
			t.Errorf("enabled %v did nothing", on)
		}
	}
}

// An address that follows from another is made only while that one stands.
func TestAnAddressWaitsForTheOneItFollowsFrom(t *testing.T) {
	h := newDispHarness(t)
	ctx := context.Background()
	other, err := h.super.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, `UPDATE app.identities SET enabled = false WHERE id = $1`, h.fixed); err != nil {
		t.Fatal(err)
	}
	got := make(chan map[string]any, 1)
	go func() {
		got <- call(t, h.api.methods["Identity/set"], h.user, map[string]any{"create": map[string]any{
			"i": map[string]any{"email": strings.Replace(h.fixedAt, "@", "+late@", 1)}}})
	}()
	select {
	case res := <-got:
		t.Fatalf("made without waiting: %v", res)
	case <-time.After(500 * time.Millisecond):
	}
	if err := other.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if res := <-got; problem(res, "notCreated", "i")["type"] != setForbidden {
		t.Errorf("made from an address that is off: %v", res)
	}
}

func TestAddressThatCannotBeSavedIsDeletedAgain(t *testing.T) {
	h := newDispHarness(t)
	svc := h.connect(t, "addy", nil)
	ids := make([]string, store.MaxDisposableAddresses)
	for i := range ids {
		ids[i] = store.NewULID().String()
	}
	if _, err := h.super.Exec(context.Background(), `INSERT INTO app.disposable_addresses (id, user_id, account_id, address)
		SELECT id, $1, $2, lower(id) || '@full.example' FROM unnest($3::text[]) id`, h.user.String(), h.account.String(), ids); err != nil {
		t.Fatal(err)
	}
	res := h.set(t, "DisposableAddress", map[string]any{"create": map[string]any{"a": map[string]any{"serviceId": svc}}})
	if p := problem(res, "notCreated", "a"); p["type"] != setForbidden || len(h.svc.made) != 1 || h.svc.state[h.svc.made[0]] != "deleted" {
		t.Errorf("%v, there %v", res, h.svc.state)
	}
}

func TestOwnDomainNeedsNoService(t *testing.T) {
	h := newDispHarness(t)
	a := h.make(t, map[string]any{"identityId": h.domain, "note": "Garden shop"})
	b := h.make(t, map[string]any{"identityId": h.fixed, "note": "Garden shop"})
	if e := a["email"].(string); !strings.HasPrefix(e, "garden-shop.") || !strings.HasSuffix(e, "@"+h.whole) {
		t.Errorf("at the domain: %s", e)
	}
	if e := b["email"].(string); !strings.HasPrefix(e, "me+garden-shop.") || !strings.HasSuffix(e, strings.TrimPrefix(h.fixedAt, "me")) {
		t.Errorf("with a plus: %s", e)
	}
	for _, m := range []map[string]any{a, b} {
		if m["serviceId"] != nil || m["writeFrom"] != "itself" || !h.sendable(t, m["email"].(string)) {
			t.Errorf("%v", m)
		}
		id := m["id"].(string)
		h.set(t, "DisposableAddress", map[string]any{"update": map[string]any{id: map[string]any{"enabled": false}}, "destroy": []string{}})
	}
	if len(h.svc.opened) != 0 {
		t.Errorf("a service was asked: %v", h.svc.opened)
	}
	for _, bad := range []map[string]any{{}, {"identityId": store.NewULID().String()}, {"identityId": h.domain, "serviceId": store.NewULID().String()},
		{"serviceId": store.NewULID().String()}, {"identityId": h.domain, "note": strings.Repeat("x", 101)}, {"identityId": h.domain, "note": "a\nb"}, {"identityId": h.domain, "email": "me@x.example"}} {
		if p := problem(h.set(t, "DisposableAddress", map[string]any{"create": map[string]any{"a": bad}}), "notCreated", "a"); p["type"] != setInvalidProps {
			t.Errorf("%v: %v", bad, p)
		}
	}
}

func TestDisposableRelay(t *testing.T) {
	h := newDispHarness(t)
	a := h.make(t, map[string]any{"serviceId": h.connect(t, "simplelogin", nil)})
	relay := func(id any, to string) (map[string]any, *MethodError) {
		raw, mErr := h.api.disposableAddressRelay(context.Background(), h.user, mustJSON(t, map[string]any{"id": id, "recipient": to}))
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out, mErr
	}
	if got, mErr := relay(a["id"], "Hello@Store.example"); mErr != nil || got["address"] != "relay+hello=store.example@masked.example" {
		t.Errorf("%v %+v", got, mErr)
	}
	for _, bad := range []string{"", "a@b.example, c@d.example", "a@b.example\r\nBcc: x@y.example"} {
		if got, mErr := relay(a["id"], bad); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%q: %v %+v", bad, got, mErr)
		}
	}
	h.svc.fail = disposable.ErrPlan
	if _, mErr := relay(a["id"], "a@b.example"); mErr == nil || mErr.Type != "servicePlan" {
		t.Errorf("%+v", mErr)
	}
	own := h.make(t, map[string]any{"identityId": h.domain})
	if _, mErr := relay(own["id"], "a@b.example"); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("%+v", mErr)
	}
}

func TestDisposableLimits(t *testing.T) {
	h := newDispHarness(t)
	for range store.MaxDisposableServices {
		h.connect(t, "addy", nil)
	}
	more := map[string]any{"create": map[string]any{"s": map[string]any{"kind": "addy", "key": h.svc.key, "identityId": h.fixed}}}
	n := len(h.svc.opened)
	if p := problem(h.set(t, "DisposableService", more), "notCreated", "s"); p["type"] != setForbidden || len(h.svc.opened) != n {
		t.Errorf("%v", p)
	}
	svc := mapOf(h.list(t, "DisposableService")[0])["id"]
	for range disposableCallsPerMinute - store.MaxDisposableServices {
		h.make(t, map[string]any{"serviceId": svc})
	}
	p := problem(h.set(t, "DisposableAddress", map[string]any{"create": map[string]any{"a": map[string]any{"serviceId": svc}}}), "notCreated", "a")
	if p["type"] != "serviceBusy" || len(h.svc.made) != disposableCallsPerMinute-store.MaxDisposableServices {
		t.Errorf("%v after %d calls", p, len(h.svc.made))
	}
}

func TestDisposableCapabilityAndDoors(t *testing.T) {
	h := newDispHarness(t)
	if err := h.api.validateUsing([]string{capCore, capDisposable}); err != nil {
		t.Error(err)
	}
	h.api.disposable = nil
	if err := h.api.validateUsing([]string{capCore, capDisposable}); err == nil {
		t.Error("a server without it accepts the capability")
	}
	if _, mErr := h.api.disposableAddressGet(context.Background(), h.user, json.RawMessage(`{}`)); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("%+v", mErr)
	}
}

// probeDisposable: A asks about, changes, uses and deletes B's service and addresses, and
// makes one at B's service and at B's domain. B's own calls show that they are there.
func probeDisposable(t *testing.T, h *rlsHarness, a, b rlsUser, method string) {
	t.Helper()
	hb := h.withDisposable(t, b.UserID, b.AccountID)
	hb.svc.canSend = true
	svc := hb.connect(t, "fastmail", map[string]any{"username": "B-secret-user"})
	relaySvc := hb.connect(t, "addy", nil)
	addr := hb.make(t, map[string]any{"serviceId": svc, "note": "B-secret-shop"})
	relayed := hb.make(t, map[string]any{"serviceId": relaySvc, "note": "B-secret-relay"})
	before := string(mustJSON(t, []any{hb.list(t, "DisposableService"), hb.list(t, "DisposableAddress")}))
	defer hb.set(t, "DisposableService", map[string]any{"destroy": []string{svc, relaySvc}}) // the next probe has the same B
	opened, fn := len(hb.svc.opened), h.api.methods[method]
	run := func(what string, args map[string]any) map[string]any {
		t.Helper()
		raw, mErr := fn(context.Background(), a.UserID, mustJSON(t, args))
		if mErr != nil {
			raw = mustJSON(t, mErr)
		}
		for _, leak := range []string{"B-secret", hb.svc.key, addr["email"].(string), hb.fixedAt, hb.whole, b.AccountID.String()} {
			if strings.Contains(string(raw), leak) {
				t.Errorf("%s tells A %q: %s", what, leak, raw)
			}
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}
	if _, mErr := fn(context.Background(), a.UserID, mustJSON(t, map[string]any{"accountId": b.UserID.String()})); mErr == nil || mErr.Type != errAccountNotFound {
		t.Errorf("naming B's account: %+v, want accountNotFound", mErr)
	}
	ids := []string{svc, addr["id"].(string), relayed["id"].(string)}
	switch method {
	case "DisposableService/get", "DisposableAddress/get":
		run("get all", map[string]any{"ids": nil})
		if res := run("get B's", map[string]any{"ids": ids}); len(res["notFound"].([]any)) != len(ids) {
			t.Errorf("%v", res)
		}
	case "DisposableAddress/relay":
		if res := run("relay", map[string]any{"id": relayed["id"], "recipient": "x@y.example"}); res["type"] != errInvalidArguments {
			t.Errorf("%v", res)
		}
	case "DisposableService/set":
		res := run("set", map[string]any{
			"create": map[string]any{"s": map[string]any{"kind": "addy", "key": hb.svc.key, "identityId": hb.fixed}},
			"update": map[string]any{svc: map[string]any{"key": hb.svc.key, "username": "A"}}, "destroy": []string{svc}})
		if !mapHasKey(res, "notCreated", "s") || !mapHasKey(res, "notUpdated", svc) || !mapHasKey(res, "notDestroyed", svc) {
			t.Errorf("%v", res)
		}
	case "DisposableAddress/set":
		id := addr["id"].(string)
		res := run("set", map[string]any{
			"create": map[string]any{"s": map[string]any{"serviceId": svc}, "i": map[string]any{"identityId": hb.domain}},
			"update": map[string]any{id: map[string]any{"enabled": false}}, "destroy": []string{id}})
		if !mapHasKey(res, "notCreated", "s") || !mapHasKey(res, "notCreated", "i") || !mapHasKey(res, "notUpdated", id) || !mapHasKey(res, "notDestroyed", id) {
			t.Errorf("%v", res)
		}
	}
	if len(hb.svc.opened) != opened {
		t.Errorf("A's %s signed in to B's service: %v", method, slices.Clone(hb.svc.opened[opened:]))
	}
	if after := string(mustJSON(t, []any{hb.list(t, "DisposableService"), hb.list(t, "DisposableAddress")})); after != before {
		t.Errorf("A's %s changed B's: %s\nwas %s", method, after, before)
	}
}
