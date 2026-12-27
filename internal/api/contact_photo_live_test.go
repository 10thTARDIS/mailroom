// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration && carddavlive

package api

// Contact photos (#343) with the servers of address_book_live_test.go: a photo
// is by far the longest line in a card, and a server may fold, move or rewrite
// it. And a link to a photo is never opened, which only a server that is allowed
// and counts its visitors can show.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mailroom/internal/addressbook"
	"mailroom/internal/auth"
	"mailroom/internal/carddav"
	"mailroom/internal/vcard"
)

func TestLiveAddressBookPhotos(t *testing.T) {
	server, home, password := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER"), os.Getenv("MAILROOM_TEST_CARDDAV_HOME"), os.Getenv("MAILROOM_TEST_CARDDAV_PASSWORD")
	if server == "" || os.Getenv("MAILROOM_TEST_APP_URL") == "" {
		t.Fatal("no server or no database: run scripts/carddav-live-test.sh")
	}
	var visits atomic.Int32
	tracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { visits.Add(1) }))
	defer tracker.Close()

	host, _, _ := strings.Cut(server, ":")
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	conn := &addressbook.Connector{Keys: fakeMasterKeys{}, Transport: carddav.NewTransport([]string{host, "127.0.0.1"})}
	WithAddressBooks(conn)(h.api)
	runner := conn.NewRunner(h.store, slog.New(slog.NewTextHandler(t.Output(), nil)))
	ctx := context.Background()
	now := time.Now()
	pass := func() {
		t.Helper()
		now = now.Add(16 * time.Minute)
		if err := runner.Pass(ctx, a.UserID, now); err != nil {
			t.Fatal(err)
		}
	}
	phone := func(method, name string, lines ...string) []byte {
		t.Helper()
		body := ""
		if lines != nil {
			body = "BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
		}
		req, err := http.NewRequestWithContext(ctx, method, "https://"+server+home+"phone/"+name, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("ada", password)
		req.Header.Set("Content-Type", "text/vcard")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		msg, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, name, resp.StatusCode, msg)
		}
		return msg
	}
	colors := map[string]color.RGBA{"red": {0xFF, 0, 0, 0xFF}, "green": {0, 0xFF, 0, 0xFF}, "blue": {0, 0, 0xFF, 0xFF}}
	line := func(name string) string {
		return "PHOTO;ENCODING=b;TYPE=PNG:" + base64.StdEncoding.EncodeToString(pngOf(colors[name], 300, 300))
	}
	colorOf := func(raw []byte) string {
		m, err := jpeg.Decode(bytes.NewReader(raw))
		if err != nil {
			return "not a JPEG"
		}
		r, g, b, _ := m.At(9, 9).RGBA()
		switch max(r, g, b) {
		case r:
			return "red"
		case g:
			return "green"
		}
		return "blue"
	}

	phone("PUT", "photo-ann.vcf", "UID:photo-ann", "FN:Ann", "N:;Ann;;;", "EMAIL:ann@photos.example", line("red"), "TITLE:Baker")
	phone("PUT", "photo-bo.vcf", "UID:photo-bo", "FN:Bo", "N:;Bo;;;", "EMAIL:bo@photos.example", "PHOTO;VALUE=uri:"+tracker.URL+"/bo.jpg")
	phone("PUT", "photo-cy.vcf", "UID:photo-cy", "FN:Cy", "N:;Cy;;;", "EMAIL:cy@photos.example", "TITLE:Miller")
	res := call(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"create": map[string]any{"n": map[string]any{
		"serverUrl": server, "username": "ada", "password": password}}})
	if len(res["created"].(map[string]any)) != 1 {
		t.Fatalf("connect: %v", res)
	}
	for _, b := range call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any) {
		if b := b.(map[string]any); strings.EqualFold(b["name"].(string), "phone") {
			call(t, h.api.addressBookSet, a.UserID, map[string]any{"update": map[string]any{b["id"].(string): map[string]any{"syncEnabled": true}}})
		}
	}
	pass()

	as := auth.DevAuth(h.api.Handler(), a.UserID)
	// shown is the color and the source of what the contact shows, or "link" or "".
	shown := func(who string) string {
		t.Helper()
		id := contactID(t, h.apiHarness, a.UserID, who+"@photos.example")
		o := call(t, h.api.contactGet, a.UserID, map[string]any{"ids": []string{id}})["list"].([]any)[0].(map[string]any)
		p, ok := o["photo"].(map[string]any)
		if !ok {
			return map[bool]string{true: "link"}[o["photoIsLink"].(bool)]
		}
		rec := serve(as, "GET", "/jmap/download/"+a.UserID.String()+"/"+p["blobId"].(string)+"/photo.jpg")
		return colorOf(rec.Body.Bytes()) + " " + p["source"].(string)
	}
	is := func(step, who, want string) {
		t.Helper()
		if got := shown(who); got != want {
			t.Errorf("%s: %s shows %q, want %q", step, who, got, want)
		}
	}
	// there is the photo in the card on the server: a color for one of ours.
	there := func(who, keep string) string {
		t.Helper()
		raw := phone("GET", "photo-"+who+".vcf")
		if !strings.Contains(string(raw), keep) {
			t.Errorf("%s's card lost %s", who, keep)
		}
		card, err := vcard.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		data, link := card.Photo()
		switch {
		case link:
			return "link"
		case data == nil:
			return ""
		}
		return colorOf(data)
	}
	choose := func(who, name string) {
		t.Helper()
		var blob any
		if name != "" {
			rec := httptest.NewRecorder()
			as.ServeHTTP(rec, httptest.NewRequest("POST", "/jmap/upload/"+a.UserID.String()+"/", bytes.NewReader(pngOf(colors[name], 900, 600))))
			var up struct{ BlobID string }
			if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil || up.BlobID == "" {
				t.Fatalf("upload: %d %s", rec.Code, rec.Body)
			}
			blob = up.BlobID
		}
		id := contactID(t, h.apiHarness, a.UserID, who+"@photos.example")
		r := call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"photo": blob}}})
		if len(r["updated"].(map[string]any)) != 1 {
			t.Fatalf("choose: %v", r)
		}
	}
	quiet := func(step string) {
		t.Helper()
		rows := func() (n int) {
			if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1`, a.UserID.String()).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := rows()
		pass()
		if n := rows() - before; n != 0 {
			t.Errorf("%s: a sync with nothing new wrote %d change rows", step, n)
		}
	}

	is("read", "ann", "red addressBook")
	is("read", "bo", "link")
	is("read", "cy", "")
	quiet("read")

	phone("PUT", "photo-ann.vcf", "UID:photo-ann", "FN:Ann", "N:;Ann;;;", "EMAIL:ann@photos.example", line("green"), "TITLE:Baker")
	pass()
	is("changed on the phone", "ann", "green addressBook")

	choose("cy", "blue")
	is("chosen", "cy", "blue mailroom")
	pass()
	pass()
	is("sent", "cy", "blue addressBook")
	if got := there("cy", "TITLE:Miller"); got != "blue" {
		t.Errorf("cy's card has %q", got)
	}
	quiet("sent")

	if n := visits.Load(); n != 0 {
		t.Errorf("the link was opened %d times", n)
	}
	choose("bo", "red")
	choose("ann", "")
	pass()
	pass()
	is("instead of a link", "bo", "red addressBook")
	is("removed", "ann", "")
	if bo, ann := there("bo", "bo@photos.example"), there("ann", "TITLE:Baker"); bo != "red" || ann != "" {
		t.Errorf("the cards have %q and %q", bo, ann)
	}
	quiet("removed")
	if n := visits.Load(); n != 0 {
		t.Errorf("the link was opened %d times", n)
	}

	// The counter does count.
	resp, err := http.DefaultClient.Get(tracker.URL + "/bo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if visits.Load() != 1 {
		t.Error("a visit was not counted")
	}
}
