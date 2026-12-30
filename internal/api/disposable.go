// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/disposable"
	"mailroom/internal/provider"
	"mailroom/internal/store"
)

// DisposableService/get and /set, DisposableAddress/get, /set and /relay, for the
// `urn:mailroom:disposableaddresses` extension (#17, ADR-084).
//
// SESSION ONLY, all five. They sign in elsewhere with the person's key, and can give their
// mail account another address to send from.
//
// The API key goes in and never comes out: no answer, log line or audit row has it. What a
// service answered never does either; its errors are a fixed list (internal/disposable).
//
// No transaction is open while a service takes its time.

// DisposableOpener makes a service that can be called. (*disposable.Connector).Open is one.
type DisposableOpener func(disposable.Settings) (disposable.Service, error)

type disposableAddresses struct {
	sealer disposable.Sealer
	open   DisposableOpener
	calls  testLimit
}

// WithDisposableAddresses turns disposable addresses on. Without it the capability is
// absent.
func WithDisposableAddresses(sealer disposable.Sealer, open DisposableOpener) Option {
	return func(a *API) {
		a.disposable = &disposableAddresses{sealer: sealer, open: open, calls: testLimit{max: disposableCallsPerMinute}}
	}
}

// disposableCallsPerMinute is how often one user can have this server call a service.
const disposableCallsPerMinute = 30

const maxDisposableNote = 100

func disposableCapability() map[string]any {
	return map[string]any{
		"services": []disposable.Kind{disposable.SimpleLogin, disposable.Addy, disposable.Fastmail, disposable.Migadu},
		// Those that can also be the person's own server.
		"selfHosted":   []disposable.Kind{disposable.SimpleLogin, disposable.Addy},
		"maxServices":  store.MaxDisposableServices,
		"maxAddresses": store.MaxDisposableAddresses,
	}
}

// The errors of a service, as SetError types.
func disposableError(err error) *SetError {
	var bad *disposable.ErrSettings
	if errors.As(err, &bad) {
		return &SetError{Type: setInvalidProps, Description: bad.Why, Properties: []string{bad.Property}}
	}
	for _, e := range []struct {
		err error
		typ string
	}{
		{disposable.ErrKey, "serviceKey"}, {disposable.ErrPlan, "servicePlan"}, {disposable.ErrBusy, "serviceBusy"},
		{disposable.ErrRefused, "serviceRefused"}, {disposable.ErrGone, "serviceGone"}, {disposable.ErrReach, "serviceUnreachable"},
	} {
		if errors.Is(err, e.err) {
			return &SetError{Type: e.typ, Description: e.err.Error()}
		}
	}
	return nil
}

func disposableFail(err error) *MethodError {
	slog.Error("disposable address method failed", "err", err)
	return &MethodError{Type: errServerFail, Description: "the disposable address could not be read or saved"}
}

