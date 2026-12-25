// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"sort"
	"testing"
)

// LinkKnownDomains is #320's rule: written to, or a saved contact, or the
// user's own - never merely "sent me mail". The negative half is the point: a
// domain that only ever mailed the user must NOT be known, or the lookalike
// that mailed them would be known itself.
func TestLinkKnownDomainsExcludesDomainsThatOnlySentMail(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := seedUser(t, h.super, "linkknown-"+NewULID().String())
	s := h.appStore()
	aID := mustULID(t, a.ID)

	addContact := func(address string, outbound int, saved bool) {
		t.Helper()
		cid := NewULID().String()
		if _, err := h.super.Exec(ctx,
			`INSERT INTO app.contacts (id, user_id, saved_at) VALUES ($1, $2, CASE WHEN $3 THEN now() END)`,
			cid, a.ID, saved); err != nil {
			t.Fatal(err)
		}
		if _, err := h.super.Exec(ctx,
			`INSERT INTO app.contact_addresses (id, user_id, contact_id, address, outbound_count)
			 VALUES ($1, $2, $3, $4, $5)`,
			NewULID().String(), a.ID, cid, address, outbound); err != nil {
			t.Fatal(err)
		}
	}
	addContact("a@written.example", 3, false)      // written to
	addContact("b@saved.example", 0, true)         // saved contact
	addContact("c@only-sent-me.example", 0, false) // only ever sent mail

	var got []string
	if err := s.UserTx(ctx, aID, func(tx *UserTx) error {
		var e error
		got, e = tx.LinkKnownDomains(ctx)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	has := map[string]bool{}
	for _, d := range got {
		has[d] = true
	}
	if !has["written.example"] || !has["saved.example"] {
		t.Errorf("written-to and saved domains must be known, got %v", got)
	}
	if has["only-sent-me.example"] {
		t.Errorf("a domain that only sent mail must not be known, got %v", got)
	}
}

// The sender warning's known set is the same definition: SenderDomainsFor must
// not hand the lookalike index a domain that only sent mail.
func TestSenderDomainsForUsesTheKnownDefinition(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a := seedUser(t, h.super, "senderknown-"+NewULID().String())
	s := h.appStore()
	cid := NewULID().String()
	if _, err := h.super.Exec(ctx, `INSERT INTO app.contacts (id, user_id) VALUES ($1, $2)`, cid, a.ID); err != nil {
		t.Fatal(err)
	}
	for addr, out := range map[string]int{"a@written.example": 2, "b@only-sent-me.example": 0} {
		if _, err := h.super.Exec(ctx,
			`INSERT INTO app.contact_addresses (id, user_id, contact_id, address, outbound_count) VALUES ($1, $2, $3, $4, $5)`,
			NewULID().String(), a.ID, cid, addr, out); err != nil {
			t.Fatal(err)
		}
	}
	var sd SenderDomains
	if err := s.UserTx(ctx, mustULID(t, a.ID), func(tx *UserTx) error {
		var e error
		sd, e = tx.SenderDomainsFor(ctx)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if len(sd.Known) != 1 || sd.Known[0] != "written.example" {
		t.Errorf("Known = %v, want [written.example]", sd.Known)
	}
}
