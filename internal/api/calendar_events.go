// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/calendar"
	"mailroom/internal/carddav"
	"mailroom/internal/ical"
	"mailroom/internal/mime"
	"mailroom/internal/ml"
	"mailroom/internal/store"
)

// READING ONE EVENT AND CHANGING IT (ADR-085 sections 7 and 8). A write goes to the person's
// calendar server while they wait, so it is outside of every transaction, and a call holds few.

const (
	maxEventsGet = 50
	maxEventsSet = 10
	maxEventKey  = 100
	// errCannotAdd is errCannotReply for putting an invitation into a calendar.
	errCannotAdd = "cannotAdd"
)

// splitEventID takes a CalendarEvent id apart: the object, and for an event that repeats the day.
func splitEventID(id string) (object ulid.ULID, original *time.Time, ok bool) {
	head, day, several := strings.Cut(id, ".")
	object, err := ulid.ParseStrict(head)
	if err != nil {
		return object, nil, false
	}
	if several {
		t, _, err := eventTime(day)
		if err != nil {
			return object, nil, false
		}
		original = &t
	}
	return object, original, true
}

func eventTime(s string) (t time.Time, isDay bool, err error) {
	if len(s) == len(time.DateOnly) {
		t, err = time.Parse(time.DateOnly, s)
		return t, true, err
	}
	t, err = time.Parse(time.RFC3339, s)
	return t.UTC(), false, err
}

func eventZone(name string) (*time.Location, *MethodError) {
	reader, err := time.LoadLocation(name)
	if err != nil || name == "Local" || len(name) > 100 {
		return nil, &MethodError{Type: errInvalidArguments, Description: "timeZone is a name such as Europe/Berlin"}
	}
	return reader, nil
}

func calendarEventDetails(d calendar.Details) map[string]any {
	o := calendarEventObject(d.Event)
	person := func(g calendar.Guest) map[string]any {
		return map[string]any{"name": nullIfEmpty(g.Name), "email": g.Email, "partstat": nullIfEmpty(g.Answer)}
	}
	o["organizer"] = nil
	if d.Organizer != nil {
		o["organizer"] = map[string]any{"name": nullIfEmpty(d.Organizer.Name), "email": d.Organizer.Email}
	}
	o["notes"], o["guests"], o["guestsOmitted"] = d.Notes, mapObjects(d.Guests, person), d.MoreGuests
	o["version"], o["cannotChangeReason"], o["cannotDeleteReason"] = d.Version, nullIfEmpty(d.NoChange), nullIfEmpty(d.NoDelete)
	return o
}

