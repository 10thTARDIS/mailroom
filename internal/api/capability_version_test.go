// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"strings"
	"testing"
)

// Every urn:mailroom:* capability the server advertises has a stability tier,
// and the table names nothing the server does not advertise: a new capability
// cannot ship unclassified (ADR-060 section 3.3).
func TestEveryMailroomCapabilityIsClassified(t *testing.T) {
	caps := capabilityObjects()
	for urn := range caps {
		if strings.HasPrefix(urn, "urn:mailroom:") {
			if s, ok := capabilityStability[urn]; !ok || (s != "stable" && s != "experimental") {
				t.Errorf("%s has no stability tier (got %q)", urn, s)
			}
		}
	}
	for urn := range capabilityStability {
		if _, ok := caps[urn]; !ok {
			t.Errorf("capabilityStability names %s, which the server does not advertise", urn)
		}
	}
}

// versionCapabilities adds revision and stability to every Mailroom capability,
// keeps a live object's own properties, and leaves the IETF capabilities as the
// RFCs define them.
func TestVersionCapabilities(t *testing.T) {
	caps := capabilityObjects()
	caps[capPGP] = map[string]any{"signing": true}
	versionCapabilities(caps)
	for urn, obj := range caps {
		m, _ := obj.(map[string]any)
		if strings.HasPrefix(urn, "urn:mailroom:") {
			wantRev := 1
			if r := capabilityRevision[urn]; r != 0 {
				wantRev = r
			}
			if m["revision"] != wantRev || (m["stability"] != "stable" && m["stability"] != "experimental") {
				t.Errorf("%s = %v, want revision %d and a stability", urn, m, wantRev)
			}
		} else if _, has := m["revision"]; has {
			t.Errorf("%s (IETF) gained a revision: %v", urn, m)
		}
	}
	if pgp := caps[capPGP].(map[string]any); pgp["signing"] != true {
		t.Errorf("the live pgp object lost its own property: %v", pgp)
	}
	if caps[capDesk].(map[string]any)["stability"] != "experimental" {
		t.Error("the desk should be experimental")
	}
	if _, inAccount := accountCapabilityObjects()[capServer]; inAccount {
		t.Error("urn:mailroom:server is server-wide and must not be advertised per account")
	}
}
