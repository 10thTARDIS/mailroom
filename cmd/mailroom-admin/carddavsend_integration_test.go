// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// edit changes a contact as the Contacts page does: its name, and its details as
// "kind value" lines, where a line of the same kind and place keeps the detail.
func (b *carddavBook) edit(address, name string, details ...string) {
	b.t.Helper()
	ctx := context.Background()
	id, err := ulid.Parse(b.text(`SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = $2::citext`, address))
	if err != nil {
		b.t.Fatal(err)
	}
	if err := b.f.h.store.UserTx(ctx, b.f.uid, func(tx *store.UserTx) error {
		c, err := tx.GetContacts(ctx, []ulid.ULID{id})
		if err != nil {
			return err
		}
		patch := store.ContactMarkersPatch{}
		if name != "" {
			patch.UserNameSet, patch.UserName = true, &name
		}
		if details != nil {
			list := []store.ContactDetail{}
			for i, l := range details {
				kind, value, _ := strings.Cut(l, " ")
				d := store.ContactDetail{Kind: kind, Value: value}
				if i < len(c[0].Details) && c[0].Details[i].Kind == kind {
					d.ID, d.Label = c[0].Details[i].ID, c[0].Details[i].Label
				}
				list = append(list, d)
			}
			patch.Details = &list
		}
		_, err = tx.SetContactMarkers(ctx, id, patch)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *carddavBook) there(name string) string {
	b.t.Helper()
	c, err := b.f.server.Card(context.Background(), base+"empty/"+name)
	if err != nil {
		b.t.Fatal(err)
	}
	s := strings.TrimSuffix(strings.TrimPrefix(string(c.Raw), "BEGIN:VCARD\r\nVERSION:3.0\r\n"), "\r\nEND:VCARD\r\n")
	return strings.ReplaceAll(s, "\r\n", "|")
}

// queue is every edit as "state reason".
func (b *carddavBook) queue() string {
	b.t.Helper()
	return b.text(`SELECT COALESCE(string_agg(concat_ws(' ', state, dead_reason, NULLIF(attempts, 0)), ', ' ORDER BY id), '') FROM app.contact_intents WHERE user_id = $1`)
}

func TestCarddavSendsEdits(t *testing.T) {
	b := newCarddavBook(t)
	is := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", step, got, want)
		}
	}
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1", "X-ODD:kept", "NOTE:theirs")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")

	// What is Mailroom's own makes no edit.
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		id, _ := ulid.Parse(b.text(`SELECT contact_id FROM app.contact_addresses WHERE user_id = $1 AND address = 'ann@example.com'`))
		vip, notes := true, "mine"
		_, err := tx.SetContactMarkers(context.Background(), id, store.ContactMarkersPatch{VIP: &vip, Notes: &notes})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	is("VIP and notes", b.queue(), "")
	b.edit("ann@example.com", "", "phone 1", "note theirs")
	is("saved without a change", b.queue(), "")

	b.edit("ann@example.com", "Ann B", "phone 2", "note theirs", "title Clerk")
	is("queued", b.queue(), "pending")
	b.want("sent", "same 1 changed 0 moved 0 removed 0 rows 0")
	is("sent", b.there("a.vcf"), "FN:Ann B|EMAIL:ann@example.com|TEL:2|X-ODD:kept|NOTE:theirs|TITLE:Clerk")
	is("sent", b.queue(), "applied 1")
	is("sent", b.person("ann@example.com"), "Ann B|saved|ann@example.com|2 theirs Clerk")
	b.want("quiet", "same 1 changed 0 moved 0 removed 0 rows 0")

	// What was added here is the card's now: a change there reaches it.
	b.put("a.vcf", `"5"`, "FN:Ann B", "EMAIL:ann@example.com", "TEL:2", "NOTE:theirs", "TITLE:Boss")
	b.want("changed there", "same 0 changed 1 moved 0 removed 0 rows 1")
	is("changed there", b.person("ann@example.com"), "Ann B|saved|ann@example.com|2 theirs Boss")

	// Both sides at once. Different fields: both stay. The same: the server's.
	b.edit("ann@example.com", "Mine", "phone 3", "note theirs", "title Boss")
	b.put("a.vcf", `"6"`, "FN:Theirs", "EMAIL:ann@example.com", "TEL:2", "NOTE:new there", "TITLE:Boss")
	b.want("both", "same 1 changed 0 moved 0 removed 0 rows 1")
	is("both, there", b.there("a.vcf"), "FN:Theirs|EMAIL:ann@example.com|TEL:3|NOTE:new there|TITLE:Boss")
	is("both, here", b.person("ann@example.com"), "Theirs|saved|ann@example.com|3 Boss new there")
	is("both", b.queue(), "applied 1, dead changedThere 1")
	is("what was lost", b.text(`SELECT payload::text FROM app.contact_intents WHERE user_id = $1 AND state = 'dead'`), `{"name": {"now": "Mine", "was": "Ann B"}}`)

	// Several edits before one sync, the last back to where it began.
	b.edit("ann@example.com", "One", "phone 4", "title Boss", "note new there")
	b.edit("ann@example.com", "Two", "phone 5", "title Boss")
	b.edit("ann@example.com", "", "phone 3", "title Boss")
	b.want("several", "same 1 changed 0 moved 0 removed 0 rows 0")
	is("several", b.there("a.vcf"), "FN:Two|EMAIL:ann@example.com|TEL:3|TITLE:Boss")
	is("several", b.person("ann@example.com"), "Two|saved|ann@example.com|3 Boss")

	// Deleted there while an edit waits: it is not brought back.
	b.edit("ann@example.com", "Late")
	b.del("a.vcf")
	b.want("deleted", "same 0 changed 0 moved 0 removed 1 rows 1")
	if !strings.HasSuffix(b.queue(), "dead deletedThere 1") {
		t.Errorf("deleted there: %s", b.queue())
	}
	b.edit("ann@example.com", "Later")
	if strings.Contains(b.queue(), "pending") {
		t.Error("an edit was queued for a card that is gone")
	}
}

