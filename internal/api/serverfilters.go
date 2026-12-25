// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/outofoffice"
	"mailroom/internal/serverfilter"
	"mailroom/internal/store"
)

// ServerFilters/get, /set and /check (#29, ADR-057, urn:mailroom:serverfilters).
//
// ONE OBJECT PER MAIL ACCOUNT, id = the ACCOUNT's id, like OutOfOffice and for
// the same reason: each provider runs its own script. The object holds the
// account's whole ORDERED filter list; /set replaces the list as a whole (a
// list is evaluated in order, so a partial patch has no meaning).
//
// The filters are compiled into ONE Sieve script, "mailroom", that the
// out-of-office reply shares (ADR-057). /set writes that script on the
// provider FIRST and saves only what the provider accepted, with one
// exception: when another script is active on the provider, nothing is
// written there, the list IS saved, and the object comes back with
// serverState "not_on_server" and serverDetail naming the script, so nothing
// the user typed is lost. That is an `updated` entry, not a `notUpdated` one.
// Everything else that stops a save (invalid filter, too large, extension the
// server lacks, server unreachable) is a notUpdated and saves nothing.
//
// Create and destroy are refused: the object exists for every account.
//
// /check asks the provider what it holds now and records it (drift: displaced,
// missing, modified), exactly as OutOfOffice/check does.

// ServerFiltersService is the seam to internal/outofoffice (whose Manager owns
// the one script the filters share with the reply).
type ServerFiltersService interface {
	ListFilters(ctx context.Context, userID ulid.ULID) ([]outofoffice.FiltersView, error)
	GetFilters(ctx context.Context, userID, accountID ulid.ULID) (outofoffice.FiltersView, error)
	SetFilters(ctx context.Context, userID, accountID ulid.ULID, in []serverfilter.Filter) (outofoffice.FiltersView, error)
	CheckFilters(ctx context.Context, userID, accountID ulid.ULID) (outofoffice.FiltersView, error)
}

// WithServerFilters installs the server-filter service. Without it the methods
// answer serverFail with a plain description.
func WithServerFilters(s ServerFiltersService) Option { return func(a *API) { a.serverFilters = s } }

// API vocabulary <-> the model's. The wire names are camelCase like the rest
// of the API; the model's are snake_case like the database's.
var (
	sfFieldWire = map[serverfilter.Field]string{
		serverfilter.FieldFrom: "from", serverfilter.FieldToCc: "toCc", serverfilter.FieldSubject: "subject",
		serverfilter.FieldListID: "listId", serverfilter.FieldHeader: "header",
	}
	sfOpWire = map[serverfilter.Op]string{
		serverfilter.OpContains: "contains", serverfilter.OpIs: "is", serverfilter.OpEndsWith: "endsWith",
	}
	sfActionWire = map[serverfilter.ActionKind]string{
		serverfilter.ActionMove: "move", serverfilter.ActionMarkRead: "markRead",
		serverfilter.ActionFlag: "flag", serverfilter.ActionStop: "stop",
	}
)

func invert[K ~string](m map[K]string) map[string]K {
	out := make(map[string]K, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}

var (
	sfFieldIn  = invert(sfFieldWire)
	sfOpIn     = invert(sfOpWire)
	sfActionIn = invert(sfActionWire)
)

// serverFiltersCapability advertises the closed vocabularies and the bounds, so
// a client renders its editor without hard-coding strings it would have to keep
// in step with the server.
func serverFiltersCapability() map[string]any {
	return map[string]any{
		"fields":        []string{"from", "toCc", "subject", "listId", "header"},
		"operators":     []string{"contains", "is", "endsWith"},
		"matches":       []string{"all", "any"},
		"actions":       []string{"move", "markRead", "flag", "stop"},
		"maxFilters":    serverfilter.MaxFilters,
		"maxConditions": serverfilter.MaxConditions,
		"maxValueLen":   serverfilter.MaxValueLen,
		"maxHeaderLen":  serverfilter.MaxHeaderLen,
		"maxNameLen":    serverfilter.MaxNameLen,
	}
}

func serverFilterObject(f outofoffice.FilterView) map[string]any {
	conds := make([]map[string]any, 0, len(f.Conditions))
	for _, c := range f.Conditions {
		conds = append(conds, map[string]any{
			"field": sfFieldWire[c.Field], "headerName": c.Header, "op": sfOpWire[c.Op], "value": c.Value,
		})
	}
	acts := make([]map[string]any, 0, len(f.Actions))
	for _, a := range f.Actions {
		o := map[string]any{"type": sfActionWire[a.Kind]}
		if a.Kind == serverfilter.ActionMove {
			o["mailboxId"] = a.MailboxID.String()
		}
		acts = append(acts, o)
	}
	match := "all"
	if f.Match == serverfilter.MatchAny {
		match = "any"
	}
	return map[string]any{
		"id": f.ID.String(), "name": f.Name, "isEnabled": f.Enabled, "match": match,
		"conditions": conds, "actions": acts,
		// The folder this filter moves mail to was deleted or renamed: the
		// filter is kept but is not in the script until it is saved again with
		// a folder.
		"needsFolder": f.NeedsFolder,
	}
}

func serverFiltersObject(v outofoffice.FiltersView) map[string]any {
	fs := make([]map[string]any, 0, len(v.Filters))
	for _, f := range v.Filters {
		fs = append(fs, serverFilterObject(f))
	}
	o := map[string]any{
		"id":          v.AccountID.String(),
		"accountName": v.AccountName,
		"filters":     fs,
		"isSupported": v.Supported,
		// What the last look at the provider found, and when. One of off,
		// active, displaced, missing, modified, error, not_on_server.
		"serverState":  v.ServerState,
		"serverDetail": v.ServerDetail,
		"checkedAt":    jmapDateOrNil(v.CheckedAt),
		// The old out-of-office script, "mailroom-vacation", was edited
		// outside Mailroom, so Mailroom left it on the server, inactive.
		"legacyScriptKept": v.LegacyKept,
		// The Sieve the filters render to, read-only (the reply's block, if
		// any, goes before it in the real script).
		"script": v.Script,
	}
	if !v.Supported {
		o["unsupportedReason"] = v.Unsupported
	}
	return o
}

func (a *API) serverFiltersUnavailable() *MethodError {
	return &MethodError{Type: errServerFail, Description: "mail server rules are not configured on this server"}
}

func (a *API) serverFiltersGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.serverFiltersRead(ctx, userID, rawArgs, false)
}

