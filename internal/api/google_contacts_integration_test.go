// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/oauthmail"
	"mailroom/internal/store"
	"mailroom/internal/xoauth2"
)

// fakeGoogle is fakeBooks with Google contacts on.
type fakeGoogle struct {
	fakeBooks
	refuse error
	read   []ulid.ULID // the mail accounts whose sign-in was used
}

func (f *fakeGoogle) DiscoverGoogle(_ context.Context, _, mail ulid.ULID) (carddav.Discovery, error) {
	f.read = append(f.read, mail)
	return carddav.Discovery{Home: "https://www.googleapis.com/home/", Books: f.books}, f.refuse
}

func TestGoogleContactsAccount(t *testing.T) {
	h := newAPIHarness(t)
	a, b := seedTwo(t, h.super)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.super.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	google := func(user ulid.ULID, who, scope string) string {
		id := seedOAuthAccountForAPI(t, h.super, user, who+user.String())
		exec(`UPDATE app.oauth_grants SET provider = 'google', address = $2, scopes = $3 WHERE account_id = $1`, id.String(), who+"@example.com", []string{"openid", scope})
		return id.String()
	}
	mailOnly, both, theirs := google(a.UserID, "mail", ""), google(a.UserID, "ada", oauthmail.ScopeGoogleContacts), google(b.UserID, "bob", oauthmail.ScopeGoogleContacts)
	microsoft := seedOAuthAccountForAPI(t, h.super, a.UserID, "ms"+a.UserID.String()).String()

	f := &fakeGoogle{fakeBooks: fakeBooks{Connector: addressbook.Connector{Keys: fakeMasterKeys{}}, password: "pw",
		books: []carddav.Book{{URL: "https://www.googleapis.com/home/default/", Name: "Address Book", ReadOnly: true}}}}
	WithAddressBooks(f)(h.api)
	WithOAuthConnect(newTestConnector(t, h.store))(h.api)
	set := func(op, key string, o map[string]any) (done bool, no map[string]any, res map[string]any) {
		t.Helper()
		res = call(t, h.api.addressBookAccountSet, a.UserID, map[string]any{op: map[string]any{key: o}})
		_, done = res[op+"d"].(map[string]any)[key]
		no, _ = res["not"+map[string]string{"create": "Created", "update": "Updated"}[op]].(map[string]any)[key].(map[string]any)
		return done, no, res
	}
	create := func(o map[string]any) (bool, map[string]any, map[string]any) { return set("create", "n", o) }

	if _, no, _ := create(map[string]any{"mailAccountId": both}); no["type"] != setNotImplemented || h.api.googleContacts() {
		t.Errorf("switched off: %v", no)
	}
	f.GoogleTokens = func(ulid.ULID, ulid.ULID) xoauth2.TokenSource { return nil }
	if !h.api.googleContacts() {
		t.Error("switched on, and not advertised")
	}

	for name, id := range map[string]string{"another person's": theirs, "Microsoft": microsoft, "none": ulid.Make().String(), "nonsense": "x"} {
		if _, no, _ := create(map[string]any{"mailAccountId": id}); no["type"] != setInvalidProps {
			t.Errorf("%s: %v", name, no)
		}
	}
	for _, p := range []string{"serverUrl", "username", "password"} {
		if _, no, _ := create(map[string]any{"mailAccountId": both, p: "x"}); no["type"] != setInvalidProps {
			t.Errorf("with %s: %v", p, no)
		}
	}
	if _, no, _ := create(map[string]any{"mailAccountId": mailOnly}); no["reason"] != "permission" {
		t.Errorf("a sign-in without contacts: %v", no)
	}
	if len(f.read) != 0 {
		t.Errorf("used the sign-in of %v before checking it", f.read)
	}
	f.refuse = carddav.ErrNotAllowed
	if _, no, _ := create(map[string]any{"mailAccountId": both}); no["reason"] != "permission" {
		t.Errorf("Google says no: %v", no)
	}
	f.refuse = nil
	// A password is never tried at Google.
	if _, no, _ := create(map[string]any{"serverUrl": "WWW.googleapis.com", "username": "ada@example.com", "password": "pw"}); no["reason"] != "authMethod" || len(f.asked) != 0 {
		t.Errorf("a password for Google: %v, sent %v", no, f.asked)
	}

	done, no, res := create(map[string]any{"mailAccountId": both})
	if !done {
		t.Fatalf("not created: %v", no)
	}
	obj := res["created"].(map[string]any)["n"].(map[string]any)
	id := obj["id"].(string)
	if obj["name"] != "ada@example.com" || obj["mailAccountId"] != both || obj["username"] != "ada@example.com" || obj["state"] != "ok" {
		t.Errorf("created %v", obj)
	}
	if books := call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any); len(books) != 1 || books[0].(map[string]any)["isReadOnly"] != true {
		t.Errorf("books = %v", books)
	}
	if _, no, _ := create(map[string]any{"mailAccountId": both}); no["type"] != setAlreadyExists || no["existingId"] != id {
		t.Errorf("connecting twice: %v", no)
	}

	for _, p := range []map[string]any{{"password": "pw"}, {"allowedHosts": []string{"x.example"}}} {
		if done, no, _ := set("update", id, p); done || no["type"] != setInvalidProps || len(f.asked) != 0 {
			t.Errorf("%v: %v", p, no)
		}
	}
	exec(`UPDATE app.address_book_accounts SET state = 'needs_password', mail_account_id = NULL WHERE id = $1`, id)
	exec(`UPDATE app.oauth_grants SET scopes = $2 WHERE account_id = $1`, mailOnly, []string{oauthmail.ScopeGoogleContacts})
	if done, no, _ := set("update", id, map[string]any{"mailAccountId": mailOnly}); done || no["type"] != setInvalidProps {
		t.Errorf("moving to another Google account: %v", no)
	}
	if done, no, _ := set("update", id, map[string]any{"mailAccountId": both}); !done {
		t.Errorf("signing in again: %v", no)
	}
	if got := call(t, h.api.addressBookAccountGet, a.UserID, map[string]any{})["list"].([]any)[0].(map[string]any); got["state"] != "ok" || got["mailAccountId"] != both {
		t.Errorf("after signing in again: %v", got)
	}

	// The person is told once it has gone on for a while, and a new sign-in is acted on at
	// once, not when the long wait is over.
	book := call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any)[0].(map[string]any)["id"].(string)
	call(t, h.api.addressBookSet, a.UserID, map[string]any{"update": map[string]any{book: map[string]any{"syncEnabled": true}}})
	syncs, answer := 0, error(carddav.ErrNotAllowed)
	run := &addressbook.Runner{Store: h.store, Log: slog.New(slog.DiscardHandler),
		Open: func(ctx context.Context, user ulid.ULID, a store.AddressBookAccount) (addressbook.Book, error) {
			return f.Open(ctx, user, a)
		},
		Sync: func(context.Context, ulid.ULID, addressbook.Book, store.AddressBook) (addressbook.Report, error) {
			syncs++
			return addressbook.Report{}, answer
		}}
	now := time.Now()
	pass := func(later time.Duration) {
		t.Helper()
		now = now.Add(later)
		if err := run.Pass(context.Background(), a.UserID, now); err != nil {
			t.Fatal(err)
		}
	}
	account := func() map[string]any {
		return call(t, h.api.addressBookAccountGet, a.UserID, map[string]any{})["list"].([]any)[0].(map[string]any)
	}
	for range 3 {
		pass(7 * time.Hour)
	}
	if got := account(); syncs != 3 || got["state"] != "error" || got["stateDetail"] != addressbook.DetailNotAllowed {
		t.Fatalf("after %d refusals: %v", syncs, got)
	}
	if pass(time.Minute); syncs != 3 {
		t.Error("asked again a minute later with nothing changed")
	}
	answer = nil
	if done, no, _ := set("update", id, map[string]any{"mailAccountId": both}); !done {
		t.Fatal(no)
	}
	if pass(time.Minute); syncs != 4 || account()["state"] != "ok" {
		t.Errorf("after signing in again: %d syncs, %v", syncs, account())
	}
	// Without its mail account there is nothing to sign in with.
	exec(`UPDATE app.address_book_accounts SET mail_account_id = NULL WHERE id = $1`, id)
	if pass(7 * time.Hour); syncs != 4 || account()["state"] != "needsPassword" {
		t.Errorf("without a mail account: %d syncs, %v", syncs, account())
	}
}
