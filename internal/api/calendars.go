// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/calendar"
	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// THE PERSON'S OWN CALENDARS (#15, ADR-085): a CalendarAccount is a server they sign in to or a
// link they subscribed to, a Calendar one calendar there, and a CalendarEvent something that
// happens in it. What address_book.go says of the password holds here, and a subscription link
// is a password.

// CalendarConnector signs in to calendar servers, reads links and opens what is stored
// (internal/calendar).
type CalendarConnector interface {
	Discover(ctx context.Context, server, username, password string, allowedHosts []string) (carddav.Discovery, error)
	Try(ctx context.Context, link string) (name string, err error)
	SealSecret(ctx context.Context, user, account ulid.ULID, secret string) ([]byte, error)
	OpenSecret(ctx context.Context, user ulid.ULID, a store.CalendarAccount) (string, error)
	Window(ctx context.Context, tx *store.UserTx, user ulid.ULID, calendars []ulid.ULID, from, to time.Time, reader *time.Location) (calendar.Window, error)
	ReadEvent(ctx context.Context, tx *store.UserTx, user, object ulid.ULID, original *time.Time, reader *time.Location) (calendar.Details, error)
	AddEvent(ctx context.Context, st *store.Store, user, calendar ulid.ULID, key string, d calendar.Draft) (ulid.ULID, error)
	ChangeEvent(ctx context.Context, st *store.Store, user, object ulid.ULID, version string, p calendar.Patch, reader *time.Location) error
	RemoveEvent(ctx context.Context, st *store.Store, user, object ulid.ULID) error
	AddInvite(ctx context.Context, st *store.Store, user, calendar ulid.ULID, in calendar.Invited) (id ulid.ULID, outcome string, err error)
}

// WithCalendars enables calendars. Without it the server does not have the capability.
func WithCalendars(c CalendarConnector) Option { return func(a *API) { a.calendars = c } }

func calendarsCapability() map[string]any {
	return map[string]any{"maxAccounts": store.MaxCalendarAccounts, "maxSyncedCalendars": store.MaxSyncedCalendars,
		"maxDays": int(calendar.MaxWindow / (24 * time.Hour))}
}

func calendarAccountObject(a store.CalendarAccount) map[string]any {
	state := a.State
	switch state {
	case store.CalendarAccountNeedsPassword:
		state = "needsPassword"
	case store.CalendarAccountNeedsHost:
		state = "needsHost"
	}
	kind := "server"
	if a.Kind == store.CalendarLink {
		kind = "link"
	}
	return map[string]any{"id": a.ID.String(), "kind": kind, "name": a.Name, "serverUrl": a.ServerURL, "username": a.Username,
		"allowedHosts": a.AllowedHosts, "state": state, "stateDetail": a.StateDetail, "checkedAt": timeOrNull(a.CheckedAt)}
}

func calendarObject(c store.Calendar) map[string]any {
	return map[string]any{"id": c.ID.String(), "calendarAccountId": c.AccountID.String(), "name": c.Name, "color": nullIfEmpty(c.Color),
		"syncEnabled": c.SyncEnabled, "isShown": c.Shown, "isReadOnly": c.ReadOnly, "state": c.State, "stateDetail": c.StateDetail,
		"unreadableEvents": c.Unreadable, "lastSyncedAt": timeOrNull(c.LastSyncedAt)}
}

// calendarsOn refuses on a server without calendars.
func (a *API) calendarsOn() *MethodError {
	if a.calendars == nil {
		return forbidden("this server has no calendars")
	}
	return nil
}

func (a *API) calendarAccountGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	return a.addressBooksGet(ctx, userID, rawArgs, store.ObjectCalendarAccount, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ListCalendarAccounts(ctx)
		return mapObjects(all, calendarAccountObject), err
	})
}

func (a *API) calendarGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	return a.addressBooksGet(ctx, userID, rawArgs, store.ObjectCalendar, func(tx *store.UserTx) ([]map[string]any, error) {
		all, err := tx.ListCalendars(ctx)
		return mapObjects(all, calendarObject), err
	})
}

