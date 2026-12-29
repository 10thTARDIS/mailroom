// SPDX-License-Identifier: AGPL-3.0-only

//go:build tantivy && cgo

package tantivy_test

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/search"
)

// EVERY WORD COUNTS. The typo-tolerance field holds 3- and 4-letter pieces of each
// subject and name. When one shared piece was enough, "invoice" matched every subject
// with "ice" in it, so a search for several words found mail with only one of them.
// The other tests did not see it: their few messages share no pieces.
func TestTantivyEveryWordCounts(t *testing.T) {
	b := open(t)
	subjects := map[string]string{
		"both":        "Invoice for the garden fence",
		"apart":       "The fence we want", // "garden" and "invoice" are in the text
		"fenceOnly":   "Fence paint, best price of the week",
		"gardenOnly":  "Garden notice: office closed",
		"pieces":      "Offence taken: a hardened voice",
		"invoiceOnly": "Invoice 42",
		"order":       "The fence of the garden",
	}
	ids, keys := map[string]ulid.ULID{}, map[ulid.ULID]string{}
	var docs []search.Document
	ms := int64(1)
	for k, s := range subjects {
		d := search.Document{ID: mkID(ms, k), Subject: s, From: search.Address{Name: "Example Shop", Address: "shop@example.com"},
			Body: "Hello", ReceivedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		if k == "apart" {
			d.Body = "The invoice is attached. It is about the garden."
		}
		ids[k], keys[d.ID] = d.ID, k
		docs = append(docs, d)
		ms++
	}
	if err := b.Upsert(context.Background(), docs); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]string{
		"invoice garden fence":   {"both", "apart"},
		"garden fence":           {"both", "apart", "order"},
		`"garden fence"`:         {"both"},
		"“garden fence”":         {"both"},
		"„garden fence“":         {"both"},
		`"fence garden"`:         nil,
		`invoice "garden fence"`: {"both"},
		"invocie garden":         {"both"}, // a typo is forgiven in the subject only
		"xylophone fence":        nil,
	} {
		// What the service does before it asks the engine.
		settled, err := search.SettleSpelling(context.Background(), b, search.Parse(q, search.ParseOptions{}))
		if err != nil {
			t.Fatal(err)
		}
		res, err := b.Search(context.Background(), settled)
		if err != nil {
			t.Fatal(err)
		}
		got := map[ulid.ULID]bool{}
		for _, h := range res.Hits {
			got[h.ID] = true
		}
		ok := len(got) == len(want)
		for _, k := range want {
			ok = ok && got[ids[k]]
		}
		if !ok {
			var names []string
			for id := range got {
				names = append(names, keys[id])
			}
			t.Errorf("%s found %v, want %v", q, names, want)
		}
	}
}
