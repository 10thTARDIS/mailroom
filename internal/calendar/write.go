// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

// A WRITE GOES TO THE SERVER FIRST, and Mailroom's copy is what the server then has. It is not
// queued: the person is looking at the form, and hears at once when it did not work.

var (
	// ErrNoEvent: there is no such calendar or event.
	ErrNoEvent = errors.New("calendar: no such event")
	// ErrEventChanged: the event is another version than the person saw. Nothing was written, and
	// Mailroom's copy is the new one.
	ErrEventChanged = errors.New("calendar: the event has changed at the server")
)

// EventServer is what a write needs of a CalDAV server. *carddav.Client satisfies it.
type EventServer interface {
	Card(ctx context.Context, url string) (carddav.Card, error)
	Create(ctx context.Context, book, name string, raw []byte) (carddav.Card, error)
	Save(ctx context.Context, was carddav.Card, raw []byte) (carddav.Card, error)
	Delete(ctx context.Context, was carddav.Card) error
}

// Guest is somebody who is invited.
type Guest struct{ Name, Email, Answer string }

// Details is one event with all that a list doesn't show.
type Details struct {
	Event
	Notes     string
	Organizer *Guest
	Guests    []Guest
	// MoreGuests is how many are left out of Guests.
	MoreGuests int
	// Version names what the person sees. A change says which one it is about.
	Version string
	// NoChange and NoDelete say why not, or are "".
	NoChange, NoDelete string
}

// maxGuests is how many of an event's guests are listed.
const maxGuests = 200

// ReadEvent reads the event with this ID, and for one that repeats the day at original.
func (c *Connector) ReadEvent(ctx context.Context, tx *store.UserTx, user, object ulid.ULID, original *time.Time, reader *time.Location) (Details, error) {
	_, calendar, o, err := eventIn(ctx, tx, object)
	if err != nil {
		return Details{}, err
	}
	raw, err := c.openEvent(ctx, user, o)
	if err != nil {
		return Details{}, err
	}
	cal, err := ical.Parse(raw)
	if err != nil {
		return Details{}, ErrNoEvent // it is counted as unreadable, and listed nowhere
	}
	d := Details{Event: Event{Calendar: o.Calendar, Object: o.ID}, Version: hash(raw), NoChange: whyNotChange(cal), NoDelete: whyNotDelete(cal)}
	if !agrees(raw, cal) {
		d.NoChange, d.NoDelete = WhyUnreadable, WhyUnreadable
	}
	if calendar.ReadOnly {
		d.NoChange, d.NoDelete = WhyReadOnly, WhyReadOnly
	}
	ev := dayOf(cal, original, reader)
	if ev == nil {
		return Details{}, ErrNoEvent
	}
	was, ok := draftOf(cal, ev, reader)
	if !ok {
		return Details{}, ErrNoEvent
	}
	d.Occurrence = Occurrence{UID: ical.Text(ev.Prop("UID"), maxText), Summary: was.Title, Location: was.Location, Start: was.Start, End: was.End,
		AllDay: was.AllDay, Free: strings.EqualFold(ical.Text(ev.Prop("TRANSP"), 20), "TRANSPARENT")}
	if original != nil {
		d.Recurring, d.Original = true, *original
		if ev.Prop("RECURRENCE-ID") == nil {
			d.Start, d.End = *original, original.Add(was.End.Sub(was.Start))
		}
	}
	d.Notes = was.Notes
	if p := ev.Prop("ORGANIZER"); p != nil {
		d.Organizer = guest(*p)
	}
	for _, p := range ev.Props("ATTENDEE") {
		if g := guest(p); g != nil && len(d.Guests) < maxGuests {
			d.Guests = append(d.Guests, *g)
		} else {
			d.MoreGuests++
		}
	}
	return d, nil
}

// dayOf is the event itself, or what was changed about the day at original.
func dayOf(cal *ical.Component, original *time.Time, reader *time.Location) (master *ical.Component) {
	zones := ical.NewZones(cal)
	for _, ev := range cal.ChildrenNamed("VEVENT") {
		id := ev.Prop("RECURRENCE-ID")
		if id == nil {
			if master == nil {
				master = ev
			}
			continue
		}
		if at, ok := zones.Read(id); ok && original != nil && instant(at, at.Time, reader).Equal(*original) {
			return ev
		}
	}
	return master
}

