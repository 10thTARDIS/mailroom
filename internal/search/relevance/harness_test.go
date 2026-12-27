// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"context"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"sort"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/search"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestScoreOne(t *testing.T) {
	id := func(n byte) ulid.ULID { return ulid.ULID{15: n} }
	q := Query{Text: "q", Judged: map[ulid.ULID]int{id(1): 2, id(2): 1}}
	ideal := 3 + 1/math.Log2(3)
	for _, c := range []struct {
		name string
		got  []ulid.ULID
		want score
	}{
		{"the ideal order", []ulid.ULID{id(1), id(2)}, score{1, 1}},
		{"the wrong order", []ulid.ULID{id(2), id(1)}, score{1, (1 + 3/math.Log2(3)) / ideal}},
		{"half of it, third", []ulid.ULID{id(8), id(9), id(1)}, score{0.5, 1.5 / ideal}},
		{"nothing", nil, score{0, 0}},
		{"past the cutoff", []ulid.ULID{id(10), id(11), id(12), id(13), id(14), id(15), id(16), id(17), id(18), id(19), id(1)}, score{0, 0}},
	} {
		got, err := scoreOne(q, c.got)
		if err != nil || !near(got.recall, c.want.recall) || !near(got.ndcg, c.want.ndcg) {
			t.Errorf("%s: %+v, %v; want %+v", c.name, got, err, c.want)
		}
	}
	many := Query{Text: "many", Judged: map[ulid.ULID]int{}}
	var first []ulid.ULID
	for n := range byte(12) {
		many.Judged[id(n+1)] = 1
		first = append(first, id(n+1))
	}
	if got, err := scoreOne(many, first); err != nil || !near(got.recall, 1) || !near(got.ndcg, 1) {
		t.Errorf("ten of twelve answers in the top ten: %+v, %v; want 1 and 1", got, err)
	}
	if _, err := scoreOne(q, []ulid.ULID{id(1), id(1)}); err == nil {
		t.Error("a message returned twice was scored")
	}
	if _, err := scoreOne(Query{Text: "none"}, nil); err == nil {
		t.Error("a query without answers was scored")
	}
}

func TestInOrderAndReciprocalRank(t *testing.T) {
	id := func(n byte) ulid.ULID { return ulid.ULID{15: n} }
	fixed := func(ns ...byte) Ranker {
		return RankerFunc(func(_ context.Context, _ string, k int) ([]ulid.ULID, error) {
			var out []ulid.ULID
			for _, n := range ns[:min(k, len(ns))] {
				out = append(out, id(n))
			}
			return out, nil
		})
	}
	a, b := fixed(1, 2, 3), fixed(3, 4)
	check := func(name string, r Ranker, k int, want ...byte) {
		t.Helper()
		got, err := r.Rank(context.Background(), "", k)
		if err != nil || len(got) != len(want) {
			t.Fatalf("%s: %v, %v; want %v", name, got, err, want)
		}
		for i := range want {
			if got[i] != id(want[i]) {
				t.Fatalf("%s: position %d is %v, want %d", name, i, got[i], want[i])
			}
		}
	}
	check("in order", InOrder(a, b), 10, 1, 2, 3, 4)
	check("in order, cut", InOrder(a, b), 2, 1, 2)
	check("reciprocal rank", ReciprocalRank(a, b), 10, 3, 1, 2, 4) // 3 is in both lists
}

// randomVectors is a semantic ranker that has learned nothing: every message
// and every query is an unrelated random vector.
func randomVectors(c Corpus) Ranker {
	const dims = 64
	vector := func(key string) (v [dims]float64) {
		h := fnv.New64a()
		_, _ = h.Write([]byte(key))
		rng := rand.New(rand.NewPCG(h.Sum64(), 0))
		for i := range v {
			v[i] = rng.NormFloat64()
		}
		return v
	}
	docs := make([][dims]float64, len(c.Messages))
	for i, m := range c.Messages {
		docs[i] = vector(m.ID.String())
	}
	return RankerFunc(func(_ context.Context, query string, k int) ([]ulid.ULID, error) {
		q := vector(query)
		order, dot := make([]int, len(docs)), make([]float64, len(docs))
		for i, d := range docs {
			order[i] = i
			for n := range d {
				dot[i] += d[n] * q[n]
			}
		}
		sort.SliceStable(order, func(i, j int) bool { return dot[order[i]] > dot[order[j]] })
		var out []ulid.ULID
		for _, i := range order[:min(k, len(order))] {
			out = append(out, c.Messages[i].ID)
		}
		return out, nil
	})
}

