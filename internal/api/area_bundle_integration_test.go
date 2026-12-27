// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// Bundles over the JMAP surface (#331, ADR-065): Area/set and Area/get carry
// presentation, notify and members; a key already in another bundle is refused
// naming `members`; each real change moves the Area state once and a no-op not
// at all; and a key holding every area scope still cannot change members.

import (
	"testing"
)

func areaByID(t *testing.T, list any, id string) map[string]any {
	t.Helper()
	for _, o := range asArr(list) {
		if m := asObj(o); m["id"] == id {
			return m
		}
	}
	t.Fatalf("area %s not in %v", id, list)
	return nil
}

func TestAreaSetBundleMembers(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)

	res := call(t, h.api.areaSet, a.UserID, map[string]any{"create": map[string]any{
		"news": map[string]any{"name": "Newsletters", "presentation": "bundle", "notify": true,
			"members": []any{map[string]any{"kind": "address", "key": "News@Example.com"}, map[string]any{"kind": "list", "key": "<List.Example.com>"}}},
		"plain": map[string]any{"name": "Plain"},
	}})
	created := asObj(res["created"])
	news, plain := asObj(created["news"]), asObj(created["plain"])
	if news == nil || plain == nil {
		t.Fatalf("create failed: %v", res)
	}
	if news["presentation"] != "bundle" || news["notify"] != true {
		t.Errorf("bundle properties not returned on create: %v", news)
	}
	if plain["presentation"] != "list" || plain["notify"] != false || len(asArr(plain["members"])) != 0 {
		t.Errorf("an ordinary area must default to list, no notify, no members: %v", plain)
	}
	newsID, plainID := news["id"].(string), plain["id"].(string)

	got := asObj(areaByID(t, call(t, h.api.areaGet, a.UserID, map[string]any{"ids": nil})["list"], newsID))
	wantMembers := []any{map[string]any{"kind": "address", "key": "news@example.com"}, map[string]any{"kind": "list", "key": "list.example.com"}}
	gm := asArr(got["members"])
	if len(gm) != 2 || asObj(gm[0])["key"] != wantMembers[0].(map[string]any)["key"] || asObj(gm[1])["key"] != "list.example.com" {
		t.Fatalf("Area/get members = %v, want the normalized %v", gm, wantMembers)
	}

	// A key already in another bundle: invalidProperties naming members.
	res = call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{
		plainID: map[string]any{"presentation": "bundle", "members": []any{map[string]any{"kind": "address", "key": "NEWS@example.com"}}}}})
	se := asObj(asObj(res["notUpdated"])[plainID])
	if se == nil || se["type"] != "invalidProperties" || asArr(se["properties"])[0] != "members" {
		t.Fatalf("a key in another bundle: %v", res)
	}
	// ...and the refused patch changed nothing: Plain is still a list.
	got = areaByID(t, call(t, h.api.areaGet, a.UserID, map[string]any{"ids": nil})["list"], plainID)
	if got["presentation"] != "list" {
		t.Errorf("a refused patch still changed presentation: %v", got)
	}

	// Members need a bundle.
	res = call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{
		plainID: map[string]any{"members": []any{map[string]any{"kind": "address", "key": "x@example.com"}}}}})
	if se := asObj(asObj(res["notUpdated"])[plainID]); se == nil || se["type"] != "invalidProperties" || asArr(se["properties"])[0] != "members" {
		t.Errorf("members on a list area: %v", res)
	}
	// A bad kind and a bad key.
	for _, bad := range []map[string]any{{"kind": "domain", "key": "example.com"}, {"kind": "address", "key": "nope"}} {
		res = call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{newsID: map[string]any{"members": []any{bad}}}})
		if se := asObj(asObj(res["notUpdated"])[newsID]); se == nil || se["type"] != "invalidProperties" {
			t.Errorf("bad member %v accepted: %v", bad, res)
		}
	}

	// State: a real change moves the Area state once; the same patch again, not at all.
	set := func(patch map[string]any) (string, string) {
		r := call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{newsID: patch}})
		if len(asObj(r["notUpdated"])) != 0 {
			t.Fatalf("update refused: %v", r)
		}
		return r["oldState"].(string), r["newState"].(string)
	}
	patch := map[string]any{"members": []any{map[string]any{"kind": "address", "key": "other@example.com"}, map[string]any{"kind": "address", "key": "more@example.com"}}}
	if o, n := set(patch); o == n {
		t.Errorf("a members change did not move the Area state (%s)", o)
	}
	if o, n := set(patch); o != n {
		t.Errorf("an identical members patch moved the Area state (%s -> %s)", o, n)
	}
	if o, n := set(map[string]any{"notify": false}); o == n {
		t.Errorf("changing notify did not move the Area state")
	}
	if o, n := set(map[string]any{"notify": false}); o != n {
		t.Errorf("an unchanged notify moved the Area state")
	}
}

// A key with every scope it can hold cannot change members: Area/set is not
// open to keys at all.
func TestKeyCannotChangeBundleMembers(t *testing.T) {
	h := newAgentHarness(t)
	a, _ := seedTwo(t, h.super)
	tok, _ := h.newKey(t, a.UserID, map[string]any{"name": "wide", "scopes": []string{"mail:read", "mail:move", "mail:draft", "mail:delete", "labels:read", "labels:write", "search:read", "contacts:read", "contacts:write"}})
	areas := h.areasOf(t, a.UserID)
	var id string
	for _, v := range areas {
		id = v.ID.String()
		break
	}
	name, res := h.keyCall(t, tok, "Area/set", map[string]any{"update": map[string]any{id: map[string]any{
		"presentation": "bundle", "members": []any{map[string]any{"kind": "address", "key": "x@example.com"}}}}})
	wantForbidden(t, "a key's Area/set with members", name, res)
}
