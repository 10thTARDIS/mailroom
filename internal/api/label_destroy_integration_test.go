//go:build integration

// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"strings"
	"testing"
)

// TestLabelSetDestroyRefusesAnAreasOwnLabel (#253): deleting an area's own label
// is a per-label refusal naming the area, not a serverFail for the whole call;
// a plain label destroyed in the same call still goes, and the area keeps its
// label.
func TestLabelSetDestroyRefusesAnAreasOwnLabel(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)

	labels := call(t, h.api.labelSet, a.UserID, map[string]any{
		"create": map[string]any{"plain": map[string]any{"name": "Throwaway"}},
	})
	plain, _ := labels["created"].(map[string]any)["plain"].(map[string]any)
	plainID, _ := plain["id"].(string)
	res := call(t, h.api.areaSet, a.UserID, map[string]any{
		"create": map[string]any{"n": map[string]any{"name": "Notices"}},
	})
	area, _ := res["created"].(map[string]any)["n"].(map[string]any)
	ownID, _ := area["labelId"].(string)
	if plainID == "" || ownID == "" {
		t.Fatalf("fixture: plain %q, own %q (%#v)", plainID, ownID, res)
	}

	res = call(t, h.api.labelSet, a.UserID, map[string]any{"destroy": []string{ownID, plainID}})
	serr, ok := res["notDestroyed"].(map[string]any)[ownID].(map[string]any)
	if !ok {
		t.Fatalf("the area's own label was not refused: %#v", res)
	}
	if typ, _ := serr["type"].(string); typ != setForbidden {
		t.Errorf("refusal type = %q, want %q", typ, setForbidden)
	}
	if desc, _ := serr["description"].(string); !strings.Contains(desc, "Notices") {
		t.Errorf("refusal does not name the area: %q", desc)
	}
	destroyed, _ := res["destroyed"].([]any)
	if len(destroyed) != 1 || destroyed[0] != plainID {
		t.Errorf("destroyed = %v, want only the plain label %s", destroyed, plainID)
	}
	after := areasByName(t, call(t, h.api.areaGet, a.UserID, map[string]any{}))
	if got, _ := after["Notices"]["labelId"].(string); got != ownID {
		t.Errorf("the area's label is now %q, want %q", got, ownID)
	}
}
