// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"testing"

	"mailroom/internal/store"
)

// seedLostEdit links u's card to u's contact and leaves one edit of it that the
// server refused.
func seedLostEdit(t *testing.T, h *rlsHarness, u rlsUser) string {
	t.Helper()
	id, card := store.NewULID().String(), u.AddressBookCardID.String()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.super.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE app.address_book_cards SET state = 'linked', contact_id = $2 WHERE id = $1`, card, u.ContactID.String())
	exec(`INSERT INTO app.contact_intents (id, user_id, book_id, card_id, contact_id, op, payload, idempotency_key, state, dead_reason, applied_at)
	      VALUES ($1::text, $2, $3, $4, $5, 'update',
	              '{"name": {"was": "Old", "now": "New"}, "details": [{"was": {"kind": "phone", "value": "1"}}]}', $1::text, 'dead', 'refused', now())`,
		id, u.UserID.String(), u.AddressBookID.String(), card, u.ContactID.String())
	t.Cleanup(func() {
		exec(`DELETE FROM app.contact_intents WHERE card_id = $1`, card)
		exec(`UPDATE app.address_book_cards SET state = 'ask', contact_id = NULL, removed_at = NULL WHERE id = $1`, card)
	})
	return id
}

// probeLostEdit shows that A can't do it to B's lost edit, and that B can.
func probeLostEdit(t *testing.T, h *rlsHarness, a, b rlsUser, method string) {
	t.Helper()
	setBookSync(t, h, b, true)
	defer setBookSync(t, h, b, false)
	args := map[string]any{"id": seedLostEdit(t, h, b)}
	if res, mErr := invokeAs(t, h, method, a.UserID, args); mErr == nil || mErr.Type != errNotFound {
		t.Errorf("%s of B's edit: %v, %+v", method, res, mErr)
	}
	if res, mErr := invokeAs(t, h, method, b.UserID, args); mErr != nil {
		t.Errorf("%s by B: %v, %+v", method, res, mErr)
	}
}

func TestAddressBookLostEdits(t *testing.T) {
	h := newRLSHarness(t)
	a, _ := seedRLSTwo(t, h.super)
	id := seedLostEdit(t, h, a)
	call := func(method string, args map[string]any) (map[string]any, *MethodError) {
		return invokeAs(t, h, method, a.UserID, args)
	}
	list := func(args map[string]any) map[string]any {
		t.Helper()
		res, mErr := call("AddressBook/lostEdits", args)
		if mErr != nil {
			t.Fatalf("%+v", mErr)
		}
		return res
	}
	e := list(nil)["list"].([]any)[0].(map[string]any)
	delete(e, "at")
	got, _ := json.Marshal(e)
	want := `{"addressBookId":"` + a.AddressBookID.String() + `","canApply":false,"contactId":"` + a.ContactID.String() +
		`","details":[{"now":null,"was":{"kind":"phone","label":"","value":"1"}}],"group":null,"id":"` + id + `","name":{"now":"New","was":"Old"},"op":"update","photo":null,"reason":"refused"}`
	if string(got) != want {
		t.Errorf("the lost edit, its address book switched off:\n%s\nwant\n%s", got, want)
	}
	if res := list(map[string]any{"contactId": store.NewULID().String()}); res["total"] != 0.0 {
		t.Errorf("of another contact: %v", res)
	}
	for name, c := range map[string]struct {
		method string
		args   map[string]any
		want   string
	}{
		"limit 0":       {"AddressBook/lostEdits", map[string]any{"limit": 0}, errInvalidArguments},
		"no contact id": {"AddressBook/lostEdits", map[string]any{"contactId": "x"}, errInvalidArguments},
		"no id":         {"AddressBook/applyLostEdit", nil, errInvalidArguments},
		"switched off":  {"AddressBook/applyLostEdit", map[string]any{"id": id}, errStateMismatch},
		"none such":     {"AddressBook/applyLostEdit", map[string]any{"id": store.NewULID().String()}, errNotFound},
		"none to drop":  {"AddressBook/dismissLostEdit", map[string]any{"id": store.NewULID().String()}, errNotFound},
	} {
		if _, mErr := call(c.method, c.args); mErr == nil || mErr.Type != c.want {
			t.Errorf("%s: %+v, want %s", name, mErr, c.want)
		}
	}
	setBookSync(t, h, a, true)
	if e := list(nil)["list"].([]any)[0].(map[string]any); e["canApply"] != true {
		t.Errorf("switched on: %v", e)
	}
	if _, mErr := call("AddressBook/dismissLostEdit", map[string]any{"id": id}); mErr != nil {
		t.Fatalf("%+v", mErr)
	}
	if res := list(nil); res["total"] != 0.0 {
		t.Errorf("dismissed: %v", res)
	}
}

// seedDeletedCard makes the user's card one that was deleted on its server.
func seedDeletedCard(t *testing.T, h *rlsHarness, u rlsUser) {
	t.Helper()
	seedLostEdit(t, h, u) // puts everything back at the end
	if _, err := h.super.Exec(context.Background(), `UPDATE app.address_book_cards SET state = 'removed', removed_at = now(), removed_from = contact_id, contact_id = NULL WHERE id = $1`,
		u.AddressBookCardID.String()); err != nil {
		t.Fatal(err)
	}
}
