// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// THE REAL SESSION carries revision and stability on every Mailroom capability,
// in both maps, including the ones the session builder fills in live (push,
// remote content, pgp, accounts); the IETF capabilities carry neither; and
// urn:mailroom:server reports the version, at the top level only (ADR-060
// section 3.2-3.3).
func TestSessionCapabilitiesAreVersioned(t *testing.T) {
	h := newAPIHarness(t)
	h.api.serverVersion = "2.0.0-test"
	f := seedAPIUser(t, h.super, "capver-"+store.NewULID().String())
	rec := httptest.NewRecorder()
	auth.DevAuth(http.HandlerFunc(h.api.SessionHandler), f.UserID).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/jmap/session", nil))
	var s map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("session: %v (%s)", err, rec.Body.String())
	}
	check := func(where string, caps map[string]any) {
		for urn, obj := range caps {
			m, _ := obj.(map[string]any)
			if strings.HasPrefix(urn, "urn:mailroom:") {
				wantRev := 1
				if r := capabilityRevision[urn]; r != 0 {
					wantRev = r
				}
				if m["revision"] != float64(wantRev) || (m["stability"] != "stable" && m["stability"] != "experimental") {
					t.Errorf("%s %s = %v", where, urn, m)
				}
			} else if _, has := m["revision"]; has {
				t.Errorf("%s %s (IETF) has a revision", where, urn)
			}
		}
	}
	top := s["capabilities"].(map[string]any)
	check("top", top)
	if v := top[capServer].(map[string]any)["version"]; v != "2.0.0-test" {
		t.Errorf("server version = %v", v)
	}
	if _, has := top[capPush].(map[string]any)["vapidPublicKey"]; !has {
		t.Error("the live push object lost its own property")
	}
	for _, a := range s["accounts"].(map[string]any) {
		ac := a.(map[string]any)["accountCapabilities"].(map[string]any)
		check("account", ac)
		if _, has := ac[capServer]; has {
			t.Error("urn:mailroom:server appears per account")
		}
	}
}
