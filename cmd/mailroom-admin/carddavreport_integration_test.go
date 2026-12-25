// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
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
		ch.Cards = append(ch.Cards, carddav.Ref{URL: u, ETag: b.cards[u].ETag})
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

// Save checks the version as a server does. A card named busy.vcf changes under
// every write, and one named refused.vcf can't be written to.
func (f fakeBook) Save(_ context.Context, was carddav.Card, raw []byte) (carddav.Card, error) {
	for _, b := range f {
		c, ok := b.cards[was.URL]
		switch {
		case !ok:
			continue
		case c.ETag != was.ETag || strings.HasSuffix(was.URL, "/busy.vcf"):
			return carddav.Card{}, carddav.ErrChanged
		case strings.HasSuffix(was.URL, "/refused.vcf"):
			return carddav.Card{}, &carddav.StatusError{Method: "PUT", Status: 403}
		}
		c = carddav.Card{URL: was.URL, ETag: was.ETag + "+", Raw: raw}
		b.cards[was.URL] = c
		return c, nil
	}
	return carddav.Card{}, carddav.ErrChanged
}

// Delete checks the version as Save does.
func (f fakeBook) Delete(_ context.Context, was carddav.Card) error {
	for _, b := range f {
		c, ok := b.cards[was.URL]
		switch {
		case !ok:
			continue
		case strings.HasSuffix(was.URL, "/refused.vcf"):
			return &carddav.StatusError{Method: "DELETE", Status: 403}
		case c.ETag != was.ETag || strings.HasSuffix(was.URL, "/busy.vcf"):
			return carddav.ErrChanged
		}
		delete(b.cards, was.URL)
	}
	return nil
}

// Create never writes over a card. It turns down the contact named "Refused".
func (f fakeBook) Create(_ context.Context, book, name string, raw []byte) (carddav.Card, error) {
	u := book + name
	if _, ok := f[book].cards[u]; ok {
		return carddav.Card{URL: u}, carddav.ErrChanged
	}
	if strings.Contains(string(raw), "FN:Refused") {
		return carddav.Card{}, &carddav.StatusError{Method: "PUT", Status: 403}
	}
	c := carddav.Card{URL: u, ETag: `"new"`, Raw: raw}
	f[book].cards[u] = c
	return c, nil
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
	exec(`INSERT INTO app.address_book_cards (id, user_id, book_id, contact_id, href, raw_ct, raw_dek, state, etag)
	      SELECT $1, user_id, id, $3, $4, 'x', $5, 'linked', '"1"' FROM app.address_books WHERE user_id = $2 AND href = $6`,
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
		c.ETag = `"1"`
		b.cards[base+"friends/"+name] = c
	}
	server[base+"friends/"] = b
	b.cut = true
	server[base+"cut/"] = b
	b.cut, b.err = false, carddav.ErrPassword
	server[base+"down/"] = b
	return carddavFixture{h: h, uid: uid, other: other, acct: acct, server: server}
}

