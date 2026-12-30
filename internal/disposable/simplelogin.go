// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// simpleLogin is SimpleLogin, hosted or not:
// https://github.com/simple-login/app/blob/master/docs/api.md
type simpleLogin struct{ api }

func (s *simpleLogin) Check(ctx context.Context) error {
	return s.call(ctx, http.MethodGet, "/api/user_info", nil, nil, http.StatusOK)
}

func (s *simpleLogin) Create(ctx context.Context, r Request) (Address, error) {
	var got struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
	}
	in := map[string]string{"note": r.Note}
	if err := s.call(ctx, http.MethodPost, "/api/alias/random/new", in, &got, http.StatusCreated); err != nil {
		return Address{}, err
	}
	email := PlainAddress(got.Email)
	if got.ID == 0 || email == "" {
		return Address{}, ErrReach
	}
	return Address{ID: strconv.FormatInt(got.ID, 10), Email: email}, nil
}

// SetEnabled: the service can only switch, and says what it switched to.
func (s *simpleLogin) SetEnabled(ctx context.Context, a Address, on bool) error {
	for range 2 {
		var got struct {
			Enabled *bool `json:"enabled"`
		}
		if err := s.call(ctx, http.MethodPost, "/api/aliases/"+url.PathEscape(a.ID)+"/toggle", nil, &got, http.StatusOK); err != nil {
			return err
		}
		if got.Enabled == nil {
			return ErrReach
		}
		if *got.Enabled == on {
			return nil
		}
	}
	return ErrReach
}

func (s *simpleLogin) Delete(ctx context.Context, a Address) error {
	return gone(s.call(ctx, http.MethodDelete, "/api/aliases/"+url.PathEscape(a.ID), nil, nil, http.StatusOK))
}

func (s *simpleLogin) Relay(ctx context.Context, a Address, recipient string) (string, error) {
	var got struct {
		Relay string `json:"reverse_alias_address"`
	}
	// 200 when there is one for this recipient already.
	if err := s.call(ctx, http.MethodPost, "/api/aliases/"+url.PathEscape(a.ID)+"/contacts",
		map[string]string{"contact": recipient}, &got, http.StatusCreated, http.StatusOK); err != nil {
		return "", err
	}
	if r := PlainAddress(got.Relay); r != "" {
		return r, nil
	}
	return "", ErrReach
}
