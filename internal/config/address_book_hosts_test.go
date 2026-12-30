// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadPrivateAddressBookHosts(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(EnvDatabaseURL, "postgres://mailroom_app@localhost/mailroom")
	t.Setenv(EnvDevAuthSubject, "dev-operator")
	t.Setenv(EnvDevAuthAck, DevAuthAckPhrase)
	t.Setenv(EnvPrivateAddressBookHosts, "contacts.example.com, radicale ,bücher.example")
	cfg, err := Load()
	if err != nil || !slices.Equal(cfg.PrivateAddressBookHosts, []string{"contacts.example.com", "radicale", "bücher.example"}) {
		t.Fatalf("%v, %v", cfg, err)
	}
	for _, bad := range []string{"https://contacts.example.com", "contacts.example.com:8443", "*.example.com", "10.0.0.0/8", "a.example/dav"} {
		t.Setenv(EnvPrivateAddressBookHosts, "contacts.example.com,"+bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), EnvPrivateAddressBookHosts) {
			t.Errorf("%q: %v, want a startup error naming the setting", bad, err)
		}
	}
}

func TestLoadPrivateDisposableHosts(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(EnvDatabaseURL, "postgres://mailroom_app@localhost/mailroom")
	t.Setenv(EnvDevAuthSubject, "dev-operator")
	t.Setenv(EnvDevAuthAck, DevAuthAckPhrase)
	t.Setenv(EnvPrivateDisposableHosts, "alias.example.com, simplelogin")
	cfg, err := Load()
	if err != nil || !slices.Equal(cfg.PrivateDisposableHosts, []string{"alias.example.com", "simplelogin"}) || cfg.PrivateAddressBookHosts != nil {
		t.Fatalf("%v, %v", cfg, err)
	}
	t.Setenv(EnvPrivateDisposableHosts, "https://alias.example.com")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), EnvPrivateDisposableHosts) {
		t.Errorf("%v, want a startup error naming the setting", err)
	}
}
