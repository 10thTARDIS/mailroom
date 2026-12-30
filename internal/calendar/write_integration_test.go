// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package calendar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

// writeServer is fakeServer with the writes of a real one.
type writeServer struct {
	*fakeServer
	n      int
	did    []string
	refuse error  // of the next write, which doesn't happen
	lose   bool   // the answer of the next write, which happens
	before func() // runs once, just before the next write
}

func (s *writeServer) write(what, url string, was *carddav.Card, raw []byte) (carddav.Card, error) {
	if f := s.before; f != nil {
		s.before = nil
		f()
	}
	if err := s.refuse; err != nil {
		s.refuse = nil
		return carddav.Card{}, err
	}
	now, there := s.events[url]
	if was == nil && there {
		return carddav.Card{URL: url}, carddav.ErrChanged
	}
	if was != nil && (!there || now.ETag != was.ETag) {
		return carddav.Card{}, carddav.ErrChanged
	}
	s.n++
	s.did = append(s.did, what)
	if raw == nil {
		delete(s.events, url)
	} else {
		s.events[url] = carddav.Card{URL: url, ETag: fmt.Sprintf(`"w%d"`, s.n), Raw: raw}
	}
	if s.lose {
		s.lose = false
		return carddav.Card{}, errors.New("the connection broke")
	}
	return s.events[url], nil
}

func (s *writeServer) Create(_ context.Context, book, name string, raw []byte) (carddav.Card, error) {
	return s.write("create", book+name, nil, raw)
}

func (s *writeServer) Save(_ context.Context, was carddav.Card, raw []byte) (carddav.Card, error) {
	return s.write("save", was.URL, &was, raw)
}

func (s *writeServer) Delete(_ context.Context, was carddav.Card) error {
	_, err := s.write("delete", was.URL, &was, nil)
	return err
}

type writing struct {
	*fixture
	c *Connector
	s *writeServer
}

func newWriting(t *testing.T, kind string) *writing {
	f := newFixture(t, kind, "secret")
	s := &writeServer{fakeServer: f.srv}
	return &writing{f, &Connector{Keys: fixedKey{}, Events: s}, s}
}

func (w *writing) read(id ulid.ULID) (d Details, err error) {
	w.t.Helper()
	err = w.st.UserTx(w.ctx, w.user, func(tx *store.UserTx) (err error) {
		d, err = w.c.ReadEvent(w.ctx, tx, w.user, id, nil, time.UTC)
		return err
	})
	return d, err
}

