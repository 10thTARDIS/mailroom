// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"strings"
)

// TYPO TOLERANCE (#626), in one place for every backend. Three rules keep it from making the
// words of a search optional:
//
//  1. A word is taken as misspelled only when no message has it (SettleSpelling).
//  2. A misspelled word matches a subject or a name that has nearly all of its pieces
//     (typoPieces), not any one of them. Every subject shares a few letters with
//     every word.
//  3. Two swapped letters, the most common slip, spoil too many pieces for that, so
//     each swap is also looked up as a word of its own (typoSwaps).

// SettleSpelling marks the free-text words of q that some message has, so that they
// are searched for as they are. The others keep their typo tolerance. It asks b once
// for each word, for one hit, and for maxLookedUp words at most. The words after that,
// and unknown ones after maxForgiven, are searched for as they are too: a pasted page
// must not turn into thousands of lookups and clauses.
func SettleSpelling(ctx context.Context, b SearchBackend, q Query) (Query, error) {
	if !q.Fuzzy {
		return q, nil
	}
	s := speller{ctx: ctx, b: b, known: map[string]bool{}, forgiven: map[string]bool{}}
	root, err := s.settle(q.Root)
	if err != nil {
		return q, err
	}
	q.Root = root
	return q, nil
}

const (
	maxLookedUp = 16
	maxForgiven = 4
)

type speller struct {
	ctx   context.Context
	b     SearchBackend
	known map[string]bool
	// forgiven holds the unknown words that keep their typo tolerance.
	forgiven map[string]bool
}

func (s speller) settle(n Node) (Node, error) {
	switch v := n.(type) {
	case And:
		ns, err := s.settleAll(v.Nodes)
		return And{Nodes: ns}, err
	case Or:
		ns, err := s.settleAll(v.Nodes)
		return Or{Nodes: ns}, err
	case Not:
		// "-garden" leaves out what has the word. Leaving out what almost has it
		// would hide mail that nobody asked to hide.
		return Not{Node: asSpelled(v.Node)}, nil
	case Term:
		if v.Field != FieldAny || v.Match != MatchToken {
			return n, nil
		}
		unknown := false
		for _, w := range strings.Fields(v.Value) {
			ok, err := s.exists(w)
			if err != nil {
				return nil, err
			}
			unknown = unknown || !ok
		}
		v.AsSpelled = !unknown || !s.forgive(v.Value)
		return v, nil
	default:
		return n, nil
	}
}

func (s speller) settleAll(ns []Node) ([]Node, error) {
	out := make([]Node, 0, len(ns))
	for _, n := range ns {
		m, err := s.settle(n)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func (s speller) exists(word string) (bool, error) {
	key := strings.ToLower(word)
	if known, ok := s.known[key]; ok {
		return known, nil
	}
	if len(s.known) >= maxLookedUp {
		return true, nil // not known, but not to be guessed at either
	}
	if err := s.ctx.Err(); err != nil {
		return false, err
	}
	res, err := s.b.Search(s.ctx, Query{Root: TermNode(FieldAny, word, MatchToken), Limit: 1})
	if err != nil {
		return false, err
	}
	s.known[key] = len(res.Hits) > 0
	return s.known[key], nil
}

// forgive reports whether value may keep its typo tolerance.
func (s speller) forgive(value string) bool {
	words := strings.Fields(strings.ToLower(value))
	added := map[string]bool{}
	for _, w := range words {
		if !s.forgiven[w] {
			added[w] = true
		}
	}
	if len(s.forgiven)+len(added) > maxForgiven {
		return false
	}
	for w := range added {
		s.forgiven[w] = true
	}
	return true
}

// asSpelled turns typo tolerance off for every word under n.
func asSpelled(n Node) Node {
	each := func(ns []Node) []Node {
		out := make([]Node, len(ns))
		for i, c := range ns {
			out[i] = asSpelled(c)
		}
		return out
	}
	switch v := n.(type) {
	case And:
		return And{Nodes: each(v.Nodes)}
	case Or:
		return Or{Nodes: each(v.Nodes)}
	case Not:
		return Not{Node: asSpelled(v.Node)}
	case Term:
		v.AsSpelled = true
		return v
	default:
		return n
	}
}

// typoPiece is the length of a piece: three letters, the shortest the index holds.
const typoPiece = 3

// typoPieces returns the sets of three-letter pieces that stand for a misspelled word.
// A text matches when it has every piece of at least one set. One wrong letter spoils
// up to three neighboring pieces, so each set leaves out one such run. Shorter words
// may leave out fewer, because two pieces have to be left to say anything. A word of
// fewer than five letters has no set: too many words are one letter away from it.
func typoPieces(word string) [][]string {
	r := []rune(strings.ToLower(word))
	n := len(r) - typoPiece + 1
	if n < 3 {
		return nil
	}
	spoiled := min(n-2, 3)
	pieces := make([]string, n)
	for i := range pieces {
		pieces[i] = string(r[i : i+typoPiece])
	}
	sets := make([][]string, 0, n-spoiled+1)
	for i := 0; i+spoiled <= n; i++ {
		set := make([]string, 0, n-spoiled)
		sets = append(sets, append(append(set, pieces[:i]...), pieces[i+spoiled:]...))
	}
	return sets
}

// typoSwaps returns the word with each pair of neighboring letters swapped.
func typoSwaps(word string) []string {
	r := []rune(strings.ToLower(word))
	if len(r) < 4 {
		return nil
	}
	var out []string
	for i := 0; i+1 < len(r); i++ {
		if r[i] == r[i+1] {
			continue
		}
		r[i], r[i+1] = r[i+1], r[i]
		out = append(out, string(r))
		r[i], r[i+1] = r[i+1], r[i]
	}
	return out
}

// maxTypoLetters bounds the clauses one word can turn into, which grow with the square
// of its length.
const maxTypoLetters = 24

// typoNode is the typo-tolerant clause for value, or nil when it has none. It reads
// subjects and names only. Every word of the value has to match.
func typoNode(value string) Node {
	var words []Node
	fields := strings.Fields(value)
	if len(fields) > maxForgiven {
		return nil
	}
	for _, w := range fields {
		if len(w) > maxTypoLetters {
			return nil
		}
		var ways []Node
		for _, set := range typoPieces(w) {
			all := make([]Node, len(set))
			for i, p := range set {
				all[i] = Term{Field: FieldFuzzy, Value: p, Match: MatchFuzzy, Boost: fuzzyBoost / float64(len(set))}
			}
			ways = append(ways, And{Nodes: all})
		}
		for _, s := range typoSwaps(w) {
			for _, f := range []Field{FieldSubject, FieldPeople} {
				ways = append(ways, Term{Field: f, Value: s, Match: MatchToken, Boost: fuzzyBoost})
			}
		}
		if len(ways) == 0 {
			return nil
		}
		words = append(words, Or{Nodes: ways})
	}
	switch len(words) {
	case 0:
		return nil
	case 1:
		return words[0]
	}
	return And{Nodes: words}
}
