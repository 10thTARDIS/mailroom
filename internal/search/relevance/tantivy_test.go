// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package relevance

import (
	"math"
	"testing"

	"mailroom/internal/search/tantivy"
)

// The same checks on the engine Mailroom ships, whose stemming and typo
// tolerance the memory backend does not have.

func TestExactQueriesMatchExactlyTheirAnswersOnTantivy(t *testing.T) {
	t.Parallel()
	checkExact(t, tantivy.Open)
}

// recorded is the full-text baseline of the shipped engine, as published in
// docs/search-relevance.md. A difference is a finding, for better or worse:
// find out what moved it, then update both.
var recorded = map[Class]score{
	ClassAbout: {recall: 0.004, ndcg: 0.005},
	ClassExact: {recall: 1, ndcg: 0.989},
	ClassMixed: {recall: 0.008, ndcg: 0.010},
}

func TestFullTextOnTantivy(t *testing.T) {
	t.Parallel()
	baseline := checkEngine(t, tantivy.Open)
	for _, class := range Classes {
		got, want := baseline.Classes[class], recorded[class]
		if math.Abs(got.Recall.Mean-want.recall) > 0.002 || math.Abs(got.NDCG.Mean-want.ndcg) > 0.002 {
			t.Errorf("%s: recall %.3f, nDCG %.3f; the recorded baseline is %.3f and %.3f", class, got.Recall.Mean, got.NDCG.Mean, want.recall, want.ndcg)
		}
	}
}

func TestMeaningOnTantivy(t *testing.T) {
	t.Parallel()
	checkMeaning(t, tantivy.Open)
}