func guest(p ical.Property) *Guest {
	address := ical.MailAddress(p)
	if address == "" {
		return nil
	}
	return &Guest{Name: ical.Text(&ical.Property{Value: p.Param("CN")}, 200), Email: address, Answer: strings.ToUpper(ical.Text(&ical.Property{Value: p.Param("PARTSTAT")}, 40))}
}

// eventIn finds an event with its calendar and account.
func eventIn(ctx context.Context, tx *store.UserTx, object ulid.ULID) (store.CalendarAccount, store.Calendar, store.CalendarObject, error) {
	o, ok, err := tx.GetCalendarObject(ctx, object)
	if err == nil && !ok {
		err = ErrNoEvent
	}
	if err != nil {
		return store.CalendarAccount{}, store.Calendar{}, o, err
	}
	a, c, err := calendarIn(ctx, tx, o.Calendar)
	return a, c, o, err
}

func calendarIn(ctx context.Context, tx *store.UserTx, id ulid.ULID) (store.CalendarAccount, store.Calendar, error) {
	all, err := tx.ListCalendars(ctx)
	if err != nil {
		return store.CalendarAccount{}, store.Calendar{}, err
	}
	for _, c := range all {
		if c.ID != id || !c.SyncEnabled {
			continue
		}
		a, ok, err := tx.GetCalendarAccount(ctx, c.AccountID)
		if err == nil && !ok {
			err = ErrNoEvent
		}
		return a, c, err
	}
	return store.CalendarAccount{}, store.Calendar{}, ErrNoEvent
}

func (c *Connector) openEvent(ctx context.Context, user ulid.ULID, o store.CalendarObject) ([]byte, error) {
	seal, err := NewSealer(ctx, c.Keys, user)
	if err != nil {
		return nil, err
	}
	defer seal.Close()
	return seal.OpenEvent(o.ID, o.RawCT)
}

// Writer writes to one calendar.
type Writer struct {
	c        *Connector
	st       *store.Store
	user     ulid.ULID
	calendar store.Calendar
	server   EventServer
	now      func() time.Time
}

func (c *Connector) writer(ctx context.Context, st *store.Store, user ulid.ULID, a store.CalendarAccount, calendar store.Calendar) (*Writer, error) {
	// A server that only receives (ADR-028) writes nowhere.
	if calendar.ReadOnly || a.Kind != store.CalendarServer || st.WritebackDisabled() {
		return nil, ErrNotHere(WhyReadOnly)
	}
	w := &Writer{c: c, st: st, user: user, calendar: calendar, now: time.Now}
	if c.Events != nil {
		w.server = c.Events
		return w, nil
	}
	secret, err := c.OpenSecret(ctx, user, a)
	if err != nil {
		return nil, err
	}
	w.server, err = carddav.NewCalendarClient(c.Transport, a.ServerURL, a.Username, secret, a.AllowedHosts)
	return w, err
}

// forCalendar is a Writer for a calendar, and forEvent one for the calendar of an event.
func (c *Connector) forCalendar(ctx context.Context, st *store.Store, user, calendar ulid.ULID) (*Writer, error) {
	var a store.CalendarAccount
	var cal store.Calendar
	if err := st.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
		a, cal, err = calendarIn(ctx, tx, calendar)
		return err
	}); err != nil {
		return nil, err
	}
	return c.writer(ctx, st, user, a, cal)
}

func (c *Connector) forEvent(ctx context.Context, st *store.Store, user, object ulid.ULID) (*Writer, store.CalendarObject, error) {
	var a store.CalendarAccount
	var cal store.Calendar
	var o store.CalendarObject
	if err := st.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
		a, cal, o, err = eventIn(ctx, tx, object)
		return err
	}); err != nil {
		return nil, o, err
	}
	w, err := c.writer(ctx, st, user, a, cal)
	return w, o, err
}

// AddEvent puts a new event into a calendar. key names this one form of the person's: sent again
// after an answer that was lost, it changes the event it made and doesn't make a second.
func (c *Connector) AddEvent(ctx context.Context, st *store.Store, user, calendar ulid.ULID, key string, d Draft) (ulid.ULID, error) {
	if err := d.Check(); err != nil {
		return ulid.ULID{}, err
	}
	w, err := c.forCalendar(ctx, st, user, calendar)
	if err != nil {
		return ulid.ULID{}, err
	}
	if key == "" {
		key = store.NewULID().String()
	}
	uid := hash([]byte("mailroom event\x00" + user.String() + "\x00" + calendar.String() + "\x00" + key))
	made, err := w.server.Create(ctx, w.calendar.Href, uid+".ics", compose(d, uid, w.now()))
	if errors.Is(err, carddav.ErrChanged) {
		was, err := w.read(ctx, made.URL)
		if err != nil {
			return ulid.ULID{}, err
		}
		p := Patch{&d.Title, &d.Location, &d.Notes, &d.Start, &d.End, &d.AllDay}
		if made, err = w.change(ctx, was, p, time.UTC); err != nil {
			return ulid.ULID{}, err
		}
		return w.keep(ctx, made), nil
	}
	if err != nil {
		return ulid.ULID{}, err
	}
	return w.keep(ctx, made), nil
}

