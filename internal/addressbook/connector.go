// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
)

// Connector signs in to address book servers and seals what that needs. One
// serves every user.
type Connector struct {
	Keys      crypto.KeyProvider
	Transport *carddav.Transport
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
