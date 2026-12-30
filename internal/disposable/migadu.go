// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// migadu makes aliases at a domain at Migadu: https://www.migadu.com/api/
//
// An alias only receives. To write from it the mailbox needs an identity of the same name.
// The documentation does not say whether both can exist, so that part is tried, and
// CanSend says how it went.
type migadu struct {
	api
	mailbox, domain string
}

func newMigadu(s Settings, c Doer) (*migadu, error) {
	if strings.TrimSpace(s.User) == "" || strings.ContainsAny(s.User, ":\r\n") {
		return nil, &ErrSettings{"username", "enter the email address you sign in to Migadu with"}
	}
	local, domain, ok := strings.Cut(PlainAddress(s.Mailbox), "@")
	if !ok {
		return nil, &ErrSettings{"mailbox", "enter the mailbox that gets the mail"}
	}
	auth := base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(s.User) + ":" + s.Key))
	return &migadu{api{c, "https://api.migadu.com/v1", map[string]string{"Authorization": "Basic " + auth}}, local, domain}, nil
}

func (s *migadu) aliases() string { return "/domains/" + url.PathEscape(s.domain) + "/aliases" }

func (s *migadu) identities() string {
	return "/domains/" + url.PathEscape(s.domain) + "/mailboxes/" + url.PathEscape(s.mailbox) + "/identities"
}

func (s *migadu) Check(ctx context.Context) error {
	return s.call(ctx, http.MethodGet, "/domains/"+url.PathEscape(s.domain)+"/mailboxes/"+url.PathEscape(s.mailbox), nil, nil, http.StatusOK)
}

func (s *migadu) makeAlias(ctx context.Context, local string) error {
	in := map[string]string{"local_part": local, "destinations": s.mailbox + "@" + s.domain}
	return s.call(ctx, http.MethodPost, s.aliases(), in, nil, http.StatusOK, http.StatusCreated)
}

func (s *migadu) Create(ctx context.Context, r Request) (Address, error) {
	email := PlainAddress(r.LocalPart + "@" + s.domain)
	if email == "" {
		return Address{}, ErrRefused
	}
	if err := s.makeAlias(ctx, r.LocalPart); err != nil {
		return Address{}, err
	}
	in := map[string]string{"name": r.Note, "local_part": r.LocalPart, "password_use": "none"}
	err := s.call(ctx, http.MethodPost, s.identities(), in, nil, http.StatusOK, http.StatusCreated)
	return Address{ID: r.LocalPart, Email: email, CanSend: err == nil}, nil
}

// SetEnabled: an alias can't be paused, so it is removed and made again. The name is long
// and random, so nobody else takes it in between.
func (s *migadu) SetEnabled(ctx context.Context, a Address, on bool) error {
	if !on {
		return gone(s.call(ctx, http.MethodDelete, s.aliases()+"/"+url.PathEscape(a.ID), nil, nil, http.StatusOK, http.StatusNoContent))
	}
	err := s.makeAlias(ctx, a.ID)
	if errors.Is(err, ErrRefused) { // there already?
		if s.call(ctx, http.MethodGet, s.aliases()+"/"+url.PathEscape(a.ID), nil, nil, http.StatusOK) == nil {
			return nil
		}
	}
	return err
}

func (s *migadu) Delete(ctx context.Context, a Address) error {
	if err := s.SetEnabled(ctx, a, false); err != nil {
		return err
	}
	return gone(s.call(ctx, http.MethodDelete, s.identities()+"/"+url.PathEscape(a.ID), nil, nil, http.StatusOK, http.StatusNoContent))
}

func (s *migadu) Relay(context.Context, Address, string) (string, error) { return "", ErrNoRelay }
