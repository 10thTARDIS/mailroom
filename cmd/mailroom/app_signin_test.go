// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"mailroom/internal/config"
)

// With MAILROOM_APP_CLIENTS empty, app sign-in is OFF: the configuration is the
// zero value, so the authorization server is built exactly as before and the
// bearer gate is given no device resolver (mountApp wires it only when
// oauthSrv.AppEnabled()).
func TestAppSigninConfigOffAndErrors(t *testing.T) {
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	app, err := appSigninConfig(&config.Config{}, nil, nil, logger)
	if err != nil || len(app.Clients) != 0 || app.Device.RoundTrip != nil || app.Device.Seal != nil {
		t.Fatalf("empty list: %+v %v, want the zero value", app, err)
	}
	// The custom-scheme opt-in alone does not turn anything on, and says so.
	logs.Reset()
	if app, err = appSigninConfig(&config.Config{AppClientsAllowCustomScheme: []string{"https://apps.example.com/m.json"}}, nil, nil, logger); err != nil || len(app.Clients) != 0 {
		t.Fatalf("opt-in only: %+v %v", app, err)
	}
	if !strings.Contains(logs.String(), config.EnvAppClients) {
		t.Errorf("the opt-in without a list is not explained: %q", logs.String())
	}
	cfg := &config.Config{AppClients: []string{"https://apps.example.com/m.json"}}
	if _, err := appSigninConfig(cfg, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Error("app sign-in was configured with no session store")
	}
	for name, c := range map[string]*config.Config{
		"a bad URL":          {AppClients: []string{"http://apps.example.com/m.json"}},
		"a bad pin":          {AppClients: []string{"https://apps.example.com/m.json#sha256=zz"}},
		"an unlisted opt-in": {AppClients: []string{"https://apps.example.com/m.json"}, AppClientsAllowCustomScheme: []string{"https://apps.example.com/other.json"}},
	} {
		if _, err := appSigninConfig(c, nil, &providerRevoker{sessions: &sessionStore{}}, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
