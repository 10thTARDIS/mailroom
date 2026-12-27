// SPDX-License-Identifier: AGPL-3.0-only

package search_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Decrypted mail is never indexed (ADR-037). The indexer cannot break that by
// accident as long as it has no way to decrypt: OpenPGP decryption happens in
// the key process, reached only through these packages.
func TestIndexerCannotDecrypt(t *testing.T) {
	decrypting := []string{"mailroom/internal/pgpkeyd", "mailroom/internal/pgpwire", "mailroom/internal/pgpmail"}
	deps := func(pkg string) []string {
		// -buildvcs=false: listing a main package otherwise asks git about the
		// checkout, which fails in a container that does not own it.
		cmd := exec.Command("go", "list", "-buildvcs=false", "-deps", pkg)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list -deps %s: %v\n%s", pkg, err, stderr.String())
		}
		return strings.Fields(string(out))
	}
	for _, pkg := range []string{"mailroom/internal/search", "mailroom/internal/search/tantivy"} {
		for _, d := range deps(pkg) {
			if slices.Contains(decrypting, d) {
				t.Errorf("%s imports %s, so the index could receive decrypted mail (ADR-037)", pkg, d)
			}
		}
	}

	// Control: the server does talk to the key process, and the same check sees it.
	if !slices.Contains(deps("mailroom/cmd/mailroom"), "mailroom/internal/pgpwire") {
		t.Fatal("control: cmd/mailroom no longer imports pgpwire; the list above is out of date")
	}
}
