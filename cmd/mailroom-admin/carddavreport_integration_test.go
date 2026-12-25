// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// fakeBook is a server with one address book per URL.
type fakeBook map[string]struct {
	cards map[string]carddav.Card
	cut   bool
	err   error
}

func (f fakeBook) Changes(_ context.Context, book, token string) (carddav.Changes, error) {
	b := f[book]
	ch := carddav.Changes{Complete: !b.cut}
	if token != "" {
		return ch, errors.New("a first sync has no token")
	}
	for u := range b.cards {
		ch.Cards = append(ch.Cards, carddav.Ref{URL: u})
	}
	return ch, b.err
}

func (f fakeBook) Cards(_ context.Context, book string, urls []string, each func(carddav.Card) error) error {
	for _, u := range urls {
		c := f[book].cards[u]
		c.URL = u
		if err := each(c); err != nil {
			return err
		}
	}
	return nil
}

// Every case once or more, counted by hand, against a real Postgres.
func TestCarddavReport(t *testing.T) {
	h := newUntangleHarness(t)
	ctx := context.Background()
	uid := seedUntangleUser(t, h.super, "cdr-"+store.NewULID().String())
	other := seedUntangleUser(t, h.super, "cdr-other-"+store.NewULID().String())
	const base = "https://dav.example.com/ada/"
	account := func() store.AddressBookAccount {
		return store.AddressBookAccount{ID: store.NewULID(), ServerURL: "https://dav.example.com/", Username: "ada", CredentialsCT: []byte("x"), CredentialsDEK: addressbook.PasswordSchemeV1, HomeURL: base}
	}
	contact := func(tx *store.UserTx, name string, addrs ...string) ulid.ULID {
		t.Helper()
		patch := store.ContactMarkersPatch{}
		if name != "" {
			patch.UserNameSet, patch.UserName = true, &name
		}
		id, err := tx.CreateContact(ctx, addrs, patch)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	acct := account()
	var linked ulid.ULID
	if err := h.store.UserTx(ctx, uid, func(tx *store.UserTx) error {
		contact(tx, "Ada", "ada@example.com", "Ada@Work.example")
		contact(tx, "Bea", "bea@example.com")
		linked = contact(tx, "Cy", "cy@example.com")
		return tx.CreateAddressBookAccount(ctx, acct, "dav.example.com", []store.FoundAddressBook{
			{Href: base + "friends/", Name: "Friends\x1b[31m"}, {Href: base + "empty/", Name: "Empty"},
			{Href: base + "cut/", Name: "Cut"}, {Href: base + "down/", Name: "Down"}})
	}); err != nil {
		t.Fatal(err)
	}
	// Another user's contact with an address of ours: it must not be seen.
	if err := h.store.UserTx(ctx, other, func(tx *store.UserTx) error {
		contact(tx, "Theirs", "new@example.com")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.super.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	mailAccount := store.NewULID().String()
	exec(`INSERT INTO app.accounts (id, user_id, name, imap_host, smtp_host, credentials_ct, credentials_dek)
	      VALUES ($1, $2, 'primary', 'mail.example.com', 'smtp.example.com', 'x', $3)`, mailAccount, uid.String(), store.NewULID().String())
	exec(`INSERT INTO app.identities (id, user_id, account_id, kind, domain) VALUES ($1, $2, $3, 'domain_wildcard', 'own.example')`,
		store.NewULID().String(), uid.String(), mailAccount)
	// Known from mail, and not saved.
	seen := store.NewULID().String()
	exec(`INSERT INTO app.contacts (id, user_id, display_name) VALUES ($1, $2, 'Dee')`, seen, uid.String())
	exec(`INSERT INTO app.contact_addresses (id, user_id, contact_id, address) VALUES ($1, $2, $3, 'dee@example.com')`,
		store.NewULID().String(), uid.String(), seen)
	exec(`INSERT INTO app.address_book_cards (id, user_id, book_id, contact_id, href, raw_ct, raw_dek, state)
	      SELECT $1, user_id, id, $3, $4, 'x', $5, 'linked' FROM app.address_books WHERE user_id = $2 AND href = $6`,
		store.NewULID().String(), uid.String(), linked.String(), base+"friends/here.vcf", addressbook.CardSchemeV1.String(), base+"friends/")

	card := func(lines ...string) carddav.Card {
		return carddav.Card{Raw: []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n")}
	}
	server := fakeBook{}
	b := server[base+"friends/"]
	b.cards = map[string]carddav.Card{}
	for name, c := range map[string]carddav.Card{
		"here.vcf":    card("FN:Cy", "EMAIL:cy@example.com"),
		"a.vcf":       card("FN:New", "EMAIL:new@example.com", "EMAIL:anything@own.example"),
		"b.vcf":       card("FN:New two", "EMAIL:new2@example.com", "EMAIL:not an address"),
		"c.vcf":       card("FN:SECRET-NAME", "TEL:1"),
		"d.vcf":       card("FN:Ada L.", "EMAIL:ADA@example.com", "EMAIL:ada@work.example"),
		"e.vcf":       card("FN:Dee", "EMAIL:dee@example.com"),
		"f.vcf":       card("FN:Both", "EMAIL:ada@example.com", "EMAIL:bea@example.com"),
		"g.vcf":       card("FN:Cy again", "EMAIL:cy@example.com"),
		"h.vcf":       card("FN:Family", "X-ADDRESSBOOKSERVER-KIND:group"),
		"i.vcf":       {Raw: []byte("not a card")},
		"gone.vcf":    {Gone: true},
		"refused.vcf": {Err: errors.New("403")},
	} {
		b.cards[base+"friends/"+name] = c
	}
	server[base+"friends/"] = b
	b.cut = true
	server[base+"cut/"] = b
	b.cut, b.err = false, carddav.ErrPassword
	server[base+"down/"] = b

	written := func() string {
		t.Helper()
		var s string
		if err := h.super.QueryRow(ctx, `SELECT concat_ws(' ',
			(SELECT count(*) FROM app.change_log WHERE user_id = $1), (SELECT count(*) FROM app.contacts WHERE user_id = $1),
			(SELECT count(*) FROM app.contact_addresses WHERE user_id = $1), (SELECT count(*) FROM app.address_book_cards WHERE user_id = $1),
			(SELECT string_agg(b::text, '|' ORDER BY b.id) FROM app.address_books b WHERE user_id = $1),
			(SELECT string_agg(a::text, '|' ORDER BY a.id) FROM app.address_book_accounts a WHERE user_id = $1))`, uid.String()).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := written()
	var out bytes.Buffer
	err := carddavReport(ctx, &out, h.store, []ulid.ULID{uid, other}, func(_ context.Context, _ ulid.ULID, a store.AddressBookAccount) (addressbook.Book, error) {
		if a.ID != acct.ID {
			t.Errorf("opened account %s", a.ID)
		}
		return server, nil
	})
	if err == nil || !strings.Contains(err.Error(), "2 of 4") {
		t.Errorf("two address books can't be measured, and the error is %v", err)
	}
	if after := written(); after != before {
		t.Errorf("the report wrote something:\n%s\n%s", before, after)
	}
	got := out.String()
	for _, want := range []string{
		"12 cards on the server",
		"     2  become a new contact\n",
		"     1  become a new contact with no email address\n",
		"     2  link to a contact Mailroom has\n",
		"     1  match several contacts",
		"     1  match a contact that has another card here",
		"     1  are groups",
		"     1  can't be read",
		"     1  are in Mailroom from an earlier sync\n",
		"     1  the server would not give\n",
		"     1  were deleted while this ran\n",
		"     4  contacts become saved",         // three new ones, and Dee
		"     1  linked contacts keep the name", // Ada
		"     1  addresses are the user's own",
		"     1  addresses can't be used",
		`address book "Empty": 0 cards on the server` + "\n    the server says it is empty\n",
		`address book "Cut": NOT MEASURED: addressbook: the server did not list the whole address book`,
		`address book "Down": NOT MEASURED: carddav: the server refused`,
		"no address book account\n",
		"4 address books, 2 not measured\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(got, "SECRET") || strings.Contains(got, "\x1b") || strings.Contains(got, "@example") {
		t.Error("the report prints what is in a card, or a control character")
	}
	if t.Failed() {
		t.Log(got)
	}
}
