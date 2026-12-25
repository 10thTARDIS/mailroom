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

// AddressBook/lostEdits, AddressBook/applyLostEdit and AddressBook/dismissLostEdit
// (#341, ADR-066 section 3): edits of a contact that did not reach its card.

const (
	addressBookLostEdits    = 20
	maxAddressBookLostEdits = 50
)

func (a *API) addressBookLostEdits(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string  `json:"accountId"`
		ContactID *string `json:"contactId"`
		Limit     *int    `json:"limit"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	limit := addressBookLostEdits
	if args.Limit != nil {
		if *args.Limit < 1 {
			return nil, &MethodError{Type: errInvalidArguments, Description: "limit must be at least 1"}
		}
		limit = min(*args.Limit, maxAddressBookLostEdits)
	}
	var contact *ulid.ULID
	if args.ContactID != nil {
		id, mErr := parseContactID(*args.ContactID, "contactId")
		if mErr != nil {
			return nil, mErr
		}
		contact = &id
	}
	var found []store.LostEdit
	var total int
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		var err error
		if found, total, err = tx.LostEdits(ctx, contact, limit); err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "list": mapObjects(found, a.lostEditObject), "total": total}), nil
}

func (a *API) lostEditObject(e store.LostEdit) map[string]any {
	var contact any
	if e.Contact != nil {
		contact = e.Contact.String()
	}
	var name any
	if n := e.Lost.Name; n != nil {
		name = map[string]any{"was": n.Was, "now": n.Now}
	}
	detail := func(d *store.EditedDetail) any {
		if d == nil {
			return nil
		}
		return map[string]any{"kind": d.Kind, "label": d.Label, "value": d.Value}
	}
	details := make([]map[string]any, len(e.Lost.Details))
	for i, d := range e.Lost.Details {
		details[i] = map[string]any{"was": detail(d.Was), "now": detail(d.Now)}
	}
	var group any
	if g := e.Group; g != nil {
		o := map[string]any{"name": g.Name, "adds": 0, "removes": 0}
		if l := e.Lost.Group; l != nil {
			o["adds"], o["removes"] = len(l.Add), len(l.Remove)
		}
		group = o
	}
	var photo any
	if p := e.Lost.Photo; p != nil {
		photo = "chosen"
		if p.Now == "" {
			photo = "removed"
		}
	}
	op := "update"
	if e.Add {
		op = "add"
		if e.Card != (ulid.ULID{}) {
			op = "putBack"
		}
	}
	if e.Delete {
		op = "delete"
	}
	return map[string]any{"id": e.ID.String(), "op": op, "addressBookId": e.Book.String(), "contactId": contact, "reason": e.Reason,
		"at": jmapDate(e.At), "name": name, "details": details, "group": group, "photo": photo, "canApply": e.CanApply && a.addressBooks != nil}
}

// lostEditID reads the arguments of the two methods about one lost edit.
func lostEditID(userID ulid.ULID, rawArgs json.RawMessage) (id ulid.ULID, mErr *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return id, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return id, mErr
	}
	id, err := ulid.ParseStrict(args.ID)
	if err != nil {
		return id, &MethodError{Type: errInvalidArguments, Description: "id must be the id of a lost edit"}
	}
	return id, nil
}

func (a *API) addressBookApplyLostEdit(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	id, mErr := lostEditID(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	err := addressbook.ErrCantApply
	if a.addressBooks != nil {
		err = a.addressBooks.ApplyLostEdit(ctx, a.store, userID, id)
	}
	switch {
	case errors.Is(err, store.ErrNoLostEdit):
		return nil, noLostEdit
	case errors.Is(err, addressbook.ErrCantApply), errors.Is(err, store.ErrContactDetailInvalid):
		return nil, &MethodError{Type: errStateMismatch, Description: "the edit can't be applied again: its card is gone or can't be changed"}
	case err != nil:
		return nil, contactWriteError(err)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "id": id.String()}), nil
}

var noLostEdit = &MethodError{Type: errNotFound, Description: "there is no such lost edit"}

func (a *API) addressBookDismissLostEdit(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	id, mErr := lostEditID(userID, rawArgs)
	if mErr != nil {
		return nil, mErr
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		err := tx.DismissLostEdit(ctx, id)
		if errors.Is(err, store.ErrNoLostEdit) {
			return noLostEdit
		}
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		return nil
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "id": id.String()}), nil
}