// oracle knows the answers.
func oracle(c Corpus) Ranker {
	return RankerFunc(func(_ context.Context, query string, k int) ([]ulid.ULID, error) {
		for _, q := range c.Queries {
			if q.Text != query {
				continue
			}
			var out []ulid.ULID
			for id := range q.Judged {
				out = append(out, id)
			}
			sort.Slice(out, func(i, j int) bool {
				if a, b := q.Judged[out[i]], q.Judged[out[j]]; a != b {
					return a > b
				}
				return out[i].Compare(out[j]) < 0
			})
			return out[:min(k, len(out))], nil
		}
		return nil, nil
	})
}

func evaluate(t *testing.T, c Corpus, r Ranker) Result {
	t.Helper()
	res, err := Evaluate(context.Background(), c, r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func regression(t *testing.T, c Corpus, baseline, candidate Result) Gate {
	t.Helper()
	g, err := NoRegression(c, baseline, candidate)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestMeaningGateControls shows that the gate can fail and can pass.
func TestMeaningGateControls(t *testing.T) {
	c := NewCorpus()
	random := evaluate(t, c, randomVectors(c))
	chance := float64(cutoff) / float64(len(c.Messages))
	if r := random.Classes[ClassAbout].Recall; r.Lo > chance || r.Hi < chance || r.Hi > 0.06 {
		t.Errorf("random vectors score %s on about queries, want an interval around chance (%.3f)", r, chance)
	}
	if g := FindsByMeaning(random); g.Pass {
		t.Errorf("random vectors passed: %s", g)
	}
	if g := FindsByMeaning(evaluate(t, c, oracle(c))); !g.Pass || g.Interval.Lo != 1 {
		t.Errorf("a ranker that knows the answers must pass with 1: %s", g)
	}
	if g := FindsByMeaning(Result{Classes: map[Class]ClassResult{ClassAbout: {Recall: Interval{math.NaN(), math.NaN(), math.NaN()}}}}); g.Pass {
		t.Error("no evidence passed")
	}
}

// checkEngine is what must hold for full-text search on any engine; the
// shipped one runs it in its own lane. It returns the baseline.
func checkEngine(t *testing.T, open search.BackendFactory) Result {
	t.Helper()
	c := NewCorpus()
	x, err := NewIndex(context.Background(), t.TempDir(), open, c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = x.Close() }()

	full, strict := Remember(x.FullText()), Remember(x.Strict())
	baseline := evaluate(t, c, full)
	for _, class := range Classes {
		r := baseline.Classes[class]
		t.Logf("full text, %-5s: %d queries, %d empty, recall %s, nDCG %s", class, r.Queries, r.Empty, r.Recall, r.NDCG)
	}
	// If full-text search can answer these, they leak keywords and prove nothing.
	if r := baseline.Classes[ClassAbout].Recall; r.Hi > 0.05 {
		t.Errorf("full text scores %s on about queries, want near zero: they are not about meaning", r)
	}
	if r := baseline.Classes[ClassExact].Recall; r.Lo < 0.95 {
		t.Errorf("full text scores %s on exact queries, want nearly all of them", r)
	}

	bad := randomVectors(c)
	if g := regression(t, c, baseline, evaluate(t, c, bad)); g.Pass {
		t.Errorf("a bad semantic ranker without the fusion step passed: %s", g)
	}
	fused := evaluate(t, c, InOrder(strict, bad, full))
	if g := regression(t, c, baseline, fused); !g.Pass {
		t.Errorf("a bad semantic ranker behind the fusion step failed: %s", g)
	}
	rrf := evaluate(t, c, ReciprocalRank(full, bad))
	t.Logf("with a bad semantic ranker: in order %s; reciprocal rank %s", regression(t, c, baseline, fused), regression(t, c, baseline, rrf))

	good := evaluate(t, c, InOrder(strict, oracle(c), full))
	if g := FindsByMeaning(good); !g.Pass {
		t.Errorf("the fusion step hides a semantic ranker that knows the answers: %s", g)
	}
	t.Logf("with a perfect semantic ranker: in order %s", FindsByMeaning(good))
	t.Logf("with a perfect semantic ranker: reciprocal rank %s", FindsByMeaning(evaluate(t, c, ReciprocalRank(full, oracle(c)))))
	return baseline
}

func TestFullTextOnTheMemoryEngine(t *testing.T) {
	t.Parallel()
	checkEngine(t, search.MemoryFactory)
}
