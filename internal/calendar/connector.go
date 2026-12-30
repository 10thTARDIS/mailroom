// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"context"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// Connector signs in to calendar servers and reads subscription links. One serves every user.
type Connector struct {
	Keys      crypto.KeyProvider
	Transport *carddav.Transport
	// Events is in place of every server in tests, and otherwise nil.
	Events EventServer
}

// Discover signs in to server and lists the calendars found there.
func (c *Connector) Discover(ctx context.Context, server, username, password string, allowedHosts []string) (carddav.Discovery, error) {
	cl, err := carddav.NewCalendarClient(c.Transport, server, username, password, allowedHosts)
	if err != nil {
		return carddav.Discovery{}, err
	}
	return cl.Discover(ctx)
}

// Try reads a link once, to say at once whether it leads to a calendar, and what that calls
// itself, which can be nothing.
func (c *Connector) Try(ctx context.Context, link string) (name string, err error) {
	feed, err := c.Transport.ReadLink(ctx, link, "")
	if err != nil {
		return "", err
	}
	if _, err := split(feed.Body); err != nil {
		return "", err
	}
	return feedName(feed.Body), nil
}

// SealSecret seals the password or the link of an account.
func (c *Connector) SealSecret(ctx context.Context, user, account ulid.ULID, secret string) ([]byte, error) {
	seal, err := NewSealer(ctx, c.Keys, user)
	if err != nil {
		return nil, err
	}
	defer seal.Close()
	return seal.SealSecret(account, secret)
}

// OpenSecret opens it.
func (c *Connector) OpenSecret(ctx context.Context, user ulid.ULID, a store.CalendarAccount) (string, error) {
	seal, err := NewSealer(ctx, c.Keys, user)
	if err != nil {
		return "", err
	}
	defer seal.Close()
	return seal.OpenSecret(a.ID, a.SecretCT)
}

// Window is ReadWindow with this server's keys.
func (c *Connector) Window(ctx context.Context, tx *store.UserTx, user ulid.ULID, calendars []ulid.ULID, from, to time.Time, reader *time.Location) (Window, error) {
	return ReadWindow(ctx, tx, c.Keys, user, calendars, from, to, reader)
}

// Sync brings the copy of one calendar of a in line with where it comes from.
func (c *Connector) Sync(ctx context.Context, st *store.Store, user ulid.ULID, a store.CalendarAccount, calendar store.Calendar) (Report, error) {
	secret, err := c.OpenSecret(ctx, user, a)
	if err != nil {
		return Report{}, err
	}
	if a.Kind == store.CalendarLink {
		return SyncLink(ctx, st, c.Keys, user, c.Transport, secret, calendar)
	}
	cl, err := carddav.NewCalendarClient(c.Transport, a.ServerURL, a.Username, secret, a.AllowedHosts)
	if err != nil {
		return Report{}, err
	}
	return SyncServer(ctx, st, c.Keys, user, cl, calendar)
}
