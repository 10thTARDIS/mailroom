// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"mailroom/internal/store"
)

func TestContactGroups(t *testing.T) {
	h := newComposeHarness(t)
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "groups-"+store.NewULID().String())
	call := func(method string, args map[string]any) map[string]any {
		t.Helper()
		raw, mErr := h.api.methods[method](ctx, u.UserID, mustJSON(t, args))
		if mErr != nil {
			t.Fatalf("%s: %+v", method, mErr)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var who []string
	if err := h.store.UserTx(ctx, u.UserID, func(tx *store.UserTx) error {
		for i := range 3 {
			id, err := tx.CreateContact(ctx, []string{fmt.Sprintf("p%d@example.com", i)}, store.ContactMarkersPatch{})
			if err != nil {
				return err
			}
			who = append(who, id.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refused := func(res map[string]any, key, id, typ string) {
		t.Helper()
		e, _ := res[key].(map[string]any)[id].(map[string]any)
		if e == nil || e["type"] != typ {
			t.Errorf("%s %s: %v, want %s", key, id, res, typ)
		}
	}

	made := call("ContactGroup/set", map[string]any{"create": map[string]any{"g": map[string]any{"name": " Family ", "memberIds": map[string]bool{who[0]: true, who[1]: true}}}})
	id := made["created"].(map[string]any)["g"].(map[string]any)["id"].(string)
	if made["oldState"] == made["newState"] {
		t.Error("making a group left the state as it was")
	}
	is := func(step, name string, members ...string) {
		t.Helper()
		in, here := map[string]any{}, []any{}
		for _, m := range members {
			in[m], here = true, append(here, m)
		}
		got := call("ContactGroup/get", map[string]any{"ids": []string{id}})["list"]
		want := []any{map[string]any{"id": id, "name": name, "memberIds": in, "onlyInMailroom": here, "addressBooks": []any{}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v\nwant %v", step, got, want)
		}
	}
	is("made", "Family", who[0], who[1])

	update := func(patch map[string]any) map[string]any {
		t.Helper()
		return call("ContactGroup/set", map[string]any{"update": map[string]any{id: patch}})
	}
	update(map[string]any{"memberIds/" + who[2]: true, "memberIds/" + who[0]: nil, "name": "Kin"})
	is("patched", "Kin", who[1], who[2])
	quiet := update(map[string]any{"memberIds/" + who[2]: true})
	if quiet["oldState"] != quiet["newState"] {
		t.Error("adding someone who is in it moved the state")
	}
	update(map[string]any{"memberIds": map[string]bool{who[0]: true, who[1]: true}})
	is("given whole", "Kin", who[0], who[1])

	// Contact/query for one group: none of them is saved.
	in := func(group string, more map[string]any) any {
		more["inGroup"] = group
		return call("Contact/query", map[string]any{"filter": more, "sort": []any{map[string]any{"property": "name"}}, "limit": 1})
	}
	first := in(id, map[string]any{}).(map[string]any)
	if first["total"] != 2.0 || !reflect.DeepEqual(first["ids"], []any{who[0]}) {
		t.Errorf("the people in the group: %v", first)
	}
	if one := in(id, map[string]any{"text": "p1@"}).(map[string]any); !reflect.DeepEqual(one["ids"], []any{who[1]}) {
		t.Errorf("searched in the group: %v", one)
	}
	if none := in(store.NewULID().String(), map[string]any{}).(map[string]any); none["total"] != 0.0 {
		t.Errorf("a group there is not: %v", none)
	}
	if _, mErr := h.api.methods["Contact/query"](ctx, u.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"inGroup": "x' OR '1'='1"}})); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("a group id that is none: %+v", mErr)
	}
	key := withPrincipal(ctx, newPrincipal(store.APIKey{ID: store.NewULID()}, ""))
	if _, mErr := h.api.methods["Contact/query"](key, u.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"inGroup": id}})); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("an API key asked who is in a group: %+v", mErr)
	}
	stranger := seedAPIUser(t, h.super, "groups-other-"+store.NewULID().String())
	if raw, mErr := h.api.methods["Contact/query"](ctx, stranger.UserID, mustJSON(t, map[string]any{"filter": map[string]any{"inGroup": id}})); mErr != nil || !strings.Contains(string(raw), `"total":0`) {
		t.Errorf("another person's group: %s %+v", raw, mErr)
	}

	for _, bad := range []map[string]any{
		{"name": nil}, {"name": 1}, {"memberIds": nil}, {"memberIds": map[string]bool{who[0]: false}}, {"memberIds/" + who[0]: false},
		{"memberIds/x": true}, {"color": "red"}, {"name": ""}, {"memberIds/" + store.NewULID().String(): true},
		{"memberIds": map[string]bool{who[0]: true}, "memberIds/" + who[1]: true},
	} {
		refused(update(bad), "notUpdated", id, setInvalidProps)
	}
	is("after refusals", "Kin", who[0], who[1])
	refused(call("ContactGroup/set", map[string]any{"create": map[string]any{"g": map[string]any{"name": "KIN"}}}), "notCreated", "g", setAlreadyExists)
	refused(call("ContactGroup/set", map[string]any{"create": map[string]any{"g": map[string]any{}}}), "notCreated", "g", setInvalidProps)
	other := store.NewULID().String()
	refused(call("ContactGroup/set", map[string]any{"update": map[string]any{other: map[string]any{"name": "X"}}, "destroy": []string{other}}), "notUpdated", other, setNotFound)

	for _, c := range []struct {
		filter any
		want   int
	}{{nil, 1}, {map[string]any{"hasMember": who[0]}, 1}, {map[string]any{"hasMember": who[2]}, 0}} {
		if got := call("ContactGroup/query", map[string]any{"filter": c.filter}); len(got["ids"].([]any)) != c.want || got["total"] != float64(c.want) {
			t.Errorf("query %v: %v", c.filter, got)
		}
	}
	since := call("ContactGroup/get", nil)["state"]
	gone := call("ContactGroup/set", map[string]any{"destroy": []string{id}})
	if !reflect.DeepEqual(gone["destroyed"], []any{id}) {
		t.Errorf("destroy: %v", gone)
	}
	if ch := call("ContactGroup/changes", map[string]any{"sinceState": since}); !reflect.DeepEqual(ch["destroyed"], []any{id}) || ch["newState"] != gone["newState"] {
		t.Errorf("changes: %v", ch)
	}
	if _, mErr := h.api.methods["AddressBook/addGroup"](ctx, u.UserID, mustJSON(t, map[string]any{"addressBookId": store.NewULID().String(), "contactGroupId": id})); mErr == nil || mErr.Type != errNotFound {
		t.Errorf("adding a group that is gone: %+v", mErr)
	}
}