func (a *API) calendarEventGet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID string   `json:"accountId"`
		IDs       []string `json:"ids"`
		TimeZone  string   `json:"timeZone"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if args.IDs == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "ids is required; CalendarEvent/between lists events"}
	}
	if len(args.IDs) > maxEventsGet {
		return nil, &MethodError{Type: errRequestTooLarge, Description: "too many events in one call"}
	}
	reader, mErr := eventZone(args.TimeZone)
	if mErr != nil {
		return nil, mErr
	}
	list, notFound := []map[string]any{}, []string{}
	var state int64
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		if state, err = tx.ChangeState(ctx, store.ObjectCalendar); err != nil {
			return err
		}
		for _, id := range args.IDs {
			object, original, ok := splitEventID(id)
			var d calendar.Details
			if ok {
				if d, err = a.calendars.ReadEvent(ctx, tx, userID, object, original, reader); err != nil && !errors.Is(err, calendar.ErrNoEvent) {
					return err
				}
				ok = err == nil
			}
			if !ok {
				notFound = append(notFound, id)
				continue
			}
			o := calendarEventDetails(d)
			o["id"] = id
			list = append(list, o)
		}
		return nil
	}); err != nil {
		slog.ErrorContext(ctx, "calendar: event could not be read", "error", err)
		return nil, &MethodError{Type: errServerFail, Description: "the event could not be read"}
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "calendarState": encodeState(state), "list": list, "notFound": notFound}), nil
}

// calendarEventWrite is what a client sends of an event.
type calendarEventWrite struct {
	CalendarID, Key, Version *string
	Title, Location, Notes   *string
	Start, End               *string
	IsAllDay                 *bool
	patch                    calendar.Patch
}

func decodeEventWrite(raw json.RawMessage, may ...string) (w calendarEventWrite, serr *SetError) {
	bad := func(p, why string) (calendarEventWrite, *SetError) { e := invalidProp(p, why); return w, &e }
	var props map[string]json.RawMessage
	if err := json.Unmarshal(raw, &props); err != nil || props == nil {
		return w, &SetError{Type: setInvalidPatch, Description: "expected an object"}
	}
	texts := map[string]**string{"calendarId": &w.CalendarID, "key": &w.Key, "version": &w.Version, "title": &w.Title, "location": &w.Location,
		"notes": &w.Notes, "start": &w.Start, "end": &w.End}
	for p, v := range props {
		ok := false
		for _, m := range may {
			ok = ok || m == p
		}
		if !ok {
			return bad(p, p+" cannot be set here")
		}
		var to any = &w.IsAllDay
		if t := texts[p]; t != nil {
			to = t
		}
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) || json.Unmarshal(v, to) != nil {
			return bad(p, p+" has the wrong type")
		}
	}
	w.patch = calendar.Patch{Title: w.Title, Location: w.Location, Notes: w.Notes, AllDay: w.IsAllDay}
	if (w.Start == nil) != (w.End == nil) || (w.Start == nil) != (w.IsAllDay == nil) {
		return bad("start", "start, end and isAllDay go together")
	}
	if w.Start != nil {
		for p, s := range map[string]*string{"start": w.Start, "end": w.End} {
			t, isDay, err := eventTime(*s)
			if err != nil || isDay != *w.IsAllDay {
				return bad(p, p+" is a date when isAllDay is true, and otherwise a time with its zone")
			}
			if p == "start" {
				w.patch.Start = &t
			} else {
				w.patch.End = &t
			}
		}
	}
	return w, nil
}

// eventSetError says what became of a write. Whatever isn't a plain no may have been written.
func eventSetError(ctx context.Context, err error) SetError {
	e := SetError{Type: setValidationFailed}
	var draft calendar.ErrDraft
	var why calendar.ErrNotHere
	switch {
	case errors.As(err, &draft):
		return invalidProp(string(draft), string(draft)+" is missing, too long, or not possible")
	case errors.As(err, &why):
		e.Type, e.Reason = setForbidden, string(why)
		e.Description = map[string]string{
			calendar.WhyReadOnly:   "this calendar can only be read",
			calendar.WhyRepeats:    "an event that repeats can't be changed in Mailroom",
			calendar.WhyGuests:     "an event with guests can't be changed in Mailroom, because the calendar server would write to them",
			calendar.WhyUnreadable: "Mailroom can't read this event",
		}[string(why)]
	case errors.Is(err, calendar.ErrNoEvent):
		return SetError{Type: setNotFound}
	case errors.Is(err, calendar.ErrEventChanged):
		e.Reason, e.Description = "changed", "the event was changed somewhere else; nothing was written"
	case carddav.Refused(err):
		slog.WarnContext(ctx, "calendar: the server refused a write", "error", err)
		e.Reason, e.Description = "refused", "the calendar server did not accept the event"
	default:
		return calendarSignInError(ctx, err)
	}
	return e
}

func (a *API) calendarEventSet(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID string                     `json:"accountId"`
		TimeZone  string                     `json:"timeZone"`
		Create    map[string]json.RawMessage `json:"create"`
		Update    map[string]json.RawMessage `json:"update"`
		Destroy   []string                   `json:"destroy"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	if len(args.Create)+len(args.Update)+len(args.Destroy) > maxEventsSet {
		return nil, &MethodError{Type: errRequestTooLarge, Description: "too many events in one call"}
	}
	reader, mErr := eventZone(args.TimeZone)
	if mErr != nil {
		return nil, mErr
	}
	ctx, cancel := context.WithTimeout(ctx, addressBookSignInTimeout)
	defer cancel()
	created, updated, destroyed := map[string]any{}, map[string]any{}, []string{}
	notCreated, notUpdated, notDestroyed := map[string]SetError{}, map[string]SetError{}, map[string]SetError{}
	for cid, raw := range args.Create {
		id, serr := a.createEvent(ctx, userID, raw)
		if serr != nil {
			notCreated[cid] = *serr
			continue
		}
		created[cid] = map[string]any{"id": id}
	}
	for id, raw := range args.Update {
		w, serr := decodeEventWrite(raw, "version", "title", "location", "notes", "start", "end", "isAllDay")
		if serr == nil && w.Version == nil {
			e := invalidProp("version", "version is required: the one that CalendarEvent/get gave")
			serr = &e
		}
		if serr != nil {
			notUpdated[id] = *serr
			continue
		}
		object, _, ok := splitEventID(id)
		err := calendar.ErrNoEvent
		if ok {
			err = a.calendars.ChangeEvent(ctx, a.store, userID, object, *w.Version, w.patch, reader)
		}
		if err != nil {
			notUpdated[id] = eventSetError(ctx, err)
			continue
		}
		updated[id] = nil
	}
	for _, id := range args.Destroy {
		object, day, ok := splitEventID(id)
		err := calendar.ErrNoEvent
		if day != nil {
			// Only all of its days can go, and a client has to mean that.
			err = calendar.ErrNotHere(calendar.WhyRepeats)
		} else if ok {
			err = a.calendars.RemoveEvent(ctx, a.store, userID, object)
		}
		if err != nil {
			notDestroyed[id] = eventSetError(ctx, err)
			continue
		}
		destroyed = append(destroyed, id)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "created": created, "updated": updated, "destroyed": destroyed,
		"notCreated": notCreated, "notUpdated": notUpdated, "notDestroyed": notDestroyed}), nil
}

