// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration && carddavlive

package api

// Contact groups in both their forms (#342), with the servers of
// address_book_live_test.go: what a server does to a group card or a CATEGORIES
// line when it stores one is its own business, and has to come back as the same
// group.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
)

func TestLiveAddressBookGroups(t *testing.T) {
	server, home, password := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER"), os.Getenv("MAILROOM_TEST_CARDDAV_HOME"), os.Getenv("MAILROOM_TEST_CARDDAV_PASSWORD")
	if server == "" || os.Getenv("MAILROOM_TEST_APP_URL") == "" {
		t.Fatal("no server or no database: run scripts/carddav-live-test.sh")
	}
	host, _, _ := strings.Cut(server, ":")
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	conn := &addressbook.Connector{Keys: fakeMasterKeys{}, Transport: carddav.NewTransport([]string{host})}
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
	// phone returns "" for a card that is not there.
	phone := func(method, name string, lines ...string) string {
		t.Helper()
		body := ""
		if lines != nil {
			body = "BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"
		}
		req, err := http.NewRequestWithContext(ctx, method, "https://"+server+home+"groups/"+name, strings.NewReader(body))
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
		if resp.StatusCode == http.StatusNotFound {
			return ""
		}
		if resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, name, resp.StatusCode, msg)
		}
		return strings.ReplaceAll(string(msg), "\r\n ", "")
	}
	const kind = "X-ADDRESSBOOKSERVER-KIND:group"
	member := func(uid string) string { return "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:" + uid }
	phone("PUT", "ann.vcf", "UID:ann", "FN:Ann", "N:;Ann;;;", "EMAIL:ann@people.example", "CATEGORIES:Team,Chess\\, Club")
	phone("PUT", "bo.vcf", "UID:bo", "FN:Bo", "N:;Bo;;;", "EMAIL:bo@people.example")
	phone("PUT", "family.vcf", "UID:family", "FN:Family", "N:Family;;;;", kind, member("ann"), member("someone-else"))

	res := call(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"create": map[string]any{"n": map[string]any{
		"serverUrl": server, "username": "ada", "password": password}}})
	if len(res["created"].(map[string]any)) != 1 {
		t.Fatalf("connect: %v", res)
	}
	book := ""
	for _, b := range call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any) {
		if b := b.(map[string]any); strings.EqualFold(b["name"].(string), "groups") {
			book = b["id"].(string)
		}
	}
	call(t, h.api.addressBookSet, a.UserID, map[string]any{"update": map[string]any{book: map[string]any{"syncEnabled": true}}})
	pass()
	ann, bo := contactID(t, h, a.UserID, "ann@people.example"), contactID(t, h, a.UserID, "bo@people.example")

	// "Name: who, [form and unknown members]", and the id by name.
	ids := map[string]string{}
	groups := func() string {
		t.Helper()
		out := []string{}
		clear(ids)
		for _, g := range call(t, h.api.contactGroupGet, a.UserID, map[string]any{})["list"].([]any) {
			g := g.(map[string]any)
			ids[g["name"].(string)] = g["id"].(string)
			who := g["memberIds"].(map[string]any)
			s := g["name"].(string) + ":"
			for _, p := range []struct{ id, name string }{{ann, " Ann"}, {bo, " Bo"}} {
				if who[p.id] == true {
					s += p.name
				}
			}
			for _, p := range g["addressBooks"].([]any) {
				p := p.(map[string]any)
				s += fmt.Sprintf(" [%v +%v pending=%v]", p["form"], p["unknownMembers"], p["isPending"])
			}
			if here := g["onlyInMailroom"].([]any); len(here) > 0 {
				s += fmt.Sprintf(" here=%d", len(here))
			}
			out = append(out, s)
		}
		slices.Sort(out)
		return strings.Join(out, "; ")
	}
	is := func(step, want string) {
		t.Helper()
		if got := groups(); got != want {
			t.Errorf("%s:\n got %s\nwant %s", step, got, want)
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
	has := func(name, line string, want bool) {
		t.Helper()
		if card := phone("GET", name); strings.Contains(card, line) != want {
			t.Errorf("%s has %q: %t, want %t\n%s", name, line, !want, want, card)
		}
	}
	const cat, card = " [category +0 pending=false]", " [card +1 pending=false]"
	is("read", "Chess, Club: Ann"+cat+"; Family: Ann"+card+"; Team: Ann"+cat)
	quiet("read")

	// Changed in Mailroom, while the phone changes something else in the same cards.
	set := func(args map[string]any) {
		t.Helper()
		r := call(t, h.api.contactGroupSet, a.UserID, args)
		for _, k := range []string{"notCreated", "notUpdated", "notDestroyed"} {
			if m, _ := r[k].(map[string]any); len(m) > 0 {
				t.Fatalf("%s: %v", k, m)
			}
		}
	}
	phone("PUT", "bo.vcf", "UID:bo", "FN:Bo", "N:;Bo;;;", "EMAIL:bo@people.example", "TITLE:Baker", "CATEGORIES:Work")
	set(map[string]any{"update": map[string]any{
		ids["Family"]: map[string]any{"name": "Kin", "memberIds/" + bo: true},
		ids["Team"]:   map[string]any{"name": "Crew", "memberIds/" + bo: true}}})
	pass()
	pass()
	is("changed", "Chess, Club: Ann"+cat+"; Crew: Ann Bo"+cat+"; Kin: Ann Bo"+card+"; Work: Bo"+cat)
	has("family.vcf", "FN:Kin\r\n", true)
	has("family.vcf", "someone-else", true)
	has("ann.vcf", "Crew", true)
	has("ann.vcf", "Chess\\, Club", true)
	has("ann.vcf", "Team", false)
	has("bo.vcf", "TITLE:Baker\r\n", true)
	has("bo.vcf", "Work", true)
	quiet("changed")

	// A group of Mailroom's own goes there when asked.
	set(map[string]any{"create": map[string]any{"g": map[string]any{"name": "Book Å, Club", "memberIds": map[string]bool{ann: true}}}})
	pass()
	is("made here", "Book Å, Club: Ann here=1; Chess, Club: Ann"+cat+"; Crew: Ann Bo"+cat+"; Kin: Ann Bo"+card+"; Work: Bo"+cat)
	call(t, h.api.addressBookAddGroup, a.UserID, map[string]any{"addressBookId": book, "contactGroupId": ids["Book Å, Club"]})
	pass()
	if got := groups(); !strings.HasPrefix(got, "Book Å, Club: Ann [") || strings.Contains(got, "pending=true") || strings.Contains(got, "here=") {
		t.Errorf("added: %s", got)
	}
	quiet("added")

	// Someone leaves, and groups are deleted. The people stay.
	set(map[string]any{"update": map[string]any{ids["Kin"]: map[string]any{"memberIds/" + ann: nil}}})
	pass()
	has("family.vcf", ":ann", false)
	has("family.vcf", "someone-else", true)
	set(map[string]any{"destroy": []string{ids["Kin"], ids["Crew"], ids["Book Å, Club"]}})
	pass()
	is("deleted", "Chess, Club: Ann"+cat+"; Work: Bo"+cat)
	if card := phone("GET", "family.vcf"); card != "" {
		t.Errorf("the deleted group is still there:\n%s", card)
	}
	has("ann.vcf", "Crew", false)
	has("ann.vcf", "EMAIL", true)
	quiet("deleted")
}
