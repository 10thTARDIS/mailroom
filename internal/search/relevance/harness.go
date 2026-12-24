// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/search"
	"mailroom/internal/stats"
)

// Ranker is anything that answers a query with message ids, best first. The
// text is what a person typed; at most k ids are read.
type Ranker interface {
	Rank(ctx context.Context, query string, k int) ([]ulid.ULID, error)
}

// RankerFunc is a function as a Ranker.
type RankerFunc func(ctx context.Context, query string, k int) ([]ulid.ULID, error)

// Rank calls f.
func (f RankerFunc) Rank(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
	return f(ctx, query, k)
}

// FullText ranks as the search box does: every word must match, and a word in
// a subject or a name may be misspelled.
func (x *Index) FullText() Ranker { return x.ranker(search.SearchOptions{}) }

// Strict is FullText without the tolerance for misspellings.
func (x *Index) Strict() Ranker { return x.ranker(search.SearchOptions{NoFuzzy: true}) }

func (x *Index) ranker(opts search.SearchOptions) Ranker {
	return RankerFunc(func(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
		o := opts
		o.Limit = k
		return x.search(ctx, query, o)
	})
}

// InOrder is the proposed fusion: everything the first ranker finds, in its
// order, then what each later one adds. With strict word matches first, no
// later ranker can push down a message that has every word of the query.
func InOrder(rankers ...Ranker) Ranker {
	return RankerFunc(func(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
		var out []ulid.ULID
		seen := map[ulid.ULID]bool{}
		for _, r := range rankers {
			if len(out) >= k {
				break
			}
			ids, err := r.Rank(ctx, query, k)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					out = append(out, id)
				}
			}
		}
		return out[:min(k, len(out))], nil
	})
}

// Remember keeps a ranker's answers, so that a search used alone and inside a
// fusion runs once. It is not safe for concurrent use.
func Remember(r Ranker) Ranker {
	type key struct {
		query string
		k     int
	}
	kept := map[key][]ulid.ULID{}
	return RankerFunc(func(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
		if ids, ok := kept[key{query, k}]; ok {
			return ids, nil
		}
		ids, err := r.Rank(ctx, query, k)
		if err == nil {
			kept[key{query, k}] = ids
		}
		return ids, err
	})
}

const (
	// rrfK is the constant of the published method (Cormack, Clarke and
	// Büttcher, SIGIR 2009).
	rrfK = 60
	// rrfDepth is how much of each list is fused.
	rrfDepth = 100
)

// ReciprocalRank is reciprocal rank fusion, the usual alternative to InOrder:
// a message scores 1/(60+rank) in every list that has it.
func ReciprocalRank(rankers ...Ranker) Ranker {
	return RankerFunc(func(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
		score := map[ulid.ULID]float64{}
		var out []ulid.ULID
		for _, r := range rankers {
			ids, err := r.Rank(ctx, query, max(k, rrfDepth))
			if err != nil {
				return nil, err
			}
			for i, id := range ids {
				if _, ok := score[id]; !ok {
					out = append(out, id)
				}
				score[id] += 1 / float64(rrfK+i+1)
			}
		}
		// Stable: a tie goes to the ranker that was named first.
		sort.SliceStable(out, func(i, j int) bool { return score[out[i]] > score[out[j]] })
		return out[:min(k, len(out))], nil
	})
}

// cutoff is how many results are scored: about what a person reads before
// searching again.
const cutoff = 10

const (
	resamples     = 2000
	bootstrapSeed = 346
)

// score is one query's result.
type score struct{ recall, ndcg float64 }

// scoreOne grades a ranking. Recall is over what the top ten could hold, so a
// query with more than ten answers can still reach 1. nDCG uses the gain
// 2^grade - 1.
func scoreOne(q Query, got []ulid.ULID) (score, error) {
	if len(q.Judged) == 0 {
		return score{}, fmt.Errorf("relevance: %q has no answers, so it can't be scored", q.Text)
	}
	got = got[:min(cutoff, len(got))]
	gain := func(grade, rank int) float64 { return (math.Exp2(float64(grade)) - 1) / math.Log2(float64(rank+2)) }

	found, dcg := 0, 0.0
	seen := map[ulid.ULID]bool{}
	for i, id := range got {
		if seen[id] {
			return score{}, fmt.Errorf("relevance: %q returned %s twice", q.Text, id)
		}
		seen[id] = true
		if g := q.Judged[id]; g > 0 {
			found++
			dcg += gain(g, i)
		}
	}
	grades := make([]int, 0, len(q.Judged))
	for _, g := range q.Judged {
		grades = append(grades, g)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(grades)))
	grades = grades[:min(cutoff, len(grades))]
	ideal := 0.0
	for i, g := range grades {
		ideal += gain(g, i)
	}
	return score{recall: float64(found) / float64(len(grades)), ndcg: dcg / ideal}, nil
}

