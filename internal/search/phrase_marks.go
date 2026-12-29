// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"strings"
	"unicode/utf8"
)

// MARKING A PHRASE AS ONE THING. The engine marks the words of a phrase wherever they
// stand, and picks a part of the text with many of them, which need not hold the
// phrase. That reads as if the quotes had been ignored.

// phraseContext is how much text a snippet shows on each side of the phrase, in bytes.
const phraseContext = 70

// markPhrases replaces the subject and body snippets of h, for a query with phrases, by
// ones that show the phrase and mark it whole. h needs its text (Query.Text). A hit that
// has no phrase word for word keeps its snippets: the engine also accepts other endings
// of a word.
func markPhrases(root Node, h *Hit) {
	var phrases, others []Term
	for _, t := range collectTerms(root) {
		switch {
		case t.Match == MatchPhrase:
			phrases = append(phrases, t)
		case t.Match != MatchFuzzy:
			others = append(others, t)
		}
	}
	if len(phrases) == 0 {
		return
	}
	texts := map[Field]string{FieldSubject: h.Subject, FieldBody: h.Body}
	runs := map[Field][][2]int{}
	found := false
	for f, text := range texts {
		runs[f] = phraseRuns(text, f, phrases)
		found = found || len(runs[f]) > 0
	}
	if !found {
		return
	}
	var out []Snippet
	for _, s := range h.Snippets {
		if _, ours := texts[s.Field]; !ours {
			out = append(out, s)
		}
	}
	for _, f := range []Field{FieldSubject, FieldBody} {
		text, lo, hi := texts[f], 0, len(texts[f])
		if f == FieldBody && len(runs[f]) > 0 {
			lo, hi = window(text, runs[f][0])
		} else if f == FieldBody {
			// The other words, without the phrase, are not worth choosing a part for.
			continue
		}
		s := Snippet{Field: f, Text: text[lo:hi]}
		run := runs[f]
		for _, tok := range analyze(text) {
			for len(run) > 0 && run[0][1] <= tok.lo {
				run = run[1:]
			}
			r := [2]int{tok.lo, tok.hi}
			switch {
			case len(run) > 0 && tok.lo >= run[0][0]:
				if tok.lo != run[0][0] {
					continue // inside a phrase that is marked already
				}
				r = run[0]
			case !marksAny(others, f, tok.text):
				continue
			}
			if r[0] >= lo && r[1] <= hi {
				s.Ranges = append(s.Ranges, [2]int{r[0] - lo, r[1] - lo})
			}
		}
		if len(s.Ranges) > 0 {
			out = append(out, s)
		}
	}
	h.Snippets = out
}

func marksAny(terms []Term, f Field, tok string) bool {
	for _, t := range terms {
		if (t.Field == f || t.Field == FieldAny) && matchesToken(t, tok) {
			return true
		}
	}
	return false
}

// phraseRuns returns where the phrases stand in text, in order and without overlap.
func phraseRuns(text string, f Field, phrases []Term) [][2]int {
	have := analyze(text)
	var out [][2]int
	for i := 0; i < len(have); {
		n := 0
		for _, p := range phrases {
			if p.Field != f && p.Field != FieldAny {
				continue
			}
			if want := analyze(p.Value); len(want) > n && startsWith(have[i:], want) {
				n = len(want)
			}
		}
		if n == 0 {
			i++
			continue
		}
		out = append(out, [2]int{have[i].lo, have[i+n-1].hi})
		i += n
	}
	return out
}

func startsWith(have, want []memToken) bool {
	if len(want) > len(have) {
		return false
	}
	for i := range want {
		if have[i].text != want[i].text {
			return false
		}
	}
	return true
}

// window returns the part of text around r, cut at spaces where there are any.
func window(text string, r [2]int) (lo, hi int) {
	if lo = r[0] - phraseContext; lo <= 0 {
		lo = 0
	} else if i := strings.IndexAny(text[lo:r[0]], " \n\t"); i >= 0 {
		lo += i + 1
	}
	if hi = r[1] + phraseContext; hi >= len(text) {
		hi = len(text)
	} else if i := strings.LastIndexAny(text[r[1]:hi], " \n\t"); i >= 0 {
		hi = r[1] + i
	}
	for lo < r[0] && !utf8.RuneStart(text[lo]) {
		lo++
	}
	for hi > r[1] && hi < len(text) && !utf8.RuneStart(text[hi]) {
		hi--
	}
	return lo, hi
}
