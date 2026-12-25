// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// Connector signs in to address book servers and seals what that needs. One
// serves every user.
type Connector struct {
	Keys      crypto.KeyProvider
	Transport *carddav.Transport
	// MaxBookBytes is how much the cards of one address book may take up; 0 means
	// 1 GB.
	MaxBookBytes int64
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
	password, err := c.OpenPassword(ctx, userID, a.ID, a.CredentialsCT)
	if err != nil {
		return nil, err
	}
	return carddav.NewClient(c.Transport, a.ServerURL, a.Username, password, a.AllowedHosts)
}