func (a *API) createEvent(ctx context.Context, userID ulid.ULID, raw json.RawMessage) (any, *SetError) {
	w, serr := decodeEventWrite(raw, "calendarId", "key", "title", "location", "notes", "start", "end", "isAllDay")
	if serr != nil {
		return nil, serr
	}
	for p, missing := range map[string]bool{"calendarId": w.CalendarID == nil, "title": w.Title == nil, "start": w.Start == nil} {
		if missing {
			e := invalidProp(p, p+" is required")
			return nil, &e
		}
	}
	key := ""
	if w.Key != nil {
		if key = *w.Key; key == "" || len(key) > maxEventKey {
			e := invalidProp("key", "key is 1 to 100 characters")
			return nil, &e
		}
	}
	d := calendar.Draft{Title: *w.Title, Start: *w.patch.Start, End: *w.patch.End, AllDay: *w.IsAllDay}
	if w.Location != nil {
		d.Location = *w.Location
	}
	if w.Notes != nil {
		d.Notes = *w.Notes
	}
	into, err := ulid.ParseStrict(*w.CalendarID)
	if err == nil {
		var id ulid.ULID
		if id, err = a.calendars.AddEvent(ctx, a.store, userID, into, key, d); err == nil {
			return optEventID(id), nil
		}
	}
	e := eventSetError(ctx, err)
	if errors.Is(err, calendar.ErrNoEvent) || into == (ulid.ULID{}) {
		e = invalidProp("calendarId", "there is no such calendar, or Mailroom keeps no copy of it")
	}
	return nil, &e
}

// optEventID is null when the event was written and Mailroom's own copy is still to come.
func optEventID(id ulid.ULID) any {
	if id == (ulid.ULID{}) {
		return nil
	}
	return id.String()
}

