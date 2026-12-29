// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// AppDevice/setPush (#293, ADR-075): an app registers the phone it runs on. Each test
// reads app.push_subscriptions itself, because the method never returns the endpoint.

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/store"
)

func newPushHarness(t *testing.T) *apiHarness {
	h := newAPIHarness(t)
	h.api.vapidPublicKey = "BTestKey"
	return h
}

func phoneKeys(t *testing.T) map[string]any {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		"auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}
}

func pushArg(p any) map[string]any { return map[string]any{"push": p} }

// pushRows is session:endpoint of each stored registration, read past the API.
func pushRows(t *testing.T, h *apiHarness, user ulid.ULID) map[string]string {
	t.Helper()
	rows, err := h.super.Query(context.Background(),
		`SELECT endpoint, COALESCE(session_id::text, '') FROM app.push_subscriptions WHERE user_id = $1`, user.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var e, s string
		if err := rows.Scan(&e, &s); err != nil {
			t.Fatal(err)
		}
		out[e] = s
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	return out
}

func activePush(t *testing.T, h *apiHarness, user ulid.ULID) int {
	t.Helper()
	n := 0
	if err := h.store.UserTx(context.Background(), user, func(tx *store.UserTx) error {
		l, err := tx.ListActivePushSubscriptions(context.Background())
		n = len(l)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

const (
	phone1 = "https://push.example.com/phone-1"
	phone2 = "https://push.example.com/phone-2"
)

func TestDevicePushRegisterReplaceChangeAndStop(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	did, dctx := makeDevice(t, h, user, "Test phone")
	set := func(p any) map[string]any {
		t.Helper()
		res := callCtx(t, dctx, h.api.appDeviceSetPush, user, pushArg(p))
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), "push.example.com") || strings.Contains(string(raw), "p256dh") {
			t.Errorf("the answer carries the endpoint or the keys: %s", raw)
		}
		o, _ := res["push"].(map[string]any)
		return o
	}

	first := set(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)})
	if first["notifyMode"] != "all" || first["showMessage"] != false || first["expiredAt"] != nil {
		t.Fatalf("a new registration = %v, want all messages and no sender or subject", first)
	}
	if got := pushRows(t, h, user); len(got) != 1 || got[phone1] != did.String() {
		t.Fatalf("stored %v, want phone-1 bound to the device", got)
	}

	// Only the choices: the endpoint stays.
	changed := set(map[string]any{"notifyMode": "vip", "showMessage": true})
	if changed["id"] != first["id"] || changed["notifyMode"] != "vip" || changed["showMessage"] != true {
		t.Errorf("after a change of choices: %v", changed)
	}
	// One choice leaves the other.
	if o := set(map[string]any{"notifyMode": "all"}); o["notifyMode"] != "all" || o["showMessage"] != true {
		t.Errorf("changing notifyMode alone = %v", o)
	}
	if o := set(map[string]any{"showMessage": false}); o["notifyMode"] != "all" || o["showMessage"] != false {
		t.Errorf("changing showMessage alone = %v", o)
	}
	set(map[string]any{"notifyMode": "vip", "showMessage": true})

	// Keys alone would be dropped without a word: refused, also with a registration.
	if _, mErr := h.api.appDeviceSetPush(dctx, user, mustJSON(t, pushArg(map[string]any{"keys": phoneKeys(t)}))); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("keys without an endpoint: %+v, want invalidArguments", mErr)
	}

	// The phone got a new endpoint: the old one goes, the choices stay.
	if o := set(map[string]any{"endpoint": phone2, "keys": phoneKeys(t)}); o["notifyMode"] != "vip" || o["showMessage"] != true {
		t.Errorf("a new endpoint changed the choices: %v", o)
	}
	if got := pushRows(t, h, user); len(got) != 1 || got[phone2] != did.String() {
		t.Errorf("after replacing: %v, want only phone-2", got)
	}

	// The device reads it back, and so does the list of devices in a browser.
	dev := callCtx(t, dctx, h.api.appDeviceGet, user, map[string]any{})["device"].(map[string]any)
	if p, _ := dev["push"].(map[string]any); p["notifyMode"] != "vip" || p["showMessage"] != true {
		t.Errorf("AppDevice/get push = %v", dev["push"])
	}
	bid, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	seen := 0
	for _, x := range asArr(callCtx(t, bctx, h.api.signedInDeviceGet, user, map[string]any{})["list"]) {
		o := x.(map[string]any)
		p, present := o["push"]
		switch o["id"] {
		case did.String():
			seen++
			if m, _ := p.(map[string]any); m["notifyMode"] != "vip" {
				t.Errorf("the device's push in the list = %v", p)
			}
		case bid.String():
			seen++
			if !present || p != nil {
				t.Errorf("a browser that registered nothing has push = %v (present %v), want null", p, present)
			}
		}
	}
	if seen != 2 {
		t.Errorf("the list showed %d of the two devices", seen)
	}

	if _, mErr := h.api.appDeviceSetPush(dctx, user, json.RawMessage(`{"push":null}`)); mErr != nil {
		t.Fatalf("stop: %+v", mErr)
	}
	if got := pushRows(t, h, user); len(got) != 0 {
		t.Errorf("after stopping: %v", got)
	}
}