func (a *API) disposableArgs(ctx context.Context, userID ulid.ULID, method string, raw json.RawMessage, into any, account *string) *MethodError {
	if mErr := sessionOnlyGuard(ctx, method); mErr != nil {
		return mErr
	}
	if a.disposable == nil {
		return forbidden("this server has no disposable addresses")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	return resolveAccount(userID, *account)
}

func disposableServiceObject(s store.DisposableService) map[string]any {
	return map[string]any{"id": s.ID.String(), "kind": s.Kind, "url": nullIfEmpty(s.URL), "username": nullIfEmpty(s.Username),
		"mailbox": nullIfEmpty(s.Mailbox), "mailAccountId": s.AccountID.String(), "createdAt": jmapDate(s.CreatedAt)}
}

// writeFrom says how the person writes from an address.
func writeFrom(a store.DisposableAddress, kinds map[ulid.ULID]string) string {
	if a.ServiceID == nil || a.IdentityID != nil {
		return "itself"
	}
	switch disposable.Kind(kinds[*a.ServiceID]) {
	case disposable.SimpleLogin, disposable.Addy:
		return "relay"
	}
	return "no"
}

func disposableAddressObject(a store.DisposableAddress, kinds map[ulid.ULID]string) map[string]any {
	var service any
	if a.ServiceID != nil {
		service = a.ServiceID.String()
	}
	return map[string]any{"id": a.ID.String(), "email": a.Address, "note": a.Note, "enabled": a.Enabled,
		"serviceId": service, "mailAccountId": a.AccountID.String(), "writeFrom": writeFrom(a, kinds), "createdAt": jmapDate(a.CreatedAt)}
}

// disposableGet is the frame of both /get methods.
func (a *API) disposableGet(ctx context.Context, userID ulid.ULID, method string, rawArgs json.RawMessage, read func(*store.UserTx) ([]map[string]any, error)) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string    `json:"accountId"`
		IDs       *[]string `json:"ids"`
	}
	if mErr := a.disposableArgs(ctx, userID, method, rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	list, notFound := []map[string]any{}, []string{}
	mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		all, err := read(tx)
		if err != nil {
			return disposableFail(err)
		}
		if args.IDs == nil {
			list = append(list, all...)
			return nil
		}
		for _, id := range *args.IDs {
			i := slices.IndexFunc(all, func(o map[string]any) bool { return o["id"] == id })
			if i < 0 {
				notFound = append(notFound, id)
				continue
			}
			list = append(list, all[i])
		}
		return nil
	})
	if mErr != nil {
		return nil, mErr
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "state": "0", "list": list, "notFound": notFound}), nil
}

func (a *API) disposableServiceGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.disposableGet(ctx, userID, "DisposableService/get", rawArgs, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ListDisposableServices(ctx)
		var out []map[string]any
		for _, s := range all {
			out = append(out, disposableServiceObject(s))
		}
		return out, err
	})
}

func serviceKinds(ctx context.Context, tx *store.UserTx) (map[ulid.ULID]string, error) {
	all, err := tx.ListDisposableServices(ctx)
	kinds := map[ulid.ULID]string{}
	for _, s := range all {
		kinds[s.ID] = s.Kind
	}
	return kinds, err
}

func (a *API) disposableAddressGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.disposableGet(ctx, userID, "DisposableAddress/get", rawArgs, func(tx *store.UserTx) ([]map[string]any, error) {
		kinds, err := serviceKinds(ctx, tx)
		if err != nil {
			return nil, err
		}
		all, err := tx.ListDisposableAddresses(ctx)
		var out []map[string]any
		for _, d := range all {
			out = append(out, disposableAddressObject(d, kinds))
		}
		return out, err
	})
}

// decodeStrict refuses a property it does not know: a misspelled one must not pass for a
// saved one.
func decodeStrict(raw json.RawMessage, into any) *SetError {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return &SetError{Type: setInvalidProps, Description: err.Error()}
	}
	return nil
}

func badProp(property, why string) *SetError {
	return &SetError{Type: setInvalidProps, Description: why, Properties: []string{property}}
}

// callService counts the call, and makes the service with its key opened.
func (a *API) callService(ctx context.Context, userID ulid.ULID, s store.DisposableService) (disposable.Service, *SetError, error) {
	if serr := a.allowServiceCall(userID); serr != nil {
		return nil, serr, nil
	}
	key, err := a.disposable.sealer.Open(ctx, userID, s.ID, s.KeyCT)
	if err != nil {
		return nil, nil, err
	}
	svc, err := a.disposable.open(disposableSettings(s, key))
	if err != nil {
		if serr := disposableError(err); serr != nil {
			return nil, serr, nil
		}
		return nil, nil, err
	}
	return svc, nil, nil
}

func disposableSettings(s store.DisposableService, key string) disposable.Settings {
	return disposable.Settings{Kind: disposable.Kind(s.Kind), URL: s.URL, User: s.Username, Mailbox: s.Mailbox, Key: key}
}

