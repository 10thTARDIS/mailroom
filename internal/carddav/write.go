// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// WRITING TO AN ADDRESS BOOK (ADR-066 sections 3 and 4). It is often the user's
// only copy, and a write reaches their phone within minutes. So nothing is ever
// written over a version of a card that Mailroom has not seen.
//
// An error that is not ErrChanged or a refusal does not say that nothing was
// written: the answer may have been lost. Read the card before trying again.

var (
	// ErrChanged: the card is not the version it was thought to be. It was changed
	// or deleted there, or, for Create, exists already. Nothing was written.
	ErrChanged = errors.New("carddav: the card has changed on the server")
	// ErrNoVersion: a card without the bytes it was read as can't be compared.
	ErrNoVersion = errors.New("carddav: a write needs the version it changes")
)

const contentTypeCard = "text/vcard; charset=utf-8"

// Refused reports whether the server turned down a write for good: trying again
// would not help. Being locked, busy or broken is not that.
func Refused(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) || se.Status < 400 || se.Status >= 500 {
		return false
	}
	switch se.Status {
	case http.StatusRequestTimeout, http.StatusLocked, http.StatusTooEarly, http.StatusTooManyRequests:
		return false
	}
	return true
}

// Save writes raw over the version was, which came from Card. It returns the card
// as the server now has it, which some servers alter. If that could not be read,
// the card is still saved: it has the bytes sent and no ETag, so that the next
// sync reads it.
func (c *Client) Save(ctx context.Context, was Card, raw []byte) (Card, error) {
	u, header, err := c.expect(ctx, was)
	if err != nil {
		return Card{}, err
	}
	header["Content-Type"] = contentTypeCard
	if _, err := c.write(ctx, http.MethodPut, u, header, raw); err != nil {
		return Card{}, err
	}
	return c.saved(ctx, was.URL, raw), nil
}

// Create writes a new card with this file name to a book, and never over one that
// is there: ErrChanged then comes with a Card that has only the URL. Otherwise the
// answer is as for Save, and its URL is where the server put the card.
func (c *Client) Create(ctx context.Context, book, name string, raw []byte) (Card, error) {
	b, err := c.address(book)
	if err != nil {
		return Card{}, err
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") {
		return Card{}, errors.New("carddav: not a file name")
	}
	u := b.JoinPath(url.PathEscape(name))
	resp, err := c.write(ctx, http.MethodPut, u, map[string]string{"If-None-Match": "*", "Content-Type": contentTypeCard}, raw)
	if errors.Is(err, ErrChanged) {
		return Card{URL: u.String()}, err
	}
	if err != nil {
		return Card{}, err
	}
	at := u.String()
	if loc := resp.header.Get("Location"); loc != "" {
		// Only within the book: later writes go there.
		if abs, err := resp.url.Parse(loc); err == nil {
			if m, err := member(b, abs.String()); err == nil && m != nil {
				at = m.String()
			}
		}
	}
	return c.saved(ctx, at, raw), nil
}

// Delete deletes the version was, which came from Card. A card that is gone
// already is no error.
func (c *Client) Delete(ctx context.Context, was Card) error {
	u, header, err := c.expect(ctx, was)
	if errors.Is(err, errAlreadyGone) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = c.write(ctx, http.MethodDelete, u, header, nil)
	if errors.Is(err, errAlreadyGone) {
		return nil
	}
	return err
}

var errAlreadyGone = fmt.Errorf("%w: it is gone", ErrChanged)

// expect makes a write conditional on the version was. If-Match does that where
// the server gives strong ETags. With others the card is read and compared just
// before, which leaves the moment in between.
func (c *Client) expect(ctx context.Context, was Card) (*url.URL, map[string]string, error) {
	u, err := c.address(was.URL)
	if err != nil {
		return nil, nil, err
	}
	if len(was.ETag) > 2 && was.ETag[0] == '"' && was.ETag[len(was.ETag)-1] == '"' {
		return u, map[string]string{"If-Match": was.ETag}, nil
	}
	if len(was.Raw) == 0 {
		return nil, nil, ErrNoVersion
	}
	now, err := c.Card(ctx, was.URL)
	switch {
	case err != nil:
		return nil, nil, err
	case now.Gone:
		return nil, nil, errAlreadyGone
	case now.Err != nil:
		return nil, nil, now.Err
	case !bytes.Equal(now.Raw, was.Raw):
		return nil, nil, ErrChanged
	}
	return u, map[string]string{}, nil
}

func (c *Client) write(ctx context.Context, method string, u *url.URL, header map[string]string, body []byte) (*response, error) {
	resp, err := c.do(ctx, method, u, header, body)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.status == http.StatusOK || resp.status == http.StatusCreated || resp.status == http.StatusNoContent:
		return resp, nil
	case resp.status == http.StatusPreconditionFailed:
		return nil, ErrChanged
	case isGone(resp.status) && header["If-None-Match"] == "":
		return nil, errAlreadyGone
	}
	return nil, &StatusError{Method: method, Status: resp.status}
}

func (c *Client) saved(ctx context.Context, at string, raw []byte) Card {
	if now, err := c.Card(ctx, at); err == nil && now.Raw != nil {
		return now
	}
	return Card{URL: at, Raw: raw}
}
