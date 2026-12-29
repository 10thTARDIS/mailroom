// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package tantivy_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mailroom/internal/search"
)

// A search by contact group asks the engine for every address of the group at once
// (#523). The largest one allowed still finds the right mail, and quickly.
func TestTantivyTakesTheLargestGroup(t *testing.T) {
	b, docs := corpus(t)
	or := search.Or{}
	for i := range search.MaxGroupAddresses {
		or.Nodes = append(or.Nodes, search.ExactTerm(search.FieldFrom, fmt.Sprintf("p%d@example.net", i)))
	}
	find := func() int {
		t.Helper()
		began := time.Now()
		res, err := b.Search(context.Background(), search.Query{Root: or})
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("a search for %d addresses took %v", len(or.Nodes), took)
		}
		return len(res.Hits)
	}
	if n := find(); n != 0 {
		t.Fatalf("found %d messages from people who wrote none", n)
	}
	or.Nodes[len(or.Nodes)-1] = search.ExactTerm(search.FieldFrom, docs["invoice"].From.Address)
	if n := find(); n != 1 {
		t.Errorf("the last address of the group found %d messages, want 1", n)
	}
}
