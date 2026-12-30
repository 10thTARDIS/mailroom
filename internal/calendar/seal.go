// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
)

// What the two kinds of keys are for. Versioned, so a later scheme cannot collide.
const (
	secretInfoV1 = "mailroom-calendar-secret-v1"
	eventInfoV1  = "mailroom-calendar-event-v1"
)

// Sealer seals calendar passwords, subscription links and events. Each user has keys of their
// own, derived from the master key, and a sealed value opens only for the row it was sealed for.
type Sealer struct{ key, eventKey, user []byte }

// NewSealer derives a user's keys. Close it after use.
func NewSealer(ctx context.Context, keys crypto.KeyProvider, user ulid.ULID) (*Sealer, error) {
	master, err := keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("calendar: master key: %w", err)
	}
	defer crypto.Zero(master)
	s := &Sealer{user: user[:]}
	if s.key, err = crypto.DeriveKey(master, user[:], secretInfoV1); err != nil {
		return nil, fmt.Errorf("calendar: derive key: %w", err)
	}
	if s.eventKey, err = crypto.DeriveKey(master, user[:], eventInfoV1); err != nil {
		s.Close()
		return nil, fmt.Errorf("calendar: derive key: %w", err)
	}
	return s, nil
}

// Close wipes the keys.
func (s *Sealer) Close() {
	crypto.Zero(s.key)
	crypto.Zero(s.eventKey)
}

func (s *Sealer) aad(row ulid.ULID) []byte { return append(append([]byte{}, s.user...), row[:]...) }

// SealSecret seals the password or the link of an account.
func (s *Sealer) SealSecret(account ulid.ULID, secret string) ([]byte, error) {
	return seal(s.key, []byte(secret), s.aad(account))
}

// OpenSecret opens what SealSecret sealed.
func (s *Sealer) OpenSecret(account ulid.ULID, ct []byte) (string, error) {
	b, err := open(s.key, ct, s.aad(account))
	return string(b), err
}

// SealEvent seals a calendar object as the server sent it.
func (s *Sealer) SealEvent(object ulid.ULID, raw []byte) ([]byte, error) {
	return seal(s.eventKey, raw, s.aad(object))
}

// OpenEvent opens what SealEvent sealed.
func (s *Sealer) OpenEvent(object ulid.ULID, ct []byte) ([]byte, error) {
	return open(s.eventKey, ct, s.aad(object))
}

func seal(key, plain, aad []byte) ([]byte, error) {
	ct, err := crypto.Seal(key, nil, plain, aad)
	if err != nil {
		return nil, fmt.Errorf("calendar: seal: %w", err)
	}
	return ct, nil
}

func open(key, ct, aad []byte) ([]byte, error) {
	b, err := crypto.Open(key, ct, aad)
	if err != nil {
		return nil, fmt.Errorf("calendar: open: %w", err)
	}
	return b, nil
}
