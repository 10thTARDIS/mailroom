// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// First-party app devices over the real store (ADR-061 sections 5, 6a and 8):
// the signed-in devices list shows apps, an app signs itself out and no other
// session, revocation ends the very next request, and a device never reaches
// another user's rows.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

// makeDevice creates an app session with a token pair and returns its id and the
// context BearerGate would give a request authenticated with it.
func makeDevice(t *testing.T, h *apiHarness, user ulid.ULID, deviceName string) (ulid.ULID, context.Context) {
	return makeDeviceWith(t, h, user, deviceName, []byte("sealed-device"))
}

// makeDeviceWith is makeDevice with the device's sealed provider token chosen (nil:
// the device has none, so signing it out calls no provider revocation).
func makeDeviceWith(t *testing.T, h *apiHarness, user ulid.ULID, deviceName string, sealed []byte) (ulid.ULID, context.Context) {
	t.Helper()
	ctx := context.Background()
	id := store.NewULID()
	if err := h.store.UserTx(ctx, user, func(tx *store.UserTx) error {
		if err := tx.CreateDeviceSession(ctx, store.NewDevice{ID: id, ClientID: "https://apps.example.com/m.json",
			ClientName: "Mailroom app", ClientHost: "apps.example.com", DeviceName: deviceName, Platform: "ios",
			RefreshCT: sealed}); err != nil {
			return err
		}
		sum := func(s string) [32]byte { var b [32]byte; copy(b[:], s+id.String()); return b }
		return tx.InsertDeviceTokens(ctx, id,
			store.NewDeviceToken{Kind: store.DeviceTokenAccess, Hash: sum("a"), ExpiresAt: time.Now().Add(time.Hour)},
			store.NewDeviceToken{Kind: store.DeviceTokenRefresh, Hash: sum("r"), ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
	}); err != nil {
		t.Fatalf("create device: %v", err)
	}
	return id, auth.ContextWithDeviceForTest(context.Background(), auth.SessionRef{ID: id, UserID: user, LastCheckedAt: time.Now()})
}

func TestSignedInDevicesListShowsApps(t *testing.T) {
	h := newAPIHarness(t)
	user := seedAPIUser(t, h.super, "dv"+store.NewULID().String()).UserID
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	did, _ := makeDevice(t, h, user, "Test <b>phone</b>")

	res := callCtx(t, bctx, h.api.signedInDeviceGet, user, map[string]any{})
	var app, browser map[string]any
	for _, x := range asArr(res["list"]) {
		o := x.(map[string]any)
		if o["id"] == did.String() {
			app = o
		} else {
			browser = o
		}
	}
	if app == nil || browser == nil {
		t.Fatalf("the list lacks the app or the browser: %v", res)
	}
	if app["kind"] != "app" || app["clientName"] != "Mailroom app" || app["clientHost"] != "apps.example.com" ||
		app["platform"] != "ios" || app["expired"] != false || app["isCurrent"] != false {
		t.Errorf("the app row = %v", app)
	}
	// Names are text: stored and returned verbatim as a string, never interpreted.
	if app["deviceName"] != "Test <b>phone</b>" {
		t.Errorf("deviceName = %v", app["deviceName"])
	}
	if browser["kind"] != "browser" || browser["clientName"] != nil || browser["isCurrent"] != true {
		t.Errorf("the browser row = %v", browser)
	}
	// An expired device (newest refresh token expired) is listed as expired.
	if _, err := h.super.Exec(context.Background(), `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute'
		WHERE session_id = $1 AND kind = 'refresh'`, did.String()); err != nil {
		t.Fatal(err)
	}
	res = callCtx(t, bctx, h.api.signedInDeviceGet, user, map[string]any{})
	for _, x := range asArr(res["list"]) {
		if o := x.(map[string]any); o["id"] == did.String() && o["expired"] != true {
			t.Errorf("an expired device is not marked expired: %v", o)
		}
	}
}

func TestDeviceMayOnlySignItselfOut(t *testing.T) {
	h := newAPIHarness(t)
	user := seedAPIUser(t, h.super, "dv"+store.NewULID().String()).UserID
	bsess, _ := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	d1, d1ctx := makeDevice(t, h, user, "one")
	d2, _ := makeDevice(t, h, user, "two")
	var revoked []ulid.ULID
	h.api.sessionRevoker = func(_, sid ulid.ULID, _ []byte) { revoked = append(revoked, sid) }
	defer func() { h.api.sessionRevoker = nil }()

	res := callCtx(t, d1ctx, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{bsess.String(), d2.String(), "*others*"}})
	for _, id := range []string{bsess.String(), d2.String(), "*others*"} {
		if !mapHasKey(res, "notDestroyed", id) {
			t.Errorf("a device destroying %s = %v, want notDestroyed", id, res)
		}
	}
	for _, id := range []ulid.ULID{bsess, d2, d1} {
		if r := sessionRevokedReason(t, h, id); r != "" {
			t.Errorf("session %s was revoked (%s) by a device that may only sign itself out", id, r)
		}
	}
	// Itself: works, revokes its tokens, and hands the sealed provider token to
	// the revoker.
	res = callCtx(t, d1ctx, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{d1.String()}})
	if !strInArr(res["destroyed"], d1.String()) {
		t.Fatalf("a device signing itself out = %v", res)
	}
	if r := sessionRevokedReason(t, h, d1); r != store.SessionRevokedSignedOutElsewhere {
		t.Errorf("the device's revoked_reason = %q", r)
	}
	if len(revoked) != 1 || revoked[0] != d1 {
		t.Errorf("provider revocation ran for %v, want the device", revoked)
	}
	var live int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.device_tokens WHERE session_id = $1 AND revoked_at IS NULL`, d1.String()).Scan(&live)
	if live != 0 {
		t.Errorf("signing out left %d live tokens", live)
	}
	// A browser session CAN end an app (and "*others*" ends every other session).
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.6", nil)
	res = callCtx(t, bctx, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{d2.String()}})
	if !strInArr(res["destroyed"], d2.String()) {
		t.Errorf("the browser could not sign out an app: %v", res)
	}
}

// Under dev-auth (no browser session) the list shows apps and destroy works on an
// app row, including the current one (ADR-061 section 9).
func TestDevAuthCanListAndDestroyApps(t *testing.T) {
	h := newAPIHarness(t)
	user := seedAPIUser(t, h.super, "dv"+store.NewULID().String()).UserID
	did, _ := makeDevice(t, h, user, "dev")
	plain := context.Background() // dev-auth: no session at all
	res := callCtx(t, plain, h.api.signedInDeviceGet, user, map[string]any{})
	found := false
	for _, x := range asArr(res["list"]) {
		if x.(map[string]any)["id"] == did.String() {
			found = true
		}
	}
	if !found {
		t.Fatalf("dev-auth's list lacks the app: %v", res)
	}
	res = callCtx(t, plain, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{did.String()}})
	if !strInArr(res["destroyed"], did.String()) {
		t.Errorf("dev-auth could not destroy an app row: %v", res)
	}
	// "*others*" with no current session does nothing.
	d2, _ := makeDevice(t, h, user, "dev2")
	callCtx(t, plain, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{"*others*"}})
	if r := sessionRevokedReason(t, h, d2); r != "" {
		t.Errorf("*others* without a session revoked an app (%s)", r)
	}
}

func TestAppDeviceGetDescribesTheCaller(t *testing.T) {
	h := newAPIHarness(t)
	user := seedAPIUser(t, h.super, "dv"+store.NewULID().String()).UserID
	did, dctx := makeDevice(t, h, user, "Phone")
	res := callCtx(t, dctx, h.api.appDeviceGet, user, map[string]any{})
	dev, _ := res["device"].(map[string]any)
	if dev["id"] != did.String() || dev["isCurrent"] != true || dev["deviceName"] != "Phone" {
		t.Errorf("AppDevice/get = %v", res)
	}
	// A browser session is refused the method even if it reached the handler.
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	if _, mErr := h.api.appDeviceGet(bctx, user, mustJSON(t, map[string]any{})); mErr == nil || !strings.Contains(mErr.Description, "only to the Mailroom app") {
		t.Errorf("AppDevice/get by a browser = %+v", mErr)
	}
}

// An app that gave no device name has none stored; a row from before 2.2 holds the
// English words. Both read as unnamed, in the list and in Activity (#450).
func TestUnnamedDeviceIsMarkedInTheListAndActivity(t *testing.T) {
	h := newAPIHarness(t)
	user := seedAPIUser(t, h.super, "dv"+store.NewULID().String()).UserID
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	names := map[string]string{}
	for _, name := range []string{"", store.LegacyUnnamedDevice, "Phone"} {
		id, _ := makeDevice(t, h, user, name)
		names[id.String()] = name
		if err := h.store.UserTx(context.Background(), user, func(tx *store.UserTx) error {
			return tx.AuditDevice(context.Background(), store.DeviceAuditSignIn, id, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	seen := 0
	for _, x := range asArr(callCtx(t, bctx, h.api.signedInDeviceGet, user, map[string]any{})["list"]) {
		o := x.(map[string]any)
		name, app := names[o["id"].(string)]
		if !app {
			if o["browser"] != "Firefox" || o["system"] != "Linux" {
				t.Errorf("the browser row = %v", o)
			}
			continue
		}
		seen++
		if unnamed := name != "Phone"; (o["deviceUnnamed"] == true) != unnamed || (unnamed && o["deviceName"] != "Unnamed device") {
			t.Errorf("stored name %q: %v", name, o)
		}
	}
	if seen != 3 {
		t.Fatalf("saw %d app devices, want 3", seen)
	}
	got := map[any]int{}
	for _, x := range asArr(callCtx(t, bctx, h.api.activityList, user, map[string]any{"limit": 100})["list"]) {
		if o := x.(map[string]any); o["kind"] == "app_device" {
			got[o["deviceName"]]++
		}
	}
	if got[nil] != 2 || got["Phone"] != 1 {
		t.Errorf("Activity device names = %v, want two unnamed and one Phone", got)
	}
}