func (a *API) allowServiceCall(userID ulid.ULID) *SetError {
	if a.disposable.calls.allow(userID, time.Now()) {
		return nil
	}
	return &SetError{Type: "serviceBusy", Description: "too many calls to services in the last minute; try again shortly"}
}

// checkService signs in with what the person typed. A service is saved only after that.
func (a *API) checkService(ctx context.Context, userID ulid.ULID, s store.DisposableService, key string) (*SetError, error) {
	svc, err := a.disposable.open(disposableSettings(s, key))
	if err == nil {
		if serr := a.allowServiceCall(userID); serr != nil {
			return serr, nil
		}
		err = svc.Check(ctx)
	}
	if err == nil {
		return nil, nil
	}
	if errors.Is(err, disposable.ErrGone) { // no such server, or no such mailbox there
		err = disposable.ErrReach
	}
	if serr := disposableError(err); serr != nil {
		return serr, nil
	}
	return nil, err
}

func (a *API) createDisposableService(ctx context.Context, userID ulid.ULID, raw json.RawMessage) (map[string]any, *SetError, error) {
	var in struct {
		Kind       string `json:"kind"`
		URL        string `json:"url"`
		Username   string `json:"username"`
		Key        string `json:"key"`
		IdentityID string `json:"identityId"`
	}
	if serr := decodeStrict(raw, &in); serr != nil {
		return nil, serr, nil
	}
	if len(in.URL) > 500 || len(in.Username) > 320 || len(in.Key) > 2000 {
		return nil, badProp("key", "one of the values is too long"), nil
	}
	s := store.DisposableService{ID: store.NewULID(), Kind: in.Kind, URL: strings.TrimRight(strings.TrimSpace(in.URL), "/"),
		Username: strings.TrimSpace(in.Username), CreatedAt: time.Now()}
	key := strings.TrimSpace(in.Key)
	tooMany := &SetError{Type: setForbidden, Description: "you have connected as many services as there can be; disconnect one first"}
	var serr *SetError
	err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		have, err := tx.ListDisposableServices(ctx)
		if err != nil {
			return err
		}
		if len(have) >= store.MaxDisposableServices {
			serr = tooMany
			return nil
		}
		// The account comes from an identity of the caller's, so it is theirs.
		id, ok, err := ownIdentity(ctx, tx, in.IdentityID)
		if err != nil {
			return err
		}
		if !ok || id.Kind != store.IdentityFixed {
			serr = badProp("identityId", "choose the address its mail goes to")
			return nil
		}
		s.AccountID, s.Mailbox = id.AccountID, id.Address
		return nil
	})
	if serr != nil || err != nil {
		return nil, serr, err
	}
	if serr, err := a.checkService(ctx, userID, s, key); serr != nil || err != nil {
		return nil, serr, err
	}
	if s.KeyCT, err = a.disposable.sealer.Seal(ctx, userID, s.ID, key); err != nil {
		return nil, nil, err
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if err := tx.LockDisposable(ctx); err != nil {
			return err
		}
		have, err := tx.ListDisposableServices(ctx)
		if err != nil {
			return err
		}
		if len(have) >= store.MaxDisposableServices {
			serr = tooMany
			return nil
		}
		if err := tx.CreateDisposableService(ctx, s); err != nil {
			return err
		}
		return tx.AuditDisposable(ctx, "disposable_service.create", "DisposableService", s.ID, map[string]any{"kind": s.Kind, "url": s.URL})
	})
	if serr != nil || err != nil {
		return nil, serr, err
	}
	return disposableServiceObject(s), nil, nil
}

func ownIdentity(ctx context.Context, tx *store.UserTx, id string) (store.Identity, bool, error) {
	iid, err := ulid.Parse(id)
	if err != nil {
		return store.Identity{}, false, nil
	}
	got, err := tx.GetIdentities(ctx, []ulid.ULID{iid})
	if err != nil || len(got) != 1 || !got[0].Enabled {
		return store.Identity{}, false, err
	}
	return got[0], true, nil
}

