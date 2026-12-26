// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"container/heap"
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"
)

// About asks for messages by meaning: `about:"money I lent to family"` (ADR-067).
//
// No backend can answer it. It is taken out of the tree (SplitAbout) by a caller that
// combines the three lists of ADR-067 §5: messages with all the words, then the
// closest in meaning, then those with nearly the words. It stands only beside other
// clauses, never inside OR or NOT: every message is about everything to some degree,
// so "not about X" has no edge.
type About struct{ Text string }

func (About) node() {}

// MaxByMeaning is how many messages one search finds by meaning.
const MaxByMeaning = 100

// ErrAbout is returned for a query with an About that is run against the index alone.
var ErrAbout = errors.New("search: about: can only be answered by a mail query")

var (
	errAboutPlace = &SyntaxError{Operator: AboutOperator, Reason: "it can't be used with OR or with a minus sign"}
	errAboutTwice = &SyntaxError{Operator: AboutOperator, Reason: "it can be used once in a search"}
)

// ContainsAbout reports whether there is an About anywhere in the tree.
func ContainsAbout(n Node) bool {
	switch v := n.(type) {
	case About:
		return true
	case And:
		for _, c := range v.Nodes {
			if ContainsAbout(c) {
				return true
			}
		}
	case Or:
		for _, c := range v.Nodes {
			if ContainsAbout(c) {
				return true
			}
		}
	case Not:
		return ContainsAbout(v.Node)
	}
	return false
}

// checkAbout reports an About in a place where it has no meaning.
func checkAbout(root Node) *SyntaxError {
	if !ContainsAbout(root) {
		return nil
	}
	n := 0
	for _, c := range flattenAnd(root) {
		if _, ok := c.(About); ok {
			n++
		} else if ContainsAbout(c) {
			return errAboutPlace
		}
	}
	if n > 1 {
		return errAboutTwice
	}
	return nil
}

// SplitAbout takes the About out of a tree: its text, and the clauses beside it. A
// tree without one comes back as it is.
func SplitAbout(root Node) (text string, rest Node) {
	if !ContainsAbout(root) {
		return "", root
	}
	var others []Node
	for _, c := range flattenAnd(root) {
		if a, ok := c.(About); ok && text == "" {
			text = a.Text
			continue
		}
		others = append(others, c)
	}
	if rest = andOf(others); rest == nil {
		rest = All{}
	}
	return text, rest
}

// AboutWords is the search for messages that have the words of an About, each
// anywhere in the message, as when they are typed without it.
func AboutWords(text string) Node {
	var words []Node
	for _, w := range strings.Fields(text) {
		if strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0 {
			words = append(words, TermNode(FieldAny, w, MatchToken))
		}
	}
	if len(words) == 0 {
		return None{} // no words, so no message has them
	}
	return andOf(words)
}

// Ranking is a user's messages by how close they are in meaning to a text. It is a
// copy: the index can change while it is read.
type Ranking struct{ rest closest }

// Next returns the next n messages, closest first; fewer at the end.
func (r *Ranking) Next(n int) []Similar {
	n = min(n, len(r.rest))
	out := make([]Similar, n)
	for i := range out {
		out[i] = heap.Pop(&r.rest).(Similar)
	}
	return out
}

// Keep leaves only the messages in a set.
func (r *Ranking) Keep(ids map[ulid.ULID]bool) {
	kept := r.rest[:0]
	for _, s := range r.rest {
		if ids[s.ID] {
			kept = append(kept, s)
		}
	}
	r.rest = kept
	heap.Init(&r.rest)
}

// Among returns which of some messages a query finds. It is how a filter that matches
// a lot of mail is applied to the closest messages: listing all it matches would be
// slow, and stop at MaxLimit.
func (s *Service) Among(ctx context.Context, userID ulid.ULID, q Query, ids []ulid.ULID) (map[ulid.ULID]bool, error) {
	out := make(map[ulid.ULID]bool, len(ids))
	const chunk = 1000
	for len(ids) > 0 {
		n := min(chunk, len(ids))
		nodes := make([]Node, n)
		for i, id := range ids[:n] {
			nodes[i] = IDTerm(FieldID, id)
		}
		ids = ids[n:]
		part := Query{Root: And{Nodes: []Node{q.Root, Or{Nodes: nodes}}}, Fuzzy: q.Fuzzy, Limit: n}
		res, err := s.Run(ctx, userID, part)
		if err != nil {
			return nil, err
		}
		for _, h := range res.Hits {
			out[h.ID] = true
		}
	}
	return out, nil
}

// FindsByMeaning reports whether About can be answered at all: the feature is on and
// its model loaded.
func (s *Service) FindsByMeaning() bool { return s != nil && s.ix.embedder != nil }

// RankByMeaning compares all of the user's messages with a text.
func (s *Service) RankByMeaning(ctx context.Context, userID ulid.ULID, text string) (*Ranking, error) {
	start := time.Now()
	r, err := s.ix.Rank(ctx, userID, text)
	if s.timing != nil {
		s.timing(TimingMeaning, time.Since(start))
	}
	return r, err
}
