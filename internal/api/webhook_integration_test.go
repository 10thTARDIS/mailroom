// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// Webhook/* (#371, ADR-076). The receiver is a stand-in; the real sender and what it may
// connect to is internal/webhook's.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
	"mailroom/internal/webhook"
)

// hookReceiver answers every request with result, after during ran.
type hookReceiver struct {
	real   *webhook.Sender
	mu     sync.Mutex
	got    []webhook.Request
	result webhook.Result
	err    error
	during func()
}

func (r *hookReceiver) CheckAddress(a string) (string, error) { return r.real.CheckAddress(a) }

func (r *hookReceiver) Send(_ context.Context, q webhook.Request) (webhook.Result, error) {
	r.mu.Lock()
	r.got = append(r.got, q)
	r.mu.Unlock()
	if r.during != nil {
		r.during()
	}
	return r.result, r.err
}

type hookHarness struct {
	*apiHarness
	rec  *hookReceiver
	user ulid.ULID
	key  string
}

func (h *apiHarness) withHooks() *hookReceiver {
	rec := &hookReceiver{real: webhook.NewSender(nil), result: webhook.Result{Status: 204}}
	WithWebhooks(webhook.Sealer{Keys: fakeMasterKeys{}}, rec)(h.api)
	return rec
}

func newHookHarness(t *testing.T) *hookHarness {
	t.Helper()
	h := newAPIHarness(t)
	u := seedAPIUser(t, h.super, "wh"+store.NewULID().String()).UserID
	hh := &hookHarness{apiHarness: h, rec: h.withHooks(), user: u}
	hh.key = hh.newKey(t, "key", nil)
	return hh
}

// newKey makes a key through the API; more overrides its settings.
func (h *hookHarness) newKey(t *testing.T, name string, more map[string]any) string {
	t.Helper()
	s := map[string]any{"name": name, "scopes": []string{"mail:read"}}
	for k, v := range more {
		s[k] = v
	}
	res := call(t, h.api.apiKeySet, h.user, map[string]any{"create": map[string]any{"k": s}})
	k, ok := mapOf(res["created"])["k"].(map[string]any)
	if !ok {
		t.Fatalf("no key: %v", res)
	}
	return k["id"].(string)
}

func mapOf(v any) map[string]any { m, _ := v.(map[string]any); return m }

const hookURL = "https://hooks.example.com/mail?key=hunter2"

func (h *hookHarness) settings(name string, more map[string]any) map[string]any {
	s := map[string]any{"apiKeyId": h.key, "name": name, "url": hookURL, "events": []string{"mail.received"}}
	for k, v := range more {
		if v == nil {
			delete(s, k)
		} else {
			s[k] = v
		}
	}
	return s
}

func (h *hookHarness) create(t *testing.T, name string, more map[string]any) (map[string]any, map[string]any) {
	t.Helper()
	res := call(t, h.api.webhookSet, h.user, map[string]any{"create": map[string]any{"w": h.settings(name, more)}})
	return mapOf(mapOf(res["created"])["w"]), mapOf(mapOf(res["notCreated"])["w"])
}

func (h *hookHarness) made(t *testing.T, name string, more map[string]any) (id, secret string) {
	t.Helper()
	w, refused := h.create(t, name, more)
	if w == nil {
		t.Fatalf("webhook %q was not made: %v", name, refused)
	}
	return w["id"].(string), w["secret"].(string)
}

// update returns what the client was told, or the refusal.
func (h *hookHarness) update(t *testing.T, id string, patch map[string]any) (told, refused map[string]any) {
	t.Helper()
	res := call(t, h.api.webhookSet, h.user, map[string]any{"update": map[string]any{id: patch}})
	if r := mapOf(mapOf(res["notUpdated"])[id]); r != nil {
		return nil, r
	}
	if !mapHasKey(res, "updated", id) {
		t.Fatalf("update of %s is in neither answer: %v", id, res)
	}
	return mapOf(mapOf(res["updated"])[id]), nil
}

func (h *hookHarness) get(t *testing.T, id string) map[string]any {
	t.Helper()
	list := asArr(call(t, h.api.webhookGet, h.user, map[string]any{"ids": []string{id}})["list"])
	if len(list) != 1 {
		t.Fatalf("webhook %s: %v", id, list)
	}
	return list[0].(map[string]any)
}

