// SPDX-License-Identifier: AGPL-3.0-only

// Package addressbook holds contact sync with address books on other servers
// (ADR-066). For now: how its two secrets are sealed at rest.
//
// Each has a key of its own, derived per user from the master key, and is
// bound to the row it belongs to. So a sealed value copied to another row,
// another user or the other purpose does not open.
package addressbook

import (
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/onboarding"
)

// The key derivation labels. Versioned, so a later scheme cannot collide.
const (
	passwordInfoV1 = "mailroom-address-book-password-v1"
	cardInfoV1     = "mailroom-address-book-card-v1"
)

// The schemes recorded in address_book_accounts.credentials_dek and
// address_book_cards.raw_dek: the keys are derived, so there is no key to name.
var (
	PasswordSchemeV1 = onboarding.SchemeULID("abook-pw-v1")
	CardSchemeV1     = onboarding.SchemeULID("abook-card-v1")
)

// SealPassword seals the password of one address book account.
func SealPassword(master []byte, userID, accountID ulid.ULID, password string) ([]byte, error) {
	return seal(master, passwordInfoV1, userID, accountID, []byte(password))
}

// OpenPassword opens what SealPassword sealed, for the same user and account.
func OpenPassword(master []byte, userID, accountID ulid.ULID, ct []byte) (string, error) {
	pt, err := open(master, passwordInfoV1, userID, accountID, ct)
	if err != nil {
		return "", err
	}
	defer crypto.Zero(pt)
	return string(pt), nil
}

// SealCard seals a card's bytes exactly as the server sent them.
func SealCard(master []byte, userID, cardID ulid.ULID, raw []byte) ([]byte, error) {
	return seal(master, cardInfoV1, userID, cardID, raw)
}

// OpenCard returns the card's bytes unchanged.
func OpenCard(master []byte, userID, cardID ulid.ULID, ct []byte) ([]byte, error) {
	return open(master, cardInfoV1, userID, cardID, ct)
}

func aad(userID, rowID ulid.ULID) []byte { return append(userID[:], rowID[:]...) }

func seal(master []byte, info string, userID, rowID ulid.ULID, pt []byte) ([]byte, error) {
	key, err := crypto.DeriveKey(master, userID[:], info)
	if err != nil {
		return nil, fmt.Errorf("addressbook: derive key: %w", err)
	}
	defer crypto.Zero(key)
	ct, err := crypto.Seal(key, nil, pt, aad(userID, rowID))
	if err != nil {
		return nil, fmt.Errorf("addressbook: seal: %w", err)
	}
	return ct, nil
}

func open(master []byte, info string, userID, rowID ulid.ULID, ct []byte) ([]byte, error) {
	key, err := crypto.DeriveKey(master, userID[:], info)
	if err != nil {
		return nil, fmt.Errorf("addressbook: derive key: %w", err)
	}
	defer crypto.Zero(key)
	pt, err := crypto.Open(key, ct, aad(userID, rowID))
	if err != nil {
		return nil, fmt.Errorf("addressbook: open: %w", err)
	}
	return pt, nil
}
