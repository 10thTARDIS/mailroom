// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// createContact is one entry of Contact/set's create (#338, ADR-066 §10): a
// contact the user writes, with any of addresses and the properties an update
// takes. It returns the whole new object, since the server cleans what was
// typed. A SetError refuses this entry; an error fails the call.
func (a *API) createContact(ctx context.Context, tx *store.UserTx, raw json.RawMessage, photo photoPatch) (map[string]any, *SetError, error) {
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil || in == nil {
		return nil, &SetError{Type: setInvalidProps, Description: "a contact is an object"}, nil
	}
	addressRefusal := func(why string) *SetError {
		return &SetError{Type: setInvalidProps, Description: why, Properties: []string{"addresses"}}
	}
	var addresses []string
	if v, ok := in["addresses"]; ok {
		var list []struct {
			Address string `json:"address"`
		}
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&list); err != nil {
			return nil, addressRefusal("addresses is a list of {address}: " + err.Error()), nil
		}
		for _, a := range list {
			addresses = append(addresses, a.Address)
		}
		delete(in, "addresses")
	}
	patch, serr := parseContactMarkers(ctx, in)
	if serr != nil {
		return nil, serr, nil
	}

	if photo.refuse != nil {
		return nil, photo.refuse, nil
	}

	id, err := tx.CreateContact(ctx, addresses, patch)
	var taken *store.ContactAddressTakenError
	switch {
	case err == nil:
	case errors.As(err, &taken):
		return nil, &SetError{Type: setAlreadyExists, Properties: []string{"addresses"}, ExistingID: taken.Contact.String(),
			Description: "another contact already has the address " + taken.Address}, nil
	case errors.Is(err, store.ErrContactAddressInvalid), errors.Is(err, store.ErrContactAddressOwn),
		errors.Is(err, store.ErrContactTooManyAddresses):
		return nil, addressRefusal(err.Error()), nil
	case errors.Is(err, store.ErrContactEmpty):
		return nil, &SetError{Type: setInvalidProps, Description: err.Error(), Properties: []string{"userName", "addresses", "details"}}, nil
	case errors.Is(err, store.ErrContactCreateUnsaved):
		return nil, &SetError{Type: setInvalidProps, Description: err.Error(), Properties: []string{"isSaved"}}, nil
	default:
		if serr := contactMarkersError(err); serr != nil {
			return nil, serr, nil
		}
		return nil, nil, err
	}
	if photo.photo != nil {
		if err := a.setPhoto(ctx, tx, id, photo); err != nil {
			return nil, nil, err
		}
	}
	cs, err := tx.GetContacts(ctx, []ulid.ULID{id})
	if err != nil {
		return nil, nil, err
	}
	if len(cs) != 1 {
		return nil, nil, fmt.Errorf("the contact just created was not found")
	}
	obj := contactObject(cs[0], nil, nil)
	if principalFrom(ctx) != nil {
		delete(obj, "photo")
		delete(obj, "photoIsLink")
	}
	return obj, nil, nil
}

// mergedNoAddressObjects renders Contact.mergedNoAddress: what
// Contact/separate's mergedContactIds can name.
func mergedNoAddressObjects(ms []store.MergedContact) []map[string]any {
	out := make([]map[string]any, 0, len(ms))
	for _, m := range ms {
		out = append(out, map[string]any{"id": m.ID.String(), "name": m.Name})
	}
	return out
}
