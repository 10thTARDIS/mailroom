// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"os"
	"testing"

	"mailroom/internal/embed"
	"mailroom/internal/search"
)

// checkMeaning holds the real model, through the real index, to ADR-067's gates.
func checkMeaning(t *testing.T, open search.BackendFactory) {
	t.Helper()
	dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR")
	if dir == "" {
		t.Skip("MAILROOM_TEST_SEARCH_MODEL_DIR is not set")
	}
	model, err := embed.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCorpus()
	x, err := NewIndex(t.Context(), t.TempDir(), open, c, search.WithEmbedder(model))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = x.Close() }()
	full, strict, meaning := Remember(x.FullText()), Remember(x.Strict()), Remember(x.Meaning())
	baseline := evaluate(t, c, full)
	alone, fused := evaluate(t, c, meaning), evaluate(t, c, InOrder(strict, meaning, full))
	for _, class := range Classes {
		t.Logf("%-5s: recall full text %s, by meaning %s, in order %s", class,
			baseline.Classes[class].Recall, alone.Classes[class].Recall, fused.Classes[class].Recall)
	}
	for _, g := range []Gate{FindsByMeaning(fused), regression(t, c, baseline, fused)} {
		if t.Log(g); !g.Pass {
			t.Error(g)
		}
	}
}

func TestMeaningOnTheMemoryEngine(t *testing.T) {
	t.Parallel()
	checkMeaning(t, search.MemoryFactory)
}