// readService reads one of the caller's services. No lock outlives it.
func (a *API) readService(ctx context.Context, userID ulid.ULID, id string) (s store.DisposableService, found bool, err error) {
	sid, perr := ulid.Parse(id)
	if perr != nil {
		return s, false, nil
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		s, found, err = tx.LockDisposableService(ctx, sid)
		return err
	})
	return s, found, err
}

func (a *API) updateDisposableService(ctx context.Context, userID ulid.ULID, id string, raw json.RawMessage) (*SetError, error) {
	var in struct {
		Username *string `json:"username"`
		Key      string  `json:"key"`
	}
	if serr := decodeStrict(raw, &in); serr != nil {
		return serr, nil
	}
	if len(in.Key) > 2000 || (in.Username != nil && len(*in.Username) > 320) {
		return badProp("key", "one of the values is too long"), nil
	}
	s, found, err := a.readService(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return &SetError{Type: setNotFound}, nil
	}
	if in.Username != nil {
		s.Username = strings.TrimSpace(*in.Username)
	}
	key := strings.TrimSpace(in.Key)
	if serr, err := a.checkService(ctx, userID, s, key); serr != nil || err != nil {
		return serr, err
	}
	ct, err := a.disposable.sealer.Seal(ctx, userID, s.ID, key)
	if err != nil {
		return nil, err
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if found, err = tx.UpdateDisposableServiceKey(ctx, s.ID, s.Username, ct); err != nil || !found {
			return err
		}
		return tx.AuditDisposable(ctx, "disposable_service.new_key", "DisposableService", s.ID, map[string]any{"kind": s.Kind, "url": s.URL})
	})
	if err == nil && !found {
		return &SetError{Type: setNotFound}, nil
	}
	return nil, err
}

// disposableSet is the frame of both /set methods. Each object is on its own: a service that
// made an address has made it, whatever happens to the next one.
func (a *API) disposableSet(ctx context.Context, userID ulid.ULID, method string, rawArgs json.RawMessage,
	create func(json.RawMessage) (map[string]any, *SetError, error), update func(string, json.RawMessage) (*SetError, error),
	destroy func(string) (*SetError, error)) (json.RawMessage, *MethodError) {
	var args emailSetArgs
	if mErr := a.disposableArgs(ctx, userID, method, rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	res := newSetResult(userID)
	res.OldState, res.NewState = "0", "0"
	failed := func(err error) *SetError {
		return &SetError{Type: errServerFail, Description: disposableFail(err).Description}
	}
	for cid, raw := range args.Create {
		obj, serr, err := create(raw)
		if err != nil {
			serr = failed(err)
		}
		if serr != nil {
			res.NotCreated[cid] = *serr
			continue
		}
		res.Created[cid] = obj
	}
	for id, raw := range args.Update {
		serr, err := update(id, raw)
		if err != nil {
			serr = failed(err)
		}
		if serr != nil {
			res.NotUpdated[id] = *serr
			continue
		}
		res.Updated[id] = nil
	}
	for _, id := range args.Destroy {
		serr, err := destroy(id)
		if err != nil {
			serr = failed(err)
		}
		if serr != nil {
			res.NotDestroyed[id] = *serr
			continue
		}
		res.Destroyed = append(res.Destroyed, id)
	}
	return mustMarshal(res), nil
}

func (a *API) disposableServiceSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.disposableSet(ctx, userID, "DisposableService/set", rawArgs,
		func(raw json.RawMessage) (map[string]any, *SetError, error) {
			return a.createDisposableService(ctx, userID, raw)
		},
		func(id string, raw json.RawMessage) (*SetError, error) {
			return a.updateDisposableService(ctx, userID, id, raw)
		},
		func(id string) (*SetError, error) {
			sid, err := ulid.Parse(id)
			if err != nil {
				return &SetError{Type: setNotFound}, nil
			}
			var serr *SetError
			err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
				s, found, err := tx.LockDisposableService(ctx, sid)
				if err != nil {
					return err
				}
				if !found {
					serr = &SetError{Type: setNotFound}
					return nil
				}
				if _, err := tx.DeleteDisposableService(ctx, sid); err != nil {
					return err
				}
				return tx.AuditDisposable(ctx, "disposable_service.delete", "DisposableService", sid, map[string]any{"kind": s.Kind, "url": s.URL})
			})
			return serr, err
		})
}