func (f fakeBook) Card(_ context.Context, url string) (carddav.Card, error) {
	for _, b := range f {
		if c, ok := b.cards[url]; ok {
			c.URL = url
			return c, nil
		}
	}
	return carddav.Card{URL: url, Gone: true}, nil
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
	if _, err := conn.Sync(ctx, f.h.store, f.uid, f.server, book, 0); !errors.Is(err, store.ErrAddressBookNotSyncing) {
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
	did, err := conn.Sync(ctx, f.h.store, f.uid, f.server, book, 0)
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
	did, err = conn.Sync(ctx, f.h.store, f.uid, f.server, book, 0)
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
	did, err := (&addressbook.Connector{Keys: fakeMasterKeyProvider{key: accountsReportMaster}}).Sync(ctx, f.h.store, f.uid, f.server, book, 0)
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

// carddavBook gives an empty address book of the fixture, syncing, and what a
// test asks of it.
type carddavBook struct {
	t    *testing.T
	f    carddavFixture
	book store.AddressBook
	conn *addressbook.Connector
}

func newCarddavBook(t *testing.T) *carddavBook {
	t.Helper()
	b := &carddavBook{t: t, f: newCarddavFixture(t), conn: &addressbook.Connector{Keys: fakeMasterKeyProvider{key: accountsReportMaster}}}
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		books, err := tx.ListAddressBooks(context.Background())
		for _, x := range books {
			if x.Href == base+"empty/" {
				b.book = x
			}
		}
		if err == nil {
			_, err = tx.SetAddressBookSync(context.Background(), b.book.ID, true)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	x := b.f.server[base+"empty/"]
	x.cards = map[string]carddav.Card{}
	b.f.server[base+"empty/"] = x
	return b
}

func (b *carddavBook) put(name, etag string, lines ...string) {
	b.f.server[base+"empty/"].cards[base+"empty/"+name] = carddav.Card{ETag: etag,
		Raw: []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n")}
}

func (b *carddavBook) del(name string) {
	delete(b.f.server[base+"empty/"].cards, base+"empty/"+name)
}

func (b *carddavBook) text(sql string, args ...any) string {
	b.t.Helper()
	var s *string
	if err := b.f.h.super.QueryRow(context.Background(), sql, append([]any{b.f.uid.String()}, args...)...).Scan(&s); err != nil {
		b.t.Fatalf("%s: %v", sql, err)
	}
	if s == nil {
		return ""
	}
	return *s
}

// sync runs once and says what it did, with the Contact rows it logged.
func (b *carddavBook) sync(mayRemove int) (string, error) {
	b.t.Helper()
	const rows = `SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact'`
	before, _ := strconv.Atoi(b.text(rows))
	r, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, b.f.server, b.book, mayRemove)
	after, _ := strconv.Atoi(b.text(rows))
	return fmt.Sprintf("same %d changed %d moved %d removed %d rows %d", r.AlreadyHere, r.Changed, r.Moved, r.Removed, after-before), err
}

func (b *carddavBook) want(step, want string) {
	b.t.Helper()
	if got, err := b.sync(0); err != nil || got != want {
		b.t.Errorf("%s: %s, %v\nwant %s", step, got, err, want)
	}
}

// person is all a contact shows, found by an address.
func (b *carddavBook) person(address string) string {
	b.t.Helper()
	return b.text(`SELECT concat_ws('|', COALESCE(c.user_display_name, c.display_name), CASE WHEN c.saved_at IS NULL THEN 'unsaved' ELSE 'saved' END,
		(SELECT string_agg(a.address::text, ' ' ORDER BY a.address) FROM app.contact_addresses a WHERE a.contact_id = c.id),
		(SELECT string_agg(d.value, ' ' ORDER BY d.position) FROM app.contact_details d WHERE d.contact_id = c.id))
		FROM app.contacts c JOIN app.contact_addresses x ON x.contact_id = c.id WHERE c.user_id = $1 AND x.address = $2::citext`, address)
}

func TestCarddavSyncChanges(t *testing.T) {
	b := newCarddavBook(t)
	b.put("d.vcf", `"1"`, "FN:Dee D.", "UID:dee", "EMAIL:dee@example.com", "EMAIL:typo@example.com", "TEL:1", "TEL:2")
	b.put("e.vcf", `"1"`, "FN:Eve", "UID:eve", "EMAIL:eve@example.com")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 2")
	is := func(step, address, want string) {
		t.Helper()
		if got := b.person(address); got != want {
			t.Errorf("%s: %q, want %q", step, got, want)
		}
	}
	is("first", "dee@example.com", "Dee D.|saved|dee@example.com typo@example.com|1 2")
	bookRows := `SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'AddressBook'`
	quiet := b.text(bookRows)
	b.want("nothing new", "same 2 changed 0 moved 0 removed 0 rows 0")
	if b.text(bookRows) != quiet {
		t.Error("a quiet sync logged a change to the address book")
	}

	// A remote edit is exactly one change. The kept phone number keeps its row.
	two := b.text(`SELECT id FROM app.contact_details WHERE user_id = $1 AND value = '2'`)
	b.put("d.vcf", `"2"`, "FN:Dee Dee", "UID:dee", "EMAIL:dee@example.com", "EMAIL:right@example.com", "TEL:2", "TEL:3", "X-NEW:kept")
	b.want("edited", "same 1 changed 1 moved 0 removed 0 rows 1")
	is("edited", "dee@example.com", "Dee Dee|saved|dee@example.com right@example.com|2 3")
	if b.text(`SELECT id FROM app.contact_details WHERE user_id = $1 AND value = '2'`) != two {
		t.Error("a detail that did not change was replaced")
	}
	// A new version that shows nothing new is no change.
	b.put("d.vcf", `"3"`, "FN:Dee Dee", "UID:dee", "EMAIL:dee@example.com", "EMAIL:right@example.com", "TEL:2", "TEL:3", "REV:20260101T000000Z")
	b.want("only REV", "same 1 changed 1 moved 0 removed 0 rows 0")

	// The user's own name stands, and an address with mail stays.
	if _, err := b.f.h.super.Exec(context.Background(), `UPDATE app.contacts SET user_display_name = 'Mine' WHERE id = (SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = 'dee@example.com')`, b.f.uid.String()); err != nil {
		t.Fatal(err)
	}
	b.put("d.vcf", `"4"`, "FN:Dolly", "UID:dee", "EMAIL:right@example.com", "TEL:3")
	b.want("renamed there", "same 1 changed 1 moved 0 removed 0 rows 1")
	is("renamed there", "dee@example.com", "Mine|saved|dee@example.com right@example.com|3")

	// An address another contact has stays there.
	b.put("d.vcf", `"5"`, "FN:Dolly", "UID:dee", "EMAIL:right@example.com", "EMAIL:eve@example.com", "TEL:3")
	b.want("shared address", "same 1 changed 1 moved 0 removed 0 rows 0")
	is("shared address", "eve@example.com", "Eve|saved|eve@example.com")

	// Garbage takes nothing away, and is recovered from.
	b.put("e.vcf", `"2"`, "X-ODD:1")
	b.want("unreadable", "same 1 changed 1 moved 0 removed 0 rows 0")
	is("unreadable", "eve@example.com", "Eve|saved|eve@example.com")
	b.put("e.vcf", `"3"`, "FN:Eva", "UID:eve", "EMAIL:eve@example.com")
	b.want("readable again", "same 1 changed 1 moved 0 removed 0 rows 1")
	is("readable again", "eve@example.com", "Eva|saved|eve@example.com")

	// The same card at another address keeps its link.
	card := b.text(`SELECT id FROM app.address_book_cards WHERE user_id = $1 AND uid = 'eve'`)
	b.del("e.vcf")
	b.put("moved.vcf", `"1"`, "FN:Eva", "UID:eve", "EMAIL:eve@example.com", "TEL:9")
	b.want("moved", "same 1 changed 0 moved 1 removed 0 rows 1")
	if b.text(`SELECT id FROM app.address_book_cards WHERE user_id = $1 AND uid = 'eve' AND state = 'linked' AND href LIKE '%moved.vcf'`) != card {
		t.Error("a moved card lost its row")
	}

	// A card that asked and is now clear is decided afresh.
	b.put("q.vcf", `"1"`, "FN:Q", "EMAIL:ada@example.com", "EMAIL:bea@example.com")
	b.want("a question", "same 2 changed 0 moved 0 removed 0 rows 0")
	b.put("q.vcf", `"2"`, "FN:Q", "EMAIL:q@example.com")
	b.want("answered there", "same 2 changed 1 moved 0 removed 0 rows 1")
	is("answered there", "q@example.com", "Q|saved|q@example.com")
}

func TestCarddavSyncDeletes(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	// Dee was known from mail and not saved; Ada the user saved and named.
	b.put("d.vcf", `"1"`, "FN:Dee D.", "UID:dee", "EMAIL:dee@example.com", "EMAIL:dee2@example.com", "TEL:1")
	b.put("a.vcf", `"1"`, "FN:Ada L.", "EMAIL:ada@example.com", "TEL:2")
	b.put("n.vcf", `"1"`, "FN:Nan", "UID:nan", "EMAIL:nan@example.com")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 3")
	if _, err := b.f.h.super.Exec(ctx, `UPDATE app.contacts SET notes = 'mine', vip = true WHERE id = (SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = 'dee@example.com')`, b.f.uid.String()); err != nil {
		t.Fatal(err)
	}

	// Missing from the listing, and still there when asked for: nothing happens.
	hidden := b.f.server[base+"empty/"].cards[base+"empty/d.vcf"]
	b.del("d.vcf")
	elsewhere := b.f.server[base+"cut/"]
	elsewhere.cards = map[string]carddav.Card{base + "empty/d.vcf": hidden}
	b.f.server[base+"cut/"] = elsewhere
	b.want("a listing that is wrong", "same 2 changed 0 moved 0 removed 0 rows 0")

	elsewhere.cards = nil
	b.f.server[base+"cut/"] = elsewhere
	// "Friends" has cards of the same names under its own address only.
	b.del("a.vcf")
	b.del("n.vcf")
	b.want("deleted", "same 0 changed 0 moved 0 removed 3 rows 3")
	for address, want := range map[string]string{
		"dee@example.com": "Dee|unsaved|dee2@example.com dee@example.com", // as it was, with its learned name
		"ada@example.com": "Ada|saved|ada@example.com ada@work.example",
		"nan@example.com": "Nan|unsaved|nan@example.com", // no other name to show
	} {
		if got := b.person(address); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
	if got := b.text(`SELECT notes || vip FROM app.contacts c JOIN app.contact_addresses a ON a.contact_id = c.id WHERE c.user_id = $1 AND a.address = 'dee@example.com'`); got != "minetrue" {
		t.Errorf("what is Mailroom's own: %s", got)
	}
	if got := b.text(`SELECT count(*)::text FROM app.address_book_cards WHERE user_id = $1 AND state = 'removed' AND removed_at IS NOT NULL AND octet_length(raw_ct) > 50`); got != "3" {
		t.Errorf("%s cards kept for Put back, want 3", got)
	}
	b.want("again", "same 0 changed 0 moved 0 removed 0 rows 0")
	b.put("d.vcf", `"1"`, "FN:Dee D.", "UID:dee", "EMAIL:dee@example.com")
	b.want("back on the server", "same 0 changed 0 moved 0 removed 0 rows 1")
	if got := b.person("dee@example.com"); got != "Dee D.|saved|dee2@example.com dee@example.com" {
		t.Errorf("back: %q", got)
	}
}

func TestCarddavSyncManyGone(t *testing.T) {
	b := newCarddavBook(t)
	for i := range 55 {
		b.put(fmt.Sprintf("%02d.vcf", i), `"1"`, fmt.Sprintf("FN:P%d", i), fmt.Sprintf("EMAIL:p%d@example.com", i))
	}
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 55")
	for i := range 11 {
		b.del(fmt.Sprintf("%02d.vcf", i))
	}
	b.want("11 of 55 is a fifth, not more", "same 44 changed 0 moved 0 removed 11 rows 11")
	b.put("new.vcf", `"1"`, "FN:New", "EMAIL:brand@example.com")
	for i := 11; i < 22; i++ {
		b.del(fmt.Sprintf("%02d.vcf", i))
	}
	if got, err := b.sync(0); !errors.Is(err, addressbook.ErrManyGone) || !strings.HasSuffix(got, "removed 0 rows 0") {
		t.Errorf("11 of 44: %s, %v", got, err)
	}
	if got := b.text(`SELECT state || ' ' || state_detail FROM app.address_books WHERE user_id = $1 AND id = $2`, b.book.ID.String()); got != "paused 11 of 44" {
		t.Errorf("the address book is %q", got)
	}
	if got, err := b.sync(11); err != nil || got != "same 33 changed 0 moved 0 removed 11 rows 12" {
		t.Errorf("with the user's yes: %s, %v", got, err)
	}
	if got := b.text(`SELECT state FROM app.address_books WHERE user_id = $1 AND id = $2`, b.book.ID.String()); got != "ok" {
		t.Errorf("the address book is %q", got)
	}

	// Listed as changed, and each of them gone when asked for.
	x := b.f.server[base+"empty/"]
	for u := range x.cards {
		x.cards[u] = carddav.Card{ETag: `"2"`, Gone: true}
	}
	if got, err := b.sync(0); !errors.Is(err, addressbook.ErrManyGone) || !strings.HasSuffix(got, "removed 0 rows 0") {
		t.Errorf("found gone one by one: %s, %v", got, err)
	}
}

// tokenBook answers with a token, and records which it was asked with.
type tokenBook struct {
	fakeBook
	asked []string
	next  carddav.Changes
	// checked are the cards asked for by themselves.
	checked []string
}

func (b *tokenBook) Card(ctx context.Context, url string) (carddav.Card, error) {
	b.checked = append(b.checked, url)
	return b.fakeBook.Card(ctx, url)
}

func (b *tokenBook) Changes(_ context.Context, _, token string) (carddav.Changes, error) {
	b.asked = append(b.asked, token)
	return b.next, nil
}

func TestCarddavSyncToken(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:A", "EMAIL:a1@example.com")
	b.put("b.vcf", `"1"`, "FN:B", "EMAIL:b1@example.com")
	const a, bb = base + "empty/a.vcf", base + "empty/b.vcf"
	server := &tokenBook{fakeBook: b.f.server}
	run := func(step string, next carddav.Changes, removed int) {
		t.Helper()
		server.next = next
		r, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, server, b.book, 0)
		if err != nil || r.Removed != removed {
			t.Errorf("%s: %+v, %v", step, r, err)
		}
	}
	run("all", carddav.Changes{Cards: []carddav.Ref{{URL: a, ETag: `"1"`}, {URL: bb, ETag: `"1"`}}, Token: "t1", Complete: true}, 0)
	// A card the server will not give: the token stays, or the change is lost.
	cards := b.f.server[base+"empty/"].cards
	good := cards[a]
	cards[a] = carddav.Card{Err: errors.New("500")}
	run("one refused", carddav.Changes{Cards: []carddav.Ref{{URL: a, ETag: `"2"`}}, Token: "t2"}, 0)
	cards[a] = good
	// Cards a partial answer leaves out are not gone.
	run("nothing named", carddav.Changes{Token: "t3"}, 0)
	delete(cards, bb)
	run("one named gone", carddav.Changes{Gone: []string{bb}, Token: "t4"}, 1)
	run("last", carddav.Changes{Token: "t5"}, 0)
	// Not even suspected: only the card named gone was checked.
	if len(server.checked) != 1 || server.checked[0] != bb {
		t.Errorf("checked %q", server.checked)
	}
	if got := strings.Join(server.asked, ","); got != ",t1,t1,t3,t4" {
		t.Errorf("asked with %q", got)
	}
}

// A card that loses its last address takes it from the contact.
func TestCarddavSyncLastAddress(t *testing.T) {
	b := newCarddavBook(t)
	b.put("l.vcf", `"1"`, "FN:Lee", "UID:lee", "EMAIL:lee@example.com", "TEL:1")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	b.put("l.vcf", `"2"`, "FN:Lee", "UID:lee", "TEL:1")
	b.want("no address", "same 0 changed 1 moved 0 removed 0 rows 1")
	if n := b.text(`SELECT count(*)::text FROM app.contact_addresses WHERE user_id = $1 AND address = 'lee@example.com'`); n != "0" {
		t.Error("the address is still there")
	}
}

// When a card that seems gone can't be asked for, nothing is decided and the
// token stays, or the deletion would never be named again.
func TestCarddavSyncUnsure(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:A", "UID:a", "EMAIL:a1@example.com")
	const a, moved = base + "empty/a.vcf", base + "empty/z.vcf"
	server := &tokenBook{fakeBook: b.f.server}
	run := func(step string, next carddav.Changes, want string) {
		t.Helper()
		server.next = next
		r, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, server, b.book, 0)
		got := fmt.Sprintf("moved %d removed %d waiting %d cards %s token %s", r.Moved, r.Removed, r.NotFetched,
			b.text(`SELECT count(*)::text FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2`, b.book.ID.String()),
			b.text(`SELECT sync_token FROM app.address_books WHERE user_id = $1 AND id = $2`, b.book.ID.String()))
		if err != nil || got != want {
			t.Errorf("%s: %s, %v\nwant %s", step, got, err, want)
		}
	}
	run("first", carddav.Changes{Cards: []carddav.Ref{{URL: a, ETag: `"1"`}}, Token: "t1", Complete: true}, "moved 0 removed 0 waiting 0 cards 1 token t1")
	cards := b.f.server[base+"empty/"].cards
	cards[a] = carddav.Card{Err: errors.New("500")}
	run("deleted, says the listing", carddav.Changes{Gone: []string{a}, Token: "t2"}, "moved 0 removed 0 waiting 0 cards 1 token t1")
	b.put("z.vcf", `"1"`, "FN:A", "UID:a", "EMAIL:a1@example.com")
	both := carddav.Changes{Cards: []carddav.Ref{{URL: moved, ETag: `"1"`}}, Gone: []string{a}, Token: "t3"}
	run("moved, says the listing", both, "moved 0 removed 0 waiting 1 cards 1 token t1")
	delete(cards, a)
	run("now it answers", both, "moved 1 removed 0 waiting 0 cards 1 token t3")
}

// The size limit holds for every way a card gets in.
func TestCarddavSyncSizeLimit(t *testing.T) {
	b := newCarddavBook(t)
	b.conn.MaxBookBytes = 1000
	b.put("q.vcf", `"1"`, "FN:Q", "EMAIL:ada@example.com", "EMAIL:bea@example.com") // a question, linked to nothing
	b.put("l.vcf", `"1"`, "FN:L", "EMAIL:l@example.com")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	big := "NOTE:" + strings.Repeat("x", 1000)
	for name, put := range map[string]func(){
		"unlinked": func() { b.put("q.vcf", `"2"`, "FN:Q", "EMAIL:ada@example.com", "EMAIL:bea@example.com", big) },
		"linked":   func() { b.put("l.vcf", `"2"`, "FN:L", "EMAIL:l@example.com", big) },
		"new":      func() { b.put("n.vcf", `"1"`, "FN:N", big) },
	} {
		cards := b.f.server[base+"empty/"].cards
		before := maps.Clone(cards)
		put()
		if got, err := b.sync(0); !errors.Is(err, addressbook.ErrBookTooLarge) {
			t.Errorf("%s: %s, %v", name, got, err)
		}
		clear(cards)
		maps.Copy(cards, before)
	}
	b.want("small again", "same 2 changed 0 moved 0 removed 0 rows 0")
}
