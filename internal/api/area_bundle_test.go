// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// Bundle properties on Area (#331, ADR-065): the parts that need no database.

// TestAreaSetMembersPolicy pins who may change a bundle's members. They are set
// through Area/set, so the rule is Area/set's: a first-party app device may (the
// decision already made for the method) and an API key may not, whatever scopes
// it holds. There is no scope that edits areas, so none can be added to a key to
// change members: the only key-visible area method is the read-only Area/get.
func TestAreaSetMembersPolicy(t *testing.T) {
	if ok, why := deviceMayCall("Area/set"); !ok {
		t.Errorf("a device is denied Area/set (%s); the decision made for it is allow", why)
	}
	pol, ok := keyPolicies["Area/set"]
	if !ok || !pol.notForKeys {
		t.Fatalf("Area/set key policy = %+v, want notForKeys", pol)
	}
	if len(pol.scopes) != 0 {
		t.Errorf("Area/set names scopes %v: a key holding one could change bundle members", pol.scopes)
	}
	// NEGATIVE CONTROL: the check above can tell a method a key may use from one
	// it may not, because Area/get is the former.
	if get := keyPolicies["Area/get"]; get.notForKeys {
		t.Errorf("control: Area/get is notForKeys, so the test above could not tell the two apart")
	}
}

func TestParseAreaMembers(t *testing.T) {
	good, serr := parseAreaMembers(json.RawMessage(`[{"kind":"address","key":"a@example.com"},{"kind":"list","key":"<l.example.com>"}]`))
	if serr != nil || len(good) != 2 || good[0].Kind != store.AreaMemberAddress || good[1].Key != "<l.example.com>" {
		t.Fatalf("good members: %+v %v", good, serr)
	}
	empty, serr := parseAreaMembers(json.RawMessage(`[]`))
	if serr != nil || empty == nil || len(empty) != 0 {
		t.Errorf("an empty set must parse to an empty non-nil slice (it means 'remove all'): %+v %v", empty, serr)
	}
	for _, raw := range []string{`null`, `{}`, `"a@example.com"`, `["a@example.com"]`, `[{"kind":"address"}]`, `[{"key":"a@example.com"}]`, `[null]`} {
		if _, serr := parseAreaMembers(json.RawMessage(raw)); serr == nil || serr.Type != setInvalidProps ||
			len(serr.Properties) != 1 || serr.Properties[0] != "members" {
			t.Errorf("members %s: err = %+v, want invalidProperties naming members", raw, serr)
		}
	}
}

func TestAreaStoreSetErrorNamesTheProperty(t *testing.T) {
	cases := []struct {
		err  error
		prop string
	}{
		{store.ErrAreaMemberTaken, "members"},
		{store.ErrAreaMemberInvalid, "members"},
		{store.ErrAreaMembersNeedBundle, "members"},
		{store.ErrAreaPresentationInvalid, "presentation"},
		{store.ErrAreaBundleHasMembers, "presentation"},
	}
	for _, c := range cases {
		se := areaStoreSetError(fmt.Errorf("wrapped: %w", c.err))
		if se.Type != setInvalidProps || len(se.Properties) != 1 || se.Properties[0] != c.prop {
			t.Errorf("%v: %+v, want invalidProperties naming %s", c.err, se, c.prop)
		}
	}
}

// TestAreaObjectCarriesBundleProperties: the three properties are always
// present, and members is an array (never null) even when empty.
func TestAreaObjectCarriesBundleProperties(t *testing.T) {
	plain := areaObject(store.AreaView{ID: ulid.Make(), LabelID: ulid.Make(), Presentation: store.AreaPresentationList})
	b, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	_ = json.Unmarshal(b, &got)
	if string(got["presentation"]) != `"list"` || string(got["notify"]) != `false` || string(got["members"]) != `[]` {
		t.Errorf("plain area: presentation=%s notify=%s members=%s", got["presentation"], got["notify"], got["members"])
	}
	bundle := areaObject(store.AreaView{ID: ulid.Make(), LabelID: ulid.Make(), Presentation: store.AreaPresentationBundle, Notify: true,
		Members: []store.AreaMember{{Kind: store.AreaMemberAddress, Key: "a@example.com"}}})
	b, _ = json.Marshal(bundle)
	got = nil
	_ = json.Unmarshal(b, &got)
	if string(got["presentation"]) != `"bundle"` || string(got["notify"]) != `true` || string(got["members"]) != `[{"key":"a@example.com","kind":"address"}]` {
		t.Errorf("bundle: presentation=%s notify=%s members=%s", got["presentation"], got["notify"], got["members"])
	}
}
