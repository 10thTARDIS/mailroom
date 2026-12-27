// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mime"
	"mailroom/internal/search"
)

// corpusDigest pins the corpus. A recorded baseline is only comparable with
// another over the same bytes, so a change here means measuring again.
const corpusDigest = "562a4d9f27985b8e16afce3ab94b36b32d2107bad773d8bbc4f2e7998c6db306"

func TestCorpusIsPinned(t *testing.T) {
	a, b := NewCorpus(), NewCorpus()
	if a.Digest() != b.Digest() {
		t.Fatal("two builds of the corpus differ: it is not deterministic")
	}
	if got := a.Digest(); got != corpusDigest {
		t.Errorf("corpus digest = %s, want %s\nIf the change is intended, measure the baselines again and update both.", got, corpusDigest)
	}
	per := map[Class]int{}
	for _, q := range a.Queries {
		per[q.Class]++
	}
	t.Logf("%d messages; queries: %v", len(a.Messages), per)
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// stem strips English endings, repeatedly. It is cruder than the engine's
// stemmer on purpose: joining too many forms makes the about test stricter.
func stem(w string) string {
	for again := true; again; {
		again = false
		for _, end := range []string{"ations", "ation", "ments", "ment", "ings", "ing", "ers", "er", "ors", "or", "ed", "es", "ly", "al", "s", "e", "y", "i"} {
			if s, ok := strings.CutSuffix(w, end); ok && len(s) >= 3 {
				w, again = s, true
				break
			}
		}
	}
	if n := len(w); n > 3 && w[n-1] == w[n-2] { // planning -> plann -> plan
		w = w[:n-1]
	}
	return w
}

// sameWord reports whether two words are forms of one word, or one is a
// compound that starts with the other ("book", "bookings").
func sameWord(a, b string) bool {
	if a == b || stem(a) == stem(b) {
		return true
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	return len(short) >= 4 && strings.HasPrefix(long, short)
}

func TestSameWord(t *testing.T) {
	for _, p := range [][2]string{{"repair", "repaired"}, {"taxes", "tax"}, {"plans", "planning"}, {"delivery", "delivered"}, {"book", "bookings"}, {"cost", "costs"}} {
		if !sameWord(p[0], p[1]) {
			t.Errorf("%q and %q are forms of one word", p[0], p[1])
		}
	}
	for _, p := range [][2]string{{"car", "card"}, {"house", "home"}, {"dental", "dentist"}, {"pet", "petrol"}} {
		if sameWord(p[0], p[1]) {
			t.Errorf("%q and %q are different words", p[0], p[1])
		}
	}
}

// text is everything of a message that search reads.
func text(t *testing.T, m Message) string {
	t.Helper()
	p, err := mime.ParseBytes(m.Raw)
	if err != nil {
		t.Fatal(err)
	}
	s := p.Header.Subject() + " " + p.Text + " " + p.HTML
	for _, a := range slices.Concat(p.Header.From(), p.Header.To()) {
		s += " " + a.Name + " " + a.Address
	}
	return s
}

// describe names a message in a failure.
func describe(c Corpus, id ulid.ULID) string {
	for _, m := range c.Messages {
		if m.ID == id {
			if m.ref != "" {
				return m.ref
			}
			_, after, _ := strings.Cut(string(m.Raw), "Subject: ")
			subject, _, _ := strings.Cut(after, "\r\n")
			return fmt.Sprintf("%q", subject)
		}
	}
	return id.String()
}

// shared returns the words of q that are, in any form, in the message.
func shared(q string, body []string) []string {
	var out []string
	for _, w := range words(q) {
		if i := slices.IndexFunc(body, func(b string) bool { return sameWord(w, b) }); i >= 0 {
			out = append(out, w+"~"+body[i])
		}
	}
	return out
}

func bodies(t *testing.T, c Corpus) map[ulid.ULID][]string {
	t.Helper()
	out := map[ulid.ULID][]string{}
	for _, m := range c.Messages {
		w := words(text(t, m))
		slices.Sort(w)
		out[m.ID] = slices.Compact(w)
	}
	return out
}

func TestAboutQueriesShareNoWordWithTheirAnswers(t *testing.T) {
	c := NewCorpus()
	in := bodies(t, c)
	checked := 0
	for _, q := range c.Queries {
		if q.Class != ClassAbout {
			continue
		}
		for id := range q.Judged {
			checked++
			if s := shared(q.Text, in[id]); len(s) > 0 {
				t.Errorf("%s: %q shares %v with %s", q.Cluster, q.Text, s, describe(c, id))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no about query was checked")
	}
}

func TestMixedQueriesAreMixed(t *testing.T) {
	c := NewCorpus()
	in := bodies(t, c)
	for _, q := range c.Queries {
		if q.Class != ClassMixed {
			continue
		}
		found := map[string]bool{}
		for id := range q.Judged {
			for _, s := range shared(q.Text, in[id]) {
				w, _, _ := strings.Cut(s, "~")
				found[w] = true
			}
		}
		if n := len(words(q.Text)); len(found) == 0 || len(found) == n {
			t.Errorf("%s: %q has %d of its %d words in the answers, want some and not all", q.Cluster, q.Text, len(found), n)
		}
	}
}

// checkExact is shared with the lane that runs it on the shipped engine, whose
// stemming can match more than the memory backend does.
func checkExact(t *testing.T, open search.BackendFactory) {
	t.Helper()
	c := NewCorpus()
	x, err := NewIndex(context.Background(), t.TempDir(), open, c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = x.Close() }()
	for _, q := range c.Queries {
		if q.Class != ClassExact {
			continue
		}
		got, err := x.search(context.Background(), q.Text, search.SearchOptions{Limit: len(c.Messages), NoFuzzy: true})
		if err != nil {
			t.Fatalf("%q: %v", q.Text, err)
		}
		for _, id := range got {
			if q.Judged[id] == 0 {
				t.Errorf("%s: %q also matches %s", q.Cluster, q.Text, describe(c, id))
			}
		}
		for id := range q.Judged {
			if !slices.Contains(got, id) {
				t.Errorf("%s: %q does not match %s", q.Cluster, q.Text, describe(c, id))
			}
		}
	}
}

func TestExactQueriesMatchExactlyTheirAnswers(t *testing.T) {
	t.Parallel()
	checkExact(t, search.MemoryFactory)
}
