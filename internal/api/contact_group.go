// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// CONTACT GROUPS (#342, ADR-071 section 6). A person's or their app's to read, and
// only a person's to change: a change goes to the address books that keep the group.

func contactGroupObject(g store.ContactGroup) map[string]any {
	members := make(map[string]bool, len(g.Members))
	for _, m := range g.Members {
		members[m.String()] = true
	}
	here := make([]string, len(g.OnlyHere))
	for i, m := range g.OnlyHere {
		here[i] = m.String()
	}
	return map[string]any{"id": g.ID.String(), "name": g.Name, "memberIds": members, "onlyInMailroom": here,
		"addressBooks": mapObjects(g.Places, func(p store.GroupPlace) map[string]any {
			form := "card"
			if p.ByCategory {
				form = "category"
			}
			return map[string]any{"addressBookId": p.Book.String(), "form": form, "unknownMembers": p.Unknown,
				"isReadOnly": p.ReadOnly, "isPending": p.Pending}
		})}
}

func (a *API) contactGroupGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.addressBooksGet(ctx, userID, rawArgs, store.ObjectContactGroup, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ContactGroups(ctx)
		return mapObjects(all, contactGroupObject), err
	})
}

func (a *API) contactGroupChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.handleChanges(ctx, userID, rawArgs, store.ObjectContactGroup)
}

