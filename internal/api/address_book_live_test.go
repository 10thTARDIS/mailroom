// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration && carddavlive

package api

// The whole way of an address book (#340): the API methods the Settings page
// calls, the real client, runner and sealing, a real Postgres, and a real
// server. Run by scripts/carddav-live-test.sh; a missing server or database
// fails it, never skips it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
)

func TestLiveAddressBookSync(t *testing.T) {
	server := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER")
	if server == "" || os.Getenv("MAILROOM_TEST_APP_URL") == "" {
		t.Fatal("no server or no database: run scripts/carddav-live-test.sh")
	}
	host, _, _ := strings.Cut(server, ":")
	// Where the server keeps ada's address books, and what she signs in with.
	home, password := os.Getenv("MAILROOM_TEST_CARDDAV_HOME"), os.Getenv("MAILROOM_TEST_CARDDAV_PASSWORD")
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	conn := &addressbook.Connector{Keys: fakeMasterKeys{}, Transport: carddav.NewTransport([]string{host})}
	WithAddressBooks(conn)(h.api)
	runner := conn.NewRunner(h.store, slog.New(slog.NewTextHandler(t.Output(), nil)))
	ctx := context.Background()
	now := time.Now()

	// What a phone does to the address book.
	phone := func(method, name string, lines ...string) string {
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
		return string(msg)
	}
	pass := func() {
		t.Helper()
		now = now.Add(16 * time.Minute)
		if err := runner.Pass(ctx, a.UserID, now); err != nil {
			t.Fatal(err)
		}
	}
	contact := func(address string) string {
		t.Helper()
		var s string
		if err := h.super.QueryRow(ctx, `SELECT COALESCE((SELECT concat_ws('|', COALESCE(c.user_display_name, c.display_name), c.saved_at IS NOT NULL,
			(SELECT string_agg(d.kind || ' ' || d.value, ', ' ORDER BY d.position) FROM app.contact_details d WHERE d.contact_id = c.id))
			FROM app.contacts c JOIN app.contact_addresses x ON x.contact_id = c.id WHERE c.user_id = $1 AND x.address = $2::citext), 'nobody')`,
			a.UserID.String(), address).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	is := func(step, address, want string) {
		t.Helper()
		if got := contact(address); got != want {
			t.Errorf("%s, %s: %q, want %q", step, address, got, want)
		}
	}
	rows := func() (n int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_type IN ('Contact', 'AddressBook', 'AddressBookAccount')`,
			a.UserID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	phone("PUT", "bo.vcf", "UID:bo", "FN:Bo Å. Berg", "N:Berg;Bo;Å.;;", "EMAIL;TYPE=INTERNET:bo@people.example", "TEL;TYPE=CELL:+47 1", "NOTE:Line one\\nline two")
	phone("PUT", "cat.vcf", "UID:cat", "FN:Cat", "N:;Cat;;;", "EMAIL:cat@people.example", "item1.ADR:;;1 Road;Town;;AB1;Land", "item1.X-ABLabel:_$!<Home>!$_")
	phone("PUT", "tel.vcf", "UID:tel", "FN:Phone Only", "N:Only;Phone;;;", "TEL:2")

	// Connect, look, and import, as the page does.
	res := call(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"create": map[string]any{"n": map[string]any{
		"serverUrl": server, "username": "ada", "password": password}}})
	created, _ := res["created"].(map[string]any)["n"].(map[string]any)
	if created == nil {
		t.Fatalf("connect: %v", res)
	}
	id := ""
	for _, b := range call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any) {
		if b := b.(map[string]any); strings.EqualFold(b["name"].(string), "phone") {
			id = b["id"].(string)
		}
	}
	pass()
	is("connected, and not switched on", "bo@people.example", "nobody")
	var look map[string]any
	for range 100 {
		if look = call(t, h.api.addressBookPreview, a.UserID, map[string]any{"addressBookId": id}); look["status"] != "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	rep, _ := look["report"].(map[string]any)
	if fmt.Sprintf("%v %v %v %v", look["status"], rep["cards"], rep["newContacts"], rep["newWithoutAddress"]) != "done 3 2 1" {
		t.Fatalf("preview: %v", look)
	}
	is("only looked at", "bo@people.example", "nobody")
	call(t, h.api.addressBookSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"syncEnabled": true}}})
	pass()
	is("imported", "bo@people.example", "Bo Å. Berg|t|phone +47 1, note Line one\nline two")
	is("imported", "cat@people.example", "Cat|t|address 1 Road, Town, AB1, Land")

	// Nothing new: nothing written.
	before := rows()
	pass()
	if n := rows(); n != before {
		t.Errorf("a quiet sync wrote %d change rows", n-before)
	}

	// An edit, an addition and a deletion on the phone.
	phone("PUT", "bo.vcf", "UID:bo", "FN:Bo Berg", "N:Berg;Bo;;;", "EMAIL:bo@people.example", "TEL;TYPE=CELL:+47 3")
	phone("PUT", "dan.vcf", "UID:dan", "FN:Dan", "N:;Dan;;;", "EMAIL:dan@people.example")
	phone("DELETE", "cat.vcf")
	before = rows()
	pass()
	is("edited", "bo@people.example", "Bo Berg|t|phone +47 3")
	is("added", "dan@people.example", "Dan|t")
	is("deleted", "cat@people.example", "Cat|f")
	if n := rows(); n != before+3 {
		t.Errorf("%d change rows for three changes", n-before)
	}

	// A card with the addresses of two people waits for an answer, and keeps it.
	phone("PUT", "both.vcf", "UID:both", "FN:Bo and Dan", "N:;Bo and Dan;;;", "EMAIL:bo@people.example", "EMAIL:dan@people.example", "EMAIL:both@people.example")
	pass()
	is("not answered", "both@people.example", "nobody")
	asked := call(t, h.api.addressBookQuestions, a.UserID, map[string]any{"addressBookId": id})
	q, _ := asked["list"].([]any)[0].(map[string]any)
	if fmt.Sprint(asked["total"], q["name"], len(q["contactIds"].([]any))) != "1Bo and Dan2" {
		t.Fatalf("questions: %v", asked)
	}
	call(t, h.api.addressBookAnswer, a.UserID, map[string]any{"cardId": q["cardId"], "contactIds": []string{}})
	is("someone else", "both@people.example", "Bo and Dan|t")
	is("someone else", "dan@people.example", "Dan|t")
	before = rows()
	pass()
	if n := rows(); n != before {
		t.Errorf("a sync after the answer wrote %d change rows", n-before)
	}

	// An edit made in Mailroom, while the phone changes something else.
	got := call(t, h.api.contactGet, a.UserID, map[string]any{"ids": []string{contactID(t, h, a.UserID, "bo@people.example")}})
	bo := got["list"].([]any)[0].(map[string]any)
	tel := bo["details"].([]any)[0].(map[string]any)
	tel["value"] = "+47 4"
	phone("PUT", "bo.vcf", "UID:bo", "FN:Bo Berg", "N:Berg;Bo;;;", "EMAIL:bo@people.example", "TEL;TYPE=CELL:+47 3", "TITLE:Baker", "X-ODD;A=b:kept")
	set := call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{bo["id"].(string): map[string]any{"userName": "Bo Beck", "details": []any{tel}}}})
	if len(set["updated"].(map[string]any)) != 1 {
		t.Fatalf("edit: %v", set)
	}
	pass()
	is("edited on both sides", "bo@people.example", "Bo Beck|t|phone +47 4, title Baker")
	card := phone("GET", "bo.vcf")
	for _, want := range []string{"FN:Bo Beck\r\n", "N:Beck;Bo;;;\r\n", "TEL;TYPE=CELL:+47 4\r\n", "TITLE:Baker\r\n", "X-ODD;A=b:kept\r\n"} {
		if !strings.Contains(card, want) {
			t.Errorf("no %q in the card on the server:\n%s", want, card)
		}
	}
	before = rows()
	pass()
	if n := rows(); n != before {
		t.Errorf("our own write came back as %d change rows", n-before)
	}

	// A contact of Mailroom's own is added, and edited after that.
	made := call(t, h.api.contactSet, a.UserID, map[string]any{"create": map[string]any{"n": map[string]any{"userName": "Eve Å. Dahl",
		"addresses": []any{map[string]any{"address": "eve@people.example"}}, "details": []any{map[string]any{"kind": "phone", "label": "boat", "value": "+47 9"}}}}})
	eve := made["created"].(map[string]any)["n"].(map[string]any)["id"].(string)
	call(t, h.api.addressBookAddContact, a.UserID, map[string]any{"addressBookId": id, "contactId": eve, "addresses": []string{"eve@people.example"}})
	pass()
	cards := func() []any {
		got := call(t, h.api.contactGet, a.UserID, map[string]any{"ids": []string{eve}})
		return got["list"].([]any)[0].(map[string]any)["cards"].([]any)
	}
	if c := cards(); len(c) != 1 || c[0].(map[string]any)["id"] == nil {
		t.Fatalf("added: %v", c)
	}
	var href string
	if err := h.super.QueryRow(ctx, `SELECT href FROM app.address_book_cards WHERE contact_id = $1`, eve).Scan(&href); err != nil {
		t.Fatal(err)
	}
	file := href[strings.LastIndex(href, "/")+1:]
	card = phone("GET", file)
	for _, want := range []string{"FN:Eve Å. Dahl\r\n", "EMAIL:eve@people.example\r\n", "TEL:+47 9\r\n", "X-ABLabel:boat\r\n"} {
		if !strings.Contains(card, want) && !strings.Contains(strings.ReplaceAll(card, "X-ABLABEL", "X-ABLabel"), want) {
			t.Errorf("no %q in the new card:\n%s", want, card)
		}
	}
	before = rows()
	pass()
	if n := rows(); n != before {
		t.Errorf("our own card came back as %d change rows", n-before)
	}
	call(t, h.api.contactSet, a.UserID, map[string]any{"update": map[string]any{eve: map[string]any{"userName": "Eve Dahl"}}})
	pass()
	if card = phone("GET", file); !strings.Contains(card, "FN:Eve Dahl\r\n") {
		t.Errorf("edited after it was added:\n%s", card)
	}

	// Deleted there, the contact stays here with its phone.
	call(t, h.api.addressBookDeleteCard, a.UserID, map[string]any{"cardId": cards()[0].(map[string]any)["id"]})
	pass()
	if c := cards(); len(c) != 0 {
		t.Errorf("deleted: %v", c)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://"+server+home+"phone/"+file, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("ada", password)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("the deleted card on the server: %d", resp.StatusCode)
	}
	is("deleted there only", "eve@people.example", "Eve Dahl|t|phone +47 9")

	// Put back, as it was and to the same contact.
	raw, mErr := h.api.addressBookDeletedCards(ctx, a.UserID, json.RawMessage(`{}`))
	var gone struct {
		List []struct{ CardID, Name string }
	}
	if err := json.Unmarshal(raw, &gone); mErr != nil || err != nil || len(gone.List) == 0 || gone.List[0].Name != "Eve Dahl" {
		t.Fatalf("deleted cards: %s, %+v, %v", raw, mErr, err)
	}
	call(t, h.api.addressBookPutBackCard, a.UserID, map[string]any{"cardId": gone.List[0].CardID})
	pass()
	if c := cards(); len(c) != 1 || c[0].(map[string]any)["id"] == nil {
		t.Fatalf("put back: %v", c)
	}
	if err := h.super.QueryRow(ctx, `SELECT href FROM app.address_book_cards WHERE contact_id = $1`, eve).Scan(&href); err != nil {
		t.Fatal(err)
	}
	if back := phone("GET", href[strings.LastIndex(href, "/")+1:]); back != card {
		t.Errorf("put back as\n%s\nwas\n%s", back, card)
	}
	is("put back", "eve@people.example", "Eve Dahl|t|phone +47 9")
	before = rows()
	pass()
	if n := rows(); n != before {
		t.Errorf("the card that was put back came as %d change rows", n-before)
	}

	// Disconnect, taking the import away.
	call(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"destroy": []string{created["id"].(string)}, "removeImported": true})
	is("disconnected", "bo@people.example", "Bo Beck|f")
	pass()
}

func contactID(t *testing.T, h *apiHarness, user ulid.ULID, address string) (id string) {
	t.Helper()
	if err := h.super.QueryRow(context.Background(), `SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = $2::citext`,
		user.String(), address).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
