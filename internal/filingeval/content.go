// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"cmp"
	"hash/fnv"
	"math"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/placement"
	"mailroom/internal/stats"
)

// What a message's content adds (#377). It can help only where the sender says nothing:
// with the FIRST message of a new sender. Once that is filed, the sender is known.

// Content is what a report may use of a message's text.
type Content struct {
	// Terms are the words and marks in it, each once, sorted (NewTerms).
	Terms []uint32
	// Vector is its meaning, of length 1, or nil.
	Vector []float32
}

// NewTerms turns words into terms.
func NewTerms(words []string) []uint32 {
	out := make([]uint32, 0, len(words))
	for _, w := range words {
		h := fnv.New32a()
		_, _ = h.Write([]byte(w))
		out = append(out, h.Sum32())
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// NewSenderWeeks replays the time from a day on, one week after another. In each, what
// was filed before it teaches, and the first message of every sender that taught nothing
// scores. later counts the other mail of those senders.
func (s Set) NewSenderWeeks(from, until time.Time) (splits []Split, later int) {
	seen := map[string]bool{}
	for day := from; day.Before(until); day = day.AddDate(0, 0, 7) {
		one := s.Split(day, NewSenders)
		one.Until = day.AddDate(0, 0, 7)
		test := one.Test
		one.Test = nil
		slices.SortFunc(test, func(a, b Filing) int {
			return cmp.Or(a.Arrived.Compare(b.Arrived), a.Message.Compare(b.Message))
		})
		for _, f := range test {
			switch {
			case !f.Arrived.Before(one.Until):
			case seen[f.Sender]:
				later++
			default:
				seen[f.Sender] = true
				one.Test = append(one.Test, f)
			}
		}
		splits = append(splits, one)
	}
	return splits, later
}

// Commonest files everything where the user files mail of the most senders. It is what a
// model that reads has to beat.
type Commonest struct{ area ulid.ULID }

// Learn implements Model.
func (m *Commonest) Learn(fs []Filing) {
	var one []Filing
	for _, mine := range bySender(fs) {
		slices.SortFunc(mine, order)
		last := mine[len(mine)-1]
		last.Area = usual(mine)
		one = append(one, last)
	}
	m.area = usual(one)
}

// File implements Model.
func (m *Commonest) File(Question) (ulid.ULID, bool) { return m.area, m.area != ulid.ULID{} }

// By is what of the content a Nearest model compares.
type By int

const (
	ByWords By = iota
	ByMeaning
	ByBoth
)

const (
	// neighbors is how many of the most similar senders decide.
	neighbors = 5
	// perSender is how many of a sender's newest messages stand for it.
	perSender = 5
)

// Nearest files a message like the mail of the five senders whose mail is most like it.
// Senders count and not messages, so a daily newsletter weighs as much as a yearly bill.
type Nearest struct {
	By       By
	examples []example
	rarity   map[uint32]float32
}

type example struct {
	area   ulid.ULID
	terms  map[uint32]float32 // of length 1
	vector []float32          // of length 1, or nil
}

// Learn implements Model.
func (m *Nearest) Learn(fs []Filing) {
	type key struct {
		sender string
		area   ulid.ULID
	}
	groups := map[key][]Filing{}
	slices.SortFunc(fs, order)
	for _, f := range slices.Backward(fs) {
		k := key{f.Sender, f.Area}
		if f.Content != nil && len(groups[k]) < perSender {
			groups[k] = append(groups[k], f)
		}
	}
	keys := make([]key, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int { return cmp.Or(cmp.Compare(a.sender, b.sender), a.area.Compare(b.area)) })
	// How many senders use each word. The keys are in order of sender, so the last one
	// that used it is enough to count each once.
	type use struct {
		last string
		n    int
	}
	uses := map[uint32]use{}
	for _, k := range keys {
		for _, f := range groups[k] {
			if m.By == ByMeaning {
				break
			}
			for _, t := range f.Content.Terms {
				if u := uses[t]; u.n == 0 || u.last != k.sender {
					uses[t] = use{k.sender, u.n + 1}
				}
			}
		}
	}
	// A word that only one sender uses, such as its name, says nothing about another.
	m.rarity = map[uint32]float32{}
	for t, u := range uses {
		if u.n > 1 {
			m.rarity[t] = float32(math.Log(1 + float64(len(groups))/float64(u.n)))
		}
	}
	m.examples = nil
	for _, k := range keys {
		e := example{area: k.area, terms: map[uint32]float32{}}
		for _, f := range groups[k] {
			for t, x := range m.weigh(f.Content.Terms) {
				e.terms[t] += x
			}
			if v := f.Content.Vector; v != nil {
				if e.vector == nil {
					e.vector = make([]float32, len(v))
				}
				for i := range v {
					e.vector[i] += v[i]
				}
			}
		}
		var sum float32
		for _, x := range e.terms {
			sum += x * x
		}
		for t := range e.terms {
			e.terms[t] /= root(sum)
		}
		sum = 0
		for _, x := range e.vector {
			sum += x * x
		}
		for i := range e.vector {
			e.vector[i] /= root(sum)
		}
		m.examples = append(m.examples, e)
	}
}

func root(x float32) float32 { return max(float32(math.Sqrt(float64(x))), 1e-9) }

// weigh is the known terms with their rarity, of length 1.
func (m *Nearest) weigh(terms []uint32) map[uint32]float32 {
	out := make(map[uint32]float32, len(terms))
	var sum float32
	for _, t := range terms {
		if r := m.rarity[t]; r > 0 {
			out[t] = r
			sum += r * r
		}
	}
	for t := range out {
		out[t] /= root(sum)
	}
	return out
}

// File implements Model. It answers whenever it has anything to compare.
func (m *Nearest) File(q Question) (ulid.ULID, bool) {
	area, _, ok := m.Rank(q)
	return area, ok
}

// Rank is the area and how clearly it is ahead of the next, from 0 to 1.
func (m *Nearest) Rank(q Question) (area ulid.ULID, lead float64, ok bool) {
	if q.Content == nil {
		return area, 0, false
	}
	type near struct {
		area ulid.ULID
		like float64
	}
	terms := map[uint32]float32{}
	if m.By != ByMeaning {
		terms = m.weigh(q.Content.Terms)
	}
	all := make([]near, 0, len(m.examples))
	for _, e := range m.examples {
		n := near{area: e.area}
		if m.By != ByMeaning {
			for t, x := range terms {
				n.like += float64(x * e.terms[t])
			}
		}
		if v := q.Content.Vector; m.By != ByWords && len(v) == len(e.vector) {
			for i := range v {
				n.like += float64(v[i] * e.vector[i])
			}
		}
		if m.By == ByBoth {
			n.like /= 2
		}
		if n.like > 0 {
			all = append(all, n)
		}
	}
	slices.SortStableFunc(all, func(a, b near) int { return cmp.Compare(b.like, a.like) })
	sums := map[ulid.ULID]float64{}
	for _, n := range all[:min(neighbors, len(all))] {
		sums[n.area] += n.like / neighbors
	}
	var best, next float64
	for id, x := range sums {
		switch {
		case x > best || x == best && id.Compare(area) < 0:
			area, best, next = id, x, best
		case x > next:
			next = x
		}
	}
	return area, best - next, best > 0
}

// Careful is a Nearest model that answers only where its own practice says that it is
// right often enough to act: the gate of learned sorting, on senders it had not seen.
type Careful struct {
	By By
	// atLeast is how clear the lead has to be, for the areas it names at all.
	atLeast map[ulid.ULID]float64
	model   Nearest
}

const folds = 5

type trial struct {
	lead  float64
	right bool
}

// Learn implements Model.
func (m *Careful) Learn(fs []Filing) {
	slices.SortFunc(fs, order)
	fold := func(f Filing) uint32 { return NewTerms([]string{f.Sender})[0] % folds }
	trials := map[ulid.ULID][]trial{}
	for k := range uint32(folds) {
		var teach, ask []Filing
		seen := map[string]bool{}
		for _, f := range fs {
			switch {
			case fold(f) != k:
				teach = append(teach, f)
			case !seen[f.Sender]:
				seen[f.Sender] = true
				ask = append(ask, f)
			}
		}
		n := Nearest{By: m.By}
		n.Learn(teach)
		for _, f := range ask {
			if area, lead, ok := n.Rank(Question{Content: f.Content}); ok {
				trials[area] = append(trials[area], trial{lead, area == f.Area})
			}
		}
	}
	m.atLeast = map[ulid.ULID]float64{}
	for area, ts := range trials {
		if lead, ok := threshold(ts); ok {
			m.atLeast[area] = lead
		}
	}
	m.model = Nearest{By: m.By}
	m.model.Learn(fs)
}

// threshold is the smallest lead from which on the answers clear the gate.
func threshold(ts []trial) (lead float64, ok bool) {
	slices.SortFunc(ts, func(a, b trial) int { return cmp.Compare(b.lead, a.lead) })
	right := 0
	for i, t := range ts {
		if t.right {
			right++
		}
		if i+1 < len(ts) && ts[i+1].lead == t.lead {
			continue
		}
		if g := placement.Gate(placement.GateCounts{Kept: right, Corrected: i + 1 - right}); g.Judged && !g.Stopped {
			lead, ok = t.lead, true
		}
	}
	return lead, ok
}

// File implements Model.
func (m *Careful) File(q Question) (ulid.ULID, bool) {
	area, lead, ok := m.model.Rank(q)
	least, may := m.atLeast[area]
	if !ok || !may || lead < least {
		return ulid.ULID{}, false
	}
	return area, true
}

// maxNeeded bounds Needed: more senders than this nobody files.
const maxNeeded = 5000

// Needed is how many answers it takes until the gate lets an area act, when so many of
// them stay right, or false when that does not happen within 5,000.
func Needed(right, answers int) (int, bool) {
	if answers == 0 {
		return 0, false
	}
	p := float64(right) / float64(answers)
	for n := placement.GateMinResolved; n <= maxNeeded; n++ {
		if stats.WilsonLowerBound(int(math.Round(p*float64(n))), n, stats.Z95) >= placement.GateMinLCB {
			return n, true
		}
	}
	return 0, false
}
