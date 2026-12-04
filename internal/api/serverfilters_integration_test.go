// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/onboarding"
	"mailroom/internal/outofoffice"
	"mailroom/internal/provider"
	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve/sievetest"
	"mailroom/internal/store"
)

type apiCreds struct{}

func (apiCreds) OpenAccountCredentials(context.Context, ulid.ULID, []byte) (onboarding.Credentials, error) {
	return onboarding.Credentials{IMAPUsername: "me@example.com", IMAPPassword: "pw"}, nil
}

func sfInvoke(t *testing.T, h *apiHarness, user ulid.ULID, method string, args map[string]any) (map[string]any, *MethodError) {
	t.Helper()
	fn, ok := h.api.methods[method]
	if !ok {
		t.Fatalf("no such method %q", method)
	}
	raw, mErr := fn(context.Background(), user, mustJSON(t, args))
	if mErr != nil {
		return nil, mErr
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out, nil
}

func sfCall(t *testing.T, h *apiHarness, user ulid.ULID, method string, args map[string]any) map[string]any {
	t.Helper()
	out, mErr := sfInvoke(t, h, user, method, args)
	if mErr != nil {
		t.Fatalf("%s: %+v", method, mErr)
	}
	return out
}

// TestServerFiltersRoundTripOverTheAPI: ServerFilters/set against a real
// manager and the fake ManageSieve server, then /get and /check; the object's
// shape is what the UI is built from.
func TestServerFiltersRoundTripOverTheAPI(t *testing.T) {
	h := newAPIHarness(t)
	f := seedAPIUser(t, h.super, "sfapi-"+store.NewULID().String())
	srv := sievetest.New(t, sievetest.Options{
		Username: "me@example.com", Password: "pw", AllowWrites: true, MaxScriptSize: 49152,
	})
	h.api.serverFilters = outofoffice.NewManager(h.store, apiCreds{},
		outofoffice.WithAllowPrivateHosts(true), outofoffice.WithTLSConfig(srv.ClientTLSConfig()),
		outofoffice.WithEndpoint(func(string, string) (provider.SieveEndpoint, bool, string) {
			return provider.SieveEndpoint{Host: srv.Host(), Port: srv.Port(), Source: "test"}, true, ""
		}))
	acct := f.AccountID.String()
	folder := store.NewULID()
	if _, err := h.super.Exec(context.Background(),
		`INSERT INTO app.mailboxes (id, user_id, account_id, imap_name, display_name) VALUES ($1, $2, $3, 'Receipts', 'Receipts')`,
		folder.String(), f.UserID.String(), acct); err != nil {
		t.Fatal(err)
	}

	// Before anything is saved: an empty list in the "off" state, and the
	// state string moves only on a change.
	got := sfCall(t, h, f.UserID, "ServerFilters/get", map[string]any{})
	list := got["list"].([]any)
	if len(list) != 1 {
		t.Fatalf("get: %v", got)
	}
	obj := list[0].(map[string]any)
	if obj["id"] != acct || obj["serverState"] != "off" || len(obj["filters"].([]any)) != 0 || obj["isSupported"] != true {
		t.Fatalf("empty object: %v", obj)
	}
	state0 := got["state"]

	patch := map[string]any{"filters": []any{map[string]any{
		"name": "Receipts", "isEnabled": true, "match": "any",
		"conditions": []any{
			map[string]any{"field": "from", "op": "endsWith", "value": "@shop.example.com"},
			map[string]any{"field": "header", "headerName": "X-Order", "op": "is", "value": "1"},
		},
		"actions": []any{
			map[string]any{"type": "move", "mailboxId": folder.String()},
			map[string]any{"type": "markRead"},
			map[string]any{"type": "stop"},
		},
	}}}
	set := sfCall(t, h, f.UserID, "ServerFilters/set", map[string]any{"update": map[string]any{acct: patch}})
	if nu := set["notUpdated"].(map[string]any); len(nu) != 0 {
		t.Fatalf("notUpdated: %v", nu)
	}
	up := set["updated"].(map[string]any)[acct].(map[string]any)
	if up["serverState"] != "active" || up["needsFolder"] != nil {
		t.Fatalf("updated: %v", up)
	}
	fl := up["filters"].([]any)[0].(map[string]any)
	if fl["id"] == "" || fl["match"] != "any" || fl["needsFolder"] != false || fl["isEnabled"] != true {
		t.Fatalf("filter: %v", fl)
	}
	if acts := fl["actions"].([]any); acts[0].(map[string]any)["mailboxId"] != folder.String() || acts[1].(map[string]any)["type"] != "markRead" {
		t.Fatalf("actions: %v", acts)
	}
	conds := fl["conditions"].([]any)
	if conds[1].(map[string]any)["headerName"] != "X-Order" || conds[0].(map[string]any)["op"] != "endsWith" {
		t.Fatalf("conditions: %v", conds)
	}
	if !strings.Contains(up["script"].(string), `fileinto "Receipts"`) {
		t.Fatalf("script: %v", up["script"])
	}
	if set["newState"] == set["oldState"] || set["oldState"] != state0 {
		t.Fatalf("states %v -> %v (was %v)", set["oldState"], set["newState"], state0)
	}
	// On the server, exactly what the object's script says.
	var onServer string
	for _, sc := range srv.Scripts() {
		if sc.Name == "mailroom" && sc.Active {
			onServer = sc.Body
		}
	}
	if !strings.Contains(onServer, `address :matches "from" "*@shop.example.com"`) || !strings.Contains(onServer, `header :is "X-Order" "1"`) {
		t.Fatalf("script on the server:\n%s", onServer)
	}

	// /get returns the same list; /check asks the server and needs ids.
	got = sfCall(t, h, f.UserID, "ServerFilters/get", map[string]any{"ids": []string{acct}})
	if g := got["list"].([]any)[0].(map[string]any)["filters"].([]any); len(g) != 1 {
		t.Fatalf("get after set: %v", got)
	}
	if _, mErr := sfInvoke(t, h, f.UserID, "ServerFilters/check", map[string]any{}); mErr == nil || mErr.Type != errInvalidArguments {
		t.Fatalf("check without ids: %+v", mErr)
	}
	srv.Replace("mailroom", "keep;\r\n")
	chk := sfCall(t, h, f.UserID, "ServerFilters/check", map[string]any{"ids": []string{acct}})
	if o := chk["list"].([]any)[0].(map[string]any); o["serverState"] != "modified" {
		t.Fatalf("check: %v", o)
	}

	// The refusals that save nothing.
	refuse := func(name string, patch map[string]any, wantType, wantText string) {
		t.Helper()
		res := sfCall(t, h, f.UserID, "ServerFilters/set", map[string]any{"update": map[string]any{acct: patch}})
		e, _ := res["notUpdated"].(map[string]any)[acct].(map[string]any)
		if e == nil || e["type"] != wantType || !strings.Contains(fmt.Sprint(e["description"]), wantText) {
			t.Errorf("%s: notUpdated = %v, want %s containing %q", name, e, wantType, wantText)
		}
	}
	cond := []any{map[string]any{"field": "subject", "op": "contains", "value": "x"}}
	mk := func(actions ...any) map[string]any {
		return map[string]any{"filters": []any{map[string]any{"isEnabled": true, "match": "all", "conditions": cond, "actions": actions}}}
	}
	for _, kind := range []string{"discard", "redirect", "reject", "ereject"} {
		refuse(kind, mk(map[string]any{"type": kind}), "invalidProperties", "never discard, reject or redirect")
	}
	refuse("a folder that does not exist", mk(map[string]any{"type": "move", "mailboxId": store.NewULID().String()}), "invalidProperties", "does not exist")
	refuse("a bad header", map[string]any{"filters": []any{map[string]any{"isEnabled": true, "match": "all", "actions": []any{map[string]any{"type": "stop"}},
		"conditions": []any{map[string]any{"field": "header", "headerName": "X Bad:", "op": "is", "value": "x"}}}}}, "invalidProperties", "header name")
	refuse("no filters property", map[string]any{}, "invalidProperties", "filters is required")
	if res := sfCall(t, h, f.UserID, "ServerFilters/set", map[string]any{"create": map[string]any{"c": map[string]any{}}}); len(res["notCreated"].(map[string]any)) != 1 {
		t.Errorf("create was not refused: %v", res)
	}
}

type stubFilters struct{ err error }

func (stubFilters) ListFilters(context.Context, ulid.ULID) ([]outofoffice.FiltersView, error) {
	return nil, nil
}
func (stubFilters) GetFilters(context.Context, ulid.ULID, ulid.ULID) (outofoffice.FiltersView, error) {
	return outofoffice.FiltersView{}, nil
}
func (stubFilters) CheckFilters(context.Context, ulid.ULID, ulid.ULID) (outofoffice.FiltersView, error) {
	return outofoffice.FiltersView{}, nil
}
func (s stubFilters) SetFilters(_ context.Context, _ ulid.ULID, id ulid.ULID, _ []serverfilter.Filter) (outofoffice.FiltersView, error) {
	return outofoffice.FiltersView{}, s.err
}

func TestServerFiltersSetMapsEveryFailure(t *testing.T) {
	h := newAPIHarness(t)
	f := seedAPIUser(t, h.super, "sfapi2-"+store.NewULID().String())
	patch := map[string]any{"filters": []any{}}
	cases := []struct {
		name     string
		err      error
		wantType string
		wantText string
	}{
		{"invalid", fmt.Errorf("%w: nope", serverfilter.ErrInvalid), "invalidProperties", "nope"},
		{"too large", fmt.Errorf("%w: 60000 bytes and the server allows 49152", outofoffice.ErrFiltersTooLarge), "overQuota", "60000 bytes"},
		{"no extension", fmt.Errorf("%w: imap4flags", outofoffice.ErrUnsupportedExtension), "forbidden", "imap4flags"},
		{"no sieve at all", outofoffice.ErrUnsupported, "forbidden", "ManageSieve"},
		{"unreachable", fmt.Errorf("dial: refused"), "forbidden", "nothing was saved"},
		{"not this user's", store.ErrAccountNotFound, "notFound", ""},
	}
	for _, c := range cases {
		h.api.serverFilters = stubFilters{err: c.err}
		res := sfCall(t, h, f.UserID, "ServerFilters/set", map[string]any{"update": map[string]any{f.AccountID.String(): patch}})
		e, _ := res["notUpdated"].(map[string]any)[f.AccountID.String()].(map[string]any)
		if e == nil || e["type"] != c.wantType || !strings.Contains(fmt.Sprint(e["description"]), c.wantText) {
			t.Errorf("%s: %v, want %s containing %q", c.name, e, c.wantType, c.wantText)
		}
	}
}