func (a *API) serverFiltersCheck(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.serverFiltersRead(ctx, userID, rawArgs, true)
}

// serverFiltersRead serves /get (stored state) and /check (asks the provider
// first). /check requires ids: asking every provider is not a side effect a
// client gets by leaving ids out.
func (a *API) serverFiltersRead(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage, check bool) (json.RawMessage, *MethodError) {
	var args outOfOfficeGetArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if a.serverFilters == nil {
		return nil, a.serverFiltersUnavailable()
	}
	if check && args.IDs == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "ServerFilters/check needs ids: it contacts each provider"}
	}
	list := []any{}
	notFound := []string{}
	if args.IDs == nil {
		views, err := a.serverFilters.ListFilters(ctx, userID)
		if err != nil {
			return nil, &MethodError{Type: errServerFail, Description: err.Error()}
		}
		for _, v := range views {
			list = append(list, serverFiltersObject(v))
		}
	} else {
		for _, raw := range args.IDs {
			id, err := ulid.Parse(raw)
			if err != nil {
				notFound = append(notFound, raw)
				continue
			}
			var v outofoffice.FiltersView
			if check {
				v, err = a.serverFilters.CheckFilters(ctx, userID, id)
			} else {
				v, err = a.serverFilters.GetFilters(ctx, userID, id)
			}
			if errors.Is(err, store.ErrAccountNotFound) {
				notFound = append(notFound, raw)
				continue
			}
			if err != nil {
				return nil, &MethodError{Type: errServerFail, Description: err.Error()}
			}
			list = append(list, serverFiltersObject(v))
		}
	}
	state, mErr := a.serverFiltersState(ctx, userID)
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{
		"accountId": userID.String(),
		"state":     state,
		"list":      list,
		"notFound":  notFound,
	}), nil
}

func (a *API) serverFiltersState(ctx context.Context, userID ulid.ULID) (string, *MethodError) {
	var st int64
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		st, e = tx.ChangeState(ctx, store.ObjectServerFilters)
		return e
	}); err != nil {
		return "", &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return encodeState(st), nil
}

// serverFiltersPatch is the whole update: the list, every filter in full.
type serverFiltersPatch struct {
	Filters *[]struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		IsEnabled  *bool  `json:"isEnabled"`
		Match      string `json:"match"`
		Conditions []struct {
			Field      string `json:"field"`
			HeaderName string `json:"headerName"`
			Op         string `json:"op"`
			Value      string `json:"value"`
		} `json:"conditions"`
		Actions []struct {
			Type      string `json:"type"`
			MailboxID string `json:"mailboxId"`
		} `json:"actions"`
	} `json:"filters"`
}