func (h *hookHarness) test(t *testing.T, id string) map[string]any {
	t.Helper()
	return call(t, h.api.webhookTest, h.user, map[string]any{"id": id})
}

func (h *hookHarness) row(t *testing.T, id, column string) string {
	t.Helper()
	var v string
	if err := h.super.QueryRow(context.Background(), `SELECT COALESCE(`+column+`::text, '') FROM app.webhooks WHERE id = $1`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWebhookLife(t *testing.T) {
	h := newHookHarness(t)
	w, refused := h.create(t, "  Automation ", map[string]any{"events": []string{"mail.changed", "mail.received", "mail.changed"}})
	if refused != nil {
		t.Fatalf("refused: %v", refused)
	}
	secret, _ := w["secret"].(string)
	if !strings.HasPrefix(secret, "whsec_") || w["state"] != "new" || w["name"] != "Automation" || w["url"] != hookURL ||
		w["host"] != "hooks.example.com" || w["includeDetails"] != false || fmt.Sprint(w["events"]) != "[mail.received mail.changed]" {
		t.Fatalf("created = %v", w)
	}
	id := w["id"].(string)

	// It cannot be turned on without a test. A refused test leaves it as it is.
	if _, r := h.update(t, id, map[string]any{"enabled": true}); r["type"] != "invalidProperties" {
		t.Errorf("turned on without a test: %v", r)
	}
	h.rec.result = webhook.Result{Reason: webhook.ReasonStatus, Status: 500}
	res := h.test(t, id)
	if at := mapOf(res["attempt"]); res["state"] != "new" || at["accepted"] != false || at["reason"] != "status" || at["status"] != 500.0 || at["event"] != "webhook.test" {
		t.Errorf("a refused test = %v", res)
	}
	if h.row(t, id, "state") != "new" {
		t.Error("a refused test turned it on")
	}

	// An accepted one does.
	h.rec.result = webhook.Result{Status: 204}
	if res := h.test(t, id); res["state"] != "on" || mapOf(res["attempt"])["accepted"] != true {
		t.Errorf("an accepted test = %v", res)
	}
	q := h.rec.got[1]
	var said map[string]any
	if err := json.Unmarshal(q.Body, &said); err != nil || said["type"] != "webhook.test" || said["timestamp"] == nil || len(mapOf(said["data"])) != 0 {
		t.Errorf("the test says %s", q.Body)
	}
	if q.Address != hookURL || len(q.Secrets) != 1 || q.Secrets[0] != secret || h.rec.got[0].ID == q.ID {
		t.Errorf("the test went to %q with %d secrets, id %s after %s", q.Address, len(q.Secrets), q.ID, h.rec.got[0].ID)
	}
	got := h.get(t, id)
	if got["state"] != "on" || got["paused"] != false || mapOf(got["lastAttempt"])["deliveryId"] != q.ID || h.row(t, id, "resync") != "false" {
		t.Errorf("get = %v", got)
	}
	att := call(t, h.api.webhookGetAttempts, h.user, map[string]any{"id": id})
	if l := asArr(att["list"]); len(l) != 2 || l[0].(map[string]any)["status"] != 204.0 || l[1].(map[string]any)["status"] != 500.0 || att["kept"] != 50.0 {
		t.Errorf("attempts = %v", att)
	}

	// Off, and on again: from the newest change, saying that something was missed.
	if told, _ := h.update(t, id, map[string]any{"enabled": false}); told["state"] != "off" || told["offReason"] != "user" {
		t.Errorf("turned off: told %v", told)
	}
	if _, err := h.super.Exec(context.Background(), `INSERT INTO app.change_seq (user_id, object_type, last_seq) VALUES ($1, 'Email', 41)
		ON CONFLICT (user_id, object_type) DO UPDATE SET last_seq = 41`, h.user.String()); err != nil {
		t.Fatal(err)
	}
	if told, _ := h.update(t, id, map[string]any{"enabled": true}); told["state"] != "on" || told["offReason"] != nil {
		t.Errorf("turned on: told %v", told)
	}
	if h.row(t, id, "position") != "41" || h.row(t, id, "resync") != "true" {
		t.Errorf("on again at %s, resync %s; want 41, true", h.row(t, id, "position"), h.row(t, id, "resync"))
	}

	// A new address needs a new test. The same one does not.
	if told, r := h.update(t, id, map[string]any{"url": hookURL, "name": "Renamed", "includeDetails": true}); told != nil || r != nil {
		t.Errorf("the same address: %v %v", told, r)
	}
	if g := h.get(t, id); g["state"] != "on" || g["name"] != "Renamed" || g["includeDetails"] != true {
		t.Errorf("after the same address: %v", g)
	}
	if _, r := h.update(t, id, map[string]any{"name": "Renamed"}); r != nil {
		t.Errorf("its own name counts as taken: %v", r)
	}
	if told, _ := h.update(t, id, map[string]any{"url": "https://other.example.com/"}); told["state"] != "new" {
		t.Errorf("a new address: told %v", told)
	}
	if g := h.get(t, id); g["host"] != "other.example.com" || g["url"] != "https://other.example.com/" {
		t.Errorf("a new address: %v", g)
	}

	res = call(t, h.api.webhookSet, h.user, map[string]any{"destroy": []string{id, "nonsense", store.NewULID().String()}})
	if !strInArr(res["destroyed"], id) || len(mapOf(res["notDestroyed"])) != 2 {
		t.Errorf("destroy = %v", res)
	}
	if nf := asArr(call(t, h.api.webhookGet, h.user, map[string]any{"ids": []string{id}})["notFound"]); len(nf) != 1 {
		t.Errorf("after delete notFound = %v", nf)
	}
}

func TestWebhookSecretIsShownOnce(t *testing.T) {
	h := newHookHarness(t)
	id, first := h.made(t, "a", nil)
	h.test(t, id)
	told, _ := h.update(t, id, map[string]any{"newSecret": true})
	second, _ := told["secret"].(string)
	if !strings.HasPrefix(second, "whsec_") || second == first || told["state"] != nil {
		t.Fatalf("newSecret told %v", told)
	}
	// Both sign for a day, the new one first; then only the new one.
	h.test(t, id)
	if s := h.rec.got[1].Secrets; len(s) != 2 || s[0] != second || s[1] != first {
		t.Errorf("after a change %d secrets sign", len(s))
	}
	var hours float64
	_ = h.super.QueryRow(context.Background(), `SELECT extract(epoch FROM old_secret_until - now())/3600 FROM app.webhooks WHERE id = $1`, id).Scan(&hours)
	if hours < 23.9 || hours > 24 {
		t.Errorf("the old secret signs for %.1f hours", hours)
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.webhooks SET old_secret_until = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	h.test(t, id)
	if s := h.rec.got[2].Secrets; len(s) != 1 || s[0] != second {
		t.Errorf("a day later %d secrets sign", len(s))
	}

	// Nothing returns, stores or audits it in the clear, and the address only where its
	// owner asks for it.
	get := string(mustJSON(t, h.get(t, id)))
	att := string(mustJSON(t, call(t, h.api.webhookGetAttempts, h.user, map[string]any{"id": id})))
	var stored, audit string
	if err := h.super.QueryRow(context.Background(), `SELECT string_agg(w::text || encode(secret_ct, 'escape') || encode(address_ct, 'escape'), ' ') FROM app.webhooks w WHERE user_id = $1`, h.user.String()).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if err := h.super.QueryRow(context.Background(), `SELECT string_agg(a::text, ' ') FROM app.audit_log a WHERE user_id = $1`, h.user.String()).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"get": get, "attempts": att, "the table": stored, "the audit log": audit} {
		for _, s := range []string{first, second} {
			if strings.Contains(text, strings.TrimPrefix(s, "whsec_")) {
				t.Errorf("%s holds a secret", name)
			}
		}
		if name != "get" && strings.Contains(text, "hunter2") {
			t.Errorf("%s holds the address", name)
		}
	}
	for _, action := range []string{"webhook_create", "webhook_on", "webhook_new_secret"} {
		if !strings.Contains(audit, "api_key."+action) {
			t.Errorf("the audit log lacks %s", action)
		}
	}
	if !strings.Contains(audit, "hooks.example.com") {
		t.Error("the audit log does not name the host (and the check above proves nothing)")
	}
}

func TestWebhookSettingsAreChecked(t *testing.T) {
	h := newHookHarness(t)
	h.made(t, "taken", nil)
	acct := ""
	if err := h.super.QueryRow(context.Background(), `SELECT id FROM app.accounts WHERE user_id = $1 LIMIT 1`, h.user.String()).Scan(&acct); err != nil {
		t.Fatal(err)
	}
	noMail := h.newKey(t, "no mail", map[string]any{"scopes": []string{"contacts:read"}})
	limited := h.newKey(t, "limited", map[string]any{"accountIds": []string{acct}})
	revoked := h.newKey(t, "revoked", nil)
	call(t, h.api.apiKeySet, h.user, map[string]any{"destroy": []string{revoked}})
	for _, c := range []struct {
		name, property string
		more           map[string]any
	}{
		{"no key", "", map[string]any{"apiKeyId": nil}},
		{"no url", "", map[string]any{"url": nil}},
		{"no events", "", map[string]any{"events": nil}},
		{"an unknown key", "apiKeyId", map[string]any{"apiKeyId": store.NewULID().String()}},
		{"a key that is no id", "apiKeyId", map[string]any{"apiKeyId": "x"}},
		{"a revoked key", "apiKeyId", map[string]any{"apiKeyId": revoked}},
		{"a key that cannot read mail", "events", map[string]any{"apiKeyId": noMail}},
		{"deletions for a limited key", "events", map[string]any{"apiKeyId": limited, "events": []string{"mail.received", "mail.deleted"}}},
		{"an empty choice", "events", map[string]any{"events": []string{}}},
		{"an unknown event", "events", map[string]any{"events": []string{"mail.received", "mail.read"}}},
		{"http", "url", map[string]any{"url": "http://hooks.example.com/"}},
		{"a private address", "url", map[string]any{"url": "https://10.0.0.1/"}},
		{"an empty name", "name", map[string]any{"name": "  "}},
		{"a long name", "name", map[string]any{"name": strings.Repeat("ä", 101)}},
		{"a name with a control character", "name", map[string]any{"name": "a\u202eb"}},
		{"started at once", "enabled", map[string]any{"enabled": true}},
		{"its own secret", "enabled", map[string]any{"newSecret": true}},
		{"a misspelled property", "", map[string]any{"includeDetail": true}},
	} {
		w, r := h.create(t, "n", c.more)
		if w != nil || r["type"] != "invalidProperties" || r["description"] == "" || (c.property != "" && !strInArr(r["properties"], c.property)) {
			t.Errorf("%s: made %v, refused %v", c.name, w != nil, r)
		}
	}
	if _, r := h.create(t, "taken", nil); r["type"] != "alreadyExists" {
		t.Errorf("a name that is taken: %v", r)
	}
	// The same rules on an update, and the longest name is a name.
	id, _ := h.made(t, strings.Repeat("ä", 100), map[string]any{"apiKeyId": limited})
	for name, patch := range map[string]map[string]any{
		"name": {"name": ""}, "url": {"url": "ftp://x.example.com"}, "events": {"events": []string{"mail.deleted"}}, "apiKeyId": {"apiKeyId": h.key},
	} {
		if _, r := h.update(t, id, patch); !strInArr(r["properties"], name) {
			t.Errorf("update %v: %v", patch, r)
		}
	}
	if _, r := h.update(t, id, map[string]any{"name": "taken"}); r["type"] != "alreadyExists" {
		t.Errorf("renamed to a name that is taken: %v", r)
	}
	if _, r := h.update(t, store.NewULID().String(), map[string]any{"name": "x"}); r["type"] != "notFound" {
		t.Errorf("an unknown webhook: %v", r)
	}
}

func TestWebhookLimits(t *testing.T) {
	h := newHookHarness(t)
	second, third := h.newKey(t, "second", nil), h.newKey(t, "third", nil)
	n := 0
	fill := func(key string, count int) {
		for range count {
			n++
			h.made(t, fmt.Sprint("w", n), map[string]any{"apiKeyId": key})
		}
	}
	fill(h.key, 5)
	if _, r := h.create(t, "sixth", nil); r["type"] != "forbidden" {
		t.Errorf("a sixth of one key: %v", r)
	}
	fill(second, 5)
	if _, r := h.create(t, "eleventh", map[string]any{"apiKeyId": third}); r["type"] != "forbidden" {
		t.Errorf("an eleventh: %v", r)
	}
}

func TestWebhooksEndWithTheirKey(t *testing.T) {
	h := newHookHarness(t)
	other := h.newKey(t, "other", nil)
	id, _ := h.made(t, "a", nil)
	stays, _ := h.made(t, "b", map[string]any{"apiKeyId": other})
	h.test(t, id)

	call(t, h.api.apiKeySet, h.user, map[string]any{"update": map[string]any{h.key: map[string]any{"suspended": true}}})
	if g := h.get(t, id); g["paused"] != true || g["state"] != "on" {
		t.Errorf("with its key suspended: %v", g)
	}
	if g := h.get(t, stays); g["paused"] != false {
		t.Errorf("another key's webhook: %v", g)
	}

	// Revoking, seen from inside the transaction that does it.
	kid := ulid.MustParse(h.key)
	undo := errors.New("undo")
	err := h.store.UserTx(context.Background(), h.user, func(tx *store.UserTx) error {
		if _, err := tx.RevokeAPIKey(context.Background(), kid); err != nil {
			return err
		}
		left, err := tx.ListWebhooks(context.Background())
		if err != nil {
			return err
		}
		if len(left) != 1 || left[0].ID.String() != stays {
			t.Errorf("in the revoking transaction %d webhooks are left", len(left))
		}
		return undo
	})
	if !errors.Is(err, undo) {
		t.Fatal(err)
	}
	h.get(t, id) // undone together
	call(t, h.api.apiKeySet, h.user, map[string]any{"destroy": []string{h.key}})
	var hooks, attempts int
	_ = h.super.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM app.webhooks WHERE user_id = $1), (SELECT count(*) FROM app.webhook_attempts WHERE user_id = $1)`, h.user.String()).Scan(&hooks, &attempts)
	if hooks != 1 || attempts != 0 {
		t.Errorf("after the revocation: %d webhooks, %d attempts; want 1 and 0", hooks, attempts)
	}
	// Below the API too.
	err = h.store.UserTx(context.Background(), h.user, func(tx *store.UserTx) error {
		return tx.CreateWebhook(context.Background(), store.Webhook{ID: store.NewULID(), KeyID: kid, Name: "late",
			AddressCT: []byte{1}, SecretCT: []byte{1}, Host: "x", Events: []string{"mail.received"}})
	})
	if !errors.Is(err, store.ErrWebhookKey) {
		t.Errorf("a webhook for a revoked key: %v", err)
	}
}

// What changes while the receiver is thinking.
func TestWebhookTestMeetsAChange(t *testing.T) {
	h := newHookHarness(t)
	id, _ := h.made(t, "a", nil)
	h.rec.during = func() { h.rec.during = nil; h.update(t, id, map[string]any{"url": "https://elsewhere.example.com/"}) }
	if res := h.test(t, id); res["state"] != "new" || h.row(t, id, "state") != "new" {
		t.Errorf("a test of the old address turned on the new one: %v", res)
	}
	h.rec.during = func() { h.rec.during = nil; call(t, h.api.webhookSet, h.user, map[string]any{"destroy": []string{id}}) }
	if _, mErr := h.api.webhookTest(context.Background(), h.user, mustJSON(t, map[string]any{"id": id})); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("deleted meanwhile: %+v", mErr)
	}
	// One that is off stays off: only the person turns it on again.
	id, _ = h.made(t, "b", nil)
	h.test(t, id)
	h.update(t, id, map[string]any{"enabled": false})
	if res := h.test(t, id); res["state"] != "off" || h.row(t, id, "off_reason") != "user" {
		t.Errorf("a test turned a webhook on that was off: %v", res)
	}
}

func TestWebhookTestsAreLimited(t *testing.T) {
	h := newHookHarness(t)
	for i := range webhookTestsPerWindow {
		id, _ := h.made(t, fmt.Sprint(i), nil)
		h.test(t, id)
		// Making it again does not start the count again.
		call(t, h.api.webhookSet, h.user, map[string]any{"destroy": []string{id}})
	}
	id, _ := h.made(t, "last", nil)
	if _, mErr := h.api.webhookTest(context.Background(), h.user, mustJSON(t, map[string]any{"id": id})); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("one more test: %+v, want forbidden", mErr)
	}
	if len(h.rec.got) != webhookTestsPerWindow {
		t.Errorf("%d requests were sent", len(h.rec.got))
	}
	now := time.Now()
	if !h.api.webhooks.tests.allow(store.NewULID(), now) || !h.api.webhooks.tests.allow(h.user, now.Add(webhookTestWindow)) {
		t.Error("another user, or a minute later, is limited too")
	}
	if n := len(h.api.webhooks.tests.sent); n != 1 {
		t.Errorf("%d users are remembered, want only the one who tested in the last minute", n)
	}
}

// Each webhook shows its own last request, whoever's comes last.
func TestWebhookLastAttemptIsItsOwn(t *testing.T) {
	h := newHookHarness(t)
	var ids []string
	for i, status := range []int{201, 202, 203} {
		id, _ := h.made(t, fmt.Sprint("hook", i), nil)
		h.rec.result = webhook.Result{Status: status}
		h.test(t, id)
		ids = append(ids, id)
	}
	for i, id := range ids {
		if got := mapOf(h.get(t, id)["lastAttempt"])["status"]; got != float64(201+i) {
			t.Errorf("webhook %d shows an attempt answered with %v, want %d", i, got, 201+i)
		}
	}
}

func TestWebhookAttemptsKept(t *testing.T) {
	h := newHookHarness(t)
	id, _ := h.made(t, "a", nil)
	other, _ := h.made(t, "b", nil)
	hid, now := ulid.MustParse(id), time.Now()
	add := func(hook ulid.ULID, at time.Time) {
		t.Helper()
		if err := h.store.UserTx(context.Background(), h.user, func(tx *store.UserTx) error {
			return tx.RecordWebhookAttempt(context.Background(), store.WebhookAttempt{WebhookID: hook, DeliveryID: store.NewULID(), At: at, Event: store.WebhookMailReceived, Messages: 3, Status: 200})
		}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(hook string) int {
		return len(asArr(call(t, h.api.webhookGetAttempts, h.user, map[string]any{"id": hook})["list"]))
	}
	add(ulid.MustParse(other), now.Add(-40*24*time.Hour))
	add(hid, now.Add(-31*24*time.Hour))
	add(hid, now.Add(-29*24*time.Hour))
	add(hid, now)
	if n := count(id); n != 2 {
		t.Errorf("%d kept, want 2: one is older than 30 days", n)
	}
	for i := range 55 {
		add(hid, now.Add(time.Duration(i)*time.Second))
	}
	if n := count(id); n != 50 {
		t.Errorf("%d kept, want 50", n)
	}
	if n := count(other); n != 1 {
		t.Errorf("another webhook's: %d, want 1", n)
	}
}

func TestWebhooksAreForAPersonInABrowser(t *testing.T) {
	h := newHookHarness(t)
	_, bctx := makeSession(t, h.apiHarness, h.user, uaFirefoxLinux, "192.0.2.5", nil)
	_, dctx := makeDevice(t, h.apiHarness, h.user, "phone")
	keyCtx := withPrincipal(auth.ContextWithKeyForTest(context.Background(), h.user, ulid.MustParse(h.key)),
		newPrincipal(store.APIKey{ID: ulid.MustParse(h.key), Scopes: allScopes}, ""))
	for name, fn := range map[string]methodFn{"Webhook/get": h.api.webhookGet, "Webhook/set": h.api.webhookSet,
		"Webhook/test": h.api.webhookTest, "Webhook/getAttempts": h.api.webhookGetAttempts} {
		args := json.RawMessage(`{"id":"x"}`)
		for who, c := range map[string]struct {
			ctx  context.Context
			want string
		}{"a key": {keyCtx, errForbidden}, "a device": {dctx, errBrowserRequired}} {
			if _, mErr := h.api.invoke(c.ctx, h.user, name, args, fn); mErr == nil || mErr.Type != c.want {
				t.Errorf("%s by %s through invoke: %+v", name, who, mErr)
			}
			if _, mErr := fn(c.ctx, h.user, args); mErr == nil || mErr.Type != c.want {
				t.Errorf("%s by %s at the handler: %+v", name, who, mErr)
			}
		}
		if _, mErr := h.api.invoke(bctx, h.user, name, args, fn); mErr != nil && mErr.Type != errInvalidArguments {
			t.Errorf("%s by a browser: %+v", name, mErr)
		}
	}
	// Turned off by the operator.
	h.api.webhooks = nil
	if _, mErr := h.api.webhookGet(bctx, h.user, json.RawMessage(`{}`)); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("turned off: %+v", mErr)
	}
	if err := h.api.validateUsing([]string{capCore, capWebhooks}); err == nil {
		t.Error("turned off: the capability is accepted")
	}
	h.withHooks()
	if err := h.api.validateUsing([]string{capCore, capWebhooks}); err != nil {
		t.Errorf("turned on: %v", err)
	}
}
