// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
)

// keyInfoV1 names the key that API keys are sealed with. Versioned, so a later scheme
// cannot collide.
const keyInfoV1 = "mailroom-disposable-address-key-v1"

// Sealer seals the API keys of services. Each user has a key of their own, derived from the
// master key, and a sealed value opens only for the row it was sealed for.
type Sealer struct{ Keys crypto.KeyProvider }

func (s Sealer) with(ctx context.Context, user, service ulid.ULID, f func(key, aad []byte) ([]byte, error)) ([]byte, error) {
	master, err := s.Keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("disposable: master key: %w", err)
	}
	defer crypto.Zero(master)
	key, err := crypto.DeriveKey(master, user[:], keyInfoV1)
	if err != nil {
		return nil, fmt.Errorf("disposable: derive key: %w", err)
	}
	defer crypto.Zero(key)
	out, err := f(key, append(append([]byte{}, user[:]...), service[:]...))
	if err != nil {
		return nil, fmt.Errorf("disposable: seal or open: %w", err)
	}
	return out, nil
}

// Seal seals the API key of one service.
func (s Sealer) Seal(ctx context.Context, user, service ulid.ULID, apiKey string) ([]byte, error) {
	return s.with(ctx, user, service, func(key, aad []byte) ([]byte, error) { return crypto.Seal(key, nil, []byte(apiKey), aad) })
}

// Open opens what Seal sealed, for the same user and service.
func (s Sealer) Open(ctx context.Context, user, service ulid.ULID, ct []byte) (string, error) {
	b, err := s.with(ctx, user, service, func(key, aad []byte) ([]byte, error) { return crypto.Open(key, ct, aad) })
	return string(b), err
}
