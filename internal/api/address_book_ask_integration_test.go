// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

func TestAddressBookQuestions(t *testing.T) {
	h := newRLSHarness(t)
	a, _ := seedRLSTwo(t, h.super)
	ask := func(more map[string]any) (map[string]any, *MethodError) {
		args := map[string]any{"addressBookId": a.AddressBookID.String()}
		for k, v := range more {
			args[k] = v
		}
		return invokeAs(t, h, "AddressBook/questions", a.UserID, args)
	}
	res, mErr := ask(nil)
	if mErr != nil {
		t.Fatalf("%+v", mErr)
	}
	q, _ := res["list"].([]any)[0].(map[string]any)
	if got := fmt.Sprint(q["cardId"], " ", strings.HasPrefix(fmt.Sprint(q["name"]), "a-"), " ", q["addresses"], q["contactIds"], q["hasOtherCard"]); got != a.AddressBookCardID.String()+" true [] [] false" {
		t.Errorf("the question: %s", got)
	}
	for name, more := range map[string]map[string]any{"limit 0": {"limit": 0}, "no such id": {"addressBookId": "x"}, "a limit that is no number": {"limit": "9"}} {
		if _, mErr := ask(more); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %+v", name, mErr)
		}
	}
	answer := func(args map[string]any) (map[string]any, *MethodError) {
		return invokeAs(t, h, "AddressBook/answer", a.UserID, args)
	}
	card := a.AddressBookCardID.String()
	yes := map[string]any{"cardId": card, "contactIds": []string{}}
	if _, mErr := answer(yes); mErr == nil || mErr.Type != errNotFound {
		t.Errorf("the address book is switched off: %+v", mErr)
	}
	setBookSync(t, h, a, true)
	for name, c := range map[string]struct {
		args map[string]any
		want string
	}{
		"no answer":            {map[string]any{"cardId": card}, errInvalidArguments},
		"null":                 {map[string]any{"cardId": card, "contactIds": nil}, errInvalidArguments},
		"not a contact id":     {map[string]any{"cardId": card, "contactIds": []string{"x"}}, errInvalidArguments},
		"not a card id":        {map[string]any{"cardId": "x", "contactIds": []string{}}, errInvalidArguments},
		"no such card":         {map[string]any{"cardId": store.NewULID().String(), "contactIds": []string{}}, errNotFound},
		"not one of the asked": {map[string]any{"cardId": card, "contactIds": []string{a.ContactID.String()}}, errStateMismatch},
	} {
		if _, mErr := answer(c.args); mErr == nil || mErr.Type != c.want {
			t.Errorf("%s: %+v, want %s", name, mErr, c.want)
		}
	}
	res, mErr = answer(yes)
	if mErr != nil {
		t.Fatalf("%+v", mErr)
	}
	if _, err := ulid.ParseStrict(fmt.Sprint(res["contactId"])); err != nil {
		t.Errorf("answered: %v", res)
	}
	if res, _ := ask(nil); res["total"] != 0.0 {
		t.Errorf("still asked: %v", res)
	}
	if err := h.store.UserTx(context.Background(), a.UserID, func(tx *store.UserTx) error {
		c, found, err := tx.ReadStoredCard(context.Background(), a.AddressBookCardID)
		if err == nil && (!found || c.State != store.CardLinked || c.Contact == nil || c.Contact.String() != res["contactId"]) {
			t.Errorf("stored: %+v", c)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func setBookSync(t *testing.T, h *rlsHarness, u rlsUser, on bool) {
	t.Helper()
	if _, err := h.super.Exec(context.Background(), `UPDATE app.address_books SET sync_enabled = $2 WHERE id = $1`, u.AddressBookID.String(), on); err != nil {
		t.Fatal(err)
	}
}

var _ AddressBookConnector = (*addressbook.Connector)(nil)