func TestDevicePushRefusals(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	_, dctx := makeDevice(t, h, user, "Test phone")
	good := phoneKeys(t)
	short := map[string]any{"p256dh": good["p256dh"], "auth": "AAAA"}
	for name, args := range map[string]any{
		"no push at all":             map[string]any{},
		"an empty object":            pushArg(map[string]any{}),
		"choices, nothing to change": pushArg(map[string]any{"showMessage": true}),
		"an endpoint without keys":   pushArg(map[string]any{"endpoint": phone1}),
		"keys without an endpoint":   pushArg(map[string]any{"keys": good}),
		"plain http":                 pushArg(map[string]any{"endpoint": "http://push.example.com/x", "keys": good}),
		"a private address":          pushArg(map[string]any{"endpoint": "https://127.0.0.1/x", "keys": good}),
		"a bad public key":           pushArg(map[string]any{"endpoint": phone1, "keys": map[string]any{"p256dh": "AAAA", "auth": good["auth"]}}),
		"a short secret":             pushArg(map[string]any{"endpoint": phone1, "keys": short}),
		"an unknown mode":            pushArg(map[string]any{"endpoint": phone1, "keys": good, "notifyMode": "loud"}),
		"a misspelled choice":        pushArg(map[string]any{"endpoint": phone1, "keys": good, "showMesage": true}),
	} {
		if _, mErr := h.api.appDeviceSetPush(dctx, user, mustJSON(t, args)); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %+v, want invalidArguments", name, mErr)
		}
	}
	h.api.vapidPublicKey = ""
	if _, mErr := h.api.appDeviceSetPush(dctx, user, mustJSON(t, pushArg(map[string]any{"endpoint": phone1, "keys": good}))); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("without notifications on the server: %+v, want forbidden", mErr)
	}
	if got := pushRows(t, h, user); len(got) != 0 {
		t.Errorf("a refused call stored %v", got)
	}
}

// Only a device registers a phone: through invoke, where each kind of caller is told
// apart, and in the handler, which is the second layer.
func TestOnlyADeviceRegistersAPhone(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	_, dctx := makeDevice(t, h, user, "Test phone")
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	keyCtx := withPrincipal(auth.ContextWithKeyForTest(context.Background(), user, ulid.Make()),
		newPrincipal(store.APIKey{ID: ulid.Make(), Scopes: allScopes}, ""))
	args := mustJSON(t, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))
	for name, ctx := range map[string]context.Context{"a browser": bctx, "a key": keyCtx, "nobody": context.Background()} {
		if _, mErr := h.api.invoke(ctx, user, "AppDevice/setPush", args, h.api.appDeviceSetPush); mErr == nil || mErr.Type != errForbidden {
			t.Errorf("%s through invoke: %+v, want forbidden", name, mErr)
		}
		if _, mErr := h.api.appDeviceSetPush(ctx, user, args); mErr == nil || mErr.Type != errForbidden {
			t.Errorf("%s at the handler: %+v, want forbidden", name, mErr)
		}
	}
	if got := pushRows(t, h, user); len(got) != 0 {
		t.Fatalf("a caller that is not a device stored %v", got)
	}
	if _, mErr := h.api.invoke(dctx, user, "AppDevice/setPush", args, h.api.appDeviceSetPush); mErr != nil {
		t.Fatalf("the device itself: %+v", mErr)
	}
	// The browser's own method still refuses the device.
	if _, mErr := h.api.pushSet(dctx, user, mustJSON(t, map[string]any{})); mErr == nil || mErr.Type != errBrowserRequired {
		t.Errorf("WebPushSubscription/set by a device: %+v, want browserRequired", mErr)
	}
}

