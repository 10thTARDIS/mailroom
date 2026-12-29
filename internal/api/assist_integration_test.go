// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/assist"
	"mailroom/internal/assist/assisttest"
	"mailroom/internal/auth"
	"mailroom/internal/config"
	"mailroom/internal/store"
)

// outsideModel is a provider that counts as an outside company's. The connection
// itself goes to m, which no real outside provider could be at.
func outsideModel(t *testing.T, s *assist.Service, m *assisttest.Model, name string) {
	t.Helper()
	s.SetProvider(name, assist.ProviderFor(m.Local(t, name)))
}

func outside(t *testing.T, name, model string) config.AIProvider {
	return assisttest.Provider(t, map[string]any{"name": name, "url": "https://ai.example.com/v1", "model": model})
}

func (h *composeHarness) assistWith(limit int64, ps ...config.AIProvider) *assist.Service {
	s := assist.New(h.store, slog.New(slog.NewTextHandler(io.Discard, nil)), ps, limit, 4)
	WithAssist(s)(h.api)
	return s
}

func (h *composeHarness) assistDo(t *testing.T, as ulid.ULID, method string, args map[string]any) (map[string]any, *MethodError) {
	t.Helper()
	raw, mErr := h.api.methods[method](context.Background(), as, mustJSON(t, args))
	if mErr != nil {
		return nil, mErr
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func (h *composeHarness) turnOn(t *testing.T, as ulid.ULID, p config.AIProvider) {
	t.Helper()
	if _, mErr := h.assistDo(t, as, "Assist/turnOn", map[string]any{"name": p.Name, "host": p.Host, "model": p.Model}); mErr != nil {
		t.Fatalf("Assist/turnOn: %+v", mErr)
	}
}

// question is a call that needs no more than 700 tokens.
var question = assist.Question{Feature: "test", Messages: 3, Prompt: assist.Prompt{System: "Be brief.", User: "the mail", MaxTokens: 200}}

func usageOf(t *testing.T, h *composeHarness, u ulid.ULID) (n int, outcome string, tokens int64) {
	t.Helper()
	superScan2(t, &rlsHarness{composeHarness: h}, `SELECT count(*), COALESCE((array_agg(outcome ORDER BY id DESC))[1], ''),
		COALESCE((array_agg(tokens ORDER BY id DESC))[1], 0) FROM app.ai_usage WHERE user_id = $1`, []any{u.String()}, &n, &outcome, &tokens)
	return n, outcome, tokens
}

// Mail must not reach an outside company before the person agreed to that company and
// that model. Each refusal is held against the same call with consent, which arrives.
func TestAssistConsentComesFirst(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "assist-"+store.NewULID().String()).UserID
	m := assisttest.New(t)
	there := outside(t, "There", "big")
	s := h.assistWith(10_000, there)
	outsideModel(t, s, m, "There")

	refused := func(why string, want error) {
		t.Helper()
		before := len(m.Requests())
		if _, err := s.Ask(ctx, u, question, nil); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", why, err, want)
		}
		if n := len(m.Requests()); n != before {
			t.Errorf("%s: the provider got %d requests", why, n-before)
		}
	}
	refused("never agreed", assist.ErrOff)
	if n, _, _ := usageOf(t, h, u); n != 0 {
		t.Errorf("a refusal is recorded as a call")
	}

	h.turnOn(t, u, there)
	a, err := s.Ask(ctx, u, question, nil)
	if err != nil || a.Text != "An answer." || len(m.Requests()) != 1 {
		t.Fatalf("after agreeing: %+v, %v, %d requests", a, err, len(m.Requests()))
	}
	if n, outcome, tokens := usageOf(t, h, u); n != 1 || outcome != "ok" || tokens != 42 {
		t.Errorf("recorded %d calls, %s, %d tokens", n, outcome, tokens)
	}

	if _, mErr := h.assistDo(t, u, "Assist/turnOff", nil); mErr != nil {
		t.Fatal(mErr)
	}
	refused("withdrawn", assist.ErrOff)
	h.turnOn(t, u, there)

	// The operator changes the model, then the host, then takes the provider away.
	s = h.assistWith(10_000, outside(t, "There", "bigger"))
	outsideModel(t, s, m, "There")
	refused("another model", assist.ErrAskAgain)
	if got, _ := h.assistDo(t, u, "Assist/get", nil); got["askAgain"] != true {
		t.Errorf("Assist/get = %v, want askAgain", got)
	}
	moved := there
	moved.Host = "other.example.com"
	s = h.assistWith(10_000, moved)
	outsideModel(t, s, m, "There")
	refused("another host", assist.ErrAskAgain)
	s = h.assistWith(10_000, outside(t, "Elsewhere", "big"))
	outsideModel(t, s, m, "Elsewhere")
	refused("no such provider any more", assist.ErrOff)
}

