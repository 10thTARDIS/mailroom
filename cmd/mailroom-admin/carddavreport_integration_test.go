// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

const base = "https://dav.example.com/ada/"

// carddavFixture has a user with contacts, and a server on which every case
// happens at least once in the address book "Friends".
type carddavFixture struct {
	h          *untangleHarness
	uid, other ulid.ULID
	acct       store.AddressBookAccount
	server     fakeBook
}

func newCarddavFixture(t *testing.T) carddavFixture {
	t.Helper()
	h := newUntangleHarness(t)
	ctx := context.Background()
	uid := seedUntangleUser(t, h.super, "cdr-"+store.NewULID().String())
	other := seedUntangleUser(t, h.super, "cdr-other-"+store.NewULID().String())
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
		"e.vcf":       card("FN:Dee D.", "UID:dee", "EMAIL:dee@example.com", "EMAIL:dee2@example.com", "TEL;TYPE=cell:123", "URL:www.example.com/dee", "URL:javascript:alert(1)", "X-ODD:kept"),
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
	return carddavFixture{h: h, uid: uid, other: other, acct: acct, server: server}
}

// Every case once or more, counted by hand, against a real Postgres.
func TestCarddavReport(t *testing.T) {
	f := newCarddavFixture(t)
	h, uid, other, acct, server := f.h, f.uid, f.other, f.acct, f.server
	ctx := context.Background()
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
		"     1  other values can't be shown",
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

func TestCarddavImport(t *testing.T) {
	f := newCarddavFixture(t)
	ctx := context.Background()
	keys := fakeMasterKeyProvider{key: accountsReportMaster}
	conn := &addressbook.Connector{Keys: keys}
	var book store.AddressBook
	in := func(fn func(tx *store.UserTx) error) {
		t.Helper()
		if err := f.h.store.UserTx(ctx, f.uid, fn); err != nil {
			t.Fatal(err)
		}
	}
	in(func(tx *store.UserTx) error {
		books, err := tx.ListAddressBooks(ctx)
		for _, b := range books {
			if b.Href == base+"friends/" {
				book = b
			}
		}
		return err
	})
	changes := func() (n, contacts int) {
		t.Helper()
		if err := f.h.super.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE object_type = 'Contact') FROM app.change_log WHERE user_id = $1`,
			f.uid.String()).Scan(&n, &contacts); err != nil {
			t.Fatal(err)
		}
		return n, contacts
	}
	text := func(sql string, args ...any) string {
		t.Helper()
		var s string
		if err := f.h.super.QueryRow(ctx, sql, append([]any{f.uid.String()}, args...)...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return s
	}

	// Off until the user turns it on.
	all, before := changes()
	if _, err := conn.Import(ctx, f.h.store, f.uid, f.server, book); !errors.Is(err, store.ErrAddressBookNotSyncing) {
		t.Fatalf("a book that is not syncing: %v", err)
	}
	if n, _ := changes(); n != all {
		t.Error("a refused import wrote something")
	}
	in(func(tx *store.UserTx) error { _, err := tx.SetAddressBookSync(ctx, book.ID, true); return err })

	said, err := addressbook.FirstSync(ctx, f.h.store, f.uid, f.server, book)
	if err != nil {
		t.Fatal(err)
	}
	did, err := conn.Import(ctx, f.h.store, f.uid, f.server, book)
	if err != nil || did != said {
		t.Fatalf("the report said %+v\nthe import did %+v, %v", said, did, err)
	}
	if _, n := changes(); n-before != 5 {
		t.Errorf("%d Contact change rows for 3 new and 2 linked contacts", n-before)
	}
	if got := text(`SELECT string_agg(state || ' ' || n, ', ' ORDER BY state) FROM
		(SELECT state, count(*) AS n FROM app.address_book_cards WHERE user_id = $1 GROUP BY state) s`); got != "ask 2, group 1, linked 6, unreadable 1" {
		t.Errorf("cards: %s", got)
	}

	// Dee was known from mail and not saved. Her own name was a learned one.
	const dee = `(SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = 'dee@example.com')`
	if got := text(`SELECT concat_ws('|', display_name, user_display_name, saved_at IS NOT NULL) FROM app.contacts WHERE user_id = $1 AND id = ` + dee); got != "Dee|Dee D.|t" {
		t.Errorf("Dee: %s", got)
	}
	if got := text(`SELECT string_agg(address || ' ' || seen_count, ', ' ORDER BY address) FROM app.contact_addresses WHERE user_id = $1 AND contact_id = ` + dee); got != "dee2@example.com 0, dee@example.com 1" {
		t.Errorf("Dee's addresses: %s", got)
	}
	if got := text(`SELECT string_agg(concat_ws(' ', d.kind, d.label, d.value, c.uid, c.contact_was_saved), ', ' ORDER BY d.position)
		FROM app.contact_details d JOIN app.address_book_cards c ON c.id = d.card_id WHERE d.user_id = $1 AND d.contact_id = ` + dee); got != "phone mobile 123 dee f, url  https://www.example.com/dee dee f" {
		t.Errorf("Dee's details: %s", got)
	}
	// Ada's name is the user's, so the card's is not used.
	if got := text(`SELECT user_display_name FROM app.contacts c JOIN app.contact_addresses a ON a.contact_id = c.id WHERE c.user_id = $1 AND a.address = 'ada@example.com'`); got != "Ada" {
		t.Errorf("Ada became %q", got)
	}
	// Nobody was joined to anybody.
	if got := text(`SELECT count(DISTINCT contact_id)::text FROM app.contact_addresses WHERE user_id = $1 AND address IN ('ada@example.com', 'bea@example.com', 'cy@example.com')`); got != "3" {
		t.Errorf("Ada, Bea and Cy are %s contacts", got)
	}

	// The card is what the server sent, and sealed.
	rows, err := f.h.super.Query(ctx, `SELECT id, href, raw_ct FROM app.address_book_cards WHERE user_id = $1 AND href <> $2`, f.uid.String(), base+"friends/here.vcf")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, href string
		var ct []byte
		if err := rows.Scan(&id, &href, &ct); err != nil {
			t.Fatal(err)
		}
		n++
		want := f.server[base+"friends/"].cards[href].Raw
		raw, err := addressbook.OpenCard(accountsReportMaster, f.uid, ulid.MustParse(id), ct)
		if err != nil || !bytes.Equal(raw, want) || bytes.Contains(ct, []byte("BEGIN")) {
			t.Errorf("%s: %q, %v", href, raw, err)
		}
	}
	if n != 9 {
		t.Errorf("%d cards stored, want 9", n)
	}

	// Again, with nothing changed.
	all, _ = changes()
	did, err = conn.Import(ctx, f.h.store, f.uid, f.server, book)
	if err != nil || did.AlreadyHere != 10 || did.Saves != 0 {
		t.Errorf("the second run: %+v, %v", did, err)
	}
	if n, _ := changes(); n != all {
		t.Errorf("the second run wrote %d change rows", n-all)
	}
}

// Matching in batches comes to what matching at once does: cards that share an
// address are far apart here.
func TestCarddavImportInBatches(t *testing.T) {
	f := newCarddavFixture(t)
	ctx := context.Background()
	b := f.server[base+"empty/"]
	b.cards = map[string]carddav.Card{}
	for i := range 130 {
		b.cards[fmt.Sprintf("%sempty/%03d.vcf", base, i)] = carddav.Card{Raw: fmt.Appendf(nil,
			"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:P%d\r\nEMAIL:p%d@example.com\r\nEMAIL:q%d@example.com\r\nEND:VCARD\r\n", i, i%60, i%110)}
	}
	f.server[base+"empty/"] = b
	var book store.AddressBook
	if err := f.h.store.UserTx(ctx, f.uid, func(tx *store.UserTx) error {
		books, err := tx.ListAddressBooks(ctx)
		for _, b := range books {
			if b.Href == base+"empty/" {
				book = b
			}
		}
		if err == nil {
			_, err = tx.SetAddressBookSync(ctx, book.ID, true)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	said, err := addressbook.FirstSync(ctx, f.h.store, f.uid, f.server, book)
	if err != nil {
		t.Fatal(err)
	}
	did, err := (&addressbook.Connector{Keys: fakeMasterKeyProvider{key: accountsReportMaster}}).Import(ctx, f.h.store, f.uid, f.server, book)
	if err != nil || did != said || did.Count(addressbook.CaseNew) == 0 || did.Count(addressbook.CaseSecond) == 0 {
		t.Errorf("the report said %+v\nthe import did %+v, %v", said, did, err)
	}
}

// A match made before the contacts changed is refused whole.
func TestImportCardStale(t *testing.T) {
	f := newCarddavFixture(t)
	ctx := context.Background()
	if err := f.h.store.UserTx(ctx, f.uid, func(tx *store.UserTx) error {
		books, err := tx.ListAddressBooks(ctx)
		if err != nil {
			return err
		}
		for name, c := range map[string]store.NewCard{
			"another contact got the address": {Contact: store.NewULID(), Make: true, Addresses: []string{"free@example.com", "bea@example.com"}},
			"the contact is gone":             {Contact: store.NewULID()},
		} {
			c.ID, c.BookID, c.URL, c.RawCT, c.RawDEK, c.State = store.NewULID(), books[0].ID, "u", []byte("x"), store.NewULID(), store.CardLinked
			if err := tx.ImportCard(ctx, c); !errors.Is(err, store.ErrCardMatchStale) {
				t.Errorf("%s: %v", name, err)
			}
		}
		m, err := tx.MatchAddressBook(ctx, books[0].ID, []string{"free@example.com"})
		if len(m.Holder) != 0 {
			t.Error("half a card was left behind")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
