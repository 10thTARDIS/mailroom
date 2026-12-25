// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"errors"
	"testing"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

// lost is the user's lost edits, newest first.
func (b *carddavBook) lost() (out []store.LostEdit) {
	b.t.Helper()
	if err := b.f.h.store.UserTx(context.Background(), b.f.uid, func(tx *store.UserTx) (err error) {
		out, _, err = tx.LostEdits(context.Background(), nil, 50)
		return err
	}); err != nil {
		b.t.Fatal(err)
	}
	return out
}

func (b *carddavBook) apply(e store.LostEdit) error {
	return b.conn.ApplyLostEdit(context.Background(), b.f.h.store, b.f.uid, e.ID)
}

func TestCarddavApplyLostEdit(t *testing.T) {
	b := newCarddavBook(t)
	is := func(step, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", step, got, want)
		}
	}
	b.put("a.vcf", `"1"`, "FN:Ann", "EMAIL:ann@example.com", "TEL:1", "BDAY:2000-01-01")
	b.put("refused.vcf", `"1"`, "FN:No", "EMAIL:no@example.com", "TEL:1")
	b.want("first", "same 0 changed 0 moved 0 removed 0 rows 2")

	// All of it was changed there too.
	b.edit("ann@example.com", "Mine", "phone 2", "birthday 2001-01-01")
	b.put("a.vcf", `"2"`, "FN:Theirs", "EMAIL:ann@example.com", "TEL:9", "BDAY:2002-02-02")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	is("theirs stands", b.person("ann@example.com"), "Theirs|saved|ann@example.com|9 2002-02-02")
	lost := b.lost()
	if len(lost) != 1 || !lost[0].CanApply || lost[0].Reason != store.EditChangedThere || lost[0].Contact == nil {
		t.Fatalf("lost: %+v", lost)
	}

	changes := func() string {
		return b.text(`SELECT count(*)::text FROM app.change_log WHERE user_id = $1 AND object_type = 'Contact' AND object_id = $2`, lost[0].Contact.String())
	}
	before := changes()
	b.f.h.store.SetWritebackDisabled(true)
	if err := b.apply(lost[0]); !errors.Is(err, addressbook.ErrCantApply) || len(b.lost()) != 1 {
		t.Errorf("in ingest-only mode: %v", err)
	}
	b.f.h.store.SetWritebackDisabled(false)
	is("nothing done", changes(), before)
	if err := b.apply(lost[0]); err != nil {
		t.Fatal(err)
	}
	if changes() == before {
		t.Error("the contact changed without a change row")
	}
	is("here", b.person("ann@example.com"), "Mine|saved|ann@example.com|9 2001-01-01 2")
	is("queued once", b.queue(), "pending")
	if err := b.apply(lost[0]); !errors.Is(err, store.ErrNoLostEdit) {
		t.Errorf("a second time: %v", err)
	}
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	is("there", b.there("a.vcf"), "FN:Mine|EMAIL:ann@example.com|TEL:9|TEL:2|BDAY:2001-01-01")
	is("here still", b.person("ann@example.com"), "Mine|saved|ann@example.com|9 2001-01-01 2")
	is("sent", b.queue(), "applied 1")

	// Refused: Mailroom shows it, and it can be sent again as it is.
	b.edit("no@example.com", "No 2", "phone 2")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	lost = b.lost()
	if len(lost) != 1 || !lost[0].CanApply {
		t.Fatalf("refused: %+v", lost)
	}
	first := lost[0]
	if err := b.apply(first); err != nil {
		t.Fatal(err)
	}
	is("queued again", b.queue(), "applied 1, pending")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if lost = b.lost(); len(lost) != 1 || lost[0].ID == first.ID || lost[0].Lost.Name == nil || *lost[0].Lost.Name != *first.Lost.Name || len(lost[0].Lost.Details) != 1 {
		t.Errorf("refused again: %+v, first %+v", lost, first)
	}
	is("here all along", b.person("no@example.com"), "No 2|saved|no@example.com|2")

	// The card is gone: there is nothing to send it to.
	b.del("refused.vcf")
	if _, err := b.sync(0); err != nil {
		t.Fatal(err)
	}
	if lost = b.lost(); len(lost) != 1 || lost[0].CanApply {
		t.Errorf("deleted there: %+v", lost)
	}
	if err := b.apply(lost[0]); !errors.Is(err, addressbook.ErrCantApply) || len(b.lost()) != 1 {
		t.Errorf("deleted there: %v", err)
	}
}
