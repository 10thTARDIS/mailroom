// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// fakeBooks is a server with one user, ada, whose sign-in moved to a second
// host. Sealing is the real thing.
type fakeBooks struct {
	addressbook.Connector
	password string
	needs    string // a host the user must agree to first, or ""
	err      error
	books    []carddav.Book
	asked    []string // "server user password hosts" of every sign-in
}

func (f *fakeBooks) Discover(_ context.Context, server, username, password string, allowed []string) (carddav.Discovery, error) {
	f.asked = append(f.asked, fmt.Sprintf("%s %s %s %v", server, username, password, allowed))
	switch {
	case f.err != nil:
		return carddav.Discovery{}, f.err
	case f.needs != "" && !slices.Contains(allowed, f.needs):
		return carddav.Discovery{}, &carddav.HostError{Host: f.needs}
	case password != f.password:
		return carddav.Discovery{}, carddav.ErrPassword
	}
	return carddav.Discovery{Home: server + username + "/", Books: f.books}, nil
}

func TestAddressBookAccountSurface(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	const secret = "s3cret-app-password"
	f := &fakeBooks{Connector: addressbook.Connector{Keys: fakeMasterKeys{}}, password: secret,
		books: []carddav.Book{{URL: "https://dav.example.com/ada/friends/", Name: "Friends"}, {URL: "https://dav.example.com/ada/work/", Name: "Work", ReadOnly: true}}}
	WithAddressBooks(f)(h.api)
	set := func(args map[string]any) map[string]any {
		t.Helper()
		res := call(t, h.api.addressBookAccountSet, a.UserID, args)
		if s := mustJSONString(t, res); strings.Contains(s, secret) {
			t.Errorf("the answer holds the password: %s", s)
		}
		return res
	}
	get := func(res map[string]any, kind, id string) map[string]any {
		m, _ := res[kind].(map[string]any)[id].(map[string]any)
		return m
	}
	create := func(o map[string]any) map[string]any { return set(map[string]any{"create": map[string]any{"n": o}}) }
	good := func(change ...any) map[string]any {
		o := map[string]any{"serverUrl": "dav.example.com", "username": "ada", "password": secret}
		for i := 0; i < len(change); i += 2 {
			o[change[i].(string)] = change[i+1]
		}
		return o
	}
	list := func(fn methodFn) []any { return call(t, fn, a.UserID, map[string]any{})["list"].([]any) }

	// What the user has to act on arrives as a reason, and nothing is stored.
	for reason, err := range map[string]error{
		"password": carddav.ErrPassword, "authMethod": carddav.ErrAuthMethod, "notFound": carddav.ErrNotFound,
		"insecure": carddav.ErrInsecure, "privateAddress": fmt.Errorf("%w (dav.example.com)", carddav.ErrPrivateAddress),
		"unreachable": errors.New("dial tcp 10.0.0.7:443: connection refused"),
	} {
		f.err = err
		no := get(create(good()), "notCreated", "n")
		if no["type"] != setValidationFailed || no["reason"] != reason || strings.Contains(mustJSONString(t, no), "10.0.0.7") {
			t.Errorf("%s: %v", reason, no)
		}
	}
	f.err = nil
	for prop, o := range map[string]map[string]any{
		"serverUrl": good("serverUrl", "http://dav.example.com"), "username": good("username", "a:b"),
		"password": good("password", ""), "name": good("name", " "), "allowedHosts": good("allowedHosts", []string{"https://x.example/"}),
		"homeUrl": good("homeUrl", "https://x.example/"),
	} {
		before := len(f.asked)
		no := get(create(o), "notCreated", "n")
		if no["type"] != setInvalidProps || !strings.Contains(mustJSONString(t, no["properties"]), prop) || len(f.asked) != before {
			t.Errorf("%s: %v, want invalidProperties naming it and no sign-in", prop, no)
		}
	}
	// A password of the wrong type is refused without being repeated.
	if no := get(create(good("password", []string{secret})), "notCreated", "n"); no["type"] != setInvalidProps {
		t.Errorf("a password that is not text: %v", no)
	}
	f.needs = "books.example.net"
	if no := get(create(good()), "notCreated", "n"); no["reason"] != "host" || no["host"] != "books.example.net" {
		t.Errorf("another host: %v", no)
	}
	if n := len(list(h.api.addressBookAccountGet)); n != 0 {
		t.Fatalf("%d accounts stored by refused sign-ins", n)
	}

	res := create(good("allowedHosts", []string{"Books.Example.net"}))
	obj := get(res, "created", "n")
	if obj == nil || obj["name"] != "dav.example.com" || obj["state"] != "ok" || obj["serverUrl"] != "https://dav.example.com/" || obj["checkedAt"] == nil {
		t.Fatalf("created %v, refused %v", obj, res["notCreated"])
	}
	id := obj["id"].(string)
	books := list(h.api.addressBookGet)
	if len(books) != 2 {
		t.Fatalf("address books = %v", books)
	}
	b := books[0].(map[string]any)
	if b["name"] != "Friends" || b["syncEnabled"] != false || b["isReadOnly"] != false || b["addressBookAccountId"] != id {
		t.Errorf("address book = %v", b)
	}
	if no := get(create(good("allowedHosts", []string{f.needs})), "notCreated", "n"); no["type"] != setAlreadyExists || no["existingId"] != id {
		t.Errorf("connecting twice: %v", no)
	}

	// Stored sealed, for this row only.
	sealed := func() []byte {
		var ct []byte
		if err := h.super.QueryRow(context.Background(), `SELECT credentials_ct FROM app.address_book_accounts WHERE id = $1`, id).Scan(&ct); err != nil {
			t.Fatal(err)
		}
		return ct
	}
	pw, err := f.OpenPassword(context.Background(), a.UserID, ulid.MustParse(id), sealed())
	if err != nil || pw != secret || bytes.Contains(sealed(), []byte(secret)) {
		t.Errorf("stored password: opens to %q, %v", pw, err)
	}
	if _, err := f.OpenPassword(context.Background(), a.UserID, store.NewULID(), sealed()); err == nil {
		t.Error("the sealed password opens for another account")
	}

	update := func(patch map[string]any) map[string]any {
		return set(map[string]any{"update": map[string]any{id: patch}})
	}
	ok := func(what string, res map[string]any) {
		t.Helper()
		if _, done := res["updated"].(map[string]any)[id]; !done {
			t.Errorf("%s: %v", what, res["notUpdated"])
		}
	}
	signIns := len(f.asked)
	ok("rename", update(map[string]any{"name": "Private"}))
	if len(f.asked) != signIns {
		t.Error("a rename signed in")
	}
	for _, p := range []string{"serverUrl", "username", "state"} {
		if no := get(update(map[string]any{p: "x"}), "notUpdated", id); no["type"] != setInvalidProps {
			t.Errorf("changing %s: %v", p, no)
		}
	}
	// The stored password is never sent to a host the user has not agreed to
	// with it, unless the account is waiting for that very host.
	if no := get(update(map[string]any{"allowedHosts": []string{"evil.example.org"}}), "notUpdated", id); no["type"] != setInvalidProps ||
		!strings.Contains(mustJSONString(t, no["properties"]), "password") || len(f.asked) != signIns {
		t.Errorf("another host without the password: %v", no)
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.address_book_accounts SET state = 'needs_host', state_detail = 'new.example.org' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if got := list(h.api.addressBookAccountGet)[0].(map[string]any); got["state"] != "needsHost" || got["stateDetail"] != "new.example.org" || got["name"] != "Private" {
		t.Errorf("waiting for a host: %v", got)
	}
	ok("agree to the host asked for", update(map[string]any{"allowedHosts": []string{f.needs, "new.example.org"}}))
	if last := f.asked[len(f.asked)-1]; last != "https://dav.example.com/ ada "+secret+" [books.example.net new.example.org]" {
		t.Errorf("signed in with %q", last)
	}
	// A wrong new password leaves the working one.
	if no := get(update(map[string]any{"password": "wrong"}), "notUpdated", id); no["reason"] != "password" {
		t.Errorf("a wrong password: %v", no)
	}
	if pw, _ := f.OpenPassword(context.Background(), a.UserID, ulid.MustParse(id), sealed()); pw != secret {
		t.Error("a refused password replaced the stored one")
	}
	f.password = "n3w"
	ok("a new password", update(map[string]any{"password": "n3w"}))
	if pw, _ := f.OpenPassword(context.Background(), a.UserID, ulid.MustParse(id), sealed()); pw != "n3w" {
		t.Error("the new password was not stored")
	}

	// Address books: only the switch is the user's.
	bset := func(args map[string]any) map[string]any { return call(t, h.api.addressBookSet, a.UserID, args) }
	bid := b["id"].(string)
	r := bset(map[string]any{"create": map[string]any{"n": map[string]any{}}, "destroy": []string{bid},
		"update": map[string]any{bid: map[string]any{"syncEnabled": true}}})
	if get(r, "notCreated", "n")["type"] != setForbidden || get(r, "notDestroyed", bid)["type"] != setForbidden ||
		list(h.api.addressBookGet)[0].(map[string]any)["syncEnabled"] != true {
		t.Errorf("address book set = %v", r)
	}
	for _, patch := range []map[string]any{{"name": "x"}, {"syncEnabled": "yes"}, {"syncEnabled": false, "url": "x"}, {}} {
		if no := get(bset(map[string]any{"update": map[string]any{bid: patch}}), "notUpdated", bid); no["type"] != setInvalidProps {
			t.Errorf("%v: %v", patch, no)
		}
	}
	ch := call(t, h.api.addressBookChanges, a.UserID, map[string]any{"sinceState": r["oldState"]})
	if u := ch["updated"].([]any); len(u) != 1 || u[0] != bid {
		t.Errorf("changes = %v", ch)
	}
	if mErr := callErr(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"ifInState": "s:0", "destroy": []string{id}}); mErr == nil || mErr.Type != errStateMismatch {
		t.Errorf("an old state: %+v", mErr)
	}
	many := map[string]any{}
	for i := range maxAddressBookSignIns + 1 {
		many[fmt.Sprint(i)] = good()
	}
	signIns = len(f.asked)
	if mErr := callErr(t, h.api.addressBookAccountSet, a.UserID, map[string]any{"create": many}); mErr == nil || mErr.Type != errRequestTooLarge || len(f.asked) != signIns {
		t.Errorf("too many sign-ins in one call: %+v", mErr)
	}

	if d := set(map[string]any{"destroy": []string{id}})["destroyed"].([]any); len(d) != 1 || len(list(h.api.addressBookGet)) != 0 {
		t.Errorf("disconnect = %v", d)
	}
}
