// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"mailroom/internal/store"
)

// The metadata of a server with app sign-in is exactly the file that client-core's
// findServer is tested with (packages/client-core/src/findServer.test.ts), so the app's
// checks and the server's answer cannot drift apart (#287).
func TestMetadataIsWhatTheAppChecks(t *testing.T) {
	clients, err := ParseAppClients([]string{"https://apps.example.com/m.json"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Issuer: "https://mail.example.com", Store: new(store.Store),
		Approve: func(context.Context, *store.UserTx, GrantApproval) (store.APIKey, string, error) {
			return store.APIKey{}, "", nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	get := func() []byte {
		rec := httptest.NewRecorder()
		s.AuthorizationServer().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
		return rec.Body.Bytes()
	}
	if bytes.Contains(get(), []byte("mailroom_app_sign_in")) {
		t.Error("app sign-in is announced while it is off")
	}
	s.apps = newAppClients(clients, nil)

	const golden = "../../packages/client-core/src/serverMetadata.testdata.json"
	var got bytes.Buffer
	if err := json.Indent(&got, get(), "", "  "); err != nil {
		t.Fatal(err)
	}
	got.WriteByte('\n')
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Errorf("metadata changed; run with UPDATE_GOLDEN=1 and look at the difference\n got %s\nwant %s", got.String(), want)
	}
}
