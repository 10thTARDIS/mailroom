// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"strings"
	"testing"

	"mailroom/internal/store"
)

// Contact/set create and Contact/separate by merged contact, over the API (#338).
func TestContactCreateSurface(t *testing.T) {
	h := newAPIHarness(t)
	a, b := seedTwo(t, h.super)
	run := strings.ToLower(store.NewULID().String())
	held := "held-" + run + "@corp.test"
	seedContact(t, h, a.UserID, "Held", held, "")
	create := func(obj any) (map[string]any, map[string]any, map[string]any) {
		t.Helper()
		res := call(t, h.api.contactSet, a.UserID, map[string]any{"create": map[string]any{"n": obj}})
		ok, _ := res["created"].(map[string]any)["n"].(map[string]any)
		no, _ := res["notCreated"].(map[string]any)["n"].(map[string]any)
		return res, ok, no
	}

	res, obj, _ := create(map[string]any{"userName": " Pat ", "addresses": []map[string]any{{"address": "Pat-" + run + "@corp.test"}},
		"details": []map[string]any{{"kind": "phone", "value": "111"}}})
	if obj == nil {
		t.Fatalf("not created: %v", res)
	}
	if obj["name"] != "Pat" || obj["isSaved"] != true || obj["firstMailAt"] != nil || obj["inboundCount"] != float64(0) ||
		len(obj["details"].([]any)) != 1 || obj["addresses"].([]any)[0].(map[string]any)["address"] != "pat-"+run+"@corp.test" {
		t.Errorf("created = %v", obj)
	}
	ch := call(t, h.api.contactChanges, a.UserID, map[string]any{"sinceState": res["oldState"]})
	if c := ch["created"].([]any); len(c) != 1 || c[0] != obj["id"] || len(ch["updated"].([]any)) != 0 {
		t.Errorf("changes = %v", ch)
	}
	if l := call(t, h.api.contactGet, b.UserID, map[string]any{"ids": []any{obj["id"]}})["list"].([]any); len(l) != 0 {
		t.Error("another user reads the created contact")
	}

	_, _, no := create(map[string]any{"userName": "X", "addresses": []map[string]any{{"address": held}}})
	if no["type"] != setAlreadyExists || no["existingId"] != contactIDFor(t, h, a.UserID, held).String() {
		t.Errorf("an address in use = %v", no)
	}
	for prop, o := range map[string]any{
		"addresses":   map[string]any{"addresses": []map[string]any{{"address": "nobody"}}},
		"userName":    map[string]any{},
		"details":     map[string]any{"userName": "X", "details": []map[string]any{{"kind": "fax", "value": "1"}}},
		"isSaved":     map[string]any{"userName": "X", "isSaved": false},
		"displayName": map[string]any{"displayName": "X"},
		"notes":       map[string]any{"userName": "X", "notes": strings.Repeat("x", 4001)},
	} {
		if _, _, no := create(o); no["type"] != setInvalidProps || !strings.Contains(mustJSONString(t, no["properties"]), prop) {
			t.Errorf("%s: %v, want invalidProperties naming it", prop, no)
		}
	}

	// Merged in without an address: listed on the contact, separated by its id.
	_, card, _ := create(map[string]any{"userName": "Card"})
	call(t, h.api.contactMerge, a.UserID, map[string]any{"into": obj["id"], "from": card["id"]})
	got := call(t, h.api.contactGet, a.UserID, map[string]any{"ids": []any{obj["id"]}})["list"].([]any)[0].(map[string]any)
	m := got["mergedNoAddress"].([]any)
	if len(m) != 1 || m[0].(map[string]any)["id"] != card["id"] || m[0].(map[string]any)["name"] != "Card" {
		t.Fatalf("mergedNoAddress = %v", m)
	}
	s := call(t, h.api.contactSeparate, a.UserID, map[string]any{"id": obj["id"], "mergedContactIds": []any{card["id"]}})
	if s["mergedContacts"].(map[string]any)[card["id"].(string)] != s["created"].([]any)[0] || s["restored"] != true {
		t.Errorf("separate = %v", s)
	}
	if mErr := callErr(t, h.api.contactSeparate, a.UserID, map[string]any{"id": obj["id"], "mergedContactIds": []any{card["id"]}}); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("a contact no longer merged here: %+v", mErr)
	}
}
