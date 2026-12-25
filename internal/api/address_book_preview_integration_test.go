// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// previewer answers a preview when the test lets it.
type previewer struct {
	fakeBooks
	runs chan string
	out  chan func() (addressbook.Report, error)
}

func (p *previewer) Preview(_ context.Context, _ *store.Store, _ ulid.ULID, a store.AddressBookAccount, b store.AddressBook) (addressbook.Report, error) {
	p.runs <- a.Username + " " + b.Name
	return (<-p.out)()
}

func TestAddressBookPreview(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	ctx := context.Background()
	p := &previewer{runs: make(chan string, 9), out: make(chan func() (addressbook.Report, error))}
	WithAddressBooks(p)(h.api)
	acct := store.AddressBookAccount{ID: store.NewULID(), ServerURL: "https://dav.example.com/", Username: "ada", CredentialsCT: []byte("x"), CredentialsDEK: store.NewULID()}
	books := map[string]string{}
	if err := h.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		if err := tx.CreateAddressBookAccount(ctx, acct, "dav", []store.FoundAddressBook{{Href: "https://dav.example.com/f/", Name: "Friends"}, {Href: "https://dav.example.com/w/", Name: "Work"}}); err != nil {
			return err
		}
		all, err := tx.ListAddressBooks(ctx)
		for _, b := range all {
			books[b.Name] = b.ID.String()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ask := func(book string, refresh bool) map[string]any {
		t.Helper()
		return call(t, h.api.addressBookPreview, a.UserID, map[string]any{"addressBookId": books[book], "refresh": refresh})
	}
	is := func(step string, res map[string]any, want string) {
		t.Helper()
		if got := fmt.Sprint(res["status"], " ", res["reason"]); got != want {
			t.Errorf("%s: %s, want %s", step, got, want)
		}
	}
	letGo := func(answer func() (addressbook.Report, error)) {
		t.Helper()
		select {
		case p.out <- answer:
		case <-time.After(5 * time.Second):
			t.Fatal("no preview is running")
		}
	}
	// until waits for a preview that was let go to be over.
	until := func(step, book, want string) map[string]any {
		t.Helper()
		var res map[string]any
		for range 200 {
			if res = ask(book, false); res["status"] != "running" {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		is(step, res, want)
		return res
	}
	is("first call", ask("Friends", false), "running <nil>")
	is("again", ask("Friends", true), "running <nil>")
	is("another address book meanwhile", ask("Work", false), "failed busy")
	letGo(func() (addressbook.Report, error) {
		r := addressbook.Report{Listed: 3, Saves: 2}
		r.Cases[addressbook.CaseNew], r.Cases[addressbook.CaseSeveral] = 2, 1
		return r, nil
	})
	rep, _ := until("done", "Friends", "done <nil>")["report"].(map[string]any)
	if rep["cards"] != 3.0 || rep["newContacts"] != 2.0 || rep["askSeveral"] != 1.0 || rep["saved"] != 2.0 || rep["linked"] != 0.0 {
		t.Errorf("report: %v", rep)
	}
	is("the same answer", ask("Friends", false), "done <nil>")
	if len(p.runs) != 1 {
		t.Errorf("ran %d times for one answer", len(p.runs))
	}
	for want, fail := range map[string]func() (addressbook.Report, error){
		"failed password":     func() (addressbook.Report, error) { return addressbook.Report{}, carddav.ErrPassword },
		"failed tooManyCards": func() (addressbook.Report, error) { return addressbook.Report{}, carddav.ErrTooManyCards },
		"failed unreachable":  func() (addressbook.Report, error) { return addressbook.Report{}, errors.New("dial tcp 10.0.0.7:443") },
		// A panic must neither end the process nor leave it "running" for good.
		"failed unreachable ": func() (addressbook.Report, error) { panic("a card") },
	} {
		is("look again", ask("Friends", true), "running <nil>")
		letGo(fail)
		if want[len(want)-1] == ' ' {
			want = want[:len(want)-1]
		}
		until("failure", "Friends", want)
	}

	// While the user has something to answer, the server is not asked.
	ran := len(p.runs)
	for state, want := range map[string]string{store.AddressBookAccountNeedsPassword: "failed password", store.AddressBookAccountNeedsHost: "failed host"} {
		if _, err := h.super.Exec(ctx, `UPDATE app.address_book_accounts SET state = $2 WHERE id = $1`, acct.ID.String(), state); err != nil {
			t.Fatal(err)
		}
		is(state, ask("Work", true), want)
	}
	if len(p.runs) != ran {
		t.Error("signed in while the account waits for the user")
	}
}

func TestAddressBookRemoveMissing(t *testing.T) {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	ctx := context.Background()
	acct := store.AddressBookAccount{ID: store.NewULID(), ServerURL: "https://dav.example.com/", Username: "ada", CredentialsCT: []byte("x"), CredentialsDEK: store.NewULID()}
	if err := h.store.UserTx(ctx, a.UserID, func(tx *store.UserTx) error {
		return tx.CreateAddressBookAccount(ctx, acct, "dav", []store.FoundAddressBook{{Href: "https://dav.example.com/f/", Name: "Friends"}})
	}); err != nil {
		t.Fatal(err)
	}
	book := func() map[string]any {
		return call(t, h.api.addressBookGet, a.UserID, map[string]any{})["list"].([]any)[0].(map[string]any)
	}
	id := book()["id"].(string)
	say := func(n any) bool {
		res := call(t, h.api.addressBookSet, a.UserID, map[string]any{"update": map[string]any{id: map[string]any{"removeMissing": n}}})
		_, ok := res["updated"].(map[string]any)[id]
		return ok
	}
	if say(0) || say(12) {
		t.Error("agreed to something that was not asked")
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.address_books SET state = 'paused', state_detail = '12 of 40' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if b := book(); b["missingCards"] != 12.0 || b["state"] != "paused" {
		t.Errorf("paused: %v", b)
	}
	if say(1) || say(13) || say(12.5) || say("12") || say(true) {
		t.Error("agreed to another number")
	}
	if !say(0) || book()["state"] != "idle" || say(0) {
		t.Error("asked to look again without removing anything, and it was refused or counted twice")
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.address_books SET state = 'paused', state_detail = '12 of 40' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if !say(12) || say(12) {
		t.Error("the yes was refused, or counted twice")
	}
	if b := book(); b["missingCards"] != 0.0 || b["state"] != "idle" || b["stateDetail"] != "" {
		t.Errorf("after the yes: %v", b)
	}
}