func TestCarddavSendTrouble(t *testing.T) {
	b := newCarddavBook(t)
	b.put("busy.vcf", `"1"`, "FN:Busy", "EMAIL:busy@example.com")
	b.put("refused.vcf", `"1"`, "FN:No", "EMAIL:no@example.com")
	b.put("fine.vcf", `"1"`, "FN:Fine", "EMAIL:fine@example.com")
	b.put("readonly.vcf", `"1"`, "FN:RO", "EMAIL:ro@example.com", "a line with no colon")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 4")
	b.edit("busy@example.com", "Busy 2")
	b.edit("no@example.com", "No 2")
	b.edit("fine@example.com", "Fine 2")
	b.edit("ro@example.com", "RO 2")
	b.want("the others go on", "same 4 changed 0 moved 0 removed 0 rows 0")
	if got := b.queue(); got != "pending 1, dead refused 1, applied 1" {
		t.Errorf("queue: %s", got)
	}
	if got := b.there("fine.vcf"); got != "FN:Fine 2|EMAIL:fine@example.com" {
		t.Errorf("fine: %s", got)
	}

	// Until it is sent, a new version there must not undo the edit here.
	b.put("busy.vcf", `"2"`, "FN:Busy", "EMAIL:busy@example.com", "TEL:1")
	b.want("a new version meanwhile", "same 3 changed 1 moved 0 removed 0 rows 0")
	if got := b.person("busy@example.com"); got != "Busy 2|saved|busy@example.com" {
		t.Errorf("the waiting edit: %s", got)
	}
	for range 3 {
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.queue(); got != "dead trouble 5, dead refused 1, applied 1" {
		t.Errorf("given up: %s", got)
	}
	// And then the new version comes in.
	if got := b.person("busy@example.com"); !strings.HasSuffix(got, "|1") {
		t.Errorf("after giving up: %s", got)
	}
}

// racing lets the user edit while a card is being saved, and loses the answer.
type racing struct {
	fakeBook
	during func()
	lose   bool
	saves  int
}

func (r *racing) Save(ctx context.Context, was carddav.Card, raw []byte) (carddav.Card, error) {
	r.saves++
	c, err := r.fakeBook.Save(ctx, was, raw)
	if f := r.during; f != nil {
		r.during = nil
		f()
	}
	if r.lose {
		r.lose = false
		return carddav.Card{}, errors.New("connection reset")
	}
	return c, err
}

func TestCarddavSendRaces(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	r := &racing{fakeBook: b.f.server}
	sync := func() error {
		_, err := b.conn.Sync(ctx, b.f.h.store, b.f.uid, r, b.book, 0)
		return err
	}
	b.edit("ann@example.com", "", "phone 2")
	r.during = func() { b.edit("ann@example.com", "", "phone 3") }
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if got := b.person("ann@example.com"); got != "Ann|saved|ann@example.com|3" {
		t.Errorf("an edit during the save was undone: %s", got)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if got := b.there("a.vcf") + " " + b.queue(); got != "FN:Ann|EMAIL:ann@example.com|TEL:3 applied 1, applied 1" {
		t.Errorf("both edits: %s", got)
	}

	b.edit("ann@example.com", "", "phone 3", "phone 4")
	r.saves, r.lose = 0, true
	if err := sync(); err == nil {
		t.Fatal("the lost answer was no error")
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if got := b.there("a.vcf"); got != "FN:Ann|EMAIL:ann@example.com|TEL:3|TEL:4" || r.saves != 1 {
		t.Errorf("after a lost answer: %d saves, %s", r.saves, got)
	}
	if got := b.queue(); strings.Contains(got, "pending") {
		t.Errorf("after a lost answer: %s", got)
	}
}

// Users edit while their address book syncs. Nothing deadlocks, and in the end
// both sides say the last thing the user did.
func TestCarddavEditDuringSync(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:0")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if _, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, b.f.server, b.book, 0); err != nil {
				done <- err
				return
			}
		}
	}()
	for i := range 60 {
		b.edit("ann@example.com", "Ann "+strings.Repeat("x", i+1), "phone "+strings.Repeat("7", i+1))
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	name, tel := "Ann "+strings.Repeat("x", 60), strings.Repeat("7", 60)
	if got := b.person("ann@example.com"); got != name+"|saved|ann@example.com|"+tel {
		t.Errorf("here: %s", got)
	}
	if got := b.there("a.vcf"); got != "FN:"+name+"|EMAIL:ann@example.com|TEL:"+tel {
		t.Errorf("there: %s", got)
	}
	if got := b.queue(); strings.Contains(got, "pending") || strings.Contains(got, "dead") {
		t.Errorf("queue: %s", got)
	}
}

// The runner sends an edit at its next look, and waits when it did not go.
func TestCarddavRunnerSends(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com")
	b.put("busy.vcf", `"1"`, "FN:Busy", "EMAIL:busy@example.com")
	runs, now := 0, time.Now()
	r := &addressbook.Runner{Store: b.f.h.store, Log: slog.New(slog.DiscardHandler),
		Open: func(context.Context, ulid.ULID, store.AddressBookAccount) (addressbook.Book, error) {
			return b.f.server, nil
		},
		Sync: func(ctx context.Context, u ulid.ULID, s addressbook.Book, book store.AddressBook) (addressbook.Report, error) {
			runs++
			return b.conn.Sync(ctx, b.f.h.store, u, s, book, 0)
		}}
	step := func(name string, want int) {
		t.Helper()
		now, runs = now.Add(time.Minute), 0
		if err := r.Pass(context.Background(), b.f.uid, now); err != nil || runs != want {
			t.Errorf("%s: %d runs, %v, want %d", name, runs, err, want)
		}
	}
	step("switched on", 1)
	step("quiet", 0)
	b.edit("ann@example.com", "Ann B")
	step("an edit", 1)
	if got := b.there("a.vcf"); got != "FN:Ann B|EMAIL:ann@example.com" {
		t.Errorf("sent: %s", got)
	}
	step("quiet again", 0)
	b.edit("busy@example.com", "Busy B")
	step("one that does not go", 1)
	step("waits for the schedule", 0)
}

// In ingest-only mode nothing is written to the server, neither what waited nor
// what comes, and lifting it sends only what waited.
func TestCarddavSendIngestOnly(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")
	b.edit("ann@example.com", "Before", "phone 1")
	b.f.h.store.SetWritebackDisabled(true)
	b.edit("ann@example.com", "", "phone 2")
	b.want("ingest-only", "same 1 changed 0 moved 0 removed 0 rows 0")
	if got := b.there("a.vcf") + " " + b.queue(); got != "FN:Ann|EMAIL:ann@example.com|TEL:1 pending, suppressed" {
		t.Errorf("ingest-only: %s", got)
	}
	b.f.h.store.SetWritebackDisabled(false)
	b.want("lifted", "same 1 changed 0 moved 0 removed 0 rows 1")
	if got := b.there("a.vcf") + " " + b.queue(); got != "FN:Before|EMAIL:ann@example.com|TEL:1 applied 1, suppressed" {
		t.Errorf("lifted: %s", got)
	}
}

// A version that could not be stored because an edit waits is named again.
func TestCarddavSendKeepsToken(t *testing.T) {
	b := newCarddavBook(t)
	b.put("busy.vcf", `"1"`, "FN:Busy", "EMAIL:busy@example.com")
	server := &tokenBook{fakeBook: b.f.server}
	run := func(token string, complete bool) {
		t.Helper()
		server.next = carddav.Changes{Cards: []carddav.Ref{{URL: base + "empty/busy.vcf", ETag: b.f.server[base+"empty/"].cards[base+"empty/busy.vcf"].ETag}}, Token: token, Complete: complete}
		if _, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, server, b.book, 0); err != nil {
			t.Fatal(err)
		}
	}
	run("t1", true)
	b.edit("busy@example.com", "Busy 2")
	b.put("busy.vcf", `"2"`, "FN:Busy", "EMAIL:busy@example.com", "TEL:1")
	run("t2", false)
	if got := b.text(`SELECT sync_token FROM app.address_books WHERE user_id = $1 AND id = $2`, b.book.ID.String()); got != "t1" {
		t.Errorf("token %s: the new version is lost", got)
	}
}