func (a *API) calendarAccountChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	return a.handleChanges(ctx, userID, rawArgs, store.ObjectCalendarAccount)
}

func (a *API) calendarChanges(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	return a.handleChanges(ctx, userID, rawArgs, store.ObjectCalendar)
}

// calendarReady is one create or update after its sign-in, ready to store.
type calendarReady struct {
	err       *SetError
	account   store.CalendarAccount
	name      *string
	fallback  string
	connected bool
	calendars []store.FoundCalendar
}

func refuseCalendar(e SetError) calendarReady { return calendarReady{err: &e} }

// prepareCalendarCreate signs in, or reads the link. Nothing is stored unless that worked.
func (a *API) prepareCalendarCreate(ctx context.Context, userID ulid.ULID, raw json.RawMessage) calendarReady {
	w, serr := decodeAddressBookWrite(raw, "name", "serverUrl", "username", "password", "allowedHosts", "link")
	if serr != nil {
		return calendarReady{err: serr}
	}
	acct := store.CalendarAccount{ID: store.NewULID(), Kind: store.CalendarServer, AllowedHosts: w.AllowedHosts}
	if w.Name != nil {
		acct.Name = *w.Name
	}
	if w.Link != nil {
		for p, given := range map[string]bool{"serverUrl": w.ServerURL != nil, "username": w.Username != nil,
			"password": w.Password != nil, "allowedHosts": w.AllowedHosts != nil} {
			if given {
				return refuseCalendar(invalidProp(p, p+" does not go with link"))
			}
		}
		acct.Kind = store.CalendarLink
		return a.subscribeToCalendar(ctx, userID, acct, *w.Link)
	}
	for p, missing := range map[string]bool{"serverUrl": w.ServerURL == nil, "username": w.Username == nil, "password": w.Password == nil} {
		if missing {
			return refuseCalendar(invalidProp(p, p+" is required"))
		}
	}
	server, err := carddav.ParseServer(*w.ServerURL)
	if err != nil {
		return refuseCalendar(invalidProp("serverUrl", "that is not a server address: use a host name or an https:// address"))
	}
	acct.ServerURL, acct.Username = server.String(), *w.Username
	return a.signInToCalendars(ctx, userID, acct, *w.Password)
}

// prepareCalendarUpdate signs in again when the password, the agreed hosts or the link change.
func (a *API) prepareCalendarUpdate(ctx context.Context, userID ulid.ULID, id string, raw json.RawMessage) calendarReady {
	w, serr := decodeAddressBookWrite(raw, "name", "password", "allowedHosts", "link")
	if serr != nil {
		return calendarReady{err: serr}
	}
	aid, err := ulid.Parse(id)
	if err != nil {
		return refuseCalendar(SetError{Type: setNotFound})
	}
	var acct store.CalendarAccount
	var found bool
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		acct, found, err = tx.GetCalendarAccount(ctx, aid)
		return err
	}); err != nil {
		return refuseCalendar(SetError{Type: errServerFail, Description: "the account could not be read"})
	}
	if !found {
		return refuseCalendar(SetError{Type: setNotFound})
	}
	link := acct.Kind == store.CalendarLink
	switch {
	case link && w.Password != nil:
		return refuseCalendar(invalidProp("password", "this calendar comes from a link"))
	case link && w.AllowedHosts != nil:
		return refuseCalendar(invalidProp("allowedHosts", "this calendar comes from a link"))
	case !link && w.Link != nil:
		return refuseCalendar(invalidProp("link", "this account signs in with a password"))
	case w.Link != nil:
		r := a.subscribeToCalendar(ctx, userID, acct, *w.Link)
		r.name = w.Name
		return r
	case w.Password == nil && w.AllowedHosts == nil:
		return calendarReady{account: acct, name: w.Name}
	}
	password := ""
	if w.Password != nil {
		password = *w.Password
	} else {
		// The stored password goes to one more host only when the account is waiting for exactly
		// that answer.
		for _, h := range w.AllowedHosts {
			asked := acct.State == store.CalendarAccountNeedsHost && acct.StateDetail == h
			if !asked && !slices.Contains(acct.AllowedHosts, h) {
				return refuseCalendar(invalidProp("password", "enter the password to sign in to another host"))
			}
		}
		if password, err = a.calendars.OpenSecret(ctx, userID, acct); err != nil {
			slog.ErrorContext(ctx, "calendar: stored password could not be opened", "calendar_account_id", id, "error", err)
			return refuseCalendar(invalidProp("password", "enter the password again"))
		}
	}
	if w.AllowedHosts != nil {
		acct.AllowedHosts = w.AllowedHosts
	}
	r := a.signInToCalendars(ctx, userID, acct, password)
	r.name = w.Name
	return r
}

