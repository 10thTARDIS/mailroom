// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"container/heap"
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
)

// About asks for messages by meaning: `about:"money I lent to family"` (ADR-067).
//
// No backend can answer it. It is taken out of the tree (SplitAbout) by a caller that
// combines the three lists of ADR-067 §5: messages with all the words, then the
// closest in meaning, then those with nearly the words. It stands only beside other
// clauses, never inside OR or NOT: every message is about everything to some degree,
// so "not about X" has no edge.
//
// `like:<message id>` asks for the messages closest to one the user has (#629). It is
// the same question with a message in place of the words, so it is an About as well.
type About struct {
	Text string
	// Like is the message to compare with, when there is no Text.
	Like ulid.ULID
}

// Asked reports whether there is anything to find by meaning.
func (a About) Asked() bool { return a.Text != "" || a.Like != ulid.ULID{} }

func (About) node() {}

// MaxByMeaning is how many messages one search finds by meaning.
const MaxByMeaning = 100

// ErrAbout is returned for a query with an About that is run against the index alone.
var ErrAbout = errors.New("search: about: can only be answered by a mail query")

var (
	errAboutPlace = &SyntaxError{Operator: AboutOperator, Reason: "it can't be used with OR or with a minus sign"}
	errAboutTwice = &SyntaxError{Operator: AboutOperator, Reason: "it can be used once in a search"}
	errLikePlace  = &SyntaxError{Operator: LikeOperator, Reason: errAboutPlace.Reason}
	errLikeTwice  = &SyntaxError{Operator: LikeOperator, Reason: "it can be used once in a search, and not with about:"}
	errLikeID     = &SyntaxError{Operator: LikeOperator, Reason: "it needs the id of a message"}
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

func containsLike(n Node) bool {
	switch v := n.(type) {
	case About:
		return v.Text == ""
	case And:
		return slices.ContainsFunc(v.Nodes, containsLike)
	case Or:
		return slices.ContainsFunc(v.Nodes, containsLike)
	case Not:
		return containsLike(v.Node)
	}
	return false
}

// checkAbout reports an About in a place where it has no meaning.
func checkAbout(root Node) *SyntaxError {
	if !ContainsAbout(root) {
		return nil
	}
	n := 0
	place, twice := errAboutPlace, errAboutTwice
	if containsLike(root) {
		place, twice = errLikePlace, errLikeTwice
	}
	for _, c := range flattenAnd(root) {
		if _, ok := c.(About); ok {
			n++
		} else if ContainsAbout(c) {
			return place
		}
	}
	if n > 1 {
		return twice
	}
	return nil
}

// SplitAbout takes the About out of a tree, and returns it and the clauses beside it. A
// tree without one comes back as it is.
func SplitAbout(root Node) (about About, rest Node) {
	if !ContainsAbout(root) {
		return About{}, root
	}
	var others []Node
	for _, c := range flattenAnd(root) {
		if a, ok := c.(About); ok && !about.Asked() {
			about = a
			continue
		}
		others = append(others, c)
	}
	if rest = andOf(others); rest == nil {
		rest = All{}
	}
	return about, rest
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
type Ranking struct {
	rest closest
	of   int
}

// Of is how many messages were compared.
func (r *Ranking) Of() int { return r.of }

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

// RankLike compares all of the user's messages with one of them.
func (s *Service) RankLike(ctx context.Context, userID, id ulid.ULID) (*Ranking, error) {
	start := time.Now()
	r, err := s.ix.RankLike(ctx, userID, id)
	if s.timing != nil {
		s.timing(TimingMeaning, time.Since(start))
	}
	return r, err
}

// How the closest messages are put in order (ADR-067 §5).
const (
	// wordShare is what comparing word by word counts for beside the vectors.
	wordShare = 0.5
	// wordChars is how much of a message is compared that way: as much as has vectors.
	wordChars = pieceChars * maxPieces
)

// OrderByWords puts messages that are close in meaning in a better order, by comparing
// their words with those of the text as well. It is slower than RankByMeaning and
// reads the messages' text from the index, so it is for the few that will be shown.
func (s *Service) OrderByWords(ctx context.Context, userID ulid.ULID, text string, found []Similar) ([]Similar, error) {
	words, ok := s.ix.embedder.(embed.WordComparer)
	if !ok || len(found) < 2 {
		return found, nil
	}
	start := time.Now()
	nodes := make([]Node, len(found))
	at := make(map[ulid.ULID]int, len(found))
	for i, f := range found {
		nodes[i], at[f.ID] = IDTerm(FieldID, f.ID), i
	}
	res, err := s.Run(ctx, userID, Query{Root: Or{Nodes: nodes}, Limit: len(found), Text: true})
	if err != nil {
		return nil, err
	}
	// A message that was deleted since has no text, and keeps the place it had without.
	texts := make([]string, len(found))
	for _, h := range res.Hits {
		if i, ok := at[h.ID]; ok {
			// Four times as much, because of the links that are taken out.
			texts[i] = clipRunes(h.Subject+"\n"+cleanAbout(clipUTF8(h.Body, 4*wordChars)), wordChars)
		}
	}
	scores, err := words.Words(ctx, text, texts)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(found)
	for i := range out {
		out[i].Score += wordShare * scores[i]
	}
	sort.Stable(closest(out))
	if s.timing != nil {
		s.timing(TimingMeaningWords, time.Since(start))
	}
	return out, nil
}
