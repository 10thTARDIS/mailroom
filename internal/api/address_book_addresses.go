// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

// AddressBook/missingAddresses and AddressBook/addAddresses (#341, ADR-066
// section 5).

func (a *API) addressBookMissingAddresses(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		ContactID string `json:"contactId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	contact, mErr := parseContactID(args.ContactID, "contactId")
	if mErr != nil {
		return nil, mErr
	}
	list := []map[string]any{}
	if a.addressBooks != nil {
		found, err := a.addressBooks.MissingAddresses(ctx, a.store, userID, contact)
		if err != nil {
			return nil, &MethodError{Type: errServerFail, Description: err.Error()}
		}
		list = mapObjects(found, func(m addressbook.MissingAddresses) map[string]any {
			return map[string]any{"cardId": m.Card.String(), "addressBookId": m.Book.String(), "addresses": m.Addresses}
		})
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "contactId": contact.String(), "list": list}), nil
}

func (a *API) addressBookAddAddresses(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	card, mErr := cardIDArg(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	var args struct {
		Addresses []string `json:"addresses"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil || len(args.Addresses) == 0 || len(args.Addresses) > store.MaxContactCreateAddresses {
		return nil, &MethodError{Type: errInvalidArguments, Description: "addresses must name the addresses to add, and not too many"}
	}
	err := store.ErrCantAddAddress
	if a.addressBooks != nil {
		err = a.addressBooks.AddAddresses(ctx, a.store, userID, card, args.Addresses)
	}
	switch {
	case errors.Is(err, store.ErrCantAddAddress):
		return nil, &MethodError{Type: errStateMismatch, Description: err.Error()}
	case err != nil:
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "cardId": card.String()}), nil
}
