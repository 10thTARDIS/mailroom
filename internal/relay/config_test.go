// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestFromEnv(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "key.p8")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(change map[string]string) (Settings, error) {
		env := map[string]string{"MAILROOM_RELAY_ORIGIN": "https://push.example.com", "MAILROOM_RELAY_APPLE_KEY_FILE": file,
			"MAILROOM_RELAY_APPLE_KEY_ID": "ABCDE12345", "MAILROOM_RELAY_APPLE_TEAM_ID": "FGHIJ67890", "MAILROOM_RELAY_APPLE_TOPIC": "com.example.mail"}
		for k, v := range change {
			env["MAILROOM_RELAY_"+k] = v
		}
		return FromEnv(func(k string) string { return env[k] })
	}
	s, err := read(map[string]string{"TRUSTED_PROXIES": "10.0.0.7, 172.16.0.0/12", "MESSAGES_PER_HOUR": "7"})
	if err != nil || s.Apple == nil || !s.Apple.Key.Equal(key) || len(s.Trusted) != 2 || s.Limits.Messages != 7 || s.Limits.NewEndpoints != DefaultLimits().NewEndpoints {
		t.Fatalf("all set: %+v %v", s, err)
	}
	if s, err := read(map[string]string{"APPLE_KEY_FILE": "", "APPLE_KEY_ID": "", "APPLE_TEAM_ID": "", "APPLE_TOPIC": ""}); err != nil || s.Apple != nil {
		t.Errorf("nothing of Apple's: %+v %v", s.Apple, err)
	}
	for what, change := range map[string]map[string]string{
		"no origin":       {"ORIGIN": ""},
		"http":            {"ORIGIN": "http://push.example.com"},
		"a path":          {"ORIGIN": "https://push.example.com/"},
		"capitals":        {"ORIGIN": "https://Push.example.com"},
		"half of Apple's": {"APPLE_TEAM_ID": ""},
		"a wrong key id":  {"APPLE_KEY_ID": "abc"},
		"no such file":    {"APPLE_KEY_FILE": file + "x"},
		"no limit at all": {"MESSAGES_PER_HOUR": "0"},
		"a proxy by name": {"TRUSTED_PROXIES": "proxy"},
	} {
		if _, err := read(change); err == nil {
			t.Errorf("%s was accepted", what)
		}
	}
	if err := os.WriteFile(file, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(nil); err == nil {
		t.Error("a file that is no key was accepted")
	}
}
