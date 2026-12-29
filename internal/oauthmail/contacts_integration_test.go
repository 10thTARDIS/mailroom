// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package oauthmail

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

const mailAndContacts = "openid email https://mail.google.com/ " + ScopeGoogleContacts

func (h *connectHarness) reauth(user, acct ulid.ULID, contacts bool, who fakeWho) (asked string, res url.Values) {
	h.t.Helper()
	s, err := h.conn.Start(h.ctx, user, ProviderGoogle, &acct, contacts)
	if err != nil {
		h.t.Fatal(err)
	}
	u, _ := url.Parse(s.AuthorizeURL)
	code, state := h.idp.authorize(h.t, ProviderGoogle, s.AuthorizeURL, who)
	return u.Query().Get("scope"), h.callback(user, ProviderGoogle, url.Values{"code": {code}, "state": {state}})
}

func TestAddContactsToAGoogleAccount(t *testing.T) {
	h := newConnectHarness(t)
	a := h.user()
	acct := mustAccount(t, h.connect(a, ProviderGoogle, alice))
	other := mustAccount(t, h.connect(a, ProviderGoogle, fakeWho{sub: "google-sub-ada", email: "ada@example.com"}))
	covers := func() bool {
		var g store.OAuthGrant
		if err := h.st.UserTx(h.ctx, a, func(tx *store.UserTx) (err error) { g, err = tx.OAuthGrant(h.ctx, acct); return err }); err != nil {
			t.Fatal(err)
		}
		return GrantsGoogleContacts(g)
	}
	with, without := alice, alice
	with.scope, without.scope = mailAndContacts, "openid email https://mail.google.com/"

	// An ordinary reconnect does not ask for contacts nobody wanted.
	if asked, res := h.reauth(a, acct, false, without); strings.Contains(asked, "carddav") || res.Get("oauth") != ResultReconnected || covers() {
		t.Fatalf("ordinary reconnect asked %q: %v", asked, res)
	}
	// Unticking the contacts is a no, and leaves the mail account with what it had.
	before := h.creds(a, acct)
	asked, res := h.reauth(a, acct, true, without)
	if asked != mailAndContacts || res.Get("oauth") != ResultMissingContacts || covers() || h.creds(a, acct).OAuth.RefreshToken != before.OAuth.RefreshToken {
		t.Fatalf("contacts refused: asked %q, %v", asked, res)
	}
	if _, res := h.reauth(a, acct, true, with); res.Get("oauth") != ResultContactsAllowed || !covers() {
		t.Fatalf("contacts allowed: %v", res)
	}
	// From now on a reconnect keeps them.
	if asked, _ := h.reauth(a, acct, false, with); asked != mailAndContacts || !covers() {
		t.Errorf("reconnect with contacts asked %q", asked)
	}

	// Address books wait for the sign-in they use, and for no other.
	add := func(name string, mail ulid.ULID) ulid.ULID {
		id := store.NewULID()
		if err := h.st.UserTx(h.ctx, a, func(tx *store.UserTx) error {
			if err := tx.CreateAddressBookAccount(h.ctx, store.AddressBookAccount{ID: id, ServerURL: "https://x.example/", HomeURL: "https://x.example/" + name,
				Username: name, CredentialsCT: []byte{1}, CredentialsDEK: id, MailAccountID: &mail}, name, nil); err != nil {
				return err
			}
			return tx.SetAddressBookAccountState(h.ctx, id, []byte{1}, store.AddressBookAccountNeedsPassword, "")
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	mine, another := add("alice@example.com", acct), add("ada@example.com", other)
	state := func(id ulid.ULID) (s string) {
		if err := h.super.QueryRow(h.ctx, `SELECT state FROM app.address_book_accounts WHERE id = $1`, id.String()).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	changes := func(id ulid.ULID) int {
		return h.count(`SELECT count(*) FROM app.change_log WHERE user_id = $1 AND object_id = $2`, a.String(), id.String())
	}
	n := changes(mine)
	if _, res := h.reauth(a, acct, false, with); res.Get("oauth") != ResultReconnected || state(mine) != store.AddressBookAccountOK || changes(mine) != n+1 {
		t.Errorf("after a reconnect: %v, state %s, %d new change rows", res, state(mine), changes(mine)-n)
	}
	if state(another) != store.AddressBookAccountNeedsPassword {
		t.Error("a reconnect resumed the address book of another account")
	}

	// After a disconnect there is no grant to read; the address book remembers.
	if _, err := h.conn.Disconnect(h.ctx, a, acct); err != nil {
		t.Fatal(err)
	}
	if err := h.st.UserTx(h.ctx, a, func(tx *store.UserTx) error {
		return tx.SetAddressBookAccountState(h.ctx, mine, []byte{1}, store.AddressBookAccountNeedsPassword, "")
	}); err != nil {
		t.Fatal(err)
	}
	if asked, res := h.reauth(a, acct, false, with); asked != mailAndContacts || res.Get("oauth") != ResultReconnected || state(mine) != store.AddressBookAccountOK {
		t.Errorf("reconnect after a disconnect asked %q: %v, state %s", asked, res, state(mine))
	}

	// Deleting the mail account keeps the address book, waiting, and says so to clients.
	n = changes(mine)
	if err := h.st.UserTx(h.ctx, a, func(tx *store.UserTx) error { _, _, err := tx.DeleteAccount(h.ctx, acct); return err }); err != nil {
		t.Fatal(err)
	}
	if state(mine) != store.AddressBookAccountNeedsPassword || changes(mine) != n+1 ||
		h.count(`SELECT count(*) FROM app.address_book_accounts WHERE id = $1 AND mail_account_id IS NULL`, mine.String()) != 1 {
		t.Errorf("after deleting the mail account: state %s, %d new change rows", state(mine), changes(mine)-n)
	}

	if _, err := h.conn.Start(h.ctx, a, ProviderGoogle, nil, true); !errors.Is(err, ErrContactsOff) {
		t.Errorf("contacts for a new account: %v", err)
	}
	if _, err := h.conn.Start(h.ctx, a, ProviderMicrosoft, &other, true); !errors.Is(err, ErrContactsOff) {
		t.Errorf("contacts from Microsoft: %v", err)
	}
}
