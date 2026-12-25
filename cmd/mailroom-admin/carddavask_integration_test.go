// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

// asks lists the waiting cards, as "name: addresses -> contacts".
func (b *carddavBook) asks(limit int) (string, map[string]addressbook.Question, int) {
	b.t.Helper()
	qs, total, err := b.conn.Questions(context.Background(), b.f.h.store, b.f.uid, b.book.ID, limit)
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	by := map[string]addressbook.Question{}
	for _, q := range qs {
		var who []string
		for _, c := range q.Contacts {
			who = append(who, b.text(`SELECT COALESCE(user_display_name, display_name) FROM app.contacts WHERE user_id = $1 AND id = $2`, c.String()))
		}
		s := q.Name + ": " + strings.Join(q.Addresses, " ") + " -> " + strings.Join(who, " ")
		if q.Second {
			s += " (second)"
		}
		out, by[q.Name] = append(out, s), q
	}
	return strings.Join(out, "\n"), by, total
}

func (b *carddavBook) answer(q addressbook.Question, contacts ...ulid.ULID) (ulid.ULID, error) {
	b.t.Helper()
	return b.conn.Answer(context.Background(), b.f.h.store, b.f.uid, q.Card, contacts)
}

// Every answer a card can get, and what a later sync makes of it.
func TestCarddavAnswers(t *testing.T) {
	b := newCarddavBook(t)
	is := func(step, address, want string) {
		t.Helper()
		if got := b.person(address); got != want {
			t.Errorf("%s: %q, want %q", step, got, want)
		}
	}
	card := func(name string) string {
		return b.text(`SELECT concat_ws(' ', id, state, etag, contact_id IS NOT NULL) FROM app.address_book_cards WHERE user_id = $1 AND href LIKE '%/' || $2`, name)
	}
	both := []string{"EMAIL:ada@example.com", "EMAIL:bea@example.com", "EMAIL:me@own.example"}
	b.put("a.vcf", `"1"`, "FN:Cy", "EMAIL:cy@example.com")
	b.put("b.vcf", `"1"`, "FN:Cy's wife", "EMAIL:cy@example.com", "EMAIL:wife@example.com", "TEL:1")
	b.put("c.vcf", `"1"`, append(both, "FN:To Ada", "EMAIL:third@example.com", "TEL:2")...)
	b.put("d.vcf", `"1"`, append(both, "FN:All one", "TEL:3")...)
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 1")

	const want = "Cy's wife: cy@example.com wife@example.com -> Cy (second)\n" +
		"To Ada: ada@example.com bea@example.com third@example.com -> Ada Bea\n" +
		"All one: ada@example.com bea@example.com -> Ada Bea"
	got, q, total := b.asks(20)
	if got != want || total != 3 {
		t.Errorf("%d questions:\n%s\nwant\n%s", total, got, want)
	}
	if first, _, total := b.asks(1); first != strings.Split(want, "\n")[0] || total != 3 {
		t.Errorf("the first of %d: %s", total, first)
	}
	cy, ada, bea := q["Cy's wife"].Contacts[0], q["To Ada"].Contacts[0], q["To Ada"].Contacts[1]

	// What is not one of the choices is refused, and nothing is done.
	rows := func() string { return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1`) }
	before := rows()
	for name, who := range map[string][]ulid.ULID{"another contact": {cy}, "nobody": {store.NewULID()}, "one twice": {ada, ada}, "one of two": {ada, cy}} {
		if _, err := b.answer(q["To Ada"], who...); !errors.Is(err, addressbook.ErrNotAsked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.answer(addressbook.Question{Card: store.NewULID()}); !errors.Is(err, addressbook.ErrNoQuestion) {
		t.Errorf("no such card: %v", err)
	}
	if rows() != before {
		t.Error("a refused answer changed something")
	}

	// Someone else: a contact of their own, and the shared address stays where it is.
	id := q["Cy's wife"].Card.String()
	if _, err := b.answer(q["Cy's wife"]); err != nil {
		t.Fatal(err)
	}
	is("someone else", "wife@example.com", "Cy's wife|saved|wife@example.com|1")
	is("the first one", "cy@example.com", "Cy|saved|cy@example.com")
	if got := card("b.vcf"); got != id+` linked "1" t` {
		t.Errorf("the answered card: %s", got)
	}
	if _, err := b.answer(q["Cy's wife"]); !errors.Is(err, addressbook.ErrNoQuestion) {
		t.Errorf("answered twice: %v", err)
	}

	// One of the two: the other keeps their address.
	if got, err := b.answer(q["To Ada"], ada); err != nil || got != ada {
		t.Fatal(got, err)
	}
	is("one of them", "ada@example.com", "Ada|saved|ada@example.com ada@work.example third@example.com|2")
	is("the other", "bea@example.com", "Bea|saved|bea@example.com")

	// They are one person.
	if got, err := b.answer(q["All one"], bea, ada); err != nil || got != bea {
		t.Fatal(got, err)
	}
	is("one person", "ada@example.com", "Bea|saved|ada@example.com ada@work.example bea@example.com third@example.com|2 3")
	if got, _, total := b.asks(20); got != "" || total != 0 {
		t.Errorf("%d left: %s", total, got)
	}

	// The answers hold: a quiet sync asks nothing, and a change goes to the
	// contact that was chosen.
	b.want("quiet", "same 4 changed 0 moved 0 removed 0 rows 0")
	b.put("b.vcf", `"2"`, "FN:Dora", "EMAIL:cy@example.com", "EMAIL:wife@example.com", "TEL:5")
	b.want("edited", "same 3 changed 1 moved 0 removed 0 rows 1")
	is("edited", "wife@example.com", "Dora|saved|wife@example.com|5")

	// A question can come down to one contact, or to none, before it is answered.
	b.put("e.vcf", `"1"`, "FN:Late", "EMAIL:bea@example.com", "EMAIL:wife@example.com")
	b.want("one more", "same 4 changed 0 moved 0 removed 0 rows 0")
	if got, q, _ = b.asks(20); got != "Late: bea@example.com wife@example.com -> Bea Dora" {
		t.Errorf("asked: %s", got)
	}
	if _, err := b.f.h.super.Exec(context.Background(), `DELETE FROM app.contact_addresses WHERE user_id = $1 AND address = 'wife@example.com'`, b.f.uid.String()); err != nil {
		t.Fatal(err)
	}
	if got, _, _ = b.asks(20); got != "Late: bea@example.com wife@example.com -> Bea (second)" {
		t.Errorf("one is left: %s", got)
	}
	if _, err := b.answer(q["Late"], q["Late"].Contacts...); !errors.Is(err, addressbook.ErrNotAsked) {
		t.Errorf("an answer to what was asked before: %v", err)
	}

	// The one that is left had no card yet: still the user's to say.
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		for _, n := range []string{"Fay", "Gil"} {
			if _, err := tx.CreateContact(context.Background(), []string{n + "@example.com"}, store.ContactMarkersPatch{UserNameSet: true, UserName: &n}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	b.put("f.vcf", `"1"`, "FN:Pair", "EMAIL:fay@example.com", "EMAIL:gil@example.com")
	b.want("a pair", "same 5 changed 0 moved 0 removed 0 rows 0")
	if _, err := b.f.h.super.Exec(context.Background(), `DELETE FROM app.contact_addresses WHERE user_id = $1 AND address = 'gil@example.com'`, b.f.uid.String()); err != nil {
		t.Fatal(err)
	}
	if got, q, _ = b.asks(20); !strings.HasSuffix(got, "\nPair: fay@example.com gil@example.com -> Fay") {
		t.Errorf("one without a card is left: %s", got)
	}
	if _, err := b.answer(q["Pair"], q["Pair"].Contacts...); err != nil {
		t.Errorf("the one that is left: %v", err)
	}
	is("the one that is left", "gil@example.com", "Fay|saved|fay@example.com gil@example.com")

	// Switched off, nothing is written.
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) error {
		_, err := tx.SetAddressBookSync(context.Background(), b.book.ID, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.answer(q["Late"]); !errors.Is(err, addressbook.ErrNoQuestion) {
		t.Errorf("switched off: %v", err)
	}
}

// Answers and a sync at the same time neither deadlock nor lose a card.
func TestCarddavAnswerDuringSync(t *testing.T) {
	b := newCarddavBook(t)
	const n = 20
	for i := range n {
		b.put(fmt.Sprintf("q%02d.vcf", i), `"1"`, fmt.Sprintf("FN:Q%02d", i), "EMAIL:ada@example.com", "EMAIL:bea@example.com", fmt.Sprintf("EMAIL:q%02d@example.com", i))
	}
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 0")
	_, qs, _ := b.asks(50)
	for i := range n {
		b.put(fmt.Sprintf("q%02d.vcf", i), `"2"`, fmt.Sprintf("FN:Q%02d", i), "EMAIL:ada@example.com", "EMAIL:bea@example.com", fmt.Sprintf("EMAIL:q%02d@example.com", i), "TEL:1")
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.conn.Sync(context.Background(), b.f.h.store, b.f.uid, b.f.server, b.book, 0)
		done <- err
	}()
	for _, q := range qs {
		// A card the sync has read again is a new one.
		if _, err := b.answer(q); err != nil && !errors.Is(err, addressbook.ErrNoQuestion) {
			t.Error(err)
		}
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if got := b.text(`SELECT concat_ws(' ', count(*), count(DISTINCT href), count(*) FILTER (WHERE etag = '"2"')) FROM app.address_book_cards WHERE user_id = $1 AND book_id = $2`, b.book.ID.String()); got != "20 20 20" {
		t.Errorf("cards, addresses, up to date: %s", got)
	}
}
