// SPDX-License-Identifier: AGPL-3.0-only

// Package assist is the optional AI tier (ADR-068): it asks a language model the
// operator set up, for a person who turned AI help on, within their daily limit.
//
// It is the only way from mail to a model. Service.Ask holds every rule that does not
// depend on the feature: consent is read right before the call, the tokens are reserved
// before it, and each call is recorded. What a model returns is text to show. Nothing
// here acts on it, and nothing here stores it.
package assist

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/config"
	"mailroom/internal/store"
)

// Refusals of Ask. A call over the limit is refused with a *store.AIBudgetError.
var (
	// ErrOff: this person has not turned AI help on, or turned it off.
	ErrOff = errors.New("assist: AI help is off")
	// ErrAskAgain: what they agreed to has changed since.
	ErrAskAgain = errors.New("assist: the language model changed since it was agreed to")
	// ErrBusy: a call of theirs is still running.
	ErrBusy = errors.New("assist: another question is still being answered")
	// ErrUnknownProvider: there is no such provider with this host and model.
	ErrUnknownProvider = errors.New("assist: no such language model")
)

type model struct {
	conf   config.AIProvider
	client Provider
}

// Service asks models.
type Service struct {
	st     *store.Store
	log    *slog.Logger
	models []model
	limit  int64
	slots  chan struct{} // calls of the whole server

	mu      sync.Mutex
	running map[ulid.ULID]context.CancelFunc // the one call of each person
}

// New returns nil when there is nothing to ask: no provider, or a limit of zero.
func New(st *store.Store, log *slog.Logger, providers []config.AIProvider, dailyTokens int64, maxCalls int) *Service {
	if len(providers) == 0 || dailyTokens <= 0 {
		return nil
	}
	s := &Service{
		st: st, log: log, limit: dailyTokens,
		slots:   make(chan struct{}, max(maxCalls, 1)),
		running: map[ulid.ULID]context.CancelFunc{},
	}
	for _, p := range providers {
		s.models = append(s.models, model{conf: p, client: newOpenAI(p)})
	}
	return s
}

// SetProvider replaces the client of a named provider. It is for tests.
func (s *Service) SetProvider(name string, p Provider) {
	for i := range s.models {
		if s.models[i].conf.Name == name {
			s.models[i].client = p
		}
	}
}

// Providers is what people can choose from.
func (s *Service) Providers() []config.AIProvider {
	out := make([]config.AIProvider, len(s.models))
	for i, m := range s.models {
		out[i] = m.conf
	}
	return out
}

func (s *Service) find(name string) *model {
	for i := range s.models {
		if s.models[i].conf.Name == name {
			return &s.models[i]
		}
	}
	return nil
}

// usable is the model a consent allows, or why there is none. A model on the operator's
// network can be replaced without asking again. An outside one cannot: consent is for
// one company's host and one model (ADR-068 section 3).
func (s *Service) usable(c *store.AIConsent) (*model, error) {
	if c == nil {
		return nil, ErrOff
	}
	m := s.find(c.Provider)
	if m == nil {
		return nil, ErrOff
	}
	if !m.conf.Local && (!c.External || c.Host != m.conf.Host || c.Model != m.conf.Model) {
		return nil, ErrAskAgain
	}
	return m, nil
}

// Settings is where a person stands.
type Settings struct {
	// Consent is what they agreed to, or nil when AI help is off. AskAgain: it does
	// not count now, because the provider changed.
	Consent  *store.AIConsent
	AskAgain bool
	// Limit and Used are tokens in the last 24 hours.
	Limit, Used int64
}

// Settings reads where a person stands.
func (s *Service) Settings(ctx context.Context, userID ulid.ULID) (Settings, error) {
	out := Settings{Limit: s.limit}
	err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		c, err := tx.AIConsent(ctx)
		if err != nil {
			return err
		}
		switch _, err := s.usable(c); {
		case errors.Is(err, ErrAskAgain):
			out.Consent, out.AskAgain = c, true
		case err == nil:
			out.Consent = c
		}
		out.Used, err = tx.AIUsed(ctx)
		return err
	})
	return out, err
}

