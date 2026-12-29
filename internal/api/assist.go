// SPDX-License-Identifier: AGPL-3.0-only

package api

// Assist/get, /turnOn and /turnOff (#353, ADR-068): whether a person uses AI help, and
// with which of the language models the operator set up. The features that ask a model
// are elsewhere; every one of them goes through assist.Service.Ask.

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/assist"
)

// WithAssist wires AI help. A nil service leaves it off.
func WithAssist(s *assist.Service) Option { return func(a *API) { a.assist = s } }

// assistCapability lists what a person can choose from, never an address or a key.
func (a *API) assistCapability() map[string]any {
	list := []map[string]any{}
	for _, p := range a.assist.Providers() {
		list = append(list, map[string]any{
			"name": p.Name, "host": p.Host, "model": p.Model, "isExternal": !p.Local,
		})
	}
	return map[string]any{"providers": list}
}

type assistAgreement struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	Model      string `json:"model"`
	IsExternal bool   `json:"isExternal"`
	AgreedAt   string `json:"agreedAt"`
}

type assistResult struct {
	AccountID string `json:"accountId"`
	// Provider is what the person agreed to, or null when AI help is off.
	Provider *assistAgreement `json:"provider"`
	// AskAgain: it does not count now, because the provider's host or model changed.
	AskAgain   bool  `json:"askAgain"`
	TokenLimit int64 `json:"tokenLimit"`
	TokensUsed int64 `json:"tokensUsed"`
}

func (a *API) assistStanding(ctx context.Context, userID ulid.ULID) (json.RawMessage, *MethodError) {
	s, err := a.assist.Settings(ctx, userID)
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	out := assistResult{AccountID: userID.String(), AskAgain: s.AskAgain, TokenLimit: s.Limit, TokensUsed: s.Used}
	if c := s.Consent; c != nil {
		out.Provider = &assistAgreement{Name: c.Provider, Host: c.Host, Model: c.Model, IsExternal: c.External, AgreedAt: jmapDate(c.GivenAt)}
	}
	return mustMarshal(out), nil
}

// assistCall is what the three methods have in common.
func (a *API) assistCall(ctx context.Context, userID ulid.ULID, method string, rawArgs json.RawMessage, args any) *MethodError {
	if mErr := sessionOnlyGuard(ctx, method); mErr != nil {
		return mErr
	}
	if a.assist == nil {
		return &MethodError{Type: errUnknownMethod}
	}
	var acct struct {
		AccountID string `json:"accountId"`
	}
	for _, v := range []any{&acct, args} {
		if v == nil {
			continue
		}
		if err := json.Unmarshal(rawArgs, v); err != nil {
			return &MethodError{Type: errInvalidArguments, Description: err.Error()}
		}
	}
	return resolveAccount(userID, acct.AccountID)
}

func (a *API) assistGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.assistCall(ctx, userID, "Assist/get", rawArgs, nil); mErr != nil {
		return nil, mErr
	}
	return a.assistStanding(ctx, userID)
}

// assistTurnOn records what the person agreed to. The client sends back the host and
// the model it showed, so nobody agrees to something other than what they read.
func (a *API) assistTurnOn(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		Name  string `json:"name"`
		Host  string `json:"host"`
		Model string `json:"model"`
	}
	if mErr := a.assistCall(ctx, userID, "Assist/turnOn", rawArgs, &args); mErr != nil {
		return nil, mErr
	}
	err := a.assist.TurnOn(ctx, userID, args.Name, args.Host, args.Model)
	if errors.Is(err, assist.ErrUnknownProvider) {
		return nil, &MethodError{Type: errInvalidArguments, Description: "no language model with this name, host and model: read the session again"}
	}
	if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return a.assistStanding(ctx, userID)
}

func (a *API) assistTurnOff(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.assistCall(ctx, userID, "Assist/turnOff", rawArgs, nil); mErr != nil {
		return nil, mErr
	}
	if err := a.assist.TurnOff(ctx, userID); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return a.assistStanding(ctx, userID)
}
