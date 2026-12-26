// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package tantivy_test

import (
	"context"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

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