func (a *API) signInToCalendars(ctx context.Context, userID ulid.ULID, acct store.CalendarAccount, password string) calendarReady {
	d, err := a.calendars.Discover(ctx, acct.ServerURL, acct.Username, password, acct.AllowedHosts)
	if err != nil {
		return refuseCalendar(calendarSignInError(ctx, err))
	}
	acct.HomeURL = d.Home
	r := calendarReady{fallback: serverName(acct.ServerURL), connected: true}
	for _, b := range d.Books {
		r.calendars = append(r.calendars, store.FoundCalendar{Href: b.URL, Name: b.Name, Color: b.Color, ReadOnly: b.ReadOnly})
	}
	return a.sealCalendar(ctx, userID, r, acct, password)
}

func (a *API) subscribeToCalendar(ctx context.Context, userID ulid.ULID, acct store.CalendarAccount, link string) calendarReady {
	u, err := carddav.ParseLink(link)
	if err != nil || !utf8.ValidString(link) || hasControl(link) {
		return refuseCalendar(invalidProp("link", "that is not a subscription link: it begins with https:// or webcal://"))
	}
	// The same calendar twice shows everything twice. Links are sealed, so they are compared here.
	var all []store.CalendarAccount
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		all, err = tx.ListCalendarAccounts(ctx)
		return err
	}); err != nil {
		return refuseCalendar(SetError{Type: errServerFail, Description: "the calendars could not be read"})
	}
	for _, b := range all {
		if b.Kind != store.CalendarLink || b.ID == acct.ID {
			continue
		}
		if had, err := a.calendars.OpenSecret(ctx, userID, b); err == nil && had == u.String() {
			return refuseCalendar(SetError{Type: setAlreadyExists, Description: "you already have that calendar", ExistingID: b.ID.String()})
		}
	}
	name, err := a.calendars.Try(ctx, u.String())
	if err != nil {
		return refuseCalendar(calendarSignInError(ctx, err))
	}
	host := carddav.LinkHost(u)
	acct.ServerURL = "https://" + host
	r := calendarReady{fallback: host, connected: true, calendars: []store.FoundCalendar{{Name: name, ReadOnly: true}}}
	if name != "" {
		r.fallback = name
	}
	return a.sealCalendar(ctx, userID, r, acct, u.String())
}

func (a *API) sealCalendar(ctx context.Context, userID ulid.ULID, r calendarReady, acct store.CalendarAccount, secret string) calendarReady {
	ct, err := a.calendars.SealSecret(ctx, userID, acct.ID, secret)
	if err != nil {
		slog.ErrorContext(ctx, "calendar: secret could not be sealed", "error", err)
		return refuseCalendar(SetError{Type: errServerFail, Description: "the account could not be stored"})
	}
	acct.SecretCT = ct
	r.account = acct
	return r
}

// calendarSignInError is addressBookSignInError, in the words for a calendar.
func calendarSignInError(ctx context.Context, err error) SetError {
	e := SetError{Type: setValidationFailed}
	switch {
	case errors.Is(err, carddav.ErrNotFound):
		e.Reason, e.Description = "notFound", "no calendars were found at that address"
	case errors.Is(err, carddav.ErrLinkRefused):
		e.Reason, e.Description = "link", "the server does not know that link"
	case errors.Is(err, calendar.ErrNotACalendar):
		e.Reason, e.Description = "notACalendar", "the link does not lead to a calendar"
	case errors.Is(err, carddav.ErrFeedTooLarge), errors.Is(err, calendar.ErrTooManyEvents):
		e.Reason, e.Description = "tooLarge", "the calendar is larger than Mailroom can keep"
	default:
		return addressBookSignInError(ctx, err)
	}
	return e
}

