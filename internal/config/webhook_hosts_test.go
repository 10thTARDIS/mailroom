// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"strings"
	"testing"
)

func TestLoadWebhookPrivateHosts(t *testing.T) {
	clearAuthEnv(t)
	t.Setenv(EnvDatabaseURL, "postgres://mailroom_app@localhost/mailroom")
	t.Setenv(EnvDevAuthSubject, "dev-operator")
	t.Setenv(EnvDevAuthAck, DevAuthAckPhrase)
	t.Setenv(EnvWebhookPrivateHosts, "automation:5678, 10.0.0.5 ,fd00::5,[fd00::6]:82,tool.example.com")
	cfg, err := Load()
	if err != nil || len(cfg.WebhookPrivateHosts) != 5 {
		t.Fatalf("%v, %v", cfg, err)
	}
	for _, bad := range []string{"http://automation", "automation:0", "automation:99999", "automation:x", "automation/x", "*.example.com", "user@automation", "[fd00::6]"} {
		t.Setenv(EnvWebhookPrivateHosts, "automation:5678,"+bad)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), EnvWebhookPrivateHosts) {
			t.Errorf("%q is accepted: %v", bad, err)
		}
	}
}