func (w *writing) mustRead(id ulid.ULID) Details {
	w.t.Helper()
	d, err := w.read(id)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

// idOf finds an event by its title in January.
func (w *writing) idOf(title string) (id ulid.ULID) {
	w.t.Helper()
	w.tx(func(tx *store.UserTx) error {
		win, err := ReadWindow(w.ctx, tx, fixedKey{}, w.user, nil, at(w.t, "2026-01-01"), at(w.t, "2026-02-01"), time.UTC)
		for _, e := range win.Events {
			if e.Summary == title {
				id = e.Object
			}
		}
		return err
	})
	if id == (ulid.ULID{}) {
		w.t.Fatalf("no %s", title)
	}
	return id
}

func (w *writing) changes() (n int) {
	w.t.Helper()
	if err := w.super.QueryRow(w.ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1`, w.user.String()).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func draft(title string) Draft {
	start := time.Date(2026, 1, 7, 10, 0, 0, 0, time.UTC)
	return Draft{Title: title, Notes: "n", Start: start, End: start.Add(time.Hour)}
}

func TestWritingAnEvent(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	cal := w.calendar().ID
	n := w.changes()
	id, err := w.c.AddEvent(w.ctx, w.st, w.user, cal, "form-1", draft("Lunch"))
	if err != nil || w.january() != "Lunch" || w.idOf("Lunch") != id || w.changes() != n+1 {
		t.Fatalf("%v, %v: %q", id, err, w.january())
	}
	w.want("a sync after it", 0, 0, "Lunch")

	d := w.mustRead(id)
	if d.Notes != "n" || d.NoChange != "" || d.NoDelete != "" || d.Version == "" {
		t.Errorf("%+v", d)
	}
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, d.Version, Patch{Title: ptr("Dinner")}, time.UTC); err != nil || w.january() != "Dinner" || w.mustRead(id).Notes != "n" {
		t.Errorf("%v: %q", err, w.january())
	}
	// The form of before is of no use now.
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, d.Version, Patch{Title: ptr("Late")}, time.UTC); !errors.Is(err, ErrEventChanged) || w.january() != "Dinner" {
		t.Errorf("an old version: %v, %q", err, w.january())
	}
	did := len(w.s.did)
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, w.mustRead(id).Version, Patch{Title: ptr("Dinner")}, time.UTC); err != nil || len(w.s.did) != did {
		t.Errorf("no change was written: %v %v", err, w.s.did)
	}
	w.want("a sync after the change", 0, 0, "Dinner")
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); err != nil || w.january() != "" || len(w.s.events) != 0 {
		t.Errorf("%v: %q", err, w.january())
	}
	if _, err := w.read(id); !errors.Is(err, ErrNoEvent) {
		t.Errorf("a removed event: %v", err)
	}
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); !errors.Is(err, ErrNoEvent) {
		t.Errorf("removed twice: %v", err)
	}
}

func TestALostAnswerMakesNoSecondEvent(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	cal := w.calendar().ID
	w.s.lose = true
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, cal, "form-1", draft("Lunch")); err == nil {
		t.Fatal("no error")
	}
	// The person corrects the title and sends it again.
	id, err := w.c.AddEvent(w.ctx, w.st, w.user, cal, "form-1", draft("Long lunch"))
	if err != nil || len(w.s.events) != 1 || w.january() != "Long lunch" || w.idOf("Long lunch") != id {
		t.Errorf("%v: %d events, %q", err, len(w.s.events), w.january())
	}
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, cal, "form-2", draft("Tea")); err != nil || len(w.s.events) != 2 {
		t.Errorf("another form: %v, %d events", err, len(w.s.events))
	}
}

func TestAChangeElsewhereIsNotOverwritten(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	w.s.put("a", `"1"`, "Ours")
	w.want("start", 1, 0, "Ours")
	id := w.idOf("Ours")
	version := w.mustRead(id).Version

	w.s.put("a", `"2"`, "Theirs")
	for name, err := range map[string]error{
		"change": w.c.ChangeEvent(w.ctx, w.st, w.user, id, version, Patch{Title: ptr("Mine")}, time.UTC),
	} {
		if !errors.Is(err, ErrEventChanged) || len(w.s.did) != 0 || w.january() != "Theirs" {
			t.Errorf("%s: %v, wrote %v, shows %q", name, err, w.s.did, w.january())
		}
	}
	w.s.put("a", `"3"`, "Again")
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); !errors.Is(err, ErrEventChanged) || len(w.s.did) != 0 || w.january() != "Again" {
		t.Errorf("remove: %v, wrote %v, shows %q", err, w.s.did, w.january())
	}
	// In the moment between reading it and writing.
	w.s.before = func() { w.s.put("a", `"4"`, "Just now") }
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, w.mustRead(id).Version, Patch{Title: ptr("Mine")}, time.UTC); !errors.Is(err, ErrEventChanged) || w.january() != "Just now" {
		t.Errorf("change: %v, shows %q", err, w.january())
	}
	w.s.before = func() { w.s.put("a", `"5"`, "And now") }
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); !errors.Is(err, ErrEventChanged) || w.january() != "And now" {
		t.Errorf("remove: %v, shows %q", err, w.january())
	}
	delete(w.s.events, home+"a")
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, w.mustRead(id).Version, Patch{Title: ptr("Mine")}, time.UTC); !errors.Is(err, ErrNoEvent) || w.january() != "" || len(w.s.did) != 0 {
		t.Errorf("a deleted one: %v, wrote %v, shows %q", err, w.s.did, w.january())
	}
}

func TestWhatIsRefusedIsNotWritten(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	event := func(name, more string) {
		w.s.put(name, `"1"`, name)
		c := w.s.events[home+name]
		c.Raw = []byte(strings.Replace(string(c.Raw), "END:VEVENT", more+"\r\nEND:VEVENT", 1))
		w.s.events[home+name] = c
	}
	event("guests", "ATTENDEE:mailto:bob@example.com")
	event("repeats", "RRULE:FREQ=YEARLY")
	event("hidden", `ATTENDEE;CN="A "B" C":mailto:x@example.org`)
	event("plain", "X-A:b")
	w.want("start", 4, 0, "guests hidden plain repeats")
	for title, want := range map[string]error{"guests": ErrNotHere(WhyGuests), "repeats": ErrNotHere(WhyRepeats), "hidden": ErrNotHere(WhyUnreadable)} {
		id := w.idOf(title)
		if d := w.mustRead(id); ErrNotHere(d.NoChange) != want || ErrNotHere(d.NoDelete) != want {
			t.Errorf("%s: %q, %q", title, d.NoChange, d.NoDelete)
		}
		if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, w.mustRead(id).Version, Patch{Title: ptr("x")}, time.UTC); !errors.Is(err, want) {
			t.Errorf("change %s: %v", title, err)
		}
		if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); !errors.Is(err, want) {
			t.Errorf("remove %s: %v", title, err)
		}
	}
	id := w.idOf("plain")
	w.s.refuse = &carddav.StatusError{Method: http.MethodPut, Status: http.StatusForbidden}
	if err := w.c.ChangeEvent(w.ctx, w.st, w.user, id, w.mustRead(id).Version, Patch{Title: ptr("x")}, time.UTC); !carddav.Refused(err) || w.january() != "guests hidden plain repeats" {
		t.Errorf("%v, %q", err, w.january())
	}
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, w.calendar().ID, "", Draft{}); err != ErrDraft("title") {
		t.Errorf("an empty form: %v", err)
	}
	if _, err := w.super.Exec(w.ctx, `UPDATE app.calendars SET read_only = true WHERE user_id = $1`, w.user.String()); err != nil {
		t.Fatal(err)
	}
	if d := w.mustRead(id); d.NoChange != WhyReadOnly || d.NoDelete != WhyReadOnly {
		t.Errorf("%+v", d)
	}
	for name, err := range map[string]error{
		"add":    func() error { _, err := w.c.AddEvent(w.ctx, w.st, w.user, w.calendar().ID, "", draft("x")); return err }(),
		"change": w.c.ChangeEvent(w.ctx, w.st, w.user, id, "", Patch{}, time.UTC),
		"remove": w.c.RemoveEvent(w.ctx, w.st, w.user, id),
	} {
		if !errors.Is(err, ErrNotHere(WhyReadOnly)) {
			t.Errorf("%s in a calendar that can only be read: %v", name, err)
		}
	}
	if _, err := w.super.Exec(w.ctx, `UPDATE app.calendars SET read_only = false WHERE user_id = $1`, w.user.String()); err != nil {
		t.Fatal(err)
	}
	w.st.SetWritebackDisabled(true)
	if d := w.mustRead(id); d.NoChange != WhyReadOnly || !w.calendar().ReadOnly {
		t.Errorf("on a server that only receives: %+v", d)
	}
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, w.calendar().ID, "", draft("x")); !errors.Is(err, ErrNotHere(WhyReadOnly)) {
		t.Errorf("on a server that only receives: %v", err)
	}
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); !errors.Is(err, ErrNotHere(WhyReadOnly)) {
		t.Errorf("on a server that only receives: %v", err)
	}
	w.st.SetWritebackDisabled(false)
	off := false
	cal := w.calendar().ID
	w.tx(func(tx *store.UserTx) error {
		_, err := tx.UpdateCalendar(w.ctx, cal, store.CalendarPatch{SyncEnabled: &off})
		return err
	})
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, cal, "", draft("x")); !errors.Is(err, ErrNoEvent) {
		t.Errorf("a calendar that is switched off: %v", err)
	}
	if len(w.s.did) != 0 {
		t.Errorf("written: %v", w.s.did)
	}
	link := newWriting(t, store.CalendarLink)
	if _, err := link.super.Exec(link.ctx, `UPDATE app.calendars SET read_only = false WHERE user_id = $1`, link.user.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := link.c.AddEvent(link.ctx, link.st, link.user, link.calendar().ID, "", draft("x")); !errors.Is(err, ErrNotHere(WhyReadOnly)) {
		t.Errorf("a link: %v", err)
	}
	if _, err := w.c.AddEvent(w.ctx, w.st, w.user, link.calendar().ID, "", draft("x")); !errors.Is(err, ErrNoEvent) {
		t.Errorf("another person's calendar: %v", err)
	}
}

func invitationOf(t *testing.T, sequence int, title, organizer string) *ical.Component {
	return parsed(t, fmt.Sprintf("METHOD:REQUEST\nBEGIN:VEVENT\nUID:meeting-1\nSEQUENCE:%d\nDTSTART:20260107T100000Z\nDTEND:20260107T110000Z\nSUMMARY:%s\nORGANIZER:mailto:%s\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:me@example.net\nEND:VEVENT", sequence, title, organizer))
}

func TestAnAcceptedInvitationIsInTheCalendarOnce(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	cal := w.calendar().ID
	const alice = "alice@example.com"
	add := func(name string, inv *ical.Component, answer string, verified bool, outcome, want string, did ...string) ulid.ULID {
		t.Helper()
		before := len(w.s.did)
		id, got, err := w.c.AddInvite(w.ctx, w.st, w.user, cal, Invited{Calendar: inv, Me: "me@example.net", Answer: answer, Verified: verified})
		if err != nil || got != outcome || w.january() != want || !slices.Equal(w.s.did[before:], did) {
			t.Errorf("%s: %q, %v; shows %q, wrote %v", name, got, err, w.january(), w.s.did[before:])
		}
		return id
	}
	id := add("the first", invitationOf(t, 1, "Plan", alice), "TENTATIVE", false, InviteAdded, "Plan", "create")
	if d := w.mustRead(id); len(d.Guests) != 1 || d.Guests[0].Answer != "TENTATIVE" || d.Organizer.Email != alice || d.NoChange != WhyGuests || d.NoDelete != "" {
		t.Errorf("%+v", d)
	}
	add("not from the organizer", invitationOf(t, 2, "Trap", alice), "ACCEPTED", false, InviteKept, "Plan")
	add("somebody else's", invitationOf(t, 2, "Trap", "eve@example.com"), "ACCEPTED", true, InviteKept, "Plan")
	add("another answer", invitationOf(t, 1, "Plan", alice), "ACCEPTED", true, InviteUpdated, "Plan", "save")
	if d := w.mustRead(id); d.Guests[0].Answer != "ACCEPTED" {
		t.Errorf("%+v", d)
	}
	add("a later version", invitationOf(t, 3, "Moved", alice), "ACCEPTED", true, InviteUpdated, "Moved", "save")
	add("an earlier one", invitationOf(t, 2, "Plan", alice), "ACCEPTED", true, InviteKept, "Moved")
	w.want("a sync", 0, 0, "Moved")

	// It goes without a word to anybody, and can come back.
	if err := w.c.RemoveEvent(w.ctx, w.st, w.user, id); err != nil || w.january() != "" {
		t.Errorf("%v: %q", err, w.january())
	}
	w.s.lose = true
	if _, _, err := w.c.AddInvite(w.ctx, w.st, w.user, cal, Invited{Calendar: invitationOf(t, 3, "Moved", alice), Me: "me@example.net", Answer: "ACCEPTED", Verified: true}); err == nil {
		t.Error("no error")
	}
	add("after an answer that was lost", invitationOf(t, 3, "Moved", alice), "ACCEPTED", true, InviteKept, "Moved")
	if len(w.s.events) != 1 {
		t.Errorf("%d events", len(w.s.events))
	}

	// The calendar's own server put it there.
	own := newWriting(t, store.CalendarServer)
	own.s.events[home+"x"] = carddav.Card{URL: home + "x", ETag: `"1"`, Raw: []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:meeting-1\r\nSEQUENCE:1\r\nDTSTART:20260107T100000Z\r\nSUMMARY:Theirs\r\nORGANIZER:mailto:" + alice + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")}
	own.want("start", 1, 0, "Theirs")
	if _, got, err := own.c.AddInvite(own.ctx, own.st, own.user, own.calendar().ID, Invited{Calendar: invitationOf(t, 1, "Plan", alice), Me: "me@example.net", Answer: "ACCEPTED", Verified: true}); err != nil || got != InviteKept || own.january() != "Theirs" {
		t.Errorf("%q, %v, %q", got, err, own.january())
	}
}

// A sync that stores the new event at the same time must not make the other one fail.
func TestASyncAndAWriteMeet(t *testing.T) {
	w := newWriting(t, store.CalendarServer)
	c := w.calendar()
	one, two := store.NewULID(), store.NewULID()
	first := at(t, "2026-01-05")
	for _, id := range []ulid.ULID{one, two} {
		w.tx(func(tx *store.UserTx) error {
			return tx.ChangeCalendarObjects(w.ctx, c.ID, c.Generation, []store.CalendarObject{{ID: id, Href: home + "a", UID: id.String(), RawCT: []byte("x"), First: &first}}, nil)
		})
	}
	w.tx(func(tx *store.UserTx) error {
		if _, ok, err := tx.GetCalendarObject(w.ctx, one); err != nil || !ok {
			t.Errorf("the first is gone: %v", err)
		}
		if _, ok, err := tx.GetCalendarObject(w.ctx, two); err != nil || ok {
			t.Errorf("both are there: %v", err)
		}
		return nil
	})
}