// Agreeing to a provider on the operator's network says nothing about a company, even
// one under the same name.
func TestAssistLocalConsentIsNotForACompany(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "assistlocal-"+store.NewULID().String()).UserID
	m := assisttest.New(t)
	here := m.Local(t, "Model")
	s := h.assistWith(10_000, here)
	if _, err := s.Ask(ctx, u, question, nil); !errors.Is(err, assist.ErrOff) {
		t.Errorf("a local provider was used without being turned on: %v", err)
	}
	h.turnOn(t, u, here)
	here.Model = "another" // the operator may replace a local model
	s = h.assistWith(10_000, here)
	if _, err := s.Ask(ctx, u, question, nil); err != nil {
		t.Errorf("local provider with another model: %v", err)
	}
	company := here
	company.Local = false
	s = h.assistWith(10_000, company)
	outsideModel(t, s, m, "Model")
	if _, err := s.Ask(ctx, u, question, nil); !errors.Is(err, assist.ErrAskAgain) {
		t.Errorf("the same provider declared outside: %v, want ErrAskAgain", err)
	}
	if n := len(m.Requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestAssistTurnOnNeedsWhatWasShown(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "assistshown-"+store.NewULID().String()).UserID
	h.assistWith(10_000, outside(t, "There", "big"))
	for _, args := range []map[string]any{
		{"name": "There", "host": "ai.example.com", "model": "small"},
		{"name": "There", "host": "other.example.com", "model": "big"},
		{"name": "Nowhere", "host": "ai.example.com", "model": "big"}, {},
	} {
		if _, mErr := h.assistDo(t, u, "Assist/turnOn", args); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("turnOn %v = %+v, want invalidArguments", args, mErr)
		}
	}
	if got, mErr := h.assistDo(t, u, "Assist/get", nil); mErr != nil || got["provider"] != nil {
		t.Errorf("Assist/get = %v, %+v", got, mErr)
	}
}

// Turning AI help off stops a call that is running.
func TestAssistTurnOffStopsACall(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "assiststop-"+store.NewULID().String()).UserID
	m := assisttest.New(t)
	m.Hold = make(chan struct{})
	defer close(m.Hold)
	here := m.Local(t, "Here")
	s := h.assistWith(10_000, here)
	h.turnOn(t, u, here)
	started, done := make(chan struct{}, 1), make(chan error, 1)
	go func() {
		_, err := s.Ask(context.Background(), u, question, func(string) { started <- struct{}{} })
		done <- err
	}()
	<-started
	if _, err := s.Ask(context.Background(), u, question, nil); !errors.Is(err, assist.ErrBusy) {
		t.Errorf("a second call at once: %v, want ErrBusy", err)
	}
	if _, mErr := h.assistDo(t, u, "Assist/turnOff", nil); mErr != nil {
		t.Fatal(mErr)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the call ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call went on")
	}
	// The provider said nothing about usage, so what was reserved stands.
	if n, outcome, tokens := usageOf(t, h, u); n != 1 || outcome != "cancelled" || tokens < 200 {
		t.Errorf("recorded %d calls, %s, %d tokens", n, outcome, tokens)
	}
}

