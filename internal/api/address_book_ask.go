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

// AddressBook/questions and AddressBook/answer (#340, ADR-066 section 2): the
// cards that could belong to more than one person. Nothing is sent to the server.

const (
	addressBookQuestions    = 20
	maxAddressBookQuestions = 50
)

func (a *API) addressBookQuestions(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID     string `json:"accountId"`
		AddressBookID string `json:"addressBookId"`
		Limit         *int   `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	limit := addressBookQuestions
	if args.Limit != nil {
		if *args.Limit < 1 {
			return nil, &MethodError{Type: errInvalidArguments, Description: "limit must be at least 1"}
		}
		limit = min(*args.Limit, maxAddressBookQuestions)
	}
	book, err := ulid.ParseStrict(args.AddressBookID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "addressBookId must be an address book id"}
	}
	list, total := []map[string]any{}, 0
	if a.addressBooks != nil {
		var found []addressbook.Question
		if found, total, err = a.addressBooks.Questions(ctx, a.store, userID, book, limit); err != nil {
			return nil, &MethodError{Type: errServerFail, Description: err.Error()}
		}
		list = mapObjects(found, addressBookQuestionObject)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "addressBookId": args.AddressBookID, "list": list, "total": total}), nil
}

func addressBookQuestionObject(q addressbook.Question) map[string]any {
	contacts := make([]string, len(q.Contacts))
	for i, c := range q.Contacts {
		contacts[i] = c.String()
	}
	addresses := q.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	return map[string]any{"cardId": q.Card.String(), "name": q.Name, "addresses": addresses,
		"contactIds": contacts, "hasOtherCard": q.Second}
}

func (a *API) addressBookAnswer(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID  string    `json:"accountId"`
		CardID     string    `json:"cardId"`
		ContactIDs *[]string `json:"contactIds"`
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
	// Left out is not the same as "someone else".
	if args.ContactIDs == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "contactIds is required; an empty list makes a new contact"}
	}
	var contacts []ulid.ULID
	for _, raw := range *args.ContactIDs {
		id, mErr := parseContactID(raw, "contactIds")
		if mErr != nil {
			return nil, mErr
		}
		contacts = append(contacts, id)
	}
	if a.addressBooks == nil {
		return nil, &MethodError{Type: errNotFound, Description: "the card is not waiting for an answer"}
	}
	contact, err := a.addressBooks.Answer(ctx, a.store, userID, card, contacts)
	switch {
	case errors.Is(err, addressbook.ErrNoQuestion):
		return nil, &MethodError{Type: errNotFound, Description: "the card is not waiting for an answer"}
	case errors.Is(err, addressbook.ErrNotAsked), errors.Is(err, store.ErrCardMatchStale):
		return nil, &MethodError{Type: errStateMismatch, Description: "whom the card can belong to has changed; ask again"}
	case err != nil:
		return nil, contactWriteError(err)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "cardId": args.CardID, "contactId": contact.String()}), nil
}

// addressBookDetachCard is AddressBook/detachCard (#341): the card is not this
// contact's.
func (a *API) addressBookDetachCard(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	card, mErr := cardIDArg(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	cant := &MethodError{Type: errStateMismatch, Description: store.ErrCantDetachCard.Error()}
	if a.addressBooks == nil {
		return nil, cant
	}
	contact, err := a.addressBooks.Detach(ctx, a.store, userID, card)
	switch {
	case errors.Is(err, store.ErrCantDetachCard), errors.Is(err, store.ErrCardMatchStale):
		return nil, cant
	case err != nil:
		return nil, contactWriteError(err)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "cardId": card.String(), "contactId": contact.String()}), nil
}
