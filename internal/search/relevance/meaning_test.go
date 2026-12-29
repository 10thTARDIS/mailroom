// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"fmt"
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

// everydayFloor is what the low end of recall@10 must stay above in everyday mail
// (#608). What Mailroom 2.4 did, one vector for each 1,000 characters of everything, is
// below both.
var everydayFloor = map[Class]float64{ClassAbout: 0.25, ClassMixed: 0.45}

// Messages in the corpus are short and to the point. Most real ones are not, and what is
// around the point must not hide it.
func TestMeaningInEverydayMail(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR")
	if dir == "" {
		t.Skip("MAILROOM_TEST_SEARCH_MODEL_DIR is not set")
	}
	model, err := embed.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, seed := range []uint64{1, 2} {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			c, err := Everyday(NewCorpus(), seed)
			if err != nil {
				t.Fatal(err)
			}
			x, err := NewIndex(t.Context(), t.TempDir(), search.MemoryFactory, c, search.WithEmbedder(model))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = x.Close() }()
			got := evaluate(t, c, x.Meaning())
			for class, floor := range everydayFloor {
				if t.Logf("%-5s: %s, the low end must be above %.2f", class, got.Classes[class].Recall, floor); got.Classes[class].Recall.Lo <= floor {
					t.Errorf("%s: messages are lost in what is around the point", class)
				}
			}
		})
	}
}
