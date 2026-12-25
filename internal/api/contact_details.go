// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"encoding/json"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// contactDetail is one entry of Contact.details (#338, ADR-066): a phone, a
// postal address, a link and so on. Contact/set replaces the whole list; an
// entry keeps its identity by carrying the id it was read with.
type contactDetail struct {
	ID    *string `json:"id"`
	Kind  string  `json:"kind"`
	Label string  `json:"label"`
	// Value is what to show. For an address the server makes it from Address,
	// and a value sent for one is ignored.
	Value   string         `json:"value"`
	Address *postalAddress `json:"address"`
}

type postalAddress struct {
	POBox      string `json:"poBox"`
	Extended   string `json:"extended"`
	Street     string `json:"street"`
	Locality   string `json:"locality"`
	Region     string `json:"region"`
	PostalCode string `json:"postalCode"`
	Country    string `json:"country"`
}

func contactDetailObjects(ds []store.ContactDetail) []contactDetail {
	out := make([]contactDetail, 0, len(ds))
	for _, d := range ds {
		id := d.ID.String()
		o := contactDetail{ID: &id, Kind: d.Kind, Label: d.Label, Value: d.Value}
		if d.Parts != nil {
			p := postalAddress(*d.Parts)
			o.Address = &p
		}
		out = append(out, o)
	}
	return out
}

// parseContactDetails reads the list strictly: a property it does not know is
// refused, because a list that is replaced whole would otherwise lose it.
func parseContactDetails(raw json.RawMessage) ([]store.ContactDetail, *SetError) {
	bad := func(why string) *SetError {
		return &SetError{Type: setInvalidProps, Description: "details: " + why, Properties: []string{"details"}}
	}
	var in []contactDetail
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, bad(err.Error())
	}
	if in == nil {
		return nil, bad("must be a list; send [] to remove them all")
	}
	out := make([]store.ContactDetail, 0, len(in))
	for _, d := range in {
		o := store.ContactDetail{Kind: d.Kind, Label: d.Label, Value: d.Value}
		if d.ID != nil {
			id, err := ulid.Parse(*d.ID)
			if err != nil {
				return nil, bad("an id is not valid; leave it out for a new detail")
			}
			o.ID = id
		}
		if d.Address != nil {
			p := store.PostalAddress(*d.Address)
			o.Parts = &p
		}
		out = append(out, o)
	}
	return out, nil
}
