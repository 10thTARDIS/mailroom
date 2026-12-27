// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"slices"
	"sort"
	"strings"
	"testing"

	"mailroom/internal/servertext"
)

// The consent screen describes each scope with the catalog's "apiKeys.scope.<scope>"
// words. They must cover ADR-042's closed scope set exactly (allScopes, the table
// the gate enforces), or a scope would reach the screen without words, or the
// screen would describe one the gate no longer has.
//
// The key dialog in the web app shows the very same keys, so the two cannot drift:
// the old test that compared the server's own table with the web catalog is gone
// because the table is gone. The catalog copy is itself checked current in CI
// (web/src/app/serverCatalog.test.ts).
func TestConsentScopeWordsMatchTheClosedSet(t *testing.T) {
	const prefix = "apiKeys.scope."
	var words []string
	for _, k := range servertext.Keys() {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		sc := strings.TrimPrefix(k, prefix)
		if servertext.EnglishLocale.T(k) == "" || servertext.EnglishLocale.T(k) == k {
			t.Errorf("scope %s has empty words", sc)
		}
		words = append(words, sc)
	}
	sort.Strings(words)
	closed := slices.Clone(allScopes)
	sort.Strings(closed)
	if !slices.Equal(words, closed) {
		t.Errorf("consent scope words %v differ from the closed scope set %v", words, closed)
	}
	// The policy the consent screen is built from is that same set.
	pol := OAuthPolicy()
	if !slices.Equal(pol.Scopes, allScopes) {
		t.Errorf("OAuthPolicy scopes %v differ from the closed set %v", pol.Scopes, allScopes)
	}
}
