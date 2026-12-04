// SPDX-License-Identifier: AGPL-3.0-only

package store

import "testing"

// The vendor named in a held-send reason comes from the provider preset (#46).
func TestProviderDisplayNameReadsPresets(t *testing.T) {
	for profile, want := range map[string]string{
		"gmail": "Google", "microsoft": "Microsoft",
		"fastmail": "your provider", "migadu": "your provider", "generic": "your provider", "": "your provider",
	} {
		if got := ProviderDisplayName(profile); got != want {
			t.Errorf("ProviderDisplayName(%q) = %q, want %q", profile, got, want)
		}
	}
}
