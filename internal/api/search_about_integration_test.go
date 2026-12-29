// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/search"
	"mailroom/internal/store"
)

// letterCounts is a model for tests: texts are close when they use the same letters.
type letterCounts struct{}

func (letterCounts) ModelID() string { return "letters" }
func (letterCounts) Dims() int       { return 26 }
func (letterCounts) Embed(_ context.Context, texts []string) ([][]float32, error) {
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

// Words says which part of the query's words a text has.
func (letterCounts) Words(_ context.Context, query string, texts []string) ([]float32, error) {
	out := make([]float32, len(texts))
	words := strings.Fields(strings.ToLower(query))
	for i, text := range texts {
		for _, w := range words {
			if strings.Contains(strings.ToLower(text), w) {
				out[i] += 1 / float32(len(words))
			}
		}
	}
	return out, nil
}

// withMeaning gives the fixture's index vectors.
func (x *opsFixture) withMeaning(t *testing.T) {
	t.Helper()
	ix, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(x.h.store), nil, search.WithEmbedder(letterCounts{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	x.ix = ix
	x.h.api.SetSearch(search.NewService(ix, search.NewStoreResolver(x.h.store)))
	for _, u := range []ulid.ULID{x.a.UserID, x.b.UserID} {
		if _, err := ix.Reindex(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
}

type aboutResult struct {
	opsResult
	FoundByMeaning    []string `json:"foundByMeaning"`
	ComparedByMeaning int      `json:"comparedByMeaning"`
}

func (x *opsFixture) about(t *testing.T, user ulid.ULID, args map[string]any) aboutResult {
	t.Helper()
	raw, mErr := x.h.api.methods["Email/query"](context.Background(), user, mustJSON(t, args))
	if mErr != nil {
		t.Fatalf("Email/query %v: %+v", args, mErr)
	}
	var out aboutResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

var byRank = []map[string]any{{"property": "relevance"}}

// Everything is about everything to some degree, so beside any other clause about:
// must find exactly what that clause finds: no more (a filter that is skipped) and no
// less (a filter that comes after the list was cut).
func TestAboutKeepsEveryFilter(t *testing.T) {
	x := newOpsFixture(t)
	for name, set := range map[string]string{
		"inX1":  "is_answered = true, is_flagged = true",
		"plain": "is_draft = true, is_seen = true",
		"inX2":  "received_at = '2001-01-01T00:00:00Z'",
		"inX3":  "received_at = '2001-01-01T23:59:59.9Z', has_attachments = true",
		"inY":   "received_at = '2001-01-02T00:00:00Z', is_seen = true",
	} {
		mustExecAPI(t, x.h, `UPDATE app.messages SET `+set+` WHERE id = $1`, x.ids[name].String())
	}
	x.withMeaning(t)
	day := time.Now().UTC().Format("2006-01-02")
	some := 0
	for _, clause := range []string{
		"invoice", "subject:pinned", "body:preview", `"invoice x2"`, "invo*",
		"from:friend@example.com", "from:example.com", "from:nobody@example.net", "to:friend@example.com", "cc:x@example.com", "recipient:x@example.com",
		"alias:shop@me.example.net", "deliveredto:shop@me.example.net",
		"filename:pdf", "attachment:budget", "has:attachment", "has:pdf",
		"label:Work", "label:Nowhere", "area:Work", "area:Nowhere", `area:"Side Projects"`,
		"account:Nowhere", "list:billing.lists.shop.example", "keyword:nothing",
		"is:unread", "is:read", "is:starred", "is:answered", "is:draft", "-is:unread", "-has:attachment", "(is:starred OR has:attachment)", "(is:unread OR on:2001-01-01) before:" + day, "after:" + day + " is:pinned", "is:snoozed", "is:pinned", "is:muted", "is:important",
		"is:trashed", "in:trash", "is:junk", "in:junk", "in:anywhere",
		"after:" + day, "since:" + day, "before:2001-01-01", "on:" + day, "on:2001-01-01", "after:2001-01-02", "before:2001-01-02", "until:2001-01-01", "date:2001", "date:" + day[:7], "newer_than:2d", "older_than:2d",
		"larger:1mb", "smaller:1mb",
		"-is:snoozed", "-from:friend@example.com", "-area:Work invoice", "(is:pinned OR subject:x2) -is:snoozed", "(area:Work OR is:muted)",
	} {
		want := x.query(t, x.a.UserID, clause, nil)
		if clause == "in:anywhere" {
			want = x.query(t, x.a.UserID, "in:anywhere in:anywhere", nil)
		}
		for _, q := range []string{`about:"quite another thing" ` + clause, clause + ` about:holiday`, `like:` + x.ids["plain"].String() + ` ` + clause} {
			got := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": q}, "sort": byRank})
			slices.Sort(got.IDs)
			slices.Sort(want.IDs)
			if !slices.Equal(got.IDs, want.IDs) || got.Total != want.Total {
				t.Errorf("%s: %d messages, and %d without about:", q, len(got.IDs), len(want.IDs))
			}
		}
		if len(want.IDs) > 0 {
			some++
		}
	}
	if some < 25 {
		t.Errorf("only %d of the clauses find anything: this proves little", some)
	}
	// The conditions that are not in the search text, and the other user.
	for name, f := range map[string]map[string]any{
		"mailbox":     {"inMailbox": x.a.InboxID.String()},
		"keyword":     {"notKeyword": "$seen"},
		"snoozed":     {"isSnoozed": true},
		"before":      {"before": "2001-01-01T00:00:00Z"},
		"from a list": {"from": "friend"},
	} {
		plain := x.about(t, x.a.UserID, map[string]any{"filter": f})
		f["query"] = "about:holiday"
		got := x.about(t, x.a.UserID, map[string]any{"filter": f})
		for _, id := range got.IDs {
			if !slices.Contains(plain.IDs, id) {
				t.Errorf("%s: about: adds %s", name, id)
			}
		}
		if (len(plain.IDs) > 0) != (len(got.IDs) > 0) {
			t.Errorf("%s: %d messages, and %d without about:", name, len(got.IDs), len(plain.IDs))
		}
	}
	for _, id := range x.about(t, x.b.UserID, map[string]any{"filter": map[string]any{"query": "about:invoice in:anywhere"}}).IDs {
		if u, _ := ulid.Parse(id); x.name[u] != "" {
			t.Errorf("b finds a's message %s", x.name[u])
		}
	}
}

// All the words first, then by meaning; and the answer says which are which.
func TestAboutOrder(t *testing.T) {
	x := newOpsFixture(t)
	x.withMeaning(t)
	got := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": "about:pinned"}, "sort": byRank})
	if len(got.IDs) != len(everyday)+1 && len(got.IDs) != len(everyday) { // the fixture has a message of its own
		t.Fatalf("%d messages", len(got.IDs))
	}
	if got.IDs[0] != x.ids["pinned"].String() || slices.Contains(got.FoundByMeaning, got.IDs[0]) {
		t.Errorf("first is %s, by meaning %v", got.IDs[0], got.FoundByMeaning)
	}
	if !slices.Equal(got.FoundByMeaning, got.IDs[1:]) {
		t.Errorf("by meaning: %d of %d", len(got.FoundByMeaning), len(got.IDs)-1)
	}
	if got.SearchCapped != 0 {
		t.Errorf("searchCapped %d", got.SearchCapped)
	}
	// The words count wherever they are: one is in the subject, one is in the text.
	both := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": `about:"preview, pinned - !"`}, "sort": byRank})
	if both.IDs[0] != x.ids["pinned"].String() || slices.Contains(both.FoundByMeaning, both.IDs[0]) {
		t.Errorf("words in two places: %d of %d by meaning", len(both.FoundByMeaning), len(both.IDs))
	}
	// "lapced" shares no word with anything. By its letters "placed" is the closest.
	if got := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": "about:\"invoice lapced\""}, "sort": byRank}); got.IDs[0] != x.ids["placed"].String() {
		id, _ := ulid.Parse(got.IDs[0])
		t.Errorf("closest is %s", x.name[id])
	}
	// A message with nearly the words does not go before a closer one, and is not
	// called found by meaning.
	later := 0
	for typo, name := range map[string]string{"snoozd": "snoozed", "pinnd": "pinned", "placd": "placed"} {
		q := typo + strings.Repeat(" preview", 12)
		want := x.ids[name].String()
		if words := x.query(t, x.a.UserID, q, nil); !slices.Equal(words.IDs, []string{want}) {
			t.Fatalf("control, %s: %d messages have nearly the words", typo, len(words.IDs))
		}
		near := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": `about:"` + q + `"`}, "sort": byRank})
		if !slices.Contains(near.IDs, want) || slices.Contains(near.FoundByMeaning, want) || len(near.FoundByMeaning) != len(near.IDs)-1 {
			t.Errorf("%s: %d of %d by meaning", typo, len(near.FoundByMeaning), len(near.IDs))
		}
		if near.IDs[0] != want {
			later++
		}
	}
	if later == 0 {
		t.Error("a message with nearly the words is always first")
	}
	// Pages of one search fit together, and say so for their own messages.
	var paged []string
	for p := 0; p < len(got.IDs); p += 4 {
		page := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": "about:pinned"}, "sort": byRank, "position": p, "limit": 4})
		paged = append(paged, page.IDs...)
		for _, id := range page.FoundByMeaning {
			if !slices.Contains(page.IDs, id) {
				t.Error("foundByMeaning names a message of another page")
			}
		}
	}
	if !slices.Equal(paged, got.IDs) {
		t.Error("the pages are not the list")
	}
	// A search without about: says nothing about meaning.
	raw, mErr := x.h.api.methods["Email/query"](context.Background(), x.a.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": "pinned"}}))
	if mErr != nil || strings.Contains(string(raw), "foundByMeaning") {
		t.Errorf("%s, %v", raw, mErr)
	}
}

// With many messages: a hundred by meaning and no more, which is reported; and a
// filter that matches one of the furthest still finds it.
func TestAboutLimit(t *testing.T) {
	x := newOpsFixture(t)
	for i := range 1100 {
		id, hash := store.NewULID(), sha256.Sum256(fmt.Appendf(nil, "about-%d-%s", i, x.a.UserID))
		mustExecAPI(t, x.h, `WITH b AS (INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id) VALUES ($1,$2,100,132,$3))
			INSERT INTO app.messages (id, user_id, content_hash, thread_id, subject, snippet, from_name, from_address, received_at, size_bytes)
			VALUES ($4,$1,$2,$5,'holiday','holiday','Friend','friend@example.com', now(), 100)`,
			x.a.UserID.String(), hash[:], store.NewULID().String(), id.String(), x.a.ThreadID.String())
	}
	x.withMeaning(t)
	got := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": "about:\"a holy diy\""}, "limit": 500})
	if len(got.FoundByMeaning) != search.MaxByMeaning || got.Total != search.MaxByMeaning || got.SearchCapped != search.MaxByMeaning {
		t.Errorf("%d by meaning, total %d, searchCapped %d", len(got.FoundByMeaning), got.Total, got.SearchCapped)
	}
	for _, clause := range []string{"area:\"Side Projects\"", "subject:y"} { // one that Postgres answers, one that the index does
		got = x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": `about:"a holy diy" ` + clause}})
		if !slices.Equal(got.IDs, []string{x.ids["inY"].String()}) || got.SearchCapped != 0 {
			t.Errorf("%s: %d messages, searchCapped %d", clause, len(got.IDs), got.SearchCapped)
		}
	}

	// A clause that matches more mail than is listed is asked about the closest.
	byRank := []any{map[string]any{"property": "relevance"}}
	ask := func(clause string) aboutResult {
		return x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": `about:"voice iny" ` + clause}, "sort": byRank, "limit": 500})
	}
	inY := x.ids["inY"].String()
	if got := ask(""); got.IDs[0] != inY {
		t.Fatalf("control: the closest is another, and this one at %d", slices.Index(got.IDs, inY))
	}
	if got := ask("from:friend@example.com"); got.IDs[0] != inY || len(got.FoundByMeaning) != search.MaxByMeaning {
		t.Errorf("one that it matches: %d by meaning, at %d", len(got.FoundByMeaning), slices.Index(got.IDs, inY))
	}
	if got := ask("-subject:y"); slices.Contains(got.IDs, inY) || len(got.FoundByMeaning) != search.MaxByMeaning {
		t.Errorf("one that it excludes: %d by meaning, at %d", len(got.FoundByMeaning), slices.Index(got.IDs, inY))
	}
}

// Where it cannot be answered it is an error, never a search without it.
func TestAboutRefused(t *testing.T) {
	x := newOpsFixture(t)
	try := func(q string) *MethodError {
		_, mErr := x.h.api.methods["Email/query"](context.Background(), x.a.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": q}}))
		return mErr
	}
	if mErr := try("about:holiday"); mErr == nil || mErr.Type != errUnsupportedFilter || !strings.Contains(mErr.Description, "off on this server") {
		t.Errorf("off: %+v", mErr)
	}
	x.withMeaning(t)
	for _, q := range []string{"-about:holiday", "about:holiday OR invoice", "invoice (about:holiday OR about:work)", "about:a about:b", "-(invoice about:holiday)"} {
		if mErr := try(q); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %+v", q, mErr)
		}
	}
	for _, q := range []string{"about:holiday", "(invoice about:holiday)", "ABOUT:holiday"} {
		if mErr := try(q); mErr != nil {
			t.Errorf("%s: %+v", q, mErr)
		}
	}
	// Nothing typed yet finds nothing.
	if got := x.query(t, x.a.UserID, "about:", nil); len(got.IDs) != 0 {
		t.Errorf("empty: %d messages", len(got.IDs))
	}
}

// A message found by its words shows them; one found by meaning has nothing to show.
func TestAboutSnippets(t *testing.T) {
	x := newOpsFixture(t)
	x.withMeaning(t)
	res := call(t, x.h.api.methods["SearchSnippet/get"], x.a.UserID, map[string]any{
		"filter": map[string]any{"query": "about:pinned is:pinned"}, "emailIds": []string{x.ids["pinned"].String(), x.ids["plain"].String()}})
	list, _ := res["list"].([]any)
	if len(list) != 2 {
		t.Fatalf("%v", res)
	}
	if s, _ := list[0].(map[string]any)["subject"].(string); !strings.Contains(s, "<mark>pinned</mark>") {
		t.Errorf("by its words: %q", s)
	}
	if s := list[1].(map[string]any)["subject"]; s != nil {
		t.Errorf("by meaning: %v", s)
	}
}

// A client learns from the session whether it can offer search by meaning, and from
// getHealth how far the mailbox is.
func TestSearchByMeaningIsAdvertised(t *testing.T) {
	x := newOpsFixture(t)
	session := func() (top, account []string) {
		t.Helper()
		rec := httptest.NewRecorder()
		auth.DevAuth(http.HandlerFunc(x.h.api.SessionHandler), x.a.UserID).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/jmap/session", nil))
		type caps map[string]json.RawMessage
		var s struct {
			Capabilities caps `json:"capabilities"`
			Accounts     map[string]struct {
				AccountCapabilities caps `json:"accountCapabilities"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		read := func(c caps) []string {
			var v struct {
				Operators []string `json:"operators"`
				Revision  int      `json:"revision"`
			}
			if err := json.Unmarshal(c[capSearch], &v); err != nil || v.Revision != 5 || !slices.Contains(v.Operators, "from") {
				t.Fatalf("search capability %s: %v", c[capSearch], err)
			}
			return v.Operators
		}
		return read(s.Capabilities), read(s.Accounts[x.a.UserID.String()].AccountCapabilities)
	}
	health := func() any { return call(t, x.h.api.accountGetHealth, x.a.UserID, map[string]any{})["searchByMeaning"] }

	if top, account := session(); slices.Contains(top, "about") || slices.Contains(account, "about") || health() != nil {
		t.Errorf("off: %v, %v, %v", top, account, health())
	}
	x.withMeaning(t)
	if top, account := session(); !slices.Contains(top, "about") || !slices.Contains(account, "about") {
		t.Errorf("on: %v, %v", top, account)
	}
	h, _ := health().(map[string]any)
	if h["ready"] != true || h["prepared"] != h["messages"] || h["messages"].(float64) < 1 {
		t.Errorf("ready: %v", h)
	}

	// On, and this mailbox is not prepared yet.
	ix, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(x.h.store), nil, search.WithEmbedder(letterCounts{}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	x.h.api.SetSearch(search.NewService(ix, search.NewStoreResolver(x.h.store)))
	if h, _ := health().(map[string]any); h["ready"] != false || h["prepared"] != 0.0 {
		t.Errorf("not ready: %v", h)
	}
	_, mErr := x.h.api.methods["Email/query"](t.Context(), x.a.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": "about:money"}}))
	if mErr == nil || mErr.Type != errServerUnavailable {
		t.Errorf("not ready: %+v", mErr)
	}
	if _, mErr := x.h.api.methods["Email/query"](t.Context(), x.a.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": "money"}})); mErr != nil {
		t.Errorf("an ordinary search: %+v", mErr)
	}
}

// Messages like another one (#629).
func TestLikeAnotherMessage(t *testing.T) {
	x := newOpsFixture(t)
	x.withMeaning(t)
	for name, id := range x.ids {
		q := "like:" + id.String()
		raw, mErr := x.h.api.methods["Email/query"](context.Background(), x.a.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": q}, "sort": byRank}))
		if mErr != nil { // the fixture has mail of the other user as well
			if mErr.Type != errInvalidArguments || !mErr.NothingToCompare {
				t.Errorf("%s: %+v", name, mErr)
			}
			continue
		}
		var got aboutResult
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.IDs) > 0 && got.IDs[0] == id.String() && slices.Contains(got.FoundByMeaning, id.String()) {
			t.Errorf("%s: found by meaning, though it is the message asked about", name)
		}
		if got.ComparedByMeaning < len(got.IDs) || got.ComparedByMeaning == 0 {
			t.Errorf("%s: %d compared for %d found", name, got.ComparedByMeaning, len(got.IDs))
		}
	}
	plain := x.ids["plain"].String()
	got := x.about(t, x.a.UserID, map[string]any{"filter": map[string]any{"query": "like:" + strings.ToLower(plain)}, "sort": byRank})
	if len(got.IDs) < 2 || got.IDs[0] != plain || len(got.FoundByMeaning) != len(got.IDs)-1 {
		t.Errorf("like: = %+v, want the message itself and then others", got)
	}
	ask := func(user ulid.ULID, q string) *MethodError {
		_, mErr := x.h.api.methods["Email/query"](context.Background(), user, mustJSON(t, map[string]any{"filter": map[string]any{"query": q}}))
		return mErr
	}
	// Another user's message looks like one that is not there.
	theirs, none := ask(x.b.UserID, "like:"+plain), ask(x.b.UserID, "like:"+ulid.Make().String())
	if theirs == nil || none == nil || *theirs != *none || !none.NothingToCompare {
		t.Errorf("another user's message: %+v, no message: %+v", theirs, none)
	}
	for _, q := range []string{"like:holiday", "-like:" + plain, "like:" + plain + " OR invoice", "like:" + plain + " about:holiday", "like:" + plain + " like:" + plain} {
		if mErr := ask(x.a.UserID, q); mErr == nil || mErr.Type != errInvalidArguments || mErr.NothingToCompare || !strings.Contains(mErr.Description, "like:") {
			t.Errorf("%s: %+v", q, mErr)
		}
	}
}
