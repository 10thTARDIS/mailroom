// SPDX-License-Identifier: AGPL-3.0-only

// Package webhook makes, seals, signs and sends webhook requests (ADR-076), and decides
// when: the dispatcher in dispatch.go. The webhooks themselves are internal/store's.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
)

// SecretPrefix marks a signing secret, as Standard Webhooks 1.0.0 writes it.
const SecretPrefix = "whsec_"

const secretLen = 32

// NewSecret makes a signing secret.
func NewSecret() (string, error) {
	b := make([]byte, secretLen)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("webhook: make secret: %w", err)
	}
	return SecretPrefix + base64.StdEncoding.EncodeToString(b), nil
}

// Sign is the webhook-signature header: "v1," and the base64 of
// HMAC-SHA256(secret, id.timestamp.body), once for each secret, separated by a space. A
// receiver accepts the request when one of them is right, so a secret can be replaced
// while the old one still works.
func Sign(secrets []string, id string, at time.Time, body []byte) (string, error) {
	if len(secrets) == 0 {
		return "", errors.New("webhook: no secret to sign with")
	}
	out := make([]string, 0, len(secrets))
	for _, s := range secrets {
		key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, SecretPrefix))
		if err != nil || len(key) < 24 { // the least the standard allows
			return "", errors.New("webhook: a stored secret is not one of ours") // never the secret itself
		}
		m := hmac.New(sha256.New, key)
		m.Write([]byte(id + "." + strconv.FormatInt(at.Unix(), 10) + "."))
		m.Write(body)
		out = append(out, "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
	}
	return strings.Join(out, " "), nil
}

// The two sealed values of a webhook. Each has a key of its own, derived for its user
// from the master key, and opens only for the row it was sealed for.
const (
	secretInfoV1  = "mailroom-webhook-secret-v1"
	addressInfoV1 = "mailroom-webhook-address-v1"
)

// Sealer seals a webhook's secret and its address. The address is sealed because its
// path or query often is the receiver's only password.
type Sealer struct{ Keys crypto.KeyProvider }

func (s Sealer) with(ctx context.Context, user, hook ulid.ULID, info string, f func(key, aad []byte) ([]byte, error)) ([]byte, error) {
	master, err := s.Keys.MasterKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("webhook: master key: %w", err)
	}
	defer crypto.Zero(master)
	key, err := crypto.DeriveKey(master, user[:], info)
	if err != nil {
		return nil, fmt.Errorf("webhook: derive key: %w", err)
	}
	defer crypto.Zero(key)
	out, err := f(key, append(append([]byte{}, user[:]...), hook[:]...))
	if err != nil {
		return nil, fmt.Errorf("webhook: seal or open: %w", err)
	}
	return out, nil
}

func (s Sealer) seal(ctx context.Context, user, hook ulid.ULID, info, text string) ([]byte, error) {
	return s.with(ctx, user, hook, info, func(key, aad []byte) ([]byte, error) {
		return crypto.Seal(key, nil, []byte(text), aad)
	})
}

func (s Sealer) open(ctx context.Context, user, hook ulid.ULID, info string, ct []byte) (string, error) {
	b, err := s.with(ctx, user, hook, info, func(key, aad []byte) ([]byte, error) { return crypto.Open(key, ct, aad) })
	return string(b), err
}

// SealSecret seals a signing secret.
func (s Sealer) SealSecret(ctx context.Context, user, hook ulid.ULID, secret string) ([]byte, error) {
	return s.seal(ctx, user, hook, secretInfoV1, secret)
}

// OpenSecret opens what SealSecret sealed.
func (s Sealer) OpenSecret(ctx context.Context, user, hook ulid.ULID, ct []byte) (string, error) {
	return s.open(ctx, user, hook, secretInfoV1, ct)
}

// SealAddress seals the address a webhook sends to.
func (s Sealer) SealAddress(ctx context.Context, user, hook ulid.ULID, address string) ([]byte, error) {
	return s.seal(ctx, user, hook, addressInfoV1, address)
}

// OpenAddress opens what SealAddress sealed.
func (s Sealer) OpenAddress(ctx context.Context, user, hook ulid.ULID, ct []byte) (string, error) {
	return s.open(ctx, user, hook, addressInfoV1, ct)
}

// Open opens what a webhook's requests need: the address, and the secrets that sign now.
func (s Sealer) Open(ctx context.Context, user ulid.ULID, w store.Webhook, now time.Time) (Request, error) {
	var r Request
	var err error
	if r.Address, err = s.OpenAddress(ctx, user, w.ID, w.AddressCT); err != nil {
		return r, err
	}
	sealed := [][]byte{w.SecretCT}
	if w.OldSecretUntil != nil && now.Before(*w.OldSecretUntil) {
		sealed = append(sealed, w.OldSecretCT)
	}
	for _, ct := range sealed {
		secret, err := s.OpenSecret(ctx, user, w.ID, ct)
		if err != nil {
			return r, err
		}
		r.Secrets = append(r.Secrets, secret)
	}
	return r, nil
}