// grown is a server that makes a card much larger when it is saved.
type grown struct{ fakeBook }

func (g grown) Save(ctx context.Context, was carddav.Card, raw []byte) (carddav.Card, error) {
	return g.fakeBook.Save(ctx, was, []byte(strings.Replace(string(raw), "END:VCARD", "X-PAD:"+strings.Repeat("x", 900)+"\r\nEND:VCARD", 1)))
}

// The size limit of an address book holds for what an edit brings back, counting
// what the book takes up already.
func TestCarddavSendSizeLimit(t *testing.T) {
	b := newCarddavBook(t)
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com")
	b.put("big.vcf", `"1"`, "FN:Big", "EMAIL:big@example.com", "NOTE:"+strings.Repeat("y", 900))
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 2")
	b.edit("ann@example.com", "Ann B")
	size := func() string {
		return b.text(`SELECT sum(octet_length(raw_ct))::text FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2`, b.book.ID.String())
	}
	before := size()
	sync := func() error {
		_, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, grown{b.f.server}, b.book, 0)
		return err
	}
	// The new card alone would fit. With the other one it does not.
	b.conn.MaxBookBytes = 1500
	if err := sync(); !errors.Is(err, addressbook.ErrBookTooLarge) || size() != before {
		t.Errorf("over the limit: %v, %s bytes, were %s", err, size(), before)
	}
	b.conn.MaxBookBytes = 5000
	if err := sync(); err != nil || b.queue() != "applied 1" {
		t.Errorf("under the limit: %v, %s", err, b.queue())
	}
}
