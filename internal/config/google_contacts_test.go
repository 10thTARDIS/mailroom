// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"strings"
	"testing"
)

func TestGoogleContactsNeedGoogleSignIn(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(EnvDatabaseURL, "postgres://mailroom_app@localhost/mailroom")
	t.Setenv(EnvDevAuthSubject, "dev-operator")
	t.Setenv(EnvDevAuthAck, DevAuthAckPhrase)
	if cfg, err := Load(); err != nil || cfg.GoogleContacts {
		t.Fatalf("by default: %v, %v", cfg, err)
	}
	t.Setenv(EnvGoogleContacts, "true")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), EnvGoogleContacts) {
		t.Errorf("without a Google client: %v", err)
	}
	t.Setenv(EnvOAuthGoogleClientID, "id")
	t.Setenv(EnvOAuthGoogleClientSecret, "secret")
	if cfg, err := Load(); err != nil || !cfg.GoogleContacts {
		t.Errorf("with one: %v", err)
	}
}
