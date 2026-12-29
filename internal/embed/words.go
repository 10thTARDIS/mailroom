// SPDX-License-Identifier: AGPL-3.0-only

package embed

import (
	"context"
	"math"
	"runtime"
	"strings"
	"sync"
	"unicode"
)

// WordComparer is an Embedder that can also compare word by word. That is slower than
// comparing two vectors, and tells better which of a few texts are really about the
// question: a vector is an average, in which one sentence is lost among many.
type WordComparer interface {
	// Words says for each text how well it covers the words of the query, 1 at most:
	// for each word the closest word there is in the text, rare words counting for more.
	Words(ctx context.Context, query string, texts []string) ([]float32, error)
}

var _ WordComparer = (*Model)(nil)

// The work is the words of the query times the different words of the texts, and both
// come from people, so both have a limit.
const (
	maxAsked = 32    // words of a query that are compared; the rest is ignored
	maxKnown = 20000 // words that are remembered from one text to the next
	// maxComparers is how many goroutines compare at the same time for one query.
	maxComparers = 4
)

// Words implements WordComparer. How much a word counts is the length of its vector:
// the model gives common words short ones.
func (m *Model) Words(ctx context.Context, query string, texts []string) ([]float32, error) {
	var asked [][]float32
	var weights []float64
	var total float64
	have := map[string]bool{}
	for w := range wordsOf(query) {
		if have[w] {
			continue
		}
		if len(asked) == maxAsked {
			break
		}
		have[w] = true
		if x, length := m.word(w); length > 0 {
			asked, weights, total = append(asked, x), append(weights, length), total+length
		}
	}
	out := make([]float32, len(texts))
	if total == 0 {
		return out, nil
	}

	workers := max(1, min(maxComparers, runtime.GOMAXPROCS(0), len(texts)))
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			c := comparison{m: m, asked: asked, weights: weights, total: total, known: map[string][]float32{}}
			for i := w; i < len(texts) && ctx.Err() == nil; i += workers {
				out[i] = c.covers(texts[i])
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// comparison compares texts with the words of one query, one text at a time.
type comparison struct {
	m       *Model
	asked   [][]float32
	weights []float64
	total   float64
	known   map[string][]float32 // how close a word is to each one asked for
}

// covers says how well a text covers the words asked for.
func (c *comparison) covers(text string) float32 {
	if len(c.known) > maxKnown {
		clear(c.known)
	}
	best := make([]float32, len(c.asked))
	for w := range wordsOf(text) {
		row, ok := c.known[w]
		if !ok {
			if x, length := c.m.word(w); length > 0 {
				row = make([]float32, len(c.asked))
				for j, a := range c.asked {
					row[j] = dot(x, a)
				}
			}
			c.known[strings.Clone(w)] = row
		}
		for j, n := range row {
			best[j] = max(best[j], n)
		}
	}
	var sum float64
	for j, n := range best {
		sum += float64(float64(n) * c.weights[j])
	}
	return float32(sum / c.total)
}

// dot multiplies number by number and adds up. Four sums at a time are three times as
// fast as one: a processor need not wait for one addition to begin the next.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	for len(a) >= 4 && len(b) >= 4 {
		s0 += float32(a[0] * b[0])
		s1 += float32(a[1] * b[1])
		s2 += float32(a[2] * b[2])
		s3 += float32(a[3] * b[3])
		a, b = a[4:], b[4:]
	}
	for i, n := range a {
		s0 += float32(n * b[i])
	}
	return s0 + s1 + s2 + s3
}

// word is the vector of one word with length 1, and the length it had.
func (m *Model) word(w string) ([]float32, float64) {
	x := make([]float32, m.dims)
	m.tok.tokens(w, func(id int32) {
		for j, n := range m.rows[int(id)*m.dims : (int(id)+1)*m.dims] {
			x[j] += float32(m.scales[id] * float32(n))
		}
	})
	var sum float64
	for _, n := range x {
		sum += float64(float64(n) * float64(n))
	}
	length := math.Sqrt(sum)
	if length > 0 {
		for j := range x {
			x[j] = float32(float64(x[j]) / length)
		}
	}
	return x, length
}

// wordsOf gives the words of a text, in lower case.
func wordsOf(text string) func(yield func(string) bool) {
	return strings.FieldsFuncSeq(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.Mn, r)
	})
}
