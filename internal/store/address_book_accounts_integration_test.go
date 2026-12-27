// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Address book accounts and the address books found in them (#339, ADR-066).

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/oklog/ulid/v2"
)

func TestAddressBookAccountLifecycle(t *testing.T) {
	f := newSavedFixture(t)
	ctx := context.Background()
	in := func(fn func(tx *UserTx) error) {
		t.Helper()
		if err := f.s.UserTx(ctx, f.aID, fn); err != nil {
			t.Fatal(err)
		}
	}
	// changed runs fn and reports how many rows of each type it logged.
	changed := func(fn func(tx *UserTx) error) [2]int {
		t.Helper()
		a, b := stateOf(t, ctx, f.s, f.aID, ObjectAddressBookAccount), stateOf(t, ctx, f.s, f.aID, ObjectAddressBook)
		in(fn)
		return [2]int{changeRowsSince(t, ctx, f.h, f.a.ID, ObjectAddressBookAccount, a),
			changeRowsSince(t, ctx, f.h, f.a.ID, ObjectAddressBook, b)}
	}
	books := func(account ulid.ULID) map[string]AddressBook {
		t.Helper()
		out := map[string]AddressBook{}
		in(func(tx *UserTx) error {
			all, err := tx.ListAddressBooks(ctx)
			for _, b := range all {
				if b.AccountID == account {
					out[b.Href] = b
				}
			}
			return err
		})
		return out
	}
	const friends, work, extra = "https://dav.example.com/a/friends/", "https://dav.example.com/a/work/", "https://dav.example.com/a/extra/"
	acct := AddressBookAccount{ID: NewULID(), ServerURL: "https://dav.example.com/", Username: "ada",
		CredentialsCT: []byte{1}, CredentialsDEK: NewULID(), HomeURL: "https://dav.example.com/a/"}

	if n := changed(func(tx *UserTx) error {
		return tx.CreateAddressBookAccount(ctx, acct, "dav.example.com",
			[]FoundAddressBook{{Href: friends, Name: "Friends"}, {Href: work, Name: "Work", ReadOnly: true}})
	}); n != [2]int{1, 2} {
		t.Errorf("create logged %v, want one account and two address books", n)
	}
	got := books(acct.ID)
	if len(got) != 2 || got[friends].SyncEnabled || got[work].SyncEnabled || !got[work].ReadOnly {
		t.Fatalf("created %+v, want two, neither syncing", got)
	}

	// The same sign-in twice, and a taken name, are refused without spoiling the
	// transaction for what else is in it.
	in(func(tx *UserTx) error {
		again := acct
		again.ID = NewULID()
		var exists *AddressBookAccountExistsError
		if err := tx.CreateAddressBookAccount(ctx, again, "x", nil); !errors.As(err, &exists) || exists.ID != acct.ID {
			t.Errorf("the same sign-in: %v, want the existing account", err)
		}
		again.Username, again.Name = "bob", "dav.example.com"
		if err := tx.CreateAddressBookAccount(ctx, again, "x", nil); !errors.Is(err, ErrAddressBookAccountName) {
			t.Errorf("a taken name: %v", err)
		}
		again.Name = ""
		if err := tx.CreateAddressBookAccount(ctx, again, "dav.example.com", nil); err != nil {
			return err
		}
		second, _, err := tx.GetAddressBookAccount(ctx, again.ID)
		if second.Name != "dav.example.com (2)" {
			t.Errorf("the default name when taken = %q", second.Name)
		}
		return err
	})

	setSync := func(id ulid.ULID, on bool) func(tx *UserTx) error {
		return func(tx *UserTx) error {
			found, err := tx.SetAddressBookSync(ctx, id, on)
			if !found {
				t.Error("address book not found")
			}
			return err
		}
	}
	if n := changed(setSync(got[friends].ID, true)); n != [2]int{0, 1} {
		t.Errorf("sync on logged %v", n)
	}
	if n := changed(setSync(got[friends].ID, true)); n != [2]int{} {
		t.Errorf("sync on again logged %v, want nothing", n)
	}

	// The server now lists a new book, renames none, and no longer lists the one
	// that syncs or the one that never did.
	reconnect := func(found ...FoundAddressBook) func(tx *UserTx) error {
		return func(tx *UserTx) error {
			ok, err := tx.ReconnectAddressBookAccount(ctx, acct, found)
			if !ok {
				t.Error("account not found")
			}
			return err
		}
	}
	if n := changed(reconnect(FoundAddressBook{Href: extra, Name: "Extra"})); n != [2]int{1, 3} {
		t.Errorf("reconnect logged %v, want the account and three address books", n)
	}
	now := books(acct.ID)
	if _, gone := now[work]; gone || len(now) != 2 || now[friends].State != "error" || !now[friends].SyncEnabled {
		t.Errorf("after the server dropped both: %+v, want the synced one kept and marked", now)
	}
	// Listed again: usable again. Nothing different: nothing logged for it.
	if n := changed(reconnect(FoundAddressBook{Href: extra, Name: "Extra"}, FoundAddressBook{Href: friends, Name: "Friends"})); n != [2]int{1, 1} {
		t.Errorf("listed again logged %v", n)
	}
	if b := books(acct.ID)[friends]; b.State != "idle" || b.StateDetail != "" || b.ID != got[friends].ID {
		t.Errorf("listed again: %+v", b)
	}

	// Another user can neither see nor touch any of it.
	if err := f.s.UserTx(ctx, f.bID, func(tx *UserTx) error {
		all, err := tx.ListAddressBooks(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(all, func(b AddressBook) bool { return b.AccountID == acct.ID }) {
			t.Error("another user reads the address books")
		}
		sync, _ := tx.SetAddressBookSync(ctx, now[friends].ID, false)
		renamed, _ := tx.RenameAddressBookAccount(ctx, acct.ID, "mine")
		reconnected, _ := tx.ReconnectAddressBookAccount(ctx, acct, nil)
		deleted, _ := tx.DeleteAddressBookAccount(ctx, acct.ID, false)
		if sync || renamed || reconnected || deleted {
			t.Error("another user changed the account")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if n := changed(func(tx *UserTx) error {
		_, err := tx.DeleteAddressBookAccount(ctx, acct.ID, false)
		return err
	}); n != [2]int{1, 2} {
		t.Errorf("delete logged %v, want the account and its two address books", n)
	}
	if len(books(acct.ID)) != 0 {
		t.Error("address books left behind")
	}
}

func TestAddressBookLimits(t *testing.T) {
	f := newSavedFixture(t)
	ctx := context.Background()
	if err := f.s.UserTx(ctx, f.aID, func(tx *UserTx) error {
		have, err := tx.ListAddressBookAccounts(ctx)
		if err != nil {
			return err
		}
		acct := AddressBookAccount{ServerURL: "https://dav.example.com/", Username: "ada", CredentialsCT: []byte{1}, CredentialsDEK: NewULID()}
		found := make([]FoundAddressBook, MaxSyncedAddressBooks+1)
		for i := range found {
			found[i].Href = "https://dav.example.com/" + NewULID().String()
		}
		for n := len(have); n < MaxAddressBookAccounts; n++ {
			acct.ID, acct.HomeURL = NewULID(), "https://dav.example.com/"+NewULID().String()
			if err := tx.CreateAddressBookAccount(ctx, acct, "dav", found); err != nil {
				return err
			}
			found = nil
		}
		acct.ID, acct.HomeURL = NewULID(), "https://dav.example.com/last/"
		if err := tx.CreateAddressBookAccount(ctx, acct, "dav", nil); !errors.Is(err, ErrAddressBookLimit) {
			t.Errorf("one account too many: %v", err)
		}
		books, err := tx.ListAddressBooks(ctx)
		if err != nil {
			return err
		}
		on := 0
		for _, b := range books {
			switch _, err := tx.SetAddressBookSync(ctx, b.ID, true); {
			case err == nil:
				on++
			case !errors.Is(err, ErrAddressBookLimit):
				return err
			}
		}
		if on != MaxSyncedAddressBooks {
			t.Errorf("%d address books sync, want %d", on, MaxSyncedAddressBooks)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