// Two devices of one person: each has its own registration, and signing one out takes
// only its own.
func TestSigningADeviceOutRemovesItsPhone(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	d1, c1 := makeDevice(t, h, user, "one")
	d2, c2 := makeDevice(t, h, user, "two")
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	callCtx(t, c1, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))
	callCtx(t, c2, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone2, "keys": phoneKeys(t)}))
	if n := activePush(t, h, user); n != 2 {
		t.Fatalf("%d active registrations before signing out, want 2", n)
	}
	callCtx(t, bctx, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{d1.String()}})
	if got := pushRows(t, h, user); len(got) != 1 || got[phone2] != d2.String() {
		t.Errorf("after signing out the first device: %v, want only the second's", got)
	}
	// A request that was already on its way when the device was signed out.
	if _, mErr := h.api.appDeviceSetPush(c1, user, mustJSON(t, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("registering after the sign-out: %+v, want forbidden", mErr)
	}
	if got := pushRows(t, h, user); len(got) != 1 {
		t.Errorf("a signed-out device registered: %v", got)
	}
	// The device signing itself out does the same.
	callCtx(t, c2, h.api.signedInDeviceSet, user, map[string]any{"destroy": []string{d2.String()}})
	if got := pushRows(t, h, user); len(got) != 0 {
		t.Errorf("after the second signed itself out: %v", got)
	}
}

