// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/auth"
	"mailroom/internal/store"
)

func pngOf(c color.RGBA, w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range w * h {
		m.SetRGBA(i%w, i/w, c)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return append(b.Bytes(), "secret place"...) // after the end, where a picture's reader stops
}

func TestContactPhotoSurface(t *testing.T) {
	h := newComposeHarness(t)
	WithAddressBooks(&addressbook.Connector{Keys: fakeMasterKeys{}})(h.api)
	a, b := seedTwo(t, h.super)
	run := strings.ToLower(store.NewULID().String())
	seedContact(t, h.apiHarness, a.UserID, "Ann", "ann-"+run+"@corp.test", "")
	id := contactIDFor(t, h.apiHarness, a.UserID, "ann-"+run+"@corp.test").String()

	as := func(u ulid.ULID) http.Handler { return auth.DevAuth(h.api.Handler(), u) }
	upload := func(u ulid.ULID, raw []byte) string {
		t.Helper()
		rec := httptest.NewRecorder()
		as(u).ServeHTTP(rec, httptest.NewRequest("POST", "/jmap/upload/"+u.String()+"/", bytes.NewReader(raw)))
		var res struct{ BlobID string }
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.BlobID == "" {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body)
		}
		return res.BlobID
	}
	download := func(u ulid.ULID, blob string) *httptest.ResponseRecorder {
		return serve(as(u), "GET", "/jmap/download/"+u.String()+"/"+blob+"/photo.jpg?type=text/html")
	}
	set := func(v any) map[string]any {
		t.Helper()
		return call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"photo": v}}})
	}
	get := func(ctx context.Context) map[string]any {
		t.Helper()
		raw, mErr := h.api.contactGet(ctx, a.UserID, json.RawMessage(`{"ids":["`+id+`"]}`))
		if mErr != nil {
			t.Fatal(mErr)
		}
		var res struct{ List []map[string]any }
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatal(err)
		}
		return res.List[0]
	}
	if o := get(t.Context()); o["photo"] != nil || o["photoIsLink"] != false {
		t.Fatalf("at first: %v", o)
	}

	red := color.RGBA{0xFF, 0, 0, 0xFF}
	up := upload(a.UserID, pngOf(red, 900, 600))
	if res := set(up); len(res["updated"].(map[string]any)) != 1 || res["oldState"] == res["newState"] {
		t.Fatalf("set: %v", res)
	}
	p := get(t.Context())["photo"].(map[string]any)
	if p["source"] != "mailroom" {
		t.Errorf("photo: %v", p)
	}
	rec := download(a.UserID, p["blobId"].(string))
	head := rec.Header()
	if rec.Code != 200 || head.Get("Content-Type") != "image/jpeg" || head.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(head.Get("Content-Disposition"), "attachment") || !strings.Contains(head.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("download: %d %v", rec.Code, head)
	}
	if m, err := jpeg.DecodeConfig(bytes.NewReader(rec.Body.Bytes())); err != nil || m.Width != 512 || m.Height != 341 || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("the bytes: %v %v", m, err)
	}

	// Theirs only, and never for an API key.
	if rec := download(b.UserID, p["blobId"].(string)); rec.Code != http.StatusNotFound {
		t.Errorf("another account's photo: %d", rec.Code)
	}
	key := withPrincipal(t.Context(), &keyPrincipal{key: store.APIKey{Name: "agent"}})
	if o := get(key); hasKey(o, "photo") || hasKey(o, "photoIsLink") || !hasKey(o, "notes") {
		t.Errorf("a key sees %v", o)
	}
	rec = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil).WithContext(key)
	h.api.servePhoto(rec, r, a.UserID, strings.TrimPrefix(p["blobId"].(string), photoBlobPrefix))
	if rec.Code != http.StatusNotFound {
		t.Errorf("a key downloads it: %d", rec.Code)
	}
	raw, mErr := h.api.contactSet(key, a.UserID, json.RawMessage(`{"update":{"`+id+`":{"photo":null}}}`))
	if mErr != nil || !strings.Contains(string(raw), `"forbidden"`) || get(t.Context())["photo"] == nil {
		t.Errorf("a key removes it: %s %v", raw, mErr)
	}

	if _, mErr := h.api.contactQuery(key, a.UserID, json.RawMessage(`{"filter":{"hasPhoto":true}}`)); mErr == nil || mErr.Type != errForbidden {
		t.Errorf("a key asks who has one: %v", mErr)
	}
	if ids := call(t, h.api.contactQuery, a.UserID, map[string]any{"filter": map[string]any{"hasPhoto": true}})["ids"].([]any); len(ids) != 1 || ids[0] != id {
		t.Errorf("who has a photo: %v", ids)
	}

	// The upload is gone, and with it what it said of the place.
	if rec := download(a.UserID, up); rec.Code != http.StatusNotFound {
		t.Errorf("the upload is still there: %d", rec.Code)
	}

	// What can't be one leaves the photo alone.
	var message string
	if err := h.super.QueryRow(t.Context(), `SELECT encode(content_hash, 'hex') FROM app.messages WHERE user_id = $1 LIMIT 1`, a.UserID.String()).Scan(&message); err != nil {
		t.Fatal(err)
	}
	theirs := upload(b.UserID, pngOf(red, 10, 10))
	for why, v := range map[string]any{
		"svg": upload(a.UserID, []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)), "another account's upload": theirs,
		"used already": up, "a photo": p["blobId"], "a part": up + ".1", "no text": 5, "an object": p, "a message": message, "nonsense": "x",
		"many pixels": upload(a.UserID, pngOf(red, 25_000, 1000)),
	} {
		res := set(v)
		no, _ := res["notUpdated"].(map[string]any)[id].(map[string]any)
		if no["type"] != setInvalidProps || !strings.Contains(mustJSONString(t, no["properties"]), "photo") || res["oldState"] != res["newState"] {
			t.Errorf("%s: %v", why, res)
		}
	}
	if now := get(t.Context())["photo"].(map[string]any); now["blobId"] != p["blobId"] {
		t.Errorf("a refused photo changed it: %v", now)
	}
	if rec := download(b.UserID, theirs); rec.Code != 200 {
		t.Errorf("the other account's upload: %d", rec.Code)
	}

	svg := upload(a.UserID, []byte(`<svg id="2"/>`))
	set(svg)
	if rec := download(a.UserID, svg); rec.Code != http.StatusNotFound {
		t.Errorf("an upload that is no photo stays: %d", rec.Code)
	}

	// A bad property next to it changes neither.
	next := upload(a.UserID, pngOf(red, 20, 20))
	res := call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"photo": next, "fax": 1}}})
	if len(res["notUpdated"].(map[string]any)) != 1 || get(t.Context())["photo"].(map[string]any)["blobId"] != p["blobId"] {
		t.Errorf("with a bad property: %v", res)
	}

	if res := set(nil); len(res["updated"].(map[string]any)) != 1 || get(t.Context())["photo"] != nil {
		t.Errorf("remove: %v", res)
	}
	if rec := download(a.UserID, p["blobId"].(string)); rec.Code != http.StatusNotFound {
		t.Errorf("a removed photo is served: %d", rec.Code)
	}

	// With a new contact.
	res = call(t, h.api.contactSet, a.UserID, map[string]any{"create": map[string]any{"n": map[string]any{"userName": "New", "photo": next}}})
	made, _ := res["created"].(map[string]any)["n"].(map[string]any)
	if made["photo"] == nil {
		t.Errorf("create: %v", res)
	}
	many := map[string]any{}
	for range maxPhotosPerSet + 2 {
		many[store.NewULID().String()] = map[string]any{"photo": "x"}
	}
	n := strings.Count(mustJSONString(t, call(t, h.api.contactSet, a.UserID, map[string]any{"update": many})), "at most 10 photos")
	if n != 2 {
		t.Errorf("%d of %d were over the limit", n, len(many))
	}
}