func (a *API) calendarAccountSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	// The sign-ins happen before the transaction, which must not wait on them.
	creates, updates := map[string]calendarReady{}, map[string]calendarReady{}
	prepare := func(args emailSetArgs) *MethodError {
		if len(args.Create)+len(args.Update) > store.MaxCalendarAccounts {
			return &MethodError{Type: errRequestTooLarge, Description: "too many accounts in one call"}
		}
		sctx, cancel := context.WithTimeout(ctx, addressBookSignInTimeout)
		defer cancel()
		for cid, raw := range args.Create {
			creates[cid] = a.prepareCalendarCreate(sctx, userID, raw)
		}
		for id, raw := range args.Update {
			updates[id] = a.prepareCalendarUpdate(sctx, userID, id, raw)
		}
		return nil
	}
	return a.addressBooksSet(ctx, userID, rawArgs, store.ObjectCalendarAccount, prepare, func(tx *store.UserTx, args emailSetArgs, res *setResult) error {
		for cid := range args.Create {
			r := creates[cid]
			if r.err == nil {
				var err error
				if r.err, err = calendarStoreError(tx.CreateCalendarAccount(ctx, r.account, r.fallback, r.calendars)); err != nil {
					return err
				}
			}
			if r.err != nil {
				res.NotCreated[cid] = *r.err
				continue
			}
			acct, _, err := tx.GetCalendarAccount(ctx, r.account.ID)
			if err != nil {
				return err
			}
			res.Created[cid] = calendarAccountObject(acct)
		}
		for id := range args.Update {
			r, found := updates[id], true
			var err error
			if r.err == nil && r.name != nil {
				found, err = tx.RenameCalendarAccount(ctx, r.account.ID, *r.name)
				if r.err, err = calendarStoreError(err); err != nil {
					return err
				}
			}
			if r.err == nil && found && r.connected {
				if found, err = tx.ReconnectCalendarAccount(ctx, r.account, r.calendars); err != nil {
					return err
				}
			}
			switch {
			case r.err != nil:
				res.NotUpdated[id] = *r.err
			case !found:
				res.NotUpdated[id] = SetError{Type: setNotFound}
			default:
				res.Updated[id] = nil
			}
		}
		for _, id := range args.Destroy {
			found := false
			if aid, err := ulid.Parse(id); err == nil {
				if found, err = tx.DeleteCalendarAccount(ctx, aid); err != nil {
					return err
				}
			}
			if !found {
				res.NotDestroyed[id] = SetError{Type: setNotFound}
				continue
			}
			res.Destroyed = append(res.Destroyed, id)
		}
		return nil
	})
}

// calendarStoreError separates what the person can act on from a failure.
func calendarStoreError(err error) (*SetError, error) {
	var exists *store.CalendarAccountExistsError
	switch {
	case errors.As(err, &exists):
		return &SetError{Type: setAlreadyExists, Description: "you are already connected to that server with this user name",
			ExistingID: exists.ID.String()}, nil
	case errors.Is(err, store.ErrCalendarAccountName):
		e := invalidProp("name", "another calendar account has that name")
		return &e, nil
	case errors.Is(err, store.ErrCalendarLimit):
		return &SetError{Type: setOverQuota, Description: strings.TrimPrefix(err.Error(), "store: ")}, nil
	}
	return nil, err
}