// calendarEventAddInvite puts the invitation in a message into a calendar, with the person's
// answer. It sends nothing: Email/replyToInvite does that.
func (a *API) calendarEventAddInvite(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	if mErr := a.calendarsOn(); mErr != nil {
		return nil, mErr
	}
	var args struct {
		AccountID  string `json:"accountId"`
		EmailID    string `json:"emailId"`
		CalendarID string `json:"calendarId"`
		PartStat   string `json:"partstat"`
	}
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if mErr := resolveAccount(userID, args.AccountID); mErr != nil {
		return nil, mErr
	}
	emailID, err := ulid.ParseStrict(args.EmailID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "emailId is not an Email id"}
	}
	into, err := ulid.ParseStrict(args.CalendarID)
	if err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "calendarId is not a Calendar id"}
	}
	answer := strings.ToUpper(strings.TrimSpace(args.PartStat))
	if answer != ical.PartStatAccepted && answer != ical.PartStatTentative {
		return nil, &MethodError{Type: errInvalidArguments, Description: `partstat must be "accepted" or "tentative"`}
	}
	msg, mErr := a.readInvitation(ctx, userID, emailID)
	if mErr != nil {
		return nil, mErr
	}
	no := func(why string) *MethodError {
		return &MethodError{Type: errCannotAdd, Description: why}
	}
	if msg.found.Invite == nil {
		return nil, no("This message carries no invitation.")
	}
	cancelled, mErr := a.invitationCancelled(ctx, userID, msg.found.Invite)
	if mErr != nil {
		return nil, mErr
	}
	if ok, reason := replyability(msg.view, msg.found.Invite, cancelled); !ok {
		return nil, no(cannotReplyText(reason))
	}
	// As the organizer of an event, the person's calendar server would invite its guests.
	var own map[string]bool
	if err := a.store.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		own, err = tx.OwnIdentityAddresses(ctx)
		return err
	}); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: "your addresses could not be read"}
	}
	if by := msg.found.Invite.Organizer.Email; own[store.NormalizeAddress(by)] || strings.EqualFold(by, msg.view.DeliveredTo) {
		return nil, no("This invitation says that it is from you, so it can't be added to a calendar in Mailroom.")
	}
	cal, err := ical.Parse(msg.found.Data)
	if err != nil {
		return nil, no("This invitation could not be read.")
	}
	ctx, cancel := context.WithTimeout(ctx, addressBookSignInTimeout)
	defer cancel()
	id, outcome, err := a.calendars.AddInvite(ctx, a.store, userID, into, calendar.Invited{Calendar: cal, Me: msg.view.DeliveredTo, Answer: answer, Verified: msg.verified})
	if errors.Is(err, calendar.ErrInvitation) {
		return nil, no("An invitation to a single day of a repeating event can't be added to a calendar in Mailroom.")
	}
	if err != nil {
		e := eventSetError(ctx, err)
		if e.Type == setNotFound {
			e.Description = "There is no such calendar, or Mailroom keeps no copy of it."
		}
		return nil, no(e.Description)
	}
	return mustMarshal(map[string]any{"accountId": userID.String(), "eventId": optEventID(id), "outcome": outcome}), nil
}

// invitation is a message with the invitation in it.
type invitation struct {
	view     store.EmailView
	parsed   *mime.Message
	found    ical.Found
	verified bool
}

// readInvitation reads a message's bytes, outside of any transaction.
func (a *API) readInvitation(ctx context.Context, userID, emailID ulid.ULID) (out invitation, mErr *MethodError) {
	dated := false
	// RLS makes another user's id indistinguishable from no id at all.
	if mErr := a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		views, err := tx.GetEmails(ctx, []ulid.ULID{emailID})
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		if len(views) == 0 {
			return &MethodError{Type: errInvalidArguments, Description: "no such email"}
		}
		out.view = views[0]
		pd, err := tx.ProviderDated(ctx, []ulid.ULID{emailID})
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		dated = pd[emailID]
		return nil
	}); mErr != nil {
		return out, mErr
	}
	raw, err := a.raw.ReadRaw(ctx, userID, out.view.ContentHash)
	if err != nil {
		slog.ErrorContext(ctx, "cannot read an invitation's bytes", "message_id", emailID.String(), "err", err)
		return out, &MethodError{Type: errServerFail, Description: "this message's contents could not be read"}
	}
	if out.parsed, _ = mime.ParseBytes(raw); out.parsed != nil {
		out.found = ical.FindInMessage(out.parsed.Structure)
	}
	if out.found.Invite != nil {
		out.verified = ical.Verified(out.found.Invite, out.parsed, ml.TrustedAt(a.trustedAuthservIDs, store.TrustTime(out.view.ReceivedAt, dated)))
	}
	return out, nil
}

// invitationCancelled: by itself, or by a later message of its organizer.
func (a *API) invitationCancelled(ctx context.Context, userID ulid.ULID, inv *ical.Invite) (cancelled bool, mErr *MethodError) {
	cancelled = inv.Method == ical.MethodCancel || inv.Status == "CANCELLED"
	key, ok := calendarKeyOf(inv)
	if !ok || inv.Method != ical.MethodRequest {
		return cancelled, nil
	}
	mErr = a.withUserTx(ctx, userID, func(tx *store.UserTx) *MethodError {
		vs, err := tx.CalendarVersions(ctx, []store.CalendarKey{key})
		if err != nil {
			return &MethodError{Type: errServerFail, Description: err.Error()}
		}
		for _, v := range vs[key] {
			if v.Verified && v.Method == store.CalendarCancel && v.Sequence >= inv.Sequence {
				cancelled = true
			}
		}
		return nil
	})
	return cancelled, mErr
}