// Interval is a mean and its 95% bootstrap interval.
type Interval struct{ Mean, Lo, Hi float64 }

func (i Interval) String() string { return fmt.Sprintf("%.3f [%.3f, %.3f]", i.Mean, i.Lo, i.Hi) }

// ClassResult is how one class of query did.
type ClassResult struct {
	Class    Class
	Queries  int
	Clusters int
	// Empty counts queries that returned nothing at all, which a mean of zero
	// can't be told apart from "returned the wrong things".
	Empty  int
	Recall Interval
	NDCG   Interval
}

// Result is one ranker over the whole corpus.
type Result struct {
	Classes map[Class]ClassResult
	scores  []score // by position in Corpus.Queries, for paired comparison
}

// Evaluate runs every query of the corpus.
func Evaluate(ctx context.Context, c Corpus, r Ranker) (Result, error) {
	if len(c.Queries) == 0 {
		return Result{}, errors.New("relevance: the corpus has no queries")
	}
	out := Result{Classes: map[Class]ClassResult{}, scores: make([]score, len(c.Queries))}
	empty := map[Class]int{}
	for i, q := range c.Queries {
		ids, err := r.Rank(ctx, q.Text, cutoff)
		if err != nil {
			return Result{}, fmt.Errorf("relevance: %q: %w", q.Text, err)
		}
		if len(ids) == 0 {
			empty[q.Class]++
		}
		if out.scores[i], err = scoreOne(q, ids); err != nil {
			return Result{}, err
		}
	}
	for _, class := range Classes {
		recall, n, clusters := interval(c, class, func(i int) float64 { return out.scores[i].recall })
		ndcg, _, _ := interval(c, class, func(i int) float64 { return out.scores[i].ndcg })
		out.Classes[class] = ClassResult{
			Class: class, Queries: n, Clusters: clusters, Empty: empty[class], Recall: recall, NDCG: ndcg,
		}
	}
	return out, nil
}

// interval bootstraps one value per query of a class, by cluster.
func interval(c Corpus, class Class, value func(i int) float64) (iv Interval, queries, clusters int) {
	at := map[string]int{}
	var groups [][]float64 // in corpus order, so that the resampling is repeatable
	for i, q := range c.Queries {
		if q.Class != class {
			continue
		}
		g, ok := at[q.Cluster]
		if !ok {
			g = len(groups)
			at[q.Cluster] = g
			groups = append(groups, nil)
		}
		groups[g] = append(groups[g], value(i))
		queries++
	}
	iv.Mean, iv.Lo, iv.Hi = stats.BootstrapMean(groups, resamples, bootstrapSeed)
	return iv, queries, len(groups)
}

const (
	// meaningFloor is the least about-recall that counts as finding by meaning.
	// Chance is about 0.02.
	meaningFloor = 0.25
	// regressionMargin is how much exact nDCG may fall before it is a regression.
	regressionMargin = 0.02
)

// Gate is a pass or a fail and the interval that decided it.
type Gate struct {
	Name     string
	Pass     bool
	Interval Interval
	Limit    float64
}

func (g Gate) String() string {
	verdict := "FAIL"
	if g.Pass {
		verdict = "PASS"
	}
	return fmt.Sprintf("%s %s: %s, the low end must be above %.2f", verdict, g.Name, g.Interval, g.Limit)
}

// newGate decides on the low end of the interval, never on the mean. Not a
// number is a fail: no evidence is not a pass.
func newGate(name string, iv Interval, limit float64) Gate {
	return Gate{Name: name, Pass: iv.Lo > limit, Interval: iv, Limit: limit}
}

// FindsByMeaning asks whether a ranker answers queries that share no word with
// their answers.
func FindsByMeaning(r Result) Gate {
	return newGate("finds by meaning (about, recall@10)", r.Classes[ClassAbout].Recall, meaningFloor)
}

// NoRegression asks whether the searches that work today still do: the paired
// difference on exact queries between a candidate and the baseline.
func NoRegression(c Corpus, baseline, candidate Result) (Gate, error) {
	if len(baseline.scores) != len(c.Queries) || len(candidate.scores) != len(c.Queries) {
		return Gate{}, errors.New("relevance: the results are not over this corpus")
	}
	diff, _, _ := interval(c, ClassExact, func(i int) float64 { return candidate.scores[i].ndcg - baseline.scores[i].ndcg })
	return newGate("no regression (exact, nDCG@10 difference)", diff, -regressionMargin), nil
}