func cleanNote(note string) (string, *SetError) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxDisposableNote || safeText(note, 4*maxDisposableNote) != note {
		return "", badProp("note", "a note has at most 100 ordinary characters")
	}
	return note, nil
}

// ownDisposable makes an address of the person's own domain: any name at a domain they may
// send from, or their address with + and a name. ResolveSendIdentity has to agree, like for
// every address mail is sent from.
func ownDisposable(ctx context.Context, tx *store.UserTx, id store.Identity, local string) (string, *SetError, error) {
	address := local + "@" + id.Domain
	if id.Kind == store.IdentityFixed {
		name, domain, _ := strings.Cut(id.Address, "@")
		if strings.Contains(name, "+") {
			return "", badProp("identityId", "this address already has a + in it; choose another"), nil
		}
		address = name + "+" + local + "@" + domain
	}
	si, err := tx.ResolveSendIdentity(ctx, address)
	if errors.Is(err, store.ErrFromNotVerified) || (err == nil && si.AccountID != id.AccountID) {
		return "", badProp("identityId", "you can't send from addresses like this one"), nil
	}
	return address, nil, err
}

func (a *API) createDisposableAddress(ctx context.Context, userID ulid.ULID, raw json.RawMessage) (map[string]any, *SetError, error) {
	var in struct {
		ServiceID  *string `json:"serviceId"`
		IdentityID *string `json:"identityId"`
		Note       string  `json:"note"`
	}
	if serr := decodeStrict(raw, &in); serr != nil {
		return nil, serr, nil
	}
	note, serr := cleanNote(in.Note)
	if serr != nil {
		return nil, serr, nil
	}
	if (in.ServiceID == nil) == (in.IdentityID == nil) {
		return nil, badProp("serviceId", "give serviceId for an address from a service, or identityId for one of your own domain"), nil
	}
	local, err := disposable.NewLocalPart(note)
	if err != nil {
		return nil, nil, err
	}
	d := store.DisposableAddress{ID: store.NewULID(), Note: note, Enabled: true, CreatedAt: time.Now()}
	kinds := map[ulid.ULID]string{}

	// save is the last step of both ways.
	save := func(tx *store.UserTx, sendAs bool) (*SetError, error) {
		if err := tx.LockDisposable(ctx); err != nil {
			return nil, err
		}
		have, err := tx.ListDisposableAddresses(ctx)
		if err != nil {
			return nil, err
		}
		if len(have) >= store.MaxDisposableAddresses {
			return &SetError{Type: setForbidden, Description: "you have as many disposable addresses as there can be; delete one first"}, nil
		}
		if slices.ContainsFunc(have, func(o store.DisposableAddress) bool { return o.Address == d.Address }) {
			return &SetError{Type: "serviceRefused", Description: "the service gave an address you already have"}, nil
		}
		if d, err = tx.CreateDisposableAddress(ctx, d, sendAs); err != nil {
			return nil, err
		}
		return nil, tx.AuditDisposable(ctx, "disposable_address.create", "DisposableAddress", d.ID, map[string]any{"address": d.Address, "identity": sendAs})
	}

	if in.IdentityID != nil {
		err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			id, ok, err := ownIdentity(ctx, tx, *in.IdentityID)
			if err != nil {
				return err
			}
			if !ok {
				serr = badProp("identityId", "there is no such address")
				return nil
			}
			d.AccountID = id.AccountID
			if d.Address, serr, err = ownDisposable(ctx, tx, id, local); serr != nil || err != nil {
				return err
			}
			serr, err = save(tx, false)
			return err
		})
		if serr != nil || err != nil {
			return nil, serr, err
		}
		return disposableAddressObject(d, kinds), nil, nil
	}

	s, found, err := a.readService(ctx, userID, *in.ServiceID)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, badProp("serviceId", "there is no such service"), nil
	}
	svc, serr, err := a.callService(ctx, userID, s)
	if serr != nil || err != nil {
		return nil, serr, err
	}
	made, err := svc.Create(ctx, disposable.Request{Note: note, LocalPart: local})
	if err != nil {
		if serr := disposableError(err); serr != nil {
			return nil, serr, nil
		}
		return nil, nil, err
	}
	d.ServiceID, d.Ref, d.Address, d.AccountID = &s.ID, made.ID, made.Email, s.AccountID
	kinds[s.ID] = s.Kind
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if _, found, err := tx.LockDisposableService(ctx, s.ID); err != nil || !found {
			serr = &SetError{Type: setNotFound}
			return err
		}
		grants, err := grantsSending(ctx, tx, s)
		if err != nil {
			return err
		}
		serr, err = save(tx, made.CanSend && grants)
		return err
	})
	if serr != nil || err != nil {
		// Nobody would know about it any more.
		if derr := svc.Delete(context.WithoutCancel(ctx), made); derr != nil {
			slog.WarnContext(ctx, "a disposable address was made and could not be saved or deleted again", "service", s.Kind)
		}
		return nil, serr, err
	}
	return disposableAddressObject(d, kinds), nil, nil
}

