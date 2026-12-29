// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package tantivy_test

import (
	"context"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
	"mailroom/internal/search"
	"mailroom/internal/search/tantivy"
)

// letters is a model for tests: a text's vector is how often it has each letter.
type letters struct{}

func (letters) ModelID() string { return "letters" }
func (letters) Dims() int       { return 26 }
func (letters) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = make([]float32, 26)
		for _, r := range strings.ToLower(text) {
			if r >= 'a' && r <= 'z' {
				out[i][r-'a']++
			}
		}
	}
	return out, nil
}

// The vectors live in the engine's own directory. They have to survive its commits
// and clean-ups, the swap after a rebuild, and a restart.
func TestVectorsBesideTheEngine(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := &streamSource{user: ulid.Make()}
	open := func() *search.Indexer {
		ix, err := search.NewIndexer(root, tantivy.Open, src, nil, search.WithEmbedder(letters{}))
		if err != nil {
			t.Fatal(err)
		}
		return ix
	}
	ix := open()
	check := func(step string, n int) {
		t.Helper()
		if _, err := ix.Sync(ctx, src.user); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		st, err := ix.Stats(ctx, src.user)
		if err != nil || st.Embedded != n || st.Documents != uint64(n) || st.Lag != 0 {
			t.Errorf("%s: %+v, %v, want %d messages", step, st, err, n)
		}
		r, err := ix.Rank(ctx, src.user, "zzz")
		if err != nil {
			t.Fatalf("%s: by meaning: %v", step, err)
		}
		if got := r.Next(1); len(got) != 1 || got[0].ID != src.msgs[1].ID {
			t.Errorf("%s: by meaning %v", step, got)
		}
		res, err := ix.Search(ctx, src.user, search.Parse("pizza", search.ParseOptions{}))
		if err != nil || len(res.Hits) != 1 || res.Hits[0].ID != src.msgs[1].ID {
			t.Errorf("%s: by words %d, %v", step, len(res.Hits), err)
		}
	}
	src.add("garden roses")
	src.add("pizza")
	check("the first index", 2)
	for range 12 { // enough commits for the engine to join its files
		src.add("nothing much")
		if _, err := ix.Sync(ctx, src.user); err != nil {
			t.Fatal(err)
		}
	}
	check("new mail", 14)
	if err := ix.Close(); err != nil {
		t.Fatal(err)
	}
	ix = open()
	t.Cleanup(func() { _ = ix.Close() })
	check("a restart", 14)
	if p, err := ix.Reindex(ctx, src.user); err != nil || !p.Rebuilt {
		t.Fatalf("%+v, %v", p, err)
	}
	src.add("one more")
	check("a rebuild", 15)
}

// Query.Text gives back what was indexed, and only when it is asked for.
func TestTantivyHitCarriesText(t *testing.T) {
	ctx := context.Background()
	b, err := tantivy.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	d := search.Document{ID: ulid.Make(), Subject: `A "quoted" subject`, Body: "first line\nsecond ü 🙂", About: "not for the index"}
	empty := search.Document{ID: ulid.Make()}
	if err := b.Upsert(ctx, []search.Document{d, empty}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []bool{true, false} {
		res, err := b.Search(ctx, search.Query{Root: search.Or{Nodes: []search.Node{search.IDTerm(search.FieldID, d.ID), search.IDTerm(search.FieldID, empty.ID)}}, Text: text})
		if err != nil || len(res.Hits) != 2 {
			t.Fatalf("%d hits, %v", len(res.Hits), err)
		}
		for _, h := range res.Hits {
			want := search.Document{}
			if text && h.ID == d.ID {
				want = d
			}
			if h.Subject != want.Subject || h.Body != want.Body {
				t.Errorf("text %v: %q, %q", text, h.Subject, h.Body)
			}
		}
	}
}

// BenchmarkOrderByWords is what the second step of a search by meaning costs: a hundred
// long messages.
func BenchmarkOrderByWords(b *testing.B) {
	model, err := embed.Load(os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR"))
	if err != nil {
		b.Skip(err)
	}
	ctx := context.Background()
	src := &streamSource{user: ulid.Make()}
	ix, err := search.NewIndexer(b.TempDir(), tantivy.Open, src, nil, search.WithEmbedder(model))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = ix.Close() })
	r := rand.New(rand.NewPCG(1, 1)) //nolint:gosec // the same text each time
	known := make([]string, 30000)   // most mail uses the same words again and again
	for i := range known {
		w := make([]byte, 3+r.IntN(6))
		for j := range w {
			w[j] = byte('a' + r.IntN(26))
		}
		known[i] = string(w)
	}
	zipf := rand.NewZipf(r, 1.1, 4, uint64(len(known)-1))
	for range 120 {
		var text strings.Builder
		for text.Len() < 16000 {
			text.WriteString(known[zipf.Uint64()] + " ")
		}
		src.add(text.String())
	}
	if _, err := ix.Sync(ctx, src.user); err != nil {
		b.Fatal(err)
	}
	svc := search.NewService(ix, nil)
	ranking, err := svc.RankByMeaning(ctx, src.user, "money I lent to family")
	if err != nil {
		b.Fatal(err)
	}
	found := ranking.Next(search.MaxByMeaning)
	for b.Loop() {
		if _, err := svc.OrderByWords(ctx, src.user, "money I lent to family", found); err != nil {
			b.Fatal(err)
		}
	}
}
