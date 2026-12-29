// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
	"mailroom/internal/store"
	"mailroom/internal/xoauth2"
)

// Connector signs in to address book servers and seals what that needs. One
// serves every user.
type Connector struct {
	Keys      crypto.KeyProvider
	Transport *carddav.Transport
	// MaxBookBytes is how much the cards of one address book may take up; 0 means
	// 1 GB.
	MaxBookBytes int64
	// GoogleTokens signs in to Google with a mail account's sign-in (ADR-081). Nil when
	// the operator has not switched Google contacts on.
	GoogleTokens func(userID, mailAccountID ulid.ULID) xoauth2.TokenSource
}

// ErrGoogleOff: this server does not read Google contacts.
var ErrGoogleOff = errors.New("addressbook: Google contacts are off on this server")

// GoogleEnabled reports whether this server reads Google contacts.
func (c *Connector) GoogleEnabled() bool { return c.GoogleTokens != nil }

// DiscoverGoogle lists the address books of a mail account's Google contacts. All are
// read-only: what Google makes of a card that is written there has not been tried.
func (c *Connector) DiscoverGoogle(ctx context.Context, userID, mailAccountID ulid.ULID) (carddav.Discovery, error) {
	if c.GoogleTokens == nil {
		return carddav.Discovery{}, ErrGoogleOff
	}
	d, err := carddav.NewGoogleClient(c.Transport, c.GoogleTokens(userID, mailAccountID)).Discover(ctx)
	for i := range d.Books {
		d.Books[i].ReadOnly = true
	}
	return d, err
}

// Discover signs in to server and lists the address books found there.
func (c *Connector) Discover(ctx context.Context, server, username, password string, allowedHosts []string) (carddav.Discovery, error) {
	cl, err := carddav.NewClient(c.Transport, server, username, password, allowedHosts)
	if err != nil {
		return carddav.Discovery{}, err
	}
	return cl.Discover(ctx)
}

// SealPassword returns the sealed password and the scheme to store beside it.
func (c *Connector) SealPassword(ctx context.Context, userID, accountID ulid.ULID, password string) ([]byte, ulid.ULID, error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return nil, ulid.ULID{}, fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	ct, err := SealPassword(master, userID, accountID, password)
	return ct, PasswordSchemeV1, err
}

// OpenPassword opens an account's sealed password.
func (c *Connector) OpenPassword(ctx context.Context, userID, accountID ulid.ULID, ct []byte) (string, error) {
	master, err := c.Keys.MasterKey(ctx)
	if err != nil {
		return "", fmt.Errorf("addressbook: master key: %w", err)
	}
	defer crypto.Zero(master)
	return OpenPassword(master, userID, accountID, ct)
}

// Open signs in to a stored account, to read its address books.
func (c *Connector) Open(ctx context.Context, userID ulid.ULID, a store.AddressBookAccount) (*carddav.Client, error) {
	if a.ServerURL == carddav.GoogleServer {
		switch {
		case a.MailAccountID == nil: // the mail account was deleted
			return nil, carddav.ErrPassword
		case c.GoogleTokens == nil:
			return nil, ErrGoogleOff
		}
		return carddav.NewGoogleClient(c.Transport, c.GoogleTokens(userID, *a.MailAccountID)), nil
	}
	password, err := c.OpenPassword(ctx, userID, a.ID, a.CredentialsCT)
	if err != nil {
		return nil, err
	}
	return carddav.NewClient(c.Transport, a.ServerURL, a.Username, password, a.AllowedHosts)
}