// contactGroupQuery lists groups by name. There are few enough to have no pages.
func (a *API) contactGroupQuery(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		Filter    *struct {
			HasMember *string `json:"hasMember"`
		} `json:"filter"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "the arguments could not be read"}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	ids, state := []string{}, int64(0)
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		if state, err = tx.ChangeState(ctx, store.ObjectContactGroup); err != nil {
			return err
		}
		all, err := tx.ContactGroups(ctx)
		for _, g := range all {
			if args.Filter == nil || args.Filter.HasMember == nil ||
				slices.ContainsFunc(g.Members, func(m ulid.ULID) bool { return m.String() == *args.Filter.HasMember }) {
				ids = append(ids, g.ID.String())
			}
		}
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "queryState": encodeState(state), "canCalculateChanges": false,
		"position": 0, "ids": ids, "total": len(ids)}), nil
}

// contactGroupWrite is a create or an update of a group. all is whether memberIds
// was given whole, and then add is everyone in it.
type contactGroupWrite struct {
	name        *string
	add, remove []ulid.ULID
	all         bool
}

func decodeContactGroup(raw json.RawMessage, create bool) (w contactGroupWrite, serr *SetError) {
	bad := func(prop, why string) (contactGroupWrite, *SetError) { e := invalidProp(prop, why); return w, &e }
	var props map[string]json.RawMessage
	if err := json.Unmarshal(raw, &props); err != nil || props == nil {
		return w, &SetError{Type: setInvalidPatch, Description: "expected an object"}
	}
	for p, v := range props {
		if one, ok := strings.CutPrefix(p, "memberIds/"); ok && !create {
			id, err := ulid.ParseStrict(one)
			var in *bool
			if err != nil || json.Unmarshal(v, &in) != nil || in != nil && !*in {
				return bad(p, "a member is a contact id, set to true or null")
			}
			if in == nil {
				w.remove = append(w.remove, id)
			} else {
				w.add = append(w.add, id)
			}
			continue
		}
		switch p {
		case "name":
			if json.Unmarshal(v, &w.name) != nil || w.name == nil {
				return bad(p, "a name is text")
			}
		case "memberIds":
			var in map[string]bool
			if json.Unmarshal(v, &in) != nil || in == nil {
				return bad(p, "memberIds is an object of contact ids, each true")
			}
			w.all = true
			for one, is := range in {
				id, err := ulid.ParseStrict(one)
				if err != nil || !is {
					return bad(p, "memberIds is an object of contact ids, each true")
				}
				w.add = append(w.add, id)
			}
		default:
			return bad(p, p+" cannot be set")
		}
	}
	if w.all && len(w.add)+len(w.remove) > 0 && len(props) > 1 {
		for p := range props {
			if strings.HasPrefix(p, "memberIds/") {
				return bad(p, "memberIds is given whole")
			}
		}
	}
	if create && w.name == nil {
		return bad("name", "a group needs a name")
	}
	if len(w.add)+len(w.remove) > store.MaxGroupMembers {
		return bad("memberIds", "too many people")
	}
	slices.SortFunc(w.add, ulid.ULID.Compare)
	slices.SortFunc(w.remove, ulid.ULID.Compare)
	return w, nil
}

// contactGroupError separates what the person can act on from a failure.
func contactGroupError(err error) (*SetError, error) {
	var e SetError
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, store.ErrNoContactGroup):
		e = SetError{Type: setNotFound}
	case errors.Is(err, store.ErrContactGroupName):
		e = invalidProp("name", "a name is 1 to 200 characters")
	case errors.Is(err, store.ErrContactGroupNameTaken):
		e = SetError{Type: setAlreadyExists, Description: "another group has that name", Properties: []string{"name"}}
	case errors.Is(err, store.ErrContactNotFound):
		e = invalidProp("memberIds", "there is no such contact")
	case errors.Is(err, store.ErrContactGroupFull):
		e = SetError{Type: setOverQuota, Description: strings.TrimPrefix(err.Error(), "store: ")}
	case errors.Is(err, store.ErrContactGroupReadOnly):
		e = SetError{Type: setForbidden, Description: "an address book that has this group can't be changed"}
	default:
		return nil, err
	}
	return &e, nil
}

func (a *API) contactGroupSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, "ContactGroup/set"); mErr != nil {
		return nil, mErr
	}
	return a.addressBooksSet(ctx, userID, rawArgs, store.ObjectContactGroup, nil, func(tx *store.UserTx, args emailSetArgs, res *setResult) error {
		for cid, raw := range args.Create {
			w, serr := decodeContactGroup(raw, true)
			var id ulid.ULID
			if serr == nil {
				var err error
				id, err = tx.CreateContactGroup(ctx, *w.name, w.add)
				if serr, err = contactGroupError(err); err != nil {
					return err
				}
			}
			if serr != nil {
				res.NotCreated[cid] = *serr
				continue
			}
			res.Created[cid] = map[string]any{"id": id.String()}
		}
		for id, raw := range args.Update {
			w, serr := decodeContactGroup(raw, false)
			gid, perr := ulid.ParseStrict(id)
			if perr != nil {
				serr = &SetError{Type: setNotFound}
			}
			if serr == nil {
				p := store.ContactGroupPatch{Name: w.name, Add: w.add, Remove: w.remove}
				if w.all {
					now, err := tx.ContactGroupMembers(ctx, gid)
					if err != nil {
						return err
					}
					p.Remove = slices.DeleteFunc(now, func(m ulid.ULID) bool { return slices.Contains(w.add, m) })
				}
				var err error
				if serr, err = contactGroupError(tx.UpdateContactGroup(ctx, gid, p)); err != nil {
					return err
				}
			}
			if serr != nil {
				res.NotUpdated[id] = *serr
				continue
			}
			res.Updated[id] = nil
		}
		for _, id := range args.Destroy {
			serr := &SetError{Type: setNotFound}
			if gid, err := ulid.ParseStrict(id); err == nil {
				if serr, err = contactGroupError(tx.DeleteContactGroup(ctx, gid)); err != nil {
					return err
				}
			}
			if serr != nil {
				res.NotDestroyed[id] = *serr
				continue
			}
			res.Destroyed = append(res.Destroyed, id)
		}
		// The new state is read next.
		return tx.SettleGroups(ctx)
	})
}

// addressBookAddGroup puts a group in an address book too.
func (a *API) addressBookAddGroup(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := sessionOnlyGuard(ctx, "AddressBook/addGroup"); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID      string `json:"accountId"`
		AddressBookID  string `json:"addressBookId"`
		ContactGroupID string `json:"contactGroupId"`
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
	group, err := ulid.ParseStrict(args.ContactGroupID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "contactGroupId must be a contact group id"}
	}
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		err := tx.UpdateContactGroup(ctx, group, store.ContactGroupPatch{AddTo: &book})
		switch {
		case err == nil:
			return nil
		case errors.Is(err, store.ErrNoContactGroup):
			return &MethodError{Type: errNotFound, Description: "there is no such group"}
		case errors.Is(err, store.ErrCantAddToBook), errors.Is(err, store.ErrContactGroupInBook):
			return &MethodError{Type: errStateMismatch, Description: err.Error()}
		}
		return &MethodError{Type: errServerFail, Description: err.Error()}
	}); mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "addressBookId": args.AddressBookID, "contactGroupId": args.ContactGroupID}), nil
}
