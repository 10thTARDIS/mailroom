// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

func TestCarddavAddAddresses(t *testing.T) {
	b := newCarddavBook(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := b.f.h.super.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	sync := func() {
		t.Helper()
		if _, err := b.sync(0); err != nil {
			t.Fatal(err)
		}
	}
	learn := func(of string, addresses ...string) {
		t.Helper()
		for _, a := range addresses {
			exec(`INSERT INTO app.contact_addresses (id, user_id, contact_id, address, seen_count) VALUES ($1, $2, $3, $4, 2)`,
				store.NewULID().String(), b.f.uid.String(), b.contact(of).ID.String(), a)
		}
	}
	missing := func(of string) (string, []addressbook.MissingAddresses) {
		t.Helper()
		m, err := b.conn.MissingAddresses(ctx, b.f.h.store, b.f.uid, b.contact(of).ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range m {
			out = append(out, strings.Join(c.Addresses, " "))
		}
		return strings.Join(out, " & "), m
	}
	lacks := func(step, of, want string) {
		t.Helper()
		if got, _ := missing(of); got != want {
			t.Errorf("%s: the card lacks %q, want %q", step, got, want)
		}
	}
	add := func(of string, addresses ...string) error {
		t.Helper()
		return b.conn.AddAddresses(ctx, b.f.h.store, b.f.uid, b.contact(of).Cards[0].ID, addresses)
	}
	b.put("ann.vcf", `"1"`, "FN:Ann", "EMAIL;TYPE=HOME:Ann@Example.com", "TEL:1", "X-ODD:kept")
	b.put("no/refused.vcf", `"1"`, "FN:No", "EMAIL:no@example.com")
	sync()
	lacks("complete", "ann@example.com", "")

	learn("ann@example.com", "new@example.com", "other@example.com")
	b.want("nothing goes by itself", "same 2 changed 0 moved 0 removed 0 rows 0")
	lacks("learned", "ann@example.com", "new@example.com other@example.com")
	for what, a := range map[string][]string{"in the card": {"ann@example.com"}, "another's": {"no@example.com"}, "one good, one not": {"new@example.com", "x@example.com"}} {
		if err := add("ann@example.com", a...); !errors.Is(err, store.ErrCantAddAddress) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := b.queue(); got != "" {
		t.Errorf("a refused address was queued: %s", got)
	}

	// Sent next to what the phone changed meanwhile.
	if err := add("ann@example.com", "NEW@example.com", "new@example.com"); err != nil {
		t.Fatal(err)
	}
	lacks("on its way", "ann@example.com", "other@example.com")
	if err := add("ann@example.com", "new@example.com"); !errors.Is(err, store.ErrCantAddAddress) {
		t.Errorf("twice: %v", err)
	}
	b.put("ann.vcf", `"2"`, "FN:Ann", "EMAIL;TYPE=HOME:Ann@Example.com", "TEL:2", "X-ODD:kept")
	sync()
	if got := b.there("ann.vcf"); strings.Count(got, "new@example.com") != 1 || !strings.Contains(got, "EMAIL;TYPE=HOME:Ann@Example.com") ||
		!strings.Contains(got, "TEL:2") || !strings.Contains(got, "X-ODD:kept") || strings.Contains(got, "other@") {
		t.Errorf("the card: %s", got)
	}
	if got := b.person("ann@example.com"); got != "Ann|saved|ann@example.com new@example.com other@example.com|2" || len(b.lost()) != 0 {
		t.Errorf("the contact: %s, lost %+v", got, b.lost())
	}
	lacks("sent", "ann@example.com", "other@example.com")
	b.want("quiet", "same 2 changed 0 moved 0 removed 0 rows 0")

	// The phone added it first: no second line.
	if err := add("ann@example.com", "other@example.com"); err != nil {
		t.Fatal(err)
	}
	b.put("ann.vcf", `"9"`, "FN:Ann", "EMAIL:ann@example.com", "EMAIL:Other@example.com")
	sync()
	if got := b.there("ann.vcf"); strings.Count(strings.ToLower(got), "other@example.com") != 1 || len(b.lost()) != 0 {
		t.Errorf("there already: %s", got)
	}

	// Refused: listed, and applied again without becoming a detail of the contact.
	learn("no@example.com", "more@example.com")
	if err := add("no@example.com", "more@example.com"); err != nil {
		t.Fatal(err)
	}
	sync()
	lost := b.lost()
	if len(lost) != 1 || lost[0].Reason != store.EditRefused || len(lost[0].Lost.Details) != 1 || lost[0].Lost.Details[0].Now.Kind != store.DetailEmail {
		t.Fatalf("refused: %+v", lost)
	}
	lacks("refused", "no@example.com", "more@example.com")
	if err := b.apply(lost[0]); err != nil {
		t.Fatal(err)
	}
	lacks("again on its way", "no@example.com", "")
	if got := b.person("no@example.com"); got != "No|saved|more@example.com no@example.com" {
		t.Errorf("applied again: %s", got)
	}

	// Another user's, and what can't be written to.
	card := b.contact("no@example.com").Cards[0].ID
	exec(`DELETE FROM app.contact_intents WHERE user_id = $1`, b.f.uid.String())
	refused := func(what string) {
		t.Helper()
		lacks(what, "no@example.com", "")
		if err := add("no@example.com", "more@example.com"); !errors.Is(err, store.ErrCantAddAddress) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := b.conn.AddAddresses(ctx, b.f.h.store, b.f.other, card, []string{"more@example.com"}); !errors.Is(err, store.ErrCantAddAddress) {
		t.Errorf("another user's: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(true)
	refused("ingest-only")
	b.f.h.store.SetWritebackDisabled(false)
	for _, x := range [][2]string{
		{`UPDATE app.address_book_cards SET read_only = true WHERE user_id = $1`, `UPDATE app.address_book_cards SET read_only = false WHERE user_id = $1`},
		{`UPDATE app.address_books SET read_only = true WHERE user_id = $1`, `UPDATE app.address_books SET read_only = false WHERE user_id = $1`},
		{`UPDATE app.address_books SET sync_enabled = false WHERE user_id = $1`, `UPDATE app.address_books SET sync_enabled = true WHERE user_id = $1`},
	} {
		exec(x[0], b.f.uid.String())
		refused(x[0])
		exec(x[1], b.f.uid.String())
	}
	lacks("writable again", "no@example.com", "more@example.com")
	if err := b.remove("no@example.com"); err != nil {
		t.Fatal(err)
	}
	refused("being deleted")
}