// A registration and a sign-out at the same time: the sign-out waits for the
// registration and then deletes it. Without the lock it would finish first, find
// nothing to delete, and the phone would stay registered.
func TestSignOutWaitsForARegistration(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	did, _ := makeDevice(t, h, user, "racing")
	ctx := context.Background()
	signedOut := make(chan error, 1)
	if err := h.store.UserTx(ctx, user, func(tx *store.UserTx) error {
		if _, err := tx.SetDevicePush(ctx, store.PushSubscriptionInput{Endpoint: phone1, KeysP256dh: "k", KeysAuth: "a", SessionID: &did}); err != nil {
			return err
		}
		go func() {
			signedOut <- h.store.UserTx(ctx, user, func(tx2 *store.UserTx) error {
				_, err := tx2.RevokeDevice(ctx, did, store.SessionRevokedSignedOutElsewhere)
				return err
			})
		}()
		select {
		case err := <-signedOut:
			t.Errorf("the sign-out finished while a registration was open (%v)", err)
			signedOut <- err
		case <-time.After(400 * time.Millisecond):
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-signedOut; err != nil {
		t.Fatal(err)
	}
	if got := pushRows(t, h, user); len(got) != 0 {
		t.Errorf("the phone is still registered after the sign-out: %v", got)
	}
}

// An app whose sign-in lapsed is refused if it calls, so it is not told about mail
// either. A live one next to it is.
func TestALapsedDeviceIsNotNotified(t *testing.T) {
	h := newPushHarness(t)
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	d1, c1 := makeDevice(t, h, user, "lapses")
	_, c2 := makeDevice(t, h, user, "stays")
	callCtx(t, c1, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))
	callCtx(t, c2, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone2, "keys": phoneKeys(t)}))
	if n := activePush(t, h, user); n != 2 {
		t.Fatalf("%d active, want 2", n)
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute'
		WHERE session_id = $1 AND kind = 'refresh'`, d1.String()); err != nil {
		t.Fatal(err)
	}
	if n := activePush(t, h, user); n != 1 {
		t.Errorf("%d active after one lapsed, want 1", n)
	}
	// A browser session has no refresh token of this kind and still counts.
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	callCtx(t, bctx, h.api.pushSet, user, map[string]any{"create": map[string]any{"b": map[string]any{
		"endpoint": "https://push.example.com/browser", "keys": phoneKeys(t)}}})
	if n := activePush(t, h, user); n != 2 {
		t.Errorf("%d active with a browser added, want 2", n)
	}
}

// Two people on one phone: the same endpoint, two registrations. Neither sees or
// removes the other's.
func TestTwoPeopleOnOnePhone(t *testing.T) {
	h := newPushHarness(t)
	a := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	b := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	da, ca := makeDevice(t, h, a, "shared")
	db, cb := makeDevice(t, h, b, "shared")
	callCtx(t, ca, h.api.appDeviceSetPush, a, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))
	callCtx(t, cb, h.api.appDeviceSetPush, b, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t), "showMessage": true}))
	if o := callCtx(t, ca, h.api.appDeviceGet, a, map[string]any{})["device"].(map[string]any)["push"].(map[string]any); o["showMessage"] != false {
		t.Errorf("one person's choice reached the other's registration: %v", o)
	}
	callCtx(t, ca, h.api.appDeviceSetPush, a, pushArg(nil))
	if got := pushRows(t, h, a); len(got) != 0 {
		t.Errorf("A's = %v after stopping", got)
	}
	if got := pushRows(t, h, b); got[phone1] != db.String() {
		t.Errorf("B's = %v, want it untouched by A's stop (A's device %s)", got, da)
	}
}

// Below the API: the store refuses a browser's session, names the registration after
// the device, and does not count a leftover of a signed-out one.
func TestDevicePushInTheStore(t *testing.T) {
	h := newPushHarness(t)
	ctx := context.Background()
	user := seedAPIUser(t, h.super, "dp"+store.NewULID().String()).UserID
	bid, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	did, dctx := makeDevice(t, h, user, "Test phone")
	if err := h.store.UserTx(ctx, user, func(tx *store.UserTx) error {
		_, err := tx.SetDevicePush(ctx, store.PushSubscriptionInput{Endpoint: phone1, KeysP256dh: "k", KeysAuth: "a", SessionID: &bid})
		if !errors.Is(err, store.ErrNotAppDevice) {
			t.Errorf("a browser's session: %v, want ErrNotAppDevice", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	callCtx(t, dctx, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))
	list := asArr(callCtx(t, bctx, h.api.pushGet, user, map[string]any{})["list"])
	if len(list) != 1 || list[0].(map[string]any)["deviceName"] != "Test phone" {
		t.Errorf("the browser's list of registrations = %v, want the phone by its name", list)
	}
	// A row that a sign-out somehow left behind.
	if n := activePush(t, h, user); n != 1 {
		t.Fatalf("%d active, want 1", n)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.sessions SET revoked_at = now(), revoked_reason = 'signed_out' WHERE id = $1`, did.String()); err != nil {
		t.Fatal(err)
	}
	if n := activePush(t, h, user); n != 0 {
		t.Errorf("%d active after the session was revoked, want 0", n)
	}
}

