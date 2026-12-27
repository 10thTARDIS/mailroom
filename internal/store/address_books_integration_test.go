// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Address book cards (#338, ADR-066) follow their contact through a merge and
// back through a separate, with the edits on their way to them. Isolation of
// the four tables is in the RLS suite, which seeds every one (fixtures_test.go).

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"
)

// card links a new card, with one pending edit, to a contact of A.
func (f *savedFixture) card(book string, contact ulid.ULID) string {
	f.t.Helper()
	id := NewULID().String()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO app.address_book_cards (id, user_id, book_id, contact_id, href, raw_ct, raw_dek, state)
		  VALUES ($1, $2, $3, $4, $5, $6, $7, 'linked')`,
			[]any{id, f.a.ID, book, contact.String(), "https://books.example.com/" + id, []byte{1}, NewULID().String()}},
		{`INSERT INTO app.contact_intents (id, user_id, book_id, card_id, contact_id, op, idempotency_key)
		  VALUES ($1, $2, $3, $4, $5, 'update', $6)`,
			[]any{NewULID().String(), f.a.ID, book, id, contact.String(), "edit-" + id}},
	} {
		if _, err := f.h.super.Exec(context.Background(), q.sql, q.args...); err != nil {
			f.t.Fatal(err)
		}
	}
	return id
}

func TestCardsFollowTheirContactThroughMergeAndSeparate(t *testing.T) {
	f := newSavedFixture(t)
	ctx := context.Background()
	var book string
	if err := f.h.super.QueryRow(ctx, `SELECT id FROM app.address_books WHERE user_id = $1`, f.a.ID).Scan(&book); err != nil {
		t.Fatal(err)
	}
	into, from, _, fromAddr := f.pair("Into", "From")
	intoCard, fromCard := f.card(book, into), f.card(book, from)
	want := func(what, card string, contact ulid.ULID) {
		t.Helper()
		var c, i *string
		if err := f.h.super.QueryRow(ctx, `
			SELECT c.contact_id, i.contact_id FROM app.address_book_cards c
			  JOIN app.contact_intents i ON i.card_id = c.id WHERE c.id = $1`, card).Scan(&c, &i); err != nil {
			t.Fatal(err)
		}
		if c == nil || *c != contact.String() || i == nil || *i != contact.String() {
			t.Errorf("%s: card on %v, its edit on %v, want both on %s", what, c, i, contact)
		}
	}
	f.mustMerge(into, from)
	want("merged, into's card", intoCard, into)
	want("merged, from's card", fromCard, into)
	f.separate(into, fromAddr)
	want("separated, into's card", intoCard, into)
	want("separated, from's card", fromCard, f.idOf(fromAddr))
}