// TurnOn records that a person chose a provider. host and model are the ones they were
// shown: if they are no longer right, nothing is recorded.
func (s *Service) TurnOn(ctx context.Context, userID ulid.ULID, name, host, modelName string) error {
	m := s.find(name)
	if m == nil || m.conf.Host != host || m.conf.Model != modelName {
		return ErrUnknownProvider
	}
	if err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		return tx.GiveAIConsent(ctx, store.AIConsent{
			Provider: name, Host: host, Model: modelName, External: !m.conf.Local,
		})
	}); err != nil {
		return err
	}
	s.stop(userID) // it was for the provider they had before
	return nil
}

// TurnOff withdraws consent and stops a call that is running.
func (s *Service) TurnOff(ctx context.Context, userID ulid.ULID) error {
	if err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error { return tx.WithdrawAIConsent(ctx) }); err != nil {
		return err
	}
	s.stop(userID)
	return nil
}

func (s *Service) stop(userID ulid.ULID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel := s.running[userID]; cancel != nil {
		cancel()
	}
}

// Model is the model a person's questions go to now, or why there is none. It is for
// measuring a prompt; Ask looks again before it sends one.
func (s *Service) Model(ctx context.Context, userID ulid.ULID) (config.AIProvider, error) {
	var m *model
	err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		c, err := tx.AIConsent(ctx)
		if err != nil {
			return err
		}
		m, err = s.usable(c)
		return err
	})
	if err != nil {
		return config.AIProvider{}, err
	}
	return m.conf, nil
}

// Room is how many tokens of mail fit into a question of m, beside the instructions and
// an answer of answer tokens.
func Room(m config.AIProvider, instructions string, answer int) int64 {
	return int64(m.ContextTokens) - int64(min(answer, m.MaxAnswerTokens)) - EstimateTokens(instructions) - 50
}

// Question is one call.
type Question struct {
	// Feature names what it is for, in Activity.
	Feature string
	// Messages is how many messages' text the prompt holds.
	Messages int
	Prompt   Prompt
}

// Ask sends a question to the person's model.
//
// The order is what makes it safe. The call is registered first, so that TurnOff can
// stop it. Consent is then read in the transaction that reserves the tokens, right
// before the connection: a withdrawal before that is seen here, and one after it
// cancels the call.
func (s *Service) Ask(ctx context.Context, userID ulid.ULID, q Question, onText func(string)) (Answer, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.running[userID] != nil {
		s.mu.Unlock()
		return Answer{}, ErrBusy
	}
	s.running[userID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, userID)
		s.mu.Unlock()
	}()

	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return Answer{}, ctx.Err()
	}

	var m *model
	var id ulid.ULID
	if err := s.st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		c, err := tx.AIConsent(ctx)
		if err != nil {
			return err
		}
		if m, err = s.usable(c); err != nil {
			return err
		}
		if q.Prompt.MaxTokens <= 0 || q.Prompt.MaxTokens > m.conf.MaxAnswerTokens {
			q.Prompt.MaxTokens = m.conf.MaxAnswerTokens
		}
		id, err = tx.ReserveAI(ctx, store.AICall{
			Provider: m.conf.Name, External: !m.conf.Local, Feature: q.Feature, Messages: q.Messages,
			Tokens: EstimateTokens(q.Prompt.System) + EstimateTokens(q.Prompt.User) + int64(q.Prompt.MaxTokens),
		}, s.limit)
		return err
	}); err != nil {
		return Answer{}, err
	}

	callCtx, cancelCall := context.WithTimeout(ctx, m.conf.Timeout())
	defer cancelCall()
	a, askErr := m.client.Ask(callCtx, q.Prompt, onText)

	outcome := store.AIUsageOK
	switch {
	case askErr == nil:
	case ctx.Err() != nil:
		outcome = store.AIUsageCancelled
	default:
		outcome = store.AIUsageFailed
		// The error names the provider and a status, never what it said.
		s.log.Warn("ai help: call failed", "provider", m.conf.Name, "feature", q.Feature, "err", askErr)
	}
	used := a.Tokens
	if used == nil && !a.Connected && askErr != nil {
		used = new(int64) // it never got there
	}
	// The person may have closed the page: record the call all the same.
	end, cancelEnd := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelEnd()
	if err := s.st.UserTx(end, userID, func(tx *store.UserTx) error {
		return tx.SettleAI(end, id, outcome, used)
	}); err != nil {
		s.log.Error("ai help: recording a call failed; its reservation stands", "err", err)
	}
	if askErr != nil && ctx.Err() != nil {
		return a, ctx.Err()
	}
	return a, askErr
}