// A phone that nothing can send to (#308): it registers without an address, fetches, and
// what it has shown is gone. Without a VAPID key too, since nothing is sent.
func TestDeviceCollects(t *testing.T) {
	h := newAPIHarness(t)
	ctx := context.Background()
	user := seedAPIUser(t, h.super, "dc"+store.NewULID().String()).UserID
	did, dctx := makeDevice(t, h, user, "Test phone")
	for _, bad := range []map[string]any{
		{"collect": false},
		{"collect": true, "endpoint": phone1, "keys": phoneKeys(t)},
		{"collect": true, "keys": phoneKeys(t)},
	} {
		if _, mErr := h.api.appDeviceSetPush(dctx, user, mustJSON(t, pushArg(bad))); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%v: %+v, want invalidArguments", bad, mErr)
		}
	}
	collect := func(shown ...any) (push map[string]any, titles []string, ids []any) {
		t.Helper()
		if shown == nil {
			shown = []any{}
		}
		res := callCtx(t, dctx, h.api.appDeviceCollect, user, map[string]any{"shown": shown})
		push, _ = res["push"].(map[string]any)
		for _, x := range asArr(res["list"]) {
			o := x.(map[string]any)
			titles = append(titles, o["notification"].(map[string]any)["title"].(string))
			ids = append(ids, o["id"])
		}
		return push, titles, ids
	}
	if push, titles, _ := collect(); push != nil || titles != nil {
		t.Fatalf("without a registration: %v %v", push, titles)
	}
	o := callCtx(t, dctx, h.api.appDeviceSetPush, user, pushArg(map[string]any{"collect": true, "showMessage": true}))["push"].(map[string]any)
	if o["collects"] != true || o["showMessage"] != true {
		t.Fatalf("registered = %v", o)
	}
	if got := pushRows(t, h, user); len(got) != 1 || got["collect:"+did.String()] != did.String() {
		t.Fatalf("stored %v", got)
	}

	id, err := ulid.Parse(o["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	keep := func(topic, title string) {
		t.Helper()
		if err := h.store.UserTx(ctx, user, func(tx *store.UserTx) error {
			return tx.KeepPush(ctx, id, store.PushNote{Topic: topic, Class: store.PushClassMail, Payload: json.RawMessage(`{"title":"` + title + `"}`)})
		}); err != nil {
			t.Fatal(err)
		}
	}
	keep("a", "one")
	keep("b", "two")
	_, titles, ids := collect()
	if strings.Join(titles, " ") != "one two" {
		t.Fatalf("waiting = %v", titles)
	}
	// Until it says so, they come again. The one that was replaced meanwhile stays.
	keep("b", "two again")
	if _, titles, _ = collect(ids...); strings.Join(titles, " ") != "two again" {
		t.Errorf("after both were shown and one replaced: %v", titles)
	}
	// At most 20, the newest.
	for i := range 25 {
		keep(fmt.Sprint("n", i), fmt.Sprint(i))
	}
	if _, titles, _ = collect(); len(titles) != 20 || titles[0] != "5" || titles[19] != "24" {
		t.Errorf("of 25 there wait %v", titles)
	}
	// After three days it is no news.
	if _, err := h.super.Exec(ctx, `UPDATE app.push_waiting SET created_at = now() - interval '73 hours' WHERE user_id = $1 AND topic <> 'n24'`, user.String()); err != nil {
		t.Fatal(err)
	}
	if _, titles, _ = collect(); len(titles) != 1 || titles[0] != "24" {
		t.Errorf("after three days: %v", titles)
	}
	// A carrier is there now: what waited goes with the old registration.
	h.api.vapidPublicKey = "BTestKey"
	if o := callCtx(t, dctx, h.api.appDeviceSetPush, user, pushArg(map[string]any{"endpoint": phone1, "keys": phoneKeys(t)}))["push"].(map[string]any); o["collects"] != false || o["showMessage"] != true {
		t.Errorf("with a carrier: %v", o)
	}
	if _, titles, _ = collect(); titles != nil {
		t.Errorf("still waiting: %v", titles)
	}
	for name, c := range map[string]string{"not an id": `{"shown":["x"]}`, "too many": `{"shown":[` + strings.Repeat(`"x",`, 100) + `"x"]}`} {
		if _, mErr := h.api.appDeviceCollect(dctx, user, json.RawMessage(c)); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %+v", name, mErr)
		}
	}
	_, bctx := makeSession(t, h, user, uaFirefoxLinux, "192.0.2.5", nil)
	if _, mErr := h.api.appDeviceCollect(bctx, user, json.RawMessage(`{}`)); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("a browser: %+v, want forbidden", mErr)
	}
}
