// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// The pieces have to survive the slips people make, and say more than one piece does.
func TestTypoPiecesSurviveOneSlip(t *testing.T) {
	matches := func(typed, text string) bool {
		for _, set := range typoPieces(typed) {
			if !slices.ContainsFunc(set, func(p string) bool { return !strings.Contains(text, p) }) {
				return true
			}
		}
		return false
	}
	for typed, text := range map[string]string{
		"invoce":      "invoice",     // a letter missing
		"invoiice":    "invoice",     // one too many
		"reservetion": "reservation", // a wrong one
		"gardem":      "garden",
	} {
		if !matches(typed, text) {
			t.Errorf("%q does not find %q", typed, text)
		}
	}
	for typed, text := range map[string]string{
		"invoice":     "best price of the week",
		"garden":      "a guardian angel",
		"reservation": "your conversation",
	} {
		if matches(typed, text) {
			t.Errorf("%q finds %q", typed, text)
		}
	}
	for _, w := range []string{"", "a", "the", "tomo"} {
		if got := typoPieces(w); got != nil {
			t.Errorf("%q is too short to be guessed at: %v", w, got)
		}
	}
	for _, w := range []string{"plans", "garden", "invoice", "quarterly"} {
		for _, set := range typoPieces(w) {
			if len(set) < 2 {
				t.Errorf("%q can match on %v alone", w, set)
			}
		}
	}
	if !slices.Contains(typoSwaps("recieve"), "receive") {
		t.Error("swapped letters are not looked up")
	}
}

func typoService(t *testing.T) (*Service, ulid.ULID, map[string]ulid.ULID) {
	t.Helper()
	user, fs, ids := testUser(t), newFakeStore(), map[string]ulid.ULID{}
	for i, m := range [][2]string{
		{"Garden fence", "We could paint the fence of the garden first. Then we talk about how the garden fence was built, and by whom, because the neighbors asked."},
		{"Hardened fence posts", "Hello"},
		{"Quarterly report", "The garden is lovely."},
	} {
		d := msg(t, int64(i+1), m[0], m[1])
		d.ReceivedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		fs.put(user, d, "created")
		ids[m[0]] = d.ID
	}
	ix, _ := newTestIndexer(t, fs, nil)
	if _, err := ix.Sync(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	return NewService(ix, &fakeResolver{}), user, ids
}

// A word that some message has is not misspelled, so it matches only as it is.
func TestOnlyAnUnknownWordIsForgiven(t *testing.T) {
	svc, user, ids := typoService(t)
	for q, want := range map[string][]string{
		"garden fence":  {"Garden fence"}, // not "Hardened fence posts"
		"gardne fence":  {"Garden fence"},
		"quartely":      {"Quarterly report"},
		"fence -gardne": {"Garden fence", "Hardened fence posts"}, // nothing is hidden on a guess
	} {
		res, err := svc.Search(context.Background(), user, q, SearchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		ok := len(res.Hits) == len(want)
		for _, w := range want {
			ok = ok && slices.ContainsFunc(res.Hits, func(h Hit) bool { return h.ID == ids[w] })
		}
		if !ok {
			t.Errorf("%q found %d, want %v", q, len(res.Hits), want)
		}
	}
}

func TestAPhraseIsMarkedWhole(t *testing.T) {
	svc, user, ids := typoService(t)
	id := ids["Garden fence"]
	for q, want := range map[string]map[Field]string{
		`"garden fence" neighbors`: {
			FieldSubject: "<mark>Garden fence</mark>",
			FieldBody:    "<mark>garden fence</mark> was built, and by whom, because the <mark>neighbors</mark> asked.",
		},
		`"paint the fence"`: {FieldBody: "We could <mark>paint the fence</mark> of the garden"},
	} {
		got, err := svc.Snippets(context.Background(), user, q, []ulid.ULID{id}, SearchOptions{})
		if err != nil {
			t.Fatal(err)
		}
		marked := map[Field]string{}
		for _, s := range got[id] {
			marked[s.Field] = s.Mark()
		}
		for _, f := range []Field{FieldSubject, FieldBody} {
			if !strings.Contains(marked[f], want[f]) || (want[f] == "") != (marked[f] == "") {
				t.Errorf("%s %s: %q, want %q", q, f, marked[f], want[f])
			}
			if strings.Contains(strings.ToLower(marked[f]), "<mark>garden</mark>") {
				t.Errorf("%s %s marks a word of the phrase alone: %q", q, f, marked[f])
			}
		}
	}
}

// countingBackend counts the searches that reach the engine.
type countingBackend struct {
	SearchBackend
	n int
}

func (c *countingBackend) Search(ctx context.Context, q Query) (Result, error) {
	c.n++
	return c.SearchBackend.Search(ctx, q)
}

// A pasted page must not turn into thousands of lookups and clauses.
func TestALongSearchStaysBounded(t *testing.T) {
	words := make([]string, 400)
	for i := range words {
		words[i] = "unheardof" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	b := &countingBackend{SearchBackend: NewMemoryBackend()}
	for name, q := range map[string]Query{
		"typed":         Parse(strings.Join(words, " "), ParseOptions{}),
		"one word":      Parse(strings.Repeat("unheardof ", 400), ParseOptions{}),
		"one condition": {Root: TermNode(FieldAny, strings.Join(words, " "), MatchToken), Fuzzy: true},
	} {
		b.n = 0
		got, err := SettleSpelling(context.Background(), b, q)
		if err != nil {
			t.Fatal(err)
		}
		pieces := 0
		for _, c := range collectTerms(Expand(got)) {
			if c.Match == MatchFuzzy {
				pieces++
			}
		}
		if b.n > maxLookedUp || pieces > maxForgiven*maxTypoLetters*maxTypoLetters {
			t.Errorf("%s: %d lookups and %d pieces", name, b.n, pieces)
		}
		if name != "one condition" && pieces == 0 {
			t.Error("the first unknown words keep their typo tolerance")
		}
	}
}
