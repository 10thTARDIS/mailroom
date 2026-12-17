// SPDX-License-Identifier: AGPL-3.0-only

package dpop

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"
)

// NonceStep is how long one nonce is the current one. A nonce is accepted
// during its own step and the next, so one lives between one and two steps.
const NonceStep = time.Minute

// MinNonceKeyLen is the shortest HMAC key Nonces accepts.
const MinNonceKeyLen = 32

// Nonces issues and checks server nonces (RFC 9449 section 8) with no state:
// a nonce is HMAC-SHA-256(key, time step), so every server process holding the
// same key agrees, and nothing is stored. The nonce only has to prove that a
// proof was signed recently against THIS server; it is not a secret.
type Nonces struct {
	key []byte
}

// NewNonces builds the nonce service. The key must be shared by every process
// that serves the token endpoint.
func NewNonces(key []byte) (*Nonces, error) {
	if len(key) < MinNonceKeyLen {
		return nil, errors.New("dpop: the nonce key must be at least 32 bytes")
	}
	return &Nonces{key: append([]byte(nil), key...)}, nil
}

func (n *Nonces) at(step int64) string {
	m := hmac.New(sha256.New, n.key)
	m.Write([]byte("mailroom-dpop-nonce-v1"))
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(step))
	m.Write(b[:])
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

func stepOf(t time.Time) int64 { return t.Unix() / int64(NonceStep/time.Second) }

// Current is the nonce to hand out at t.
func (n *Nonces) Current(t time.Time) string { return n.at(stepOf(t)) }

// Valid reports whether nonce is the current or the previous step's at t.
func (n *Nonces) Valid(nonce string, t time.Time) bool {
	step := stepOf(t)
	ok := subtle.ConstantTimeCompare([]byte(nonce), []byte(n.at(step)))
	ok |= subtle.ConstantTimeCompare([]byte(nonce), []byte(n.at(step-1)))
	return ok == 1
}