// grantsSending says whether a service is believed when it says that the account may send as
// an address (ADR-084 section 4). Its host must be fixed, because whoever chooses the host
// chooses the answer. And the account must send through the same provider: then the one who
// says yes is also the one who refuses mail that is not allowed.
func grantsSending(ctx context.Context, tx *store.UserTx, s store.DisposableService) (bool, error) {
	kind := disposable.Kind(s.Kind)
	if s.URL != "" || (kind != disposable.Fastmail && kind != disposable.Migadu) {
		return false, nil
	}
	account, err := tx.GetAccount(ctx, s.AccountID)
	if err != nil {
		return false, err
	}
	// The kinds have the names of the provider profiles.
	preset, known := provider.Lookup(s.Kind)
	return known && slices.Contains(preset.SMTPHosts, strings.ToLower(account.SMTPHost)), nil
}

// readDisposable reads one of the caller's addresses and its service, which is nil for one
// of their own domain.
func (a *API) readDisposable(ctx context.Context, userID ulid.ULID, id string) (d store.DisposableAddress, s *store.DisposableService, found bool, err error) {
	did, perr := ulid.Parse(id)
	if perr != nil {
		return d, nil, false, nil
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if d, found, err = tx.LockDisposableAddress(ctx, did); err != nil || !found || d.ServiceID == nil {
			return err
		}
		got, ok, err := tx.LockDisposableService(ctx, *d.ServiceID)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("api: a disposable address without its service")
		}
		s = &got
		return nil
	})
	return d, s, found, err
}

func atService(d store.DisposableAddress) disposable.Address {
	return disposable.Address{ID: d.Ref, Email: d.Address, CanSend: d.IdentityID != nil}
}

