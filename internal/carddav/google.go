// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"mailroom/internal/xoauth2"
)

// GoogleServer is where Google's address books are found. Its guide says that the
// addresses behind it may change, so they are always discovered from here.
const GoogleServer = "https://www.googleapis.com/.well-known/carddav"

// ErrNotAllowed: the sign-in works and does not cover the contacts. The person took the
// permission away, or the operator has not switched on the CardDAV API.
var ErrNotAllowed = errors.New("carddav: the server does not allow this sign-in to read the contacts")

// NewGoogleClient reads a person's Google contacts with the token of their mail account
// (ADR-081). The token goes to GoogleServer's host and to no other: whoever has it can
// also read and send the person's mail.
func NewGoogleClient(t *Transport, tokens xoauth2.TokenSource) *Client {
	u, _ := url.Parse(GoogleServer)
	return &Client{kind: cards, t: t, server: u, tokens: tokens}
}

// googleBooks finds the address books when the ordinary way has not. Google's guide
// describes a principal with a list of address books; other CardDAV clients report that
// the well-known address leads straight to one address book, that the principal answers
// 404, and that nothing says which collection is an address book. So the place it leads to
// is taken for one when its path says so. If Google sends us to the principal instead, the
// address book is looked for where the guide puts it.
func (c *Client) googleBooks(ctx context.Context) (Discovery, error) {
	ms, at, err := c.propfind(ctx, c.server, "0", c.kind.list)
	if err != nil {
		return Discovery{}, err
	}
	path := strings.TrimSuffix(at.Path, "/")
	parts := strings.Split(strings.Trim(path, "/"), "/") // carddav v1 principals <email> lists <name>
	switch {
	case len(parts) == 6 && parts[2] == "principals" && parts[4] == "lists":
	case len(parts) == 4 && parts[2] == "principals":
		book := *at
		book.Path, book.RawPath = path+"/lists/default/", ""
		if ms, at, err = c.propfind(ctx, &book, "0", c.kind.list); err != nil {
			return Discovery{}, err
		}
	default:
		return Discovery{}, ErrNotFound
	}
	b := Book{URL: at.String(), ReadOnly: true}
	for _, r := range ms.Responses {
		if u, err := member(at, r.Href); err == nil && u == nil {
			b.Name = strings.TrimSpace(r.ok().DisplayName)
		}
	}
	return Discovery{Home: b.URL, Books: []Book{b}}, nil
}

// denied turns Google's 403 into ErrNotAllowed. Not for every request: a sync token that
// has run out is refused with a 403 too, and a full listing puts that right.
func (c *Client) denied(err error) error {
	var se *StatusError
	if c.tokens != nil && errors.As(err, &se) && se.Status == http.StatusForbidden {
		return ErrNotAllowed
	}
	return err
}

// send asks with a token. One that Google refuses is renewed once: it can have been
// taken back before its time.
func (c *Client) send(ctx context.Context, req func() (*http.Request, error)) (*http.Response, error) {
	for try := 0; ; try++ {
		r, err := req()
		if err != nil {
			return nil, err
		}
		if c.tokens == nil {
			r.SetBasicAuth(c.username, c.password)
			return c.t.doer(r.URL.Hostname()).Do(r)
		}
		tok, err := c.tokens.Token(ctx)
		if err != nil {
			if errors.Is(err, xoauth2.ErrReauthRequired) {
				return nil, fmt.Errorf("%w: %w", ErrPassword, err)
			}
			return nil, err
		}
		r.Header.Set("Authorization", "Bearer "+tok.Reveal())
		resp, err := c.t.doer(r.URL.Hostname()).Do(r)
		if err != nil {
			return nil, err
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized && try == 0:
			_ = resp.Body.Close()
			c.tokens.Reject(tok)
			continue
		case resp.StatusCode == http.StatusUnauthorized:
			_ = resp.Body.Close()
			return nil, ErrPassword
		}
		return resp, nil
	}
}