// calendarSet says which calendars Mailroom keeps a copy of, and which are shown. Which ones
// exist is the server's to say.
func (a *API) calendarSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	return a.addressBooksSet(ctx, userID, rawArgs, store.ObjectCalendar, nil, func(tx *store.UserTx, args emailSetArgs, res *setResult) error {
		no := SetError{Type: setForbidden, Description: "calendars are made and removed on their own server"}
		for cid := range args.Create {
			res.NotCreated[cid] = no
		}
		for _, id := range args.Destroy {
			res.NotDestroyed[id] = no
		}
		for id, raw := range args.Update {
			var patch map[string]*bool
			if err := json.Unmarshal(raw, &patch); err != nil {
				res.NotUpdated[id] = SetError{Type: setInvalidPatch, Description: "expected syncEnabled and isShown, each true or false"}
				continue
			}
			bad := ""
			for p, v := range patch {
				if v == nil || p != "syncEnabled" && p != "isShown" {
					bad = p
				}
			}
			if bad != "" {
				res.NotUpdated[id] = invalidProp(bad, "only syncEnabled and isShown can be set, each to true or false")
				continue
			}
			found := false
			if cid, err := ulid.Parse(id); err == nil {
				var serr *SetError
				found, err = tx.UpdateCalendar(ctx, cid, store.CalendarPatch{SyncEnabled: patch["syncEnabled"], Shown: patch["isShown"]})
				if serr, err = calendarStoreError(err); err != nil {
					return err
				}
				if serr != nil {
					res.NotUpdated[id] = *serr
					continue
				}
			}
			if !found {
				res.NotUpdated[id] = SetError{Type: setNotFound}
				continue
			}
			res.Updated[id] = nil
		}
		return nil
	})
}

// calendarEventBetween is what happens in a stretch of time. It has no /changes of its own: when
// a Calendar changes, a client asks again.
func (a *API) calendarEventBetween(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID   string    `json:"accountId"`
		After       time.Time `json:"after"`
		Before      time.Time `json:"before"`
		TimeZone    string    `json:"timeZone"`
		CalendarIDs *[]string `json:"calendarIds"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if args.After.IsZero() || !args.After.Before(args.Before) || args.Before.Sub(args.After) > calendar.MaxWindow {
		return nil, &MethodError{Type: errInvalidArguments, Description: "after and before are needed, at most 100 days apart"}
	}
	reader, mErr := eventZone(args.TimeZone)
	if mErr != nil {
		return nil, mErr
	}
	var calendars []ulid.ULID
	if args.CalendarIDs != nil {
		calendars = []ulid.ULID{}
		if len(*args.CalendarIDs) > 500 {
			return nil, &MethodError{Type: errRequestTooLarge, Description: "too many calendars"}
		}
		for _, id := range *args.CalendarIDs {
			if c, err := ulid.Parse(id); err == nil { // one that is gone has nothing in it
				calendars = append(calendars, c)
			}
		}
	}
	var state int64
	var win calendar.Window
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		if state, err = tx.ChangeState(ctx, store.ObjectCalendar); err != nil {
			return err
		}
		win, err = a.calendars.Window(ctx, tx, userID, calendars, args.After, args.Before, reader)
		return err
	}); err != nil {
		slog.ErrorContext(ctx, "calendar: window could not be read", "error", err)
		return nil, &MethodError{Type: errServerFail, Description: "the calendars could not be read"}
	}
	incomplete := make([]string, len(win.Incomplete))
	for i, c := range win.Incomplete {
		incomplete[i] = c.String()
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "calendarState": encodeState(state),
		"list": mapObjects(win.Events, calendarEventObject), "incompleteCalendarIds": incomplete}), nil
}

// calendarEventObject: a day is a date, and a time an instant. Their end is the first moment
// after it.
func calendarEventObject(e calendar.Event) map[string]any {
	format := func(t time.Time) string {
		if e.AllDay {
			return t.Format(time.DateOnly)
		}
		return t.UTC().Format(time.RFC3339)
	}
	id := e.Object.String()
	if e.Recurring {
		id += "." + format(e.Original)
	}
	return map[string]any{"id": id, "calendarId": e.Calendar.String(), "uid": e.UID, "title": e.Summary, "location": e.Location,
		"start": format(e.Start), "end": format(e.End), "isAllDay": e.AllDay, "isRecurring": e.Recurring, "isFree": e.Free}
}
