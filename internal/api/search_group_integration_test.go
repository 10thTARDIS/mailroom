// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"crypto/sha256"
	"slices"
	"testing"

	"mailroom/internal/search"
	"mailroom/internal/store"
)

// Searching by contact group (#523) finds the mail of everyone in the group and of
// nobody else, with the group as it is at the time.
func TestSearchByContactGroup(t *testing.T) {
	ctx := context.Background()
	h := newAgentHarness(t)
	ix, err := search.NewIndexer(t.TempDir(), search.MemoryFactory, search.NewStoreSource(h.store), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	h.api.SetSearch(search.NewService(ix, search.NewStoreResolver(h.store)))
	u, other := seedTwo(t, h.super)

	names := map[string]string{}
	mail := func(f apiFixture, uid int, from string) {
		t.Helper()
		id := store.NewULID()
		hash := sha256.Sum256([]byte(id.String()))
		for _, x := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO app.blobs (user_id, content_hash, size_plain, size_stored, dek_id) VALUES ($1,$2,100,132,$3)`,
				[]any{f.UserID.String(), hash[:], store.NewULID().String()}},
			{`INSERT INTO app.messages (id, user_id, content_hash, thread_id, subject, snippet, from_name, from_address, received_at, size_bytes)
			  VALUES ($1,$2,$3,$4,'Hello','a preview','Somebody',$5, now(), 100)`,
				[]any{id.String(), f.UserID.String(), hash[:], f.ThreadID.String(), from}},
			{`INSERT INTO app.message_provenance (id, user_id, message_id, account_id, mailbox_id, uid, uidvalidity) VALUES ($1,$2,$3,$4,$5,$6,1)`,
				[]any{store.NewULID().String(), f.UserID.String(), id.String(), f.AccountID.String(), f.InboxID.String(), uid}},
		} {
			if _, err := h.super.Exec(ctx, x.sql, x.args...); err != nil {
				t.Fatal(err)
			}
		}
		names[id.String()] = from
	}
	for i, from := range []string{"ann@example.com", "ann@work.example", "bob@example.com", "cy@example.com"} {
		mail(u, 500+i, from)
	}
	mail(other, 500, "ann@example.com")
	for _, f := range []apiFixture{u, other} {
		if _, err := ix.Reindex(ctx, f.UserID); err != nil {
			t.Fatal(err)
		}
	}

	people := map[string]string{}
	if err := h.store.UserTx(ctx, u.UserID, func(tx *store.UserTx) error {
		for who, addrs := range map[string][]string{"ann": {"Ann@Example.com", "ann@work.example"}, "bob": {"bob@example.com"}, "cy": {"cy@example.com"}} {
			id, err := tx.CreateContact(ctx, addrs, store.ContactMarkersPatch{})
			if err != nil {
				return err
			}
			people[who] = id.String()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	made := call(t, h.api.methods["ContactGroup/set"], u.UserID, map[string]any{"create": map[string]any{
		"g": map[string]any{"name": `The "Book" club`, "memberIds": map[string]bool{people["ann"]: true, people["bob"]: true}}}})
	group := made["created"].(map[string]any)["g"].(map[string]any)["id"].(string)

	find := func(f apiFixture, q string) ([]string, *MethodError) {
		t.Helper()
		res, mErr := h.api.methods["Email/query"](ctx, f.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"query": q}}))
		if mErr != nil {
			return nil, mErr
		}
		got := []string{}
		for id := range idSet(t, res) {
			got = append(got, names[id])
		}
		slices.Sort(got)
		return got, nil
	}
	want := func(q string, addrs ...string) {
		t.Helper()
		got, mErr := find(u, q)
		if mErr != nil || !slices.Equal(got, addrs) {
			t.Errorf("%s: %v %+v, want %v", q, got, mErr, addrs)
		}
	}
	// A quote can't be written in a search, so it does not count. Both addresses of Ann do.
	const club = `from:group:"the book club"`
	want(club, "ann@example.com", "ann@work.example", "bob@example.com")
	want(club+` is:unread`, "ann@example.com", "ann@work.example", "bob@example.com")

	call(t, h.api.methods["ContactGroup/set"], u.UserID, map[string]any{"update": map[string]any{group: map[string]any{"memberIds/" + people["ann"]: nil}}})
	want(club, "bob@example.com")

	unknown := func(f apiFixture, q, name string) {
		t.Helper()
		if got, mErr := find(f, q); mErr == nil || mErr.Type != errInvalidArguments || mErr.UnknownGroup != name {
			t.Errorf("%s: %v %+v, want no group %q", q, got, mErr, name)
		}
	}
	unknown(u, "-from:group:Famly", "Famly")
	unknown(other, club, "the book club") // somebody else's group
	call(t, h.api.methods["ContactGroup/set"], u.UserID, map[string]any{"destroy": []string{group}})
	unknown(u, club, "the book club")

	// Whose mail is found says who is in the group, which a key may not read.
	tok, _ := h.newKey(t, u.UserID, map[string]any{"name": "reader", "scopes": []string{"mail:read", "search:read", "contacts:read"}})
	filter := map[string]any{"query": `x OR (from:group:any)`}
	for method, args := range map[string]map[string]any{"Email/query": {"filter": filter}, "SearchSnippet/get": {"filter": filter, "emailIds": []string{}}} {
		if _, res := h.keyCall(t, tok, method, args); res["type"] != errForbidden {
			t.Errorf("%s by a key: %v, want forbidden", method, res)
		}
	}
	if name, res := h.keyCall(t, tok, "Email/query", map[string]any{"filter": map[string]any{"query": "from:bob@example.com"}}); name != "Email/query" || len(asArr(res["ids"])) != 1 {
		t.Errorf("another search by the same key: %s %v", name, res)
	}
}