// parseServerFilters turns a patch into model filters. Words the model does not
// know are passed through unmapped, so the validator's own sentence (for
// "discard", "redirect", "reject", "ereject" in particular) is what the user
// reads, rather than a generic parse failure.
func parseServerFilters(raw json.RawMessage) ([]serverfilter.Filter, *SetError) {
	bad := func(why string) *SetError { return &SetError{Type: setInvalidProps, Description: why} }
	var p serverFiltersPatch
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, bad("a ServerFilters update is an object")
	}
	if p.Filters == nil {
		return nil, bad("filters is required: the whole list, in order")
	}
	out := make([]serverfilter.Filter, 0, len(*p.Filters))
	for _, in := range *p.Filters {
		if in.IsEnabled == nil {
			return nil, bad("every filter needs isEnabled")
		}
		f := serverfilter.Filter{Name: in.Name, Enabled: *in.IsEnabled, Match: serverfilter.Match(in.Match)}
		if in.ID != "" {
			if id, err := ulid.Parse(in.ID); err == nil {
				f.ID = id
			}
		}
		for _, c := range in.Conditions {
			field, ok := sfFieldIn[c.Field]
			if !ok {
				field = serverfilter.Field(c.Field)
			}
			op, ok := sfOpIn[c.Op]
			if !ok {
				op = serverfilter.Op(c.Op)
			}
			f.Conditions = append(f.Conditions, serverfilter.Condition{Field: field, Header: c.HeaderName, Op: op, Value: c.Value})
		}
		for _, ac := range in.Actions {
			kind, ok := sfActionIn[ac.Type]
			if !ok {
				kind = serverfilter.ActionKind(strings.ToLower(ac.Type))
			}
			act := serverfilter.Action{Kind: kind}
			if ac.MailboxID != "" {
				id, err := ulid.Parse(ac.MailboxID)
				if err != nil {
					return nil, bad("mailboxId is not a mailbox id")
				}
				act.MailboxID = id
			}
			f.Actions = append(f.Actions, act)
		}
		out = append(out, f)
	}
	return out, nil
}

func (a *API) serverFiltersSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	// Handler-level device decision (ADR-061 section 6): a second layer beside invoke.
	if mErr := deviceGuard(ctx, "ServerFilters/set"); mErr != nil {
		return nil, mErr
	}
	var args emailSetArgs
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if a.serverFilters == nil {
		return nil, a.serverFiltersUnavailable()
	}
	oldState, mErr := a.serverFiltersState(ctx, userID)
	if mErr != nil {
		return nil, mErr
	}
	if args.IfInState != nil && *args.IfInState != oldState {
		return nil, &MethodError{Type: errStateMismatch}
	}
	res := setResult{
		AccountID:    userID.String(),
		OldState:     oldState,
		Created:      map[string]any{},
		Updated:      map[string]any{},
		Destroyed:    []string{},
		NotCreated:   map[string]SetError{},
		NotUpdated:   map[string]SetError{},
		NotDestroyed: map[string]SetError{},
	}
	for cid := range args.Create {
		res.NotCreated[cid] = SetError{Type: setForbidden, Description: "every account has a server-filters object; update it"}
	}
	for _, id := range args.Destroy {
		res.NotDestroyed[id] = SetError{Type: setForbidden, Description: "every account has a server-filters object; update it with an empty list instead"}
	}
	for raw, patch := range args.Update {
		id, err := ulid.Parse(raw)
		if err != nil {
			res.NotUpdated[raw] = SetError{Type: setNotFound}
			continue
		}
		in, serr := parseServerFilters(patch)
		if serr != nil {
			res.NotUpdated[raw] = *serr
			continue
		}
		v, err := a.serverFilters.SetFilters(ctx, userID, id, in)
		switch {
		case err == nil:
			res.Updated[raw] = serverFiltersObject(v)
		case errors.Is(err, store.ErrAccountNotFound):
			res.NotUpdated[raw] = SetError{Type: setNotFound}
		case errors.Is(err, serverfilter.ErrInvalid), errors.Is(err, outofoffice.ErrInvalid), errors.Is(err, outofoffice.ErrNoContacts):
			res.NotUpdated[raw] = SetError{Type: setInvalidProps, Description: err.Error()}
		case errors.Is(err, outofoffice.ErrFiltersTooLarge), errors.Is(err, outofoffice.ErrTooLarge):
			res.NotUpdated[raw] = SetError{Type: setOverQuota, Description: err.Error()}
		case errors.Is(err, outofoffice.ErrUnsupportedExtension), errors.Is(err, outofoffice.ErrUnsupported):
			res.NotUpdated[raw] = SetError{Type: setForbidden, Description: err.Error()}
		default:
			// The provider could not be reached or said no: the user must see
			// it, and nothing was saved.
			res.NotUpdated[raw] = SetError{Type: setForbidden, Description: "The mail server did not accept the change, so nothing was saved: " + err.Error()}
		}
	}
	newState, mErr := a.serverFiltersState(ctx, userID)
	if mErr != nil {
		return nil, mErr
	}
	res.NewState = newState
	return mustMarshal(res), nil
}