// ChangeEvent changes the version of an event that the person saw.
func (c *Connector) ChangeEvent(ctx context.Context, st *store.Store, user, object ulid.ULID, version string, p Patch, reader *time.Location) error {
	w, o, err := c.forEvent(ctx, st, user, object)
	if err != nil {
		return err
	}
	was, err := w.seen(ctx, o, version)
	if err != nil {
		return err
	}
	now, err := w.change(ctx, was, p, reader)
	if errors.Is(err, carddav.ErrChanged) {
		w.refresh(ctx, o.Href)
	}
	if err != nil {
		return err
	}
	w.keep(ctx, now)
	return nil
}

// RemoveEvent deletes the version of an event that Mailroom has a copy of.
func (c *Connector) RemoveEvent(ctx context.Context, st *store.Store, user, object ulid.ULID) error {
	w, o, err := c.forEvent(ctx, st, user, object)
	if err != nil {
		return err
	}
	raw, err := c.openEvent(ctx, user, o)
	if err != nil {
		return err
	}
	was, err := w.seen(ctx, o, hash(raw))
	if errors.Is(err, ErrNoEvent) {
		return nil // somebody else did
	}
	if err != nil {
		return err
	}
	cal, err := ical.Parse(trim(was.Raw))
	if err != nil {
		return ErrNotHere(WhyUnreadable)
	}
	if why := whyNotDelete(cal); why != "" {
		return ErrNotHere(why)
	}
	if !agrees(was.Raw, cal) {
		return ErrNotHere(WhyUnreadable)
	}
	if err := w.server.Delete(ctx, was); errors.Is(err, carddav.ErrChanged) {
		w.refresh(ctx, o.Href)
		return ErrEventChanged
	} else if err != nil {
		return err
	}
	w.forget(ctx, o.Href)
	return nil
}

// Invited is an invitation that the person said yes or maybe to.
type Invited struct {
	Calendar *ical.Component
	Me       string
	Answer   string
	// Verified: it is from the one who it says organizes the event. Only then does it replace
	// what is in the calendar.
	Verified bool
}

// What AddInvite did.
const (
	InviteAdded   = "added"
	InviteUpdated = "updated" // it was there, in this calendar or in another
	InviteKept    = "kept"    // it was there, and stays as it is
)

// AddInvite puts an invitation into a calendar, once.
func (c *Connector) AddInvite(ctx context.Context, st *store.Store, user, calendar ulid.ULID, in Invited) (id ulid.ULID, outcome string, err error) {
	raw, err := accept(in.Calendar, in.Me, in.Answer, time.Now())
	if err != nil {
		return id, "", err
	}
	inv, err := ical.InviteFrom(in.Calendar)
	if err != nil {
		return id, "", ErrInvitation
	}
	var had []store.CalendarObject
	if err := st.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
		had, err = tx.CalendarObjectsOfUID(ctx, ical.Text(&ical.Property{Value: ical.TextProperty("", inv.UID).Value}, maxText))
		return err
	}); err != nil {
		return id, "", err
	}
	for _, o := range had {
		replaced, err := c.renewInvite(ctx, st, user, o, inv, in, raw)
		if errors.Is(err, ErrNoEvent) || errors.Is(err, ErrNotHere(WhyReadOnly)) {
			continue // a copy that is gone, or in a calendar that shows somebody else's events
		}
		if outcome = InviteKept; replaced {
			outcome = InviteUpdated
		}
		return o.ID, outcome, err
	}
	w, err := c.forCalendar(ctx, st, user, calendar)
	if err != nil {
		return id, "", err
	}
	made, err := w.server.Create(ctx, w.calendar.Href, hash([]byte("invitation\x00"+inv.UID))+".ics", raw)
	if errors.Is(err, carddav.ErrChanged) && made.URL != "" {
		// From an answer that was lost, or Mailroom has no copy yet.
		was, err := w.read(ctx, made.URL)
		if err != nil {
			return id, "", err
		}
		return w.keep(ctx, was), InviteKept, nil
	}
	if err != nil {
		return id, "", err
	}
	return w.keep(ctx, made), InviteAdded, nil
}

