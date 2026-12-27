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

// AddressBook/deletedCards and AddressBook/putBackCard (#341, ADR-066 section 4).

const (
	addressBookDeletedCards    = 20
	maxAddressBookDeletedCards = 50
)

func (a *API) addressBookDeletedCards(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		Limit     *int   `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	limit := addressBookDeletedCards
	if args.Limit != nil {
		if *args.Limit < 1 {
			return nil, &MethodError{Type: errInvalidArguments, Description: "limit must be at least 1"}
		}
		limit = min(*args.Limit, maxAddressBookDeletedCards)
	}
	list, total := []map[string]any{}, 0
	if a.addressBooks != nil {
		found, n, err := a.addressBooks.DeletedCards(ctx, a.store, userID, limit)
		if err != nil {
			return nil, &MethodError{Type: errServerFail, Description: err.Error()}
		}
		list, total = mapObjects(found, deletedCardObject), n
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "list": list, "total": total}), nil
}

func deletedCardObject(c addressbook.DeletedCard) map[string]any {
	addresses := c.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	return map[string]any{"cardId": c.ID.String(), "addressBookId": c.Book.String(), "name": c.Name, "addresses": addresses,
		"deletedAt": jmapDate(c.At), "canPutBack": c.CanPutBack, "isOnItsWay": c.OnItsWay}
}

func (a *API) addressBookPutBackCard(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	card, mErr := cardIDArg(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		err := tx.PutBackCard(ctx, card)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, store.ErrCantPutBack):
			return &MethodError{Type: errStateMismatch, Description: err.Error()}
		}
		return &MethodError{Type: errServerFail, Description: err.Error()}
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "cardId": card.String()}), nil
}

// cardIDArg reads the arguments of a method about one card.
func cardIDArg(userID ulid.ULID, rawArgs json.RawMessage) (card ulid.ULID, mErr *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		CardID    string `json:"cardId"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return card, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return card, mErr
	}
	card, err := ulid.ParseStrict(args.CardID)
	if err != nil {
		return card, &MethodError{Type: errInvalidArguments, Description: "cardId must be a card id"}
	}
	return card, nil
}