func (a *API) updateDisposableAddress(ctx context.Context, userID ulid.ULID, id string, raw json.RawMessage) (*SetError, error) {
	var in struct {
		Note    *string `json:"note"`
		Enabled *bool   `json:"enabled"`
	}
	if serr := decodeStrict(raw, &in); serr != nil {
		return serr, nil
	}
	d, s, found, err := a.readDisposable(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return &SetError{Type: setNotFound}, nil
	}
	if in.Note != nil {
		note, serr := cleanNote(*in.Note)
		if serr != nil {
			return serr, nil
		}
		d.Note = note
	}
	if in.Enabled != nil && *in.Enabled != d.Enabled {
		d.Enabled = *in.Enabled
		if s != nil {
			svc, serr, err := a.callService(ctx, userID, *s)
			if serr != nil || err != nil {
				return serr, err
			}
			if err := svc.SetEnabled(ctx, atService(d), d.Enabled); err != nil {
				return disposableError(err), notKnown(err)
			}
		}
	}
	err = a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if found, err = tx.UpdateDisposableAddress(ctx, d.ID, d.Note, d.Enabled); err != nil || !found || in.Enabled == nil {
			return err
		}
		return tx.AuditDisposable(ctx, "disposable_address.update", "DisposableAddress", d.ID, map[string]any{"address": d.Address, "enabled": d.Enabled})
	})
	if err == nil && !found {
		return &SetError{Type: setNotFound}, nil
	}
	return nil, err
}

// notKnown is err when it is none of a service's errors.
func notKnown(err error) error {
	if disposableError(err) != nil {
		return nil
	}
	return err
}

func (a *API) destroyDisposableAddress(ctx context.Context, userID ulid.ULID, id string) (*SetError, error) {
	d, s, found, err := a.readDisposable(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return &SetError{Type: setNotFound}, nil
	}
	if s != nil {
		svc, serr, err := a.callService(ctx, userID, *s)
		if serr != nil || err != nil {
			return serr, err
		}
		if err := svc.Delete(ctx, atService(d)); err != nil {
			return disposableError(err), notKnown(err)
		}
	}
	return nil, a.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		if _, err := tx.DeleteDisposableAddress(ctx, d); err != nil {
			return err
		}
		return tx.AuditDisposable(ctx, "disposable_address.delete", "DisposableAddress", d.ID, map[string]any{"address": d.Address})
	})
}

func (a *API) disposableAddressSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	return a.disposableSet(ctx, userID, "DisposableAddress/set", rawArgs,
		func(raw json.RawMessage) (map[string]any, *SetError, error) {
			return a.createDisposableAddress(ctx, userID, raw)
		},
		func(id string, raw json.RawMessage) (*SetError, error) {
			return a.updateDisposableAddress(ctx, userID, id, raw)
		},
		func(id string) (*SetError, error) { return a.destroyDisposableAddress(ctx, userID, id) })
}

// disposableAddressRelay is DisposableAddress/relay: the address to write to, so that the
// recipient gets the message from the disposable address.
func (a *API) disposableAddressRelay(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var args struct {
		AccountID string `json:"accountId"`
		ID        string `json:"id"`
		Recipient string `json:"recipient"`
	}
	if mErr := a.disposableArgs(ctx, userID, "DisposableAddress/relay", rawArgs, &args, &args.AccountID); mErr != nil {
		return nil, mErr
	}
	recipient := disposable.PlainAddress(args.Recipient)
	if recipient == "" {
		return nil, &MethodError{Type: errInvalidArguments, Description: "recipient must be one email address"}
	}
	d, s, found, err := a.readDisposable(ctx, userID, args.ID)
	if err != nil {
		return nil, disposableFail(err)
	}
	if !found {
		return nil, &MethodError{Type: errInvalidArguments, Description: "there is no such address"}
	}
	if s == nil {
		return nil, forbidden(disposable.ErrNoRelay.Error())
	}
	svc, serr, err := a.callService(ctx, userID, *s)
	if err != nil {
		return nil, disposableFail(err)
	}
	var to string
	if serr == nil {
		if to, err = svc.Relay(ctx, atService(d), recipient); err != nil {
			if errors.Is(err, disposable.ErrNoRelay) {
				return nil, forbidden(err.Error())
			}
			if serr = disposableError(err); serr == nil {
				return nil, disposableFail(err)
			}
		}
	}
	if serr != nil {
		return nil, &MethodError{Type: serr.Type, Description: serr.Description}
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "id": args.ID, "recipient": recipient, "address": to}), nil
}
