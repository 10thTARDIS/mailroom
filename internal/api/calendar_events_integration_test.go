// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

// eventServer has the person's events. err is what the next write gets for an answer.
type eventServer struct {
	events map[string]carddav.Card
	n      int
	err    error
}

func newEventServer() *eventServer { return &eventServer{events: map[string]carddav.Card{}} }

func (s *eventServer) Card(_ context.Context, url string) (carddav.Card, error) {
	c, ok := s.events[url]
	c.URL, c.Gone = url, !ok
	return c, nil
}

func (s *eventServer) put(url string, raw []byte) (carddav.Card, error) {
	if err := s.err; err != nil {
		s.err = nil
		return carddav.Card{}, err
	}
	s.n++
	s.events[url] = carddav.Card{URL: url, ETag: fmt.Sprintf(`"%d"`, s.n), Raw: raw}
	return s.events[url], nil
}

func (s *eventServer) Create(_ context.Context, book, name string, raw []byte) (carddav.Card, error) {
	if _, there := s.events[book+name]; there {
		return carddav.Card{URL: book + name}, carddav.ErrChanged
	}
	return s.put(book+name, raw)
}

func (s *eventServer) Save(_ context.Context, was carddav.Card, raw []byte) (carddav.Card, error) {
	return s.put(was.URL, raw)
}

func (s *eventServer) Delete(_ context.Context, was carddav.Card) error {
	s.n++
	delete(s.events, was.URL)
	return nil
}

// writable connects ada's calendars and returns the one that can be changed and the one that
// can't.
func (h *calHarness) writable() (s *eventServer, home, work string) {
	h.t.Helper()
	s = newEventServer()
	h.f.Events = s
	if made, no := h.create(server()); made == nil {
		h.t.Fatal(no)
	}
	for _, c := range h.list(h.api.calendarGet) {
		h.update(h.api.calendarSet, c["id"].(string), map[string]any{"syncEnabled": true})
		if c["isReadOnly"] == true {
			work = c["id"].(string)
		} else {
			home = c["id"].(string)
		}
	}
	return s, home, work
}

func timed(change ...any) map[string]any {
	o := map[string]any{"title": "Lunch", "start": "2026-03-28T12:00:00+01:00", "end": "2026-03-28T12:00:00Z", "isAllDay": false}
	for i := 0; i < len(change); i += 2 {
		if o[change[i].(string)] = change[i+1]; change[i+1] == nil {
			delete(o, change[i].(string))
		}
	}
	return o
}

func (h *calHarness) add(o map[string]any) (id string, refused map[string]any) {
	h.t.Helper()
	res := h.call(h.api.calendarEventSet, map[string]any{"create": map[string]any{"n": o}})
	if made, ok := res["created"].(map[string]any)["n"].(map[string]any); ok {
		id, _ = made["id"].(string)
	}
	refused, _ = res["notCreated"].(map[string]any)["n"].(map[string]any)
	return id, refused
}

func (h *calHarness) get(id string) map[string]any {
	h.t.Helper()
	res := h.call(h.api.calendarEventGet, map[string]any{"ids": []string{id}, "timeZone": "Europe/Berlin"})
	list := res["list"].([]any)
	if len(list) != 1 {
		return nil
	}
	return list[0].(map[string]any)
}

