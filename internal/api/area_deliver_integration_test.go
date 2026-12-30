// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"encoding/json"
	"testing"
)

func TestAreaSchedule(t *testing.T) {
	h := newAPIHarness(t)
	a, b := seedTwo(t, h.super)
	sched := map[string]any{"at": 1080, "days": []any{1, 5}, "timeZone": "Europe/Berlin"}
	res := call(t, h.api.areaSet, a.UserID, map[string]any{"create": map[string]any{
		"news":  map[string]any{"name": "Letters", "presentation": "bundle", "schedule": sched},
		"list":  map[string]any{"name": "Plain", "schedule": sched},
		"plain": map[string]any{"name": "Plain too"},
	}})
	created := asObj(res["created"])
	news, plain := asObj(created["news"]), asObj(created["plain"])
	if news == nil || plain == nil {
		t.Fatalf("create: %v", res)
	}
	if se := asObj(asObj(res["notCreated"])["list"]); se == nil || asArr(se["properties"])[0] != "schedule" {
		t.Errorf("a list with a schedule: %v", res["notCreated"])
	}
	got := asObj(news["schedule"])
	if got["at"] != 1080.0 || got["timeZone"] != "Europe/Berlin" || len(asArr(got["days"])) != 2 || news["nextDeliveryAt"] == nil {
		t.Errorf("schedule came back as %v, next %v", got, news["nextDeliveryAt"])
	}
	if s, there := plain["schedule"]; !there || s != nil || plain["nextDeliveryAt"] != nil {
		t.Errorf("an area without a schedule: %v", plain)
	}
	id := news["id"].(string)
	for _, bad := range []any{
		"18:00", map[string]any{}, map[string]any{"at": 1440, "days": []any{1}, "timeZone": "UTC"},
		map[string]any{"at": 0, "days": []any{}, "timeZone": "UTC"}, map[string]any{"at": 0, "days": []any{7}, "timeZone": "UTC"},
		map[string]any{"at": 0, "days": []any{1}, "timeZone": "Mars/Base"},
	} {
		r := call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"schedule": bad}}})
		if se := asObj(asObj(r["notUpdated"])[id]); se == nil || asArr(se["properties"])[0] != "schedule" {
			t.Errorf("schedule %v: %v", bad, r)
		}
	}
	// The same schedule again changes nothing.
	r := call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"schedule": sched}}})
	if r["oldState"] != r["newState"] {
		t.Errorf("the same schedule moved the state: %v", r)
	}

	r = call(t, h.api.areaDeliverNow, a.UserID, map[string]any{"areaId": id})
	if r["delivered"] != 0.0 || r["areaId"] != id {
		t.Errorf("deliverNow: %v", r)
	}
	for who, args := range map[string]struct {
		user apiFixture
		id   any
	}{"no schedule": {a, plain["id"]}, "another user's bundle": {b, id}, "not an id": {a, "x"}} {
		raw, _ := json.Marshal(map[string]any{"areaId": args.id})
		if _, mErr := h.api.areaDeliverNow(t.Context(), args.user.UserID, raw); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %v", who, mErr)
		}
	}
	for _, row := range asArr(call(t, h.api.areaGetSummary, a.UserID, map[string]any{})["list"]) {
		if asObj(row)["held"] != 0.0 {
			t.Errorf("summary row without held: %v", row)
		}
	}
	r = call(t, h.api.areaSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"schedule": nil}}})
	if len(asObj(r["notUpdated"])) != 0 {
		t.Errorf("turning it off: %v", r)
	}
}
