// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

// randomLetters has no letters that look alike and no vowels, so that it spells no words.
const randomLetters = "bcdfghjkmnpqrstvwxz23456789"

// randomLen gives about 38 bits. Somebody who knows one address must not be able to guess
// another.
const randomLen = 8

// NewLocalPart makes the part before the @: the note as far as it can be written there, and
// something random. "Garden shop!" becomes "garden-shop.k7wq2mzd".
func NewLocalPart(note string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToLower(note) {
		switch {
		case b.Len() >= 20:
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	name := strings.Trim(b.String(), "-")
	if name != "" {
		name += "."
	}
	for range randomLen {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(randomLetters))))
		if err != nil {
			return "", fmt.Errorf("disposable: random: %w", err)
		}
		name += string(randomLetters[n.Int64()])
	}
	return name, nil
}