func TestAnEventIsAddedChangedAndRemoved(t *testing.T) {
	h := newCalHarness(t)
	s, home, work := h.writable()
	id, no := h.add(timed("calendarId", home, "notes", "Two\nlines", "location", "Café"))
	if id == "" {
		t.Fatal(no)
	}
	e := h.get(id)
	for p, want := range map[string]any{"title": "Lunch", "notes": "Two\nlines", "location": "Café", "start": "2026-03-28T11:00:00Z", "end": "2026-03-28T12:00:00Z",
		"isAllDay": false, "isRecurring": false, "calendarId": home, "organizer": nil, "cannotChangeReason": nil, "cannotDeleteReason": nil, "guestsOmitted": 0.0, "id": id} {
		if e[p] != want {
			t.Errorf("%s: %v, want %v", p, e[p], want)
		}
	}
	version := e["version"].(string)
	set := func(id string, patch map[string]any) map[string]any {
		t.Helper()
		return h.update(h.api.calendarEventSet, id, patch)
	}
	if no := set(id, map[string]any{"version": version, "isAllDay": true, "start": "2026-03-28", "end": "2026-03-30"}); no != nil {
		t.Fatal(no)
	}
	if e := h.get(id); e["start"] != "2026-03-28" || e["end"] != "2026-03-30" || e["title"] != "Lunch" {
		t.Errorf("%v", e)
	}
	if no := set(id, map[string]any{"version": version, "title": "Late"}); no["reason"] != "changed" || h.get(id)["title"] != "Lunch" {
		t.Errorf("an old version: %v", no)
	}

	n := s.n
	for prop, o := range map[string]map[string]any{
		"calendarId": timed("calendarId", store.NewULID().String()), "title": timed("calendarId", home, "title", " "),
		"start": timed("calendarId", home, "start", nil), "end": timed("calendarId", home, "end", "2026-03-28"), "key": timed("calendarId", home, "key", ""),
		"guests": timed("calendarId", home, "guests", []string{"bob@example.com"}), "notes": timed("calendarId", home, "notes", 5),
		"isAllDay": timed("calendarId", home, "isAllDay", "yes"),
	} {
		if _, no := h.add(o); no["type"] != setInvalidProps || !strings.Contains(mustJSONString(t, no["properties"]), prop) {
			t.Errorf("%s: %v", prop, no)
		}
	}
	if _, no := h.add(timed("calendarId", work)); no["type"] != setForbidden || no["reason"] != "readOnly" {
		t.Errorf("a calendar that can only be read: %v", no)
	}
	for name, patch := range map[string]map[string]any{"no version": {"title": "x"}, "half a time": {"version": version, "start": "2026-03-28"}, "another calendar": {"version": version, "calendarId": work}} {
		if no := set(id, patch); no["type"] != setInvalidProps {
			t.Errorf("%s: %v", name, no)
		}
	}
	if s.n != n {
		t.Errorf("%d writes of what was refused", s.n-n)
	}
	for reason, err := range map[string]error{"password": carddav.ErrPassword, "refused": &carddav.StatusError{Method: "PUT", Status: http.StatusForbidden},
		"unreachable": errors.New("dial tcp 10.0.0.7:443: refused")} {
		s.err = err
		if _, no := h.add(timed("calendarId", home)); no["reason"] != reason || strings.Contains(mustJSONString(t, no), "10.0.0.7") {
			t.Errorf("%s: %v", reason, no)
		}
	}

	res := h.call(h.api.calendarEventSet, map[string]any{"destroy": []string{id, "x"}})
	if !strInArr(res["destroyed"], id) || h.get(id) != nil || len(s.events) != 0 || res["notDestroyed"].(map[string]any)["x"] == nil {
		t.Errorf("%v", res)
	}
	many := map[string]any{}
	for i := range maxEventsSet + 1 {
		many[fmt.Sprint(i)] = timed("calendarId", home)
	}
	if _, mErr := h.api.calendarEventSet(context.Background(), h.user, mustJSON(t, map[string]any{"create": many})); mErr == nil || mErr.Type != errRequestTooLarge {
		t.Errorf("%v", mErr)
	}
}

func TestOneDayOfARepeatingEvent(t *testing.T) {
	h := newCalHarness(t)
	_, home, _ := h.writable()
	object := h.event(mustID(t, home), "DTSTART:20260328T110000Z\nDTEND:20260328T120000Z\nRRULE:FREQ=DAILY;COUNT=3\nSUMMARY:Standup\nDESCRIPTION:Each day\nATTENDEE;CN=Bob;PARTSTAT=ACCEPTED:mailto:bob@example.com\nATTENDEE:urn:x\nORGANIZER;CN=Al:mailto:al@example.com")
	res := h.call(h.api.calendarEventBetween, map[string]any{"after": "2026-03-29T00:00:00Z", "before": "2026-03-30T00:00:00Z"})
	day := res["list"].([]any)[0].(map[string]any)
	e := h.get(day["id"].(string))
	no := h.call(h.api.calendarEventSet, map[string]any{"destroy": []string{day["id"].(string)}})["notDestroyed"].(map[string]any)[day["id"].(string)].(map[string]any)
	if no["reason"] != "repeats" {
		t.Errorf("one day of it: %v", no)
	}
	if !strings.HasPrefix(day["id"].(string), object.String()+".") || e == nil {
		t.Fatalf("%v: %v", day, e)
	}
	for p, v := range day {
		if fmt.Sprint(e[p]) != fmt.Sprint(v) {
			t.Errorf("%s: %v, and %v in the list", p, e[p], v)
		}
	}
	if e["notes"] != "Each day" || e["cannotChangeReason"] != "repeats" || e["cannotDeleteReason"] != "repeats" || e["guestsOmitted"] != 1.0 ||
		mustJSONString(t, e["guests"]) != `[{"email":"bob@example.com","name":"Bob","partstat":"ACCEPTED"}]` || mustJSONString(t, e["organizer"]) != `{"email":"al@example.com","name":"Al"}` {
		t.Errorf("%v", e)
	}
}

