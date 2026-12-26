// SPDX-License-Identifier: AGPL-3.0-only

package webpush

import (
	"strings"
	"testing"
	"time"
)

func TestVerifyVAPID(t *testing.T) {
	key, err := DeriveVAPIDKey(testMaster())
	if err != nil {
		t.Fatal(err)
	}
	const relay = "https://push.example.com"
	header, err := key.AuthorizationHeader(relay+"/p/x", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// The control: what our own sender makes is accepted, and names its key.
	if got, err := VerifyVAPID(header, relay, now); err != nil || got != key.PublicKeyBase64URL() {
		t.Fatalf("our own header: %q %v", got, err)
	}
	if _, err := VerifyVAPID(strings.Replace(header, ",k=", ", k=", 1), relay, now); err != nil {
		t.Errorf("a space after the comma, as RFC 8292 writes it: %v", err)
	}

	otherMaster := testMaster()
	otherMaster[0] ^= 1
	other, err := DeriveVAPIDKey(otherMaster)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.TrimPrefix(strings.SplitN(header, ",", 2)[0], "vapid t=")
	parts := strings.Split(token, ".")
	k := ",k=" + key.PublicKeyBase64URL()
	for what, bad := range map[string]string{
		"nothing":                "",
		"another scheme":         "Bearer " + token,
		"no key":                 "vapid t=" + token,
		"no token":               "vapid k=" + key.PublicKeyBase64URL(),
		"somebody else's key":    "vapid t=" + token + ",k=" + other.PublicKeyBase64URL(),
		"no signature":           "vapid t=" + parts[0] + "." + parts[1] + "." + k,
		"the algorithm none":     "vapid t=eyJhbGciOiJub25lIn0." + parts[1] + "." + k,
		"another algorithm":      "vapid t=eyJhbGciOiJIUzI1NiJ9." + parts[1] + "." + parts[2] + k,
		"a padded key":           header + "=",
		"a key that is no point": "vapid t=" + token + ",k=BAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
	} {
		if _, err := VerifyVAPID(bad, relay, now); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	if _, err := VerifyVAPID(header, "https://elsewhere.example.com", now); err == nil {
		t.Error("a token for another push service was accepted")
	}
	if _, err := VerifyVAPID(header, relay, now.Add(vapidTokenTTL+time.Second)); err == nil {
		t.Error("an expired token was accepted")
	}
	if _, err := VerifyVAPID(header, relay, now.Add(-13*time.Hour)); err == nil {
		t.Error("a token good for longer than a day was accepted")
	}
}