func TestAssistLimit(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "assistlimit-"+store.NewULID().String()).UserID
	m := assisttest.New(t)
	m.Tokens = 300
	here := m.Local(t, "Here")
	s := h.assistWith(500, here)
	h.turnOn(t, u, here)
	if _, err := s.Ask(ctx, u, question, nil); err != nil {
		t.Fatal(err)
	}
	var over *store.AIBudgetError
	_, err := s.Ask(ctx, u, question, nil)
	if !errors.As(err, &over) || time.Until(over.FreeAt) < 23*time.Hour || time.Until(over.FreeAt) > 24*time.Hour {
		t.Fatalf("over the limit: %v %+v", err, over)
	}
	big := question
	big.Prompt.User = string(make([]byte, 3000))
	if _, err := s.Ask(ctx, u, big, nil); !errors.As(err, &over) || !over.FreeAt.IsZero() {
		t.Errorf("a question over the whole limit: %v", err)
	}
	if n := len(m.Requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
	if got, _ := h.assistDo(t, u, "Assist/get", nil); got["tokensUsed"] != 300.0 || got["tokenLimit"] != 500.0 {
		t.Errorf("Assist/get = %v", got)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.ai_usage SET created_at = now() - interval '25 hours' WHERE user_id = $1`, u.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ask(ctx, u, question, nil); err != nil {
		t.Errorf("a day later: %v", err)
	}
}

// Reservations at the same moment cannot together pass the limit.
func TestAssistReservationsRace(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "assistrace-"+store.NewULID().String()).UserID
	var wg sync.WaitGroup
	var mu sync.Mutex
	fits := 0
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := h.store.UserTx(ctx, u, func(tx *store.UserTx) error {
				_, err := tx.ReserveAI(ctx, store.AICall{Provider: "Here", Feature: "test", Tokens: 100}, 450)
				return err
			})
			var over *store.AIBudgetError
			switch {
			case err == nil:
				mu.Lock()
				fits++
				mu.Unlock()
			case !errors.As(err, &over):
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if fits != 4 {
		t.Errorf("%d calls of 100 fit under 450, want 4", fits)
	}
}

// A call that never got to the provider costs nothing.
func TestAssistUnreachable(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "assistgone-"+store.NewULID().String()).UserID
	here := assisttest.Provider(t, map[string]any{"name": "Here", "url": "http://127.0.0.1:1/v1", "model": "m", "local": true})
	s := h.assistWith(10_000, here)
	h.turnOn(t, u, here)
	if _, err := s.Ask(context.Background(), u, question, nil); !errors.Is(err, assist.ErrProvider) {
		t.Errorf("got %v", err)
	}
	if n, outcome, tokens := usageOf(t, h, u); n != 1 || outcome != "failed" || tokens != 0 {
		t.Errorf("recorded %d calls, %s, %d tokens", n, outcome, tokens)
	}
}

// Without a language model there is nothing in the API; with one, an API key's session
// still has nothing.
func TestAssistIsAbsentWithoutAProvider(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "assistabsent-"+store.NewULID().String()).UserID
	session := func(p *keyPrincipal) Session {
		t.Helper()
		w := httptest.NewRecorder()
		auth.DevAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p != nil {
				r = r.WithContext(withPrincipal(r.Context(), p))
			}
			h.api.SessionHandler(w, r)
		}), u).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/.well-known/jmap", nil))
		var s Session
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatalf("%v: %s", err, w.Body)
		}
		return s
	}
	has := func(s Session) (bool, bool) {
		_, top := s.Capabilities[capAssist]
		_, acct := s.Accounts[u.String()].AccountCapabilities[capAssist]
		return top, acct
	}
	for name, s := range map[string]*assist.Service{
		"no provider": assist.New(h.store, slog.Default(), nil, 1000, 1),
		"no limit":    assist.New(h.store, slog.Default(), []config.AIProvider{outside(t, "There", "big")}, 0, 1),
	} {
		WithAssist(s)(h.api)
		if top, acct := has(session(nil)); top || acct {
			t.Errorf("%s: the session has the capability", name)
		}
		if err := h.api.validateUsing([]string{capCore, capAssist}); err == nil {
			t.Errorf("%s: a request may use the capability", name)
		}
		for _, m := range []string{"Assist/get", "Assist/turnOn", "Assist/turnOff"} {
			if _, mErr := h.assistDo(t, u, m, map[string]any{}); mErr == nil || mErr.Type != errUnknownMethod {
				t.Errorf("%s: %s = %+v", name, m, mErr)
			}
		}
	}
	h.assistWith(1000, outside(t, "There", "big"))
	s := session(nil)
	if top, acct := has(s); !top || !acct {
		t.Error("control: the session of a person lacks the capability")
	}
	b, _ := json.Marshal(s.Capabilities[capAssist])
	if want := `{"providers":[{"host":"ai.example.com","isExternal":true,"model":"big","name":"There"}],"revision":1,"stability":"experimental"}`; string(b) != want {
		t.Errorf("capability: %s", b)
	}
	if err := h.api.validateUsing([]string{capCore, capAssist}); err != nil {
		t.Errorf("control: %+v", err)
	}
	if top, acct := has(session(&keyPrincipal{key: store.APIKey{Name: "agent"}})); top || acct {
		t.Error("an API key's session has the capability")
	}
}

func TestAssistInActivity(t *testing.T) {
	h := newComposeHarness(t)
	u := seedAPIUser(t, h.super, "assistactivity-"+store.NewULID().String()).UserID
	m := assisttest.New(t)
	here := m.Local(t, "Here")
	s := h.assistWith(10_000, here)
	h.turnOn(t, u, here)
	if _, err := s.Ask(context.Background(), u, question, nil); err != nil {
		t.Fatal(err)
	}
	got, mErr := h.assistDo(t, u, "Activity/list", map[string]any{"sources": []string{"ai_help"}})
	if mErr != nil {
		t.Fatal(mErr)
	}
	list := asArr(got["list"])
	if len(list) != 1 {
		t.Fatalf("activity: %v", got)
	}
	e := list[0].(map[string]any)
	for k, want := range map[string]any{"kind": "ai_help", "outcome": "ok", "keyName": "Here", "method": "test",
		"purpose": "local", "count": 3.0, "tokens": 42.0, "object": nil} {
		if e[k] != want {
			t.Errorf("%s = %v, want %v", k, e[k], want)
		}
	}
}

// A's calls never see or change what B agreed to or used.
func probeAssist(method string) func(t *testing.T, h *rlsHarness, a, b rlsUser) {
	return func(t *testing.T, h *rlsHarness, a, b rlsUser) {
		there := outside(t, "There", "big")
		s := h.assistWith(10_000, there)
		t.Cleanup(func() { h.api.assist = nil })
		// A may have asked something of their own already: the probes share one harness.
		own, err := s.Settings(context.Background(), a.UserID)
		if err != nil {
			t.Fatal(err)
		}
		h.turnOn(t, b.UserID, there)
		if err := h.store.UserTx(context.Background(), b.UserID, func(tx *store.UserTx) error {
			_, err := tx.ReserveAI(context.Background(), store.AICall{Provider: "There", External: true, Feature: "test", Tokens: 77}, 10_000)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		got, mErr := invokeAs(t, h, method, a.UserID, map[string]any{"name": "There", "host": there.Host, "model": there.Model})
		if mErr != nil {
			t.Fatalf("%s: %+v", method, mErr)
		}
		if on := method == "Assist/turnOn"; (got["provider"] != nil) != on || got["tokensUsed"] != float64(own.Used) {
			t.Errorf("%s for A = %v, who used %d", method, got, own.Used)
		}
		st, err := s.Settings(context.Background(), b.UserID)
		if err != nil || st.Consent == nil || st.Used < 77 {
			t.Errorf("%s as A changed B's: %+v, %v", method, st, err)
		}
		if method == "Assist/turnOn" { // the shared harness's A starts without it
			_ = s.TurnOff(context.Background(), a.UserID)
		}
	}
}