func TestAnInvitationIsPutIntoTheCalendar(t *testing.T) {
	h := newCalendarHarness(t)
	a, b := seedTwo(t, h.super)
	seedSendable(t, h.super, a, inviteeAddr, "")
	f := newFakeCalendars()
	WithCalendars(f)(h.api)
	cal := &calHarness{&apiHarness{store: h.store, api: h.api, super: h.super}, t, f, a.UserID}
	s, home, _ := cal.writable()
	first := ingestMail(t, h, a, inviteMail(icsSample(t, "google_request.ics"), inviteeAddr, "Invitation", "v0@example.com"))
	drafts := calRows(t, h, `SELECT count(*) FROM app.messages`)
	args := func(change ...any) json.RawMessage {
		o := map[string]any{"emailId": first.String(), "calendarId": home, "partstat": "accepted"}
		for i := 0; i < len(change); i += 2 {
			o[change[i].(string)] = change[i+1]
		}
		return mustJSON(t, o)
	}
	res := cal.call(h.api.calendarEventAddInvite, map[string]any{"emailId": first.String(), "calendarId": home, "partstat": "accepted"})
	id, _ := res["eventId"].(string)
	if res["outcome"] != "added" || id == "" || len(s.events) != 1 {
		t.Fatalf("%v", res)
	}
	if n := calRows(t, h, `SELECT count(*) FROM app.messages`); n != drafts {
		t.Errorf("a message was written: %d, before %d", n, drafts)
	}
	for _, c := range s.events {
		if raw := strings.ReplaceAll(string(c.Raw), "\r\n ", ""); !strings.Contains(raw, "SCHEDULE-AGENT=CLIENT") || strings.Contains(raw, "METHOD") {
			t.Errorf("%s", raw)
		}
	}
	if res := cal.call(h.api.calendarEventAddInvite, map[string]any{"emailId": first.String(), "calendarId": home, "partstat": "accepted"}); res["eventId"] != id || res["outcome"] == "added" || len(s.events) != 1 {
		t.Errorf("twice: %v", res)
	}
	cal.call(h.api.calendarEventSet, map[string]any{"destroy": []string{id}})
	if len(s.events) != 0 {
		t.Error("it can't be taken out again")
	}

	mine := strings.ReplaceAll(strings.Replace(icsSample(t, "google_request.ics"), "alice@example.com", inviteeAddr, 1), "UID:", "UID:mine-")
	fake := ingestMail(t, h, a, inviteMail(mine, inviteeAddr, "From you", "m@example.com"))
	reply := ingestMail(t, h, a, inviteMail(strings.Replace(icsSample(t, "google_request.ics"), "METHOD:REQUEST", "METHOD:CANCEL", 1), inviteeAddr, "Canceled", "c@example.com"))
	for name, c := range map[string]struct {
		raw  json.RawMessage
		want string
	}{
		"a no":              {args("partstat", "declined"), errInvalidArguments},
		"from oneself":      {args("emailId", fake.String()), errCannotAdd},
		"a cancellation":    {args("emailId", reply.String()), errCannotAdd},
		"canceled since":    {args(), errCannotAdd},
		"no such message":   {args("emailId", store.NewULID().String()), errInvalidArguments},
		"no such calendar":  {args("calendarId", store.NewULID().String()), errCannotAdd},
		"another's account": {args("accountId", b.UserID.String()), errAccountNotFound},
	} {
		if _, mErr := h.api.calendarEventAddInvite(context.Background(), a.UserID, c.raw); mErr == nil || mErr.Type != c.want {
			t.Errorf("%s: %+v, want %s", name, mErr, c.want)
		}
	}
	if len(s.events) != 0 {
		t.Errorf("%d events", len(s.events))
	}
}
