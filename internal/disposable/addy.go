// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// addy is addy.io, hosted or not: https://app.addy.io/docs/
type addy struct{ api }

func (s *addy) Check(ctx context.Context) error {
	return s.call(ctx, http.MethodGet, "/api/v1/account-details", nil, nil, http.StatusOK)
}

// Create uses the domain and the form of address the person chose there.
func (s *addy) Create(ctx context.Context, r Request) (Address, error) {
	var opts struct {
		Domain string `json:"defaultAliasDomain"`
		Format string `json:"defaultAliasFormat"`
	}
	if err := s.call(ctx, http.MethodGet, "/api/v1/domain-options", nil, &opts, http.StatusOK); err != nil {
		return Address{}, err
	}
	if opts.Domain == "" {
		return Address{}, ErrReach
	}
	in := map[string]string{"domain": opts.Domain, "description": r.Note}
	if opts.Format != "" && opts.Format != "custom" { // custom needs a name of ours
		in["format"] = opts.Format
	}
	var got struct {
		Data struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"data"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/aliases", in, &got, http.StatusCreated); err != nil {
		return Address{}, err
	}
	email := PlainAddress(got.Data.Email)
	if got.Data.ID == "" || email == "" {
		return Address{}, ErrReach
	}
	return Address{ID: got.Data.ID, Email: email}, nil
}

func (s *addy) SetEnabled(ctx context.Context, a Address, on bool) error {
	if on {
		return s.call(ctx, http.MethodPost, "/api/v1/active-aliases", map[string]string{"id": a.ID}, nil, http.StatusOK)
	}
	return s.call(ctx, http.MethodDelete, "/api/v1/active-aliases/"+url.PathEscape(a.ID), nil, nil, http.StatusNoContent)
}

func (s *addy) Delete(ctx context.Context, a Address) error {
	return gone(s.call(ctx, http.MethodDelete, "/api/v1/aliases/"+url.PathEscape(a.ID), nil, nil, http.StatusNoContent))
}

// Relay is written, not asked for: shop@me.example and hello@store.example make
// shop+hello=store.example@me.example (https://addy.io/help/sending-email-from-an-alias/).
func (s *addy) Relay(_ context.Context, a Address, recipient string) (string, error) {
	local, domain, ok := strings.Cut(a.Email, "@")
	to := PlainAddress(recipient)
	i := strings.LastIndex(to, "@")
	if !ok || i < 1 {
		return "", ErrRefused
	}
	if r := PlainAddress(local + "+" + to[:i] + "=" + to[i+1:] + "@" + domain); r != "" {
		return r, nil
	}
	return "", ErrRefused
}
