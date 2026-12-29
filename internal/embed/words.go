// SPDX-License-Identifier: AGPL-3.0-only

package embed

import (
	"context"
	"math"
	"strings"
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

	known := map[string][]float32{} // how close a word is to each one asked for
	best := make([]float32, len(asked))
	for i, text := range texts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		clear(best)
		if len(known) > maxKnown {
			clear(known)
		}
		for w := range wordsOf(text) {
			row, ok := known[w]
			if !ok {
				if x, length := m.word(w); length > 0 {
					row = make([]float32, len(asked))
					for j, a := range asked {
						for k, n := range x {
							row[j] += float32(n * a[k])
						}
					}
				}
				known[strings.Clone(w)] = row
			}
			for j, n := range row {
				best[j] = max(best[j], n)
			}
		}
		var sum float64
		for j, n := range best {
			sum += float64(float64(n) * weights[j])
		}
		out[i] = float32(sum / total)
	}
	return out, nil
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
