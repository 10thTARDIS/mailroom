// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"
)

// comparing is a wordEmbedder that can also compare word by word: a text gets 1 when
// the query is in it.
type comparing struct {
	*wordEmbedder
	texts []string
	err   error
}

func (c *comparing) Words(_ context.Context, query string, texts []string) ([]float32, error) {
	c.texts = texts
	out := make([]float32, len(texts))
	for i, text := range texts {
		if strings.Contains(text, query) {
			out[i] = 1
		}
	}
	return out, c.err
}

func TestOrderByWords(t *testing.T) {
	f := newVectorFixture(t, words())
	_ = f.ix.Close()
	model := &comparing{wordEmbedder: words()}
	var err error
	if f.ix, err = NewIndexer(f.root, MemoryFactory, f.fs, f.fs, WithEmbedder(model)); err != nil {
		t.Fatal(err)
	}
	a, b, c := msg(t, 1, "One", "nothing"), msg(t, 2, "Two", "the leak https://x.example/leak"), msg(t, 3, "Three", "nothing")
	for _, m := range []Message{a, b, c} {
		f.fs.put(f.user, m, "created")
	}
	f.sync()
	svc := NewService(f.ix, nil)
	gone := ulid.ULID{9}
	found := []Similar{{a.ID, 0.9}, {gone, 0.8}, {b.ID, 0.5}, {c.ID, 0.1}}
	order := func() []ulid.ULID {
		t.Helper()
		got, err := svc.OrderByWords(t.Context(), f.user, "leak", found)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]ulid.ULID, len(got))
		for i, s := range got {
			ids[i] = s.ID
		}
		return ids
	}
	// 0.5 and half of 1 is more than 0.9; a message that is gone keeps its place.
	if got := order(); !slices.Equal(got, []ulid.ULID{b.ID, a.ID, gone, c.ID}) {
		t.Errorf("order: %v", got)
	}
	if found[0].ID != a.ID || found[2].Score != 0.5 {
		t.Error("it changed what it was given")
	}
	if want := []string{"One\nnothing", "", "Two\nthe leak", "Three\nnothing"}; !slices.Equal(model.texts, want) {
		t.Errorf("compared %q, want %q", model.texts, want)
	}
	model.err = errors.New("no")
	if _, err := svc.OrderByWords(t.Context(), f.user, "leak", found); !errors.Is(err, model.err) {
		t.Errorf("a failure: %v", err)
	}
	// A model that can't compare words leaves the order as it is.
	f.open(words())
	svc = NewService(f.ix, nil)
	if got := order(); !slices.Equal(got, []ulid.ULID{a.ID, gone, b.ID, c.ID}) {
		t.Errorf("without words: %v", got)
	}
}