// renewInvite replaces an invitation in the calendar with a later version of it, or with the
// same one and another answer.
func (c *Connector) renewInvite(ctx context.Context, st *store.Store, user ulid.ULID, o store.CalendarObject, inv *ical.Invite, in Invited, raw []byte) (bool, error) {
	w, o, err := c.forEvent(ctx, st, user, o.ID)
	if err != nil {
		return false, err
	}
	was, err := w.read(ctx, o.Href)
	if errors.Is(err, ErrNoEvent) {
		w.forget(ctx, o.Href)
	}
	if err != nil {
		return false, err
	}
	cal, err := ical.Parse(trim(was.Raw))
	if err != nil || !in.Verified {
		return false, nil
	}
	ev := dayOf(cal, nil, time.UTC)
	if ev == nil {
		return false, nil
	}
	by := ev.Prop("ORGANIZER")
	if by == nil || !strings.EqualFold(ical.MailAddress(*by), inv.Organizer.Email) || ical.Text(ev.Prop("UID"), maxText) != ical.Text(in.Calendar.ChildrenNamed("VEVENT")[0].Prop("UID"), maxText) {
		return false, nil
	}
	ours := strings.EqualFold(by.Param(scheduleAgent), "CLIENT")
	if n := sequence(ev.Prop("SEQUENCE")); n > inv.Sequence || n == inv.Sequence && !ours {
		return false, nil
	}
	now, err := w.server.Save(ctx, was, raw)
	if errors.Is(err, carddav.ErrChanged) {
		w.refresh(ctx, o.Href)
		return false, ErrEventChanged
	}
	if err != nil {
		return false, err
	}
	w.keep(ctx, now)
	return true, nil
}

// read gets an event from the server.
func (w *Writer) read(ctx context.Context, href string) (carddav.Card, error) {
	now, err := w.server.Card(ctx, href)
	switch {
	case err != nil:
		return now, err
	case now.Gone:
		return now, ErrNoEvent
	}
	return now, now.Err
}

// seen reads an event, which has to be the version that the person saw.
func (w *Writer) seen(ctx context.Context, o store.CalendarObject, version string) (carddav.Card, error) {
	now, err := w.read(ctx, o.Href)
	if errors.Is(err, ErrNoEvent) {
		w.forget(ctx, o.Href)
	}
	if err != nil {
		return now, err
	}
	if hash(trim(now.Raw)) != version {
		w.keep(ctx, now)
		return now, ErrEventChanged
	}
	return now, nil
}

func (w *Writer) change(ctx context.Context, was carddav.Card, p Patch, reader *time.Location) (carddav.Card, error) {
	raw, err := rewrite(was.Raw, p, reader, w.now())
	if err != nil || bytes.Equal(raw, was.Raw) {
		return was, err
	}
	now, err := w.server.Save(ctx, was, raw)
	if errors.Is(err, carddav.ErrChanged) {
		return now, errors.Join(ErrEventChanged, err)
	}
	return now, err
}

func (w *Writer) refresh(ctx context.Context, href string) {
	now, err := w.read(ctx, href)
	switch {
	case errors.Is(err, ErrNoEvent):
		w.forget(ctx, href)
	case err == nil:
		w.keep(ctx, now)
	}
}

// keep brings Mailroom's copy in line with what was written, and says which one it is. The write
// has happened: when this fails, the next sync does it.
func (w *Writer) keep(ctx context.Context, now carddav.Card) ulid.ULID {
	var id ulid.ULID
	w.copy(ctx, func(s *syncRun) error {
		if err := s.keep(ctx, now.URL, now.ETag, now.Raw); err != nil {
			return err
		}
		id = s.save[0].ID
		return nil
	})
	return id
}

func (w *Writer) forget(ctx context.Context, href string) {
	w.copy(ctx, func(s *syncRun) error { return s.remove(ctx, href) })
}

func (w *Writer) copy(ctx context.Context, do func(*syncRun) error) {
	// Also when the person has gone away meanwhile.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	s, _, err := newSyncRun(ctx, w.st, w.c.Keys, w.user, w.calendar)
	if err == nil {
		defer s.seal.Close()
		if err = do(s); err == nil {
			err = s.flush(ctx, 1)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "calendar: the copy of an event could not be updated; the next sync does it", "calendar_id", w.calendar.ID.String(), "error", err)
	}
}
