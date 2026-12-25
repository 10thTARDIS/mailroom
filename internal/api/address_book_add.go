// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// AddressBook/addContact (#341, ADR-066 section 5): the only way a contact gets
// into an address book from Mailroom.

func (a *API) addressBookAddContact(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID     string    `json:"accountId"`
		AddressBookID string    `json:"addressBookId"`
		ContactID     string    `json:"contactId"`
		Addresses     *[]string `json:"addresses"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	book, err := ulid.ParseStrict(args.AddressBookID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "addressBookId must be an address book id"}
	}
	contact, mErr := parseContactID(args.ContactID, "contactId")
	if mErr != nil {
		return nil, mErr
	}
	// Some may have been learned from mail, so the user says which.
	if args.Addresses == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "addresses is required: the contact's email addresses to send"}
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		err := tx.AddToAddressBook(ctx, book, contact, *args.Addresses)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, store.ErrCantAddToBook), errors.Is(err, store.ErrInBook):
			return &MethodError{Type: errStateMismatch, Description: err.Error()}
		case errors.Is(err, store.ErrNothingToAdd):
			return &MethodError{Type: errInvalidArguments, Description: err.Error()}
		}
		return contactWriteError(err)
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "addressBookId": args.AddressBookID, "contactId": args.ContactID}), nil
}

func contactCardObjects(cards []store.ContactCard) []map[string]any {
	return mapObjects(cards, func(c store.ContactCard) map[string]any {
		var id any
		if c.ID != (ulid.ULID{}) {
			id = c.ID.String()
		}
		return map[string]any{"id": id, "addressBookId": c.Book.String(), "isReadOnly": c.ReadOnly, "isDeleting": c.Deleting}
	})
}

// addressBookDeleteCard is AddressBook/deleteCard (ADR-066 section 4). The contact
// stays as it is.
func (a *API) addressBookDeleteCard(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		CardID    string `json:"cardId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	card, err := ulid.ParseStrict(args.CardID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "cardId must be a card id"}
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		err := tx.DeleteFromAddressBook(ctx, card)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, store.ErrCantDeleteCard):
			return &MethodError{Type: errStateMismatch, Description: err.Error()}
		}
		return contactWriteError(err)
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "cardId": args.CardID}), nil
}
