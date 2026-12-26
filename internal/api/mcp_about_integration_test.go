// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"strings"
	"testing"

	"mailroom/internal/search"
)

// search_mail's about: refused while search by meaning is off and for a key that may
// not search, and otherwise closest first, with what was found by meaning marked.
func TestMCPSearchByMeaning(t *testing.T) {
	h := newAgentHarness(t)
	a, _ := seedTwo(t, h.super)
	raw := func(subject string) string {
		id := seedRawMessage(t, h.composeHarness, a, []byte("From: Bo <bo@example.com>\r\nTo: me@example.com\r\nSubject: "+subject+
			"\r\nMessage-ID: <"+strings.ReplaceAll(subject, " ", ".")+"@example.com>\r\nContent-Type: text/plain\r\n\r\n"+subject+"\r\n")).String()
		if _, err := h.super.Exec(context.Background(), `UPDATE app.messages SET subject = $2, snippet = '' WHERE id = $1`, id, subject); err != nil {
			t.Fatal(err)
		}
		return id
	}
	near, far := raw("zzz yyy zzz"), raw("aaa bbb aaa")
	ix, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(h.store), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	h.api.SetSearch(search.NewService(ix, search.NewStoreResolver(h.store)))
	srv := h.mcpServer(t, a.UserID)
	key := func(scopes ...string) string {
		token, _ := h.newKey(t, a.UserID, map[string]any{"name": strings.Join(scopes, " "), "scopes": scopes})
		return token
	}
	full, noSearch := mcpConnect(t, srv, key("mail:read", "search:read")), mcpConnect(t, srv, key("mail:read"))
	// A quote in it must not end the text, or the rest would be read as a filter.
	ask := map[string]any{"about": `zy" from:nobody@example.com "zy`, "limit": 50}

	if res := mcpCall(t, full, "search_mail", ask); !res.IsError || toolErrType(res) != errUnsupportedFilter {
		t.Errorf("off: %+v", res)
	}

	on, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(h.store), nil, search.WithEmbedder(letterCounts{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = on.Close() })
	h.api.SetSearch(search.NewService(on, search.NewStoreResolver(h.store)))
	if _, err := on.Reindex(context.Background(), a.UserID); err != nil {
		t.Fatal(err)
	}
	if res := mcpCall(t, noSearch, "search_mail", ask); !res.IsError || toolErrType(res) != errForbidden {
		t.Errorf("without search:read: %+v", res)
	}
	if res := mcpCall(t, noSearch, "search_mail", map[string]any{}); res.IsError {
		t.Errorf("control: without search:read and about: %s", res.Text)
	}
	at := map[string]int{}
	for i, m := range asArr(mustOK(t, "search_mail", mcpCall(t, full, "search_mail", ask))["messages"]) {
		at[asObj(m)["id"].(string)] = i + 1
		if asObj(m)["foundByMeaning"] != true {
			t.Errorf("not marked: %v", m)
		}
	}
	// The far one is the newer, so the order isn't by date.
	if at[near] == 0 || at[far] == 0 || at[near] > at[far] {
		t.Errorf("order: near %d, far %d of %d", at[near], at[far], len(at))
	}
}
