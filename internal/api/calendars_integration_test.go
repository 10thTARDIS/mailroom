// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/calendar"
	"mailroom/internal/carddav"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

// fakeCalendars is a server with one user, ada, and links that all work. What is stored is
// sealed and opened for real.
type fakeCalendars struct {
	calendar.Connector
	password string
	needs    string
	err      error
	found    []carddav.Book
	name     string // what a link's calendar calls itself
	asked    []string
}

func newFakeCalendars() *fakeCalendars {
	return &fakeCalendars{Connector: calendar.Connector{Keys: fakeMasterKeys{}}, password: "s3cret-app-password",
		found: []carddav.Book{{URL: "https://dav.example.com/ada/home/", Name: "Home", Color: "#aabbcc"}, {URL: "https://dav.example.com/ada/work/", Name: "Work", ReadOnly: true}}}
}

func (f *fakeCalendars) Discover(_ context.Context, server, username, password string, allowed []string) (carddav.Discovery, error) {
	f.asked = append(f.asked, fmt.Sprintf("%s %s %s %v", server, username, password, allowed))
	switch {
	case f.err != nil:
		return carddav.Discovery{}, f.err
	case f.needs != "" && !slices.Contains(allowed, f.needs):
		return carddav.Discovery{}, &carddav.HostError{Host: f.needs}
	case password != f.password:
		return carddav.Discovery{}, carddav.ErrPassword
	}
	return carddav.Discovery{Home: server + username + "/", Books: f.found}, nil
}

func (f *fakeCalendars) Try(_ context.Context, link string) (string, error) {
	f.asked = append(f.asked, link)
	return f.name, f.err
}

type calHarness struct {
	*apiHarness
	t    *testing.T
	f    *fakeCalendars
	user ulid.ULID
}

func newCalHarness(t *testing.T) *calHarness {
	h := newAPIHarness(t)
	a, _ := seedTwo(t, h.super)
	f := newFakeCalendars()
	WithCalendars(f)(h.api)
	return &calHarness{h, t, f, a.UserID}
}

// call checks each answer for the secrets, whatever was asked.
func (h *calHarness) call(fn methodFn, args map[string]any) map[string]any {
	h.t.Helper()
	res := call(h.t, fn, h.user, args)
	if s := mustJSONString(h.t, res); strings.Contains(s, h.f.password) || strings.Contains(s, "private-123") {
		h.t.Errorf("the answer holds a secret: %s", s)
	}
	return res
}

func (h *calHarness) create(o map[string]any) (made, refused map[string]any) {
	h.t.Helper()
	res := h.call(h.api.calendarAccountSet, map[string]any{"create": map[string]any{"n": o}})
	made, _ = res["created"].(map[string]any)["n"].(map[string]any)
	refused, _ = res["notCreated"].(map[string]any)["n"].(map[string]any)
	return made, refused
}

func (h *calHarness) update(fn methodFn, id string, patch map[string]any) (refused map[string]any) {
	h.t.Helper()
	res := h.call(fn, map[string]any{"update": map[string]any{id: patch}})
	refused, _ = res["notUpdated"].(map[string]any)[id].(map[string]any)
	if _, ok := res["updated"].(map[string]any)[id]; ok == (refused != nil) {
		h.t.Errorf("neither updated nor refused, or both: %v", res)
	}
	return refused
}

func (h *calHarness) list(fn methodFn) (out []map[string]any) {
	h.t.Helper()
	for _, o := range h.call(fn, map[string]any{})["list"].([]any) {
		out = append(out, o.(map[string]any))
	}
	return out
}

func server(change ...any) map[string]any {
	o := map[string]any{"serverUrl": "dav.example.com", "username": "ada", "password": "s3cret-app-password"}
	for i := 0; i < len(change); i += 2 {
		o[change[i].(string)] = change[i+1]
	}
	return o
}

func TestConnectingACalendarServer(t *testing.T) {
	h := newCalHarness(t)
	for reason, err := range map[string]error{
		"password": carddav.ErrPassword, "authMethod": carddav.ErrAuthMethod, "notFound": carddav.ErrNotFound,
		"insecure": carddav.ErrInsecure, "privateAddress": fmt.Errorf("%w (dav.example.com)", carddav.ErrPrivateAddress),
		"unreachable": errors.New("dial tcp 10.0.0.7:443: connection refused"),
	} {
		h.f.err = err
		_, no := h.create(server())
		if no["type"] != setValidationFailed || no["reason"] != reason || strings.Contains(mustJSONString(t, no), "10.0.0.7") || strings.Contains(mustJSONString(t, no), "address book") {
			t.Errorf("%s: %v", reason, no)
		}
	}
	h.f.err = nil
	for prop, o := range map[string]map[string]any{
		"serverUrl": server("serverUrl", "http://dav.example.com"), "username": server("username", "a:b"),
		"password": server("password", ""), "name": server("name", " "), "allowedHosts": server("allowedHosts", []string{"https://x.example/"}),
		"homeUrl": server("homeUrl", "https://x.example/"), "mailAccountId": server("mailAccountId", "x"),
	} {
		before := len(h.f.asked)
		if _, no := h.create(o); no["type"] != setInvalidProps || !strings.Contains(mustJSONString(t, no["properties"]), prop) || len(h.f.asked) != before {
			t.Errorf("%s: %v, want invalidProperties naming it and no sign-in", prop, no)
		}
	}
	h.f.needs = "cal.example.net"
	if _, no := h.create(server()); no["reason"] != "host" || no["host"] != h.f.needs {
		t.Errorf("another host: %v", no)
	}
	if n := len(h.list(h.api.calendarAccountGet)); n != 0 {
		t.Fatalf("%d accounts stored by refused sign-ins", n)
	}
	made, no := h.create(server("allowedHosts", []string{"Cal.Example.net"}))
	if made == nil || made["name"] != "dav.example.com" || made["kind"] != "server" || made["state"] != "ok" || made["serverUrl"] != "https://dav.example.com/" {
		t.Fatalf("created %v, refused %v", made, no)
	}
	id := made["id"].(string)
	all := h.list(h.api.calendarGet)
	if len(all) != 2 || all[0]["name"] != "Home" || all[0]["color"] != "#aabbcc" || all[0]["syncEnabled"] != false || all[0]["isShown"] != true ||
		all[1]["color"] != nil || all[1]["isReadOnly"] != true || all[1]["calendarAccountId"] != id {
		t.Errorf("calendars = %v", all)
	}
	if _, no := h.create(server("allowedHosts", []string{h.f.needs})); no["type"] != setAlreadyExists || no["existingId"] != id {
		t.Errorf("connecting twice: %v", no)
	}

	// Sealed, and only for this row.
	var ct []byte
	if err := h.super.QueryRow(context.Background(), `SELECT secret_ct FROM app.calendar_accounts WHERE id = $1`, id).Scan(&ct); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ct), h.f.password) {
		t.Error("the password is stored as it is")
	}

	// A stored password goes to one more host only when the server asked for that one.
	set := h.api.calendarAccountSet
	if no := h.update(set, id, map[string]any{"allowedHosts": []string{"evil.example.org"}}); no["type"] != setInvalidProps {
		t.Errorf("a host nobody asked for: %v", no)
	}
	if last := h.f.asked[len(h.f.asked)-1]; strings.Contains(last, "evil") {
		t.Errorf("signed in with %q", last)
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.calendar_accounts SET state = 'needs_host', state_detail = 'new.example.org' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	h.f.needs = "new.example.org"
	if got := h.list(h.api.calendarAccountGet)[0]; got["state"] != "needsHost" || got["stateDetail"] != "new.example.org" {
		t.Errorf("waiting: %v", got)
	}
	if no := h.update(set, id, map[string]any{"allowedHosts": []string{"new.example.org"}}); no != nil {
		t.Errorf("the host it asked for: %v", no)
	}
	if last := h.f.asked[len(h.f.asked)-1]; last != "https://dav.example.com/ ada "+h.f.password+" [new.example.org]" {
		t.Errorf("signed in with %q", last)
	}
	if no := h.update(set, id, map[string]any{"password": "wrong"}); no["reason"] != "password" {
		t.Errorf("a wrong new password: %v", no)
	}
	for _, p := range []string{"serverUrl", "username", "link"} {
		if no := h.update(set, id, map[string]any{p: "https://evil.example.org"}); no["type"] != setInvalidProps {
			t.Errorf("changing %s: %v", p, no)
		}
	}
	before := len(h.f.asked)
	if no := h.update(set, id, map[string]any{"name": "Mine"}); no != nil || len(h.f.asked) != before || h.list(h.api.calendarAccountGet)[0]["name"] != "Mine" {
		t.Errorf("a new name: %v, %d sign-ins", no, len(h.f.asked)-before)
	}

	// Which calendars.
	cal := all[0]["id"].(string)
	for _, patch := range []map[string]any{{"name": true}, {"syncEnabled": nil}, {"syncEnabled": true, "isReadOnly": false}} {
		if no := h.update(h.api.calendarSet, cal, patch); no["type"] != setInvalidProps {
			t.Errorf("%v: %v", patch, no)
		}
	}
	if no := h.update(h.api.calendarSet, cal, map[string]any{"syncEnabled": "yes"}); no["type"] != setInvalidPatch {
		t.Errorf("not a yes or no: %v", no)
	}
	if no := h.update(h.api.calendarSet, cal, map[string]any{"syncEnabled": true, "isShown": false}); no != nil {
		t.Error(no)
	}
	if c := h.list(h.api.calendarGet)[0]; c["syncEnabled"] != true || c["isShown"] != false {
		t.Errorf("after switching: %v", c)
	}
	res := h.call(h.api.calendarSet, map[string]any{"create": map[string]any{"n": map[string]any{}}, "destroy": []string{cal}})
	if !mapHasKey(res, "notCreated", "n") || !mapHasKey(res, "notDestroyed", cal) {
		t.Errorf("making and deleting calendars: %v", res)
	}
	res = h.call(set, map[string]any{"destroy": []string{id, "nope"}})
	if !strInArr(res["destroyed"], id) || !mapHasKey(res, "notDestroyed", "nope") || len(h.list(h.api.calendarGet)) != 0 {
		t.Errorf("disconnecting: %v", res)
	}
}

func TestSubscribingToALink(t *testing.T) {
	h := newCalHarness(t)
	const link = "webcal://Cal.Example.com/private-123/basic.ics"
	for _, bad := range []any{"http://cal.example.com/private-123", "cal.example.com", "", 7, "https://cal.example.com/private-123\n"} {
		if _, no := h.create(map[string]any{"link": bad}); no["type"] != setInvalidProps {
			t.Errorf("%v: %v", bad, no)
		}
	}
	if _, no := h.create(server("link", link)); no["type"] != setInvalidProps {
		t.Errorf("a link and a password: %v", no)
	}
	if len(h.f.asked) != 0 {
		t.Errorf("asked %v", h.f.asked)
	}
	for reason, err := range map[string]error{"link": carddav.ErrLinkRefused, "notACalendar": calendar.ErrNotACalendar,
		"tooLarge": carddav.ErrFeedTooLarge, "privateAddress": carddav.ErrPrivateAddress} {
		h.f.err = err
		if _, no := h.create(map[string]any{"link": link}); no["reason"] != reason {
			t.Errorf("%s: %v", reason, no)
		}
	}
	h.f.err, h.f.name = nil, "Holidays"
	made, no := h.create(map[string]any{"link": link})
	if made == nil || made["kind"] != "link" || made["name"] != "Holidays" || made["serverUrl"] != "https://cal.example.com" || made["username"] != "" {
		t.Fatalf("subscribed %v, refused %v", made, no)
	}
	id := made["id"].(string)
	if c := h.list(h.api.calendarGet)[0]; c["syncEnabled"] != true || c["isReadOnly"] != true || c["name"] != "Holidays" {
		t.Errorf("its calendar: %v", c)
	}
	// The same one under its other name.
	if _, no := h.create(map[string]any{"link": "https://cal.example.com/private-123/basic.ics#x"}); no["type"] != setAlreadyExists || no["existingId"] != id {
		t.Errorf("twice: %v", no)
	}
	// Another one from the same host, without a name of its own.
	h.f.name = ""
	if made, no := h.create(map[string]any{"link": "https://cal.example.com/private-123/other.ics"}); made["name"] != "cal.example.com" {
		t.Errorf("a second one: %v, %v", made, no)
	}
	if no := h.update(h.api.calendarAccountSet, id, map[string]any{"link": "https://new.example.com/private-123.ics", "name": "Days off"}); no != nil {
		t.Error(no)
	}
	h.tx(func(tx *store.UserTx) error {
		a, _, err := tx.GetCalendarAccount(context.Background(), mustID(t, id))
		if got, oerr := h.f.OpenSecret(context.Background(), h.user, a); oerr != nil || got != "https://new.example.com/private-123.ics" || a.ServerURL != "https://new.example.com" || a.Name != "Days off" {
			t.Errorf("after the change: %q, %+v, %v", got, a, oerr)
		}
		return err
	})
	for _, p := range []string{"password", "allowedHosts"} {
		if no := h.update(h.api.calendarAccountSet, id, map[string]any{p: map[string]any{"password": "x", "allowedHosts": []string{}}[p]}); no["type"] != setInvalidProps {
			t.Errorf("%s of a link: %v", p, no)
		}
	}
}

func mustID(t *testing.T, s string) ulid.ULID {
	t.Helper()
	id, err := ulid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (h *calHarness) tx(fn func(tx *store.UserTx) error) {
	h.t.Helper()
	if err := h.api.store.UserTx(context.Background(), h.user, fn); err != nil {
		h.t.Fatal(err)
	}
}

// event stores one in a calendar, as a sync does.
func (h *calHarness) event(cal ulid.ULID, lines string) ulid.ULID {
	h.t.Helper()
	raw := []byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:" + store.NewULID().String() + "\r\n" + strings.ReplaceAll(lines, "\n", "\r\n") + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	seal, err := calendar.NewSealer(context.Background(), fakeMasterKeys{}, h.user)
	if err != nil {
		h.t.Fatal(err)
	}
	defer seal.Close()
	o := store.CalendarObject{ID: store.NewULID()}
	o.Href = o.ID.String()
	if o.RawCT, err = seal.SealEvent(o.ID, raw); err != nil {
		h.t.Fatal(err)
	}
	parsed, err := ical.Parse(raw)
	if err != nil {
		h.t.Fatal(err)
	}
	first, last, _ := calendar.Span(parsed)
	o.First, o.Last = &first, last
	h.tx(func(tx *store.UserTx) error {
		return tx.ChangeCalendarObjects(context.Background(), cal, 0, []store.CalendarObject{o}, nil)
	})
	return o.ID
}

func TestWhatHappensBetween(t *testing.T) {
	h := newCalHarness(t)
	if _, no := h.create(server()); no != nil {
		t.Fatal(no)
	}
	var home, work ulid.ULID
	for i, c := range h.list(h.api.calendarGet) {
		id := c["id"].(string)
		if no := h.update(h.api.calendarSet, id, map[string]any{"syncEnabled": true}); no != nil {
			t.Fatal(no)
		}
		*[]*ulid.ULID{&home, &work}[i] = mustID(t, id)
	}
	standup := h.event(home, "DTSTART;TZID=Europe/Berlin:20260327T090000\nDTEND;TZID=Europe/Berlin:20260327T093000\nRRULE:FREQ=DAILY\nSUMMARY:Standup\\, short\nLOCATION:Room 1")
	h.event(work, "DTSTART;VALUE=DATE:20260328\nSUMMARY:Holiday\nTRANSP:TRANSPARENT")
	h.event(work, "DTSTART:20260328T080000\nSUMMARY:Breakfast")
	h.event(work, "DTSTART:20260401T080000Z\nSUMMARY:Later")

	between := func(args map[string]any) (string, map[string]any) {
		t.Helper()
		for k, v := range map[string]any{"after": "2026-03-28T00:00:00Z", "before": "2026-03-30T00:00:00Z", "timeZone": "America/New_York"} {
			if _, ok := args[k]; !ok {
				args[k] = v
			}
		}
		res := h.call(h.api.calendarEventBetween, args)
		var out []string
		for _, e := range res["list"].([]any) {
			m := e.(map[string]any)
			out = append(out, fmt.Sprintf("%v %v-%v", m["title"], m["start"], m["end"]))
		}
		return strings.Join(out, "\n"), res
	}
	got, res := between(map[string]any{})
	// The clocks in Berlin change on March 29, and breakfast is at eight wherever they are.
	if want := "Holiday 2026-03-28-2026-03-29\n" +
		"Standup, short 2026-03-28T08:00:00Z-2026-03-28T08:30:00Z\n" +
		"Breakfast 2026-03-28T12:00:00Z-2026-03-28T12:00:00Z\n" +
		"Standup, short 2026-03-29T07:00:00Z-2026-03-29T07:30:00Z"; got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if fmt.Sprint(res["incompleteCalendarIds"]) != "[]" {
		t.Error("said to be incomplete")
	}
	first, second := res["list"].([]any)[0].(map[string]any), res["list"].([]any)[1].(map[string]any)
	if first["isAllDay"] != true || first["isFree"] != true || first["isRecurring"] != false || first["calendarId"] != work.String() {
		t.Errorf("the holiday: %v", first)
	}
	if uid, _ := first["uid"].(string); len(uid) != 26 || uid == second["uid"] {
		t.Errorf("the identifiers in the calendar: %v, %v", first["uid"], second["uid"])
	}
	if second["id"] != standup.String()+".2026-03-28T08:00:00Z" || second["location"] != "Room 1" || second["isRecurring"] != true || second["isAllDay"] != false {
		t.Errorf("the standup: %v", second)
	}
	if got, _ := between(map[string]any{"calendarIds": []string{home.String(), "gone"}}); strings.Contains(got, "Holiday") || !strings.Contains(got, "Standup") {
		t.Errorf("one calendar: %s", got)
	}
	if got, _ := between(map[string]any{"calendarIds": []string{}}); got != "" {
		t.Errorf("no calendar: %s", got)
	}

	// The state is the calendars', so a client knows whether an answer is out of date.
	was := res["calendarState"]
	h.event(home, "DTSTART:20260328T200000Z\nRRULE:FREQ=HOURLY\nSUMMARY:Odd")
	got, res = between(map[string]any{})
	if res["calendarState"] == was || fmt.Sprint(res["incompleteCalendarIds"]) != fmt.Sprint([]string{home.String()}) || strings.Count(got, "Odd") != 1 {
		t.Errorf("an event that can't be followed: %v, %v, %s", res["calendarState"], res["incompleteCalendarIds"], got)
	}
	changes := h.call(h.api.calendarChanges, map[string]any{"sinceState": was})
	if !strInArr(changes["updated"], home.String()) || strInArr(changes["updated"], work.String()) {
		t.Errorf("changes: %v", changes)
	}

	for name, args := range map[string]map[string]any{
		"no times": {"after": nil, "before": nil}, "backwards": {"after": "2026-04-01T00:00:00Z"}, "too long": {"before": "2027-01-01T00:00:00Z"},
		"no such zone": {"timeZone": "Mars/Olympus"}, "a path": {"timeZone": "../../etc/passwd"}, "the server's": {"timeZone": "Local"},
	} {
		full := map[string]any{"after": "2026-03-28T00:00:00Z", "before": "2026-03-30T00:00:00Z"}
		for k, v := range args {
			full[k] = v
		}
		if _, mErr := h.api.calendarEventBetween(context.Background(), h.user, mustJSON(t, full)); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %+v", name, mErr)
		}
	}
}

func TestAServerWithoutCalendars(t *testing.T) {
	h := newCalHarness(t)
	if err := h.api.validateUsing([]string{capCore, capCalendars}); err != nil {
		t.Error(err)
	}
	h.api.calendars = nil
	if err := h.api.validateUsing([]string{capCore, capCalendars}); err == nil {
		t.Error("it accepts the capability")
	}
	for name, fn := range h.api.methods {
		if methodCapabilities[name] != capCalendars {
			continue
		}
		if _, mErr := fn(context.Background(), h.user, json.RawMessage(`{}`)); mErr == nil || mErr.Type != errForbidden {
			t.Errorf("%s: %+v", name, mErr)
		}
	}
}

// probeCalendar: A reads, changes and deletes B's calendars and events. B's own calls show that
// they are there.
func probeCalendar(t *testing.T, h *rlsHarness, a, b rlsUser, method string) {
	t.Helper()
	f := newFakeCalendars()
	WithCalendars(f)(h.api)
	hb := &calHarness{h.apiHarness, t, f, b.UserID}
	made, no := hb.create(server("name", "B-secret-account"))
	if made == nil {
		t.Fatal(no)
	}
	account := made["id"].(string)
	defer hb.call(h.api.calendarAccountSet, map[string]any{"destroy": []string{account}}) // the next probe has the same B
	cal := hb.list(h.api.calendarGet)[0]["id"].(string)
	hb.update(h.api.calendarSet, cal, map[string]any{"syncEnabled": true})
	event := hb.event(mustID(t, cal), "DTSTART:20260328T080000Z\nSUMMARY:B-secret-event").String()
	srv := newEventServer()
	f.Events = srv
	window := map[string]any{"after": "2026-03-28T00:00:00Z", "before": "2026-03-30T00:00:00Z"}
	look := func() string {
		return string(mustJSON(t, []any{hb.list(h.api.calendarAccountGet), hb.list(h.api.calendarGet), hb.call(h.api.calendarEventBetween, window)}))
	}
	before := look()
	if !strings.Contains(before, "B-secret-event") {
		t.Fatalf("B doesn't see the event: %s", before)
	}
	run := func(args map[string]any) map[string]any {
		t.Helper()
		res, mErr := invokeAs(t, h, method, a.UserID, args)
		if mErr != nil {
			t.Fatalf("%v: %+v", args, mErr)
		}
		if s := string(mustJSON(t, res)); strings.Contains(s, "B-secret") {
			t.Errorf("A is told %s", s)
		}
		return res
	}
	if _, mErr := invokeAs(t, h, method, a.UserID, map[string]any{"accountId": b.UserID.String(), "sinceState": "s:0", "after": window["after"], "before": window["before"]}); mErr == nil || mErr.Type != errAccountNotFound {
		t.Errorf("naming B's account: %+v, want accountNotFound", mErr)
	}
	switch method {
	case "CalendarAccount/get", "Calendar/get":
		id := map[string]string{"CalendarAccount/get": account, "Calendar/get": cal}[method]
		if res := run(map[string]any{}); len(res["list"].([]any)) != 0 {
			t.Errorf("A has %v", res)
		}
		if res := run(map[string]any{"ids": []string{id}}); !strInArr(res["notFound"], id) {
			t.Errorf("%v", res)
		}
	case "CalendarAccount/changes", "Calendar/changes":
		if s := string(mustJSON(t, run(map[string]any{"sinceState": "s:0"}))); strings.Contains(s, account) || strings.Contains(s, cal) {
			t.Errorf("A is told %s", s)
		}
	case "CalendarAccount/set":
		asked := len(f.asked)
		for _, patch := range []map[string]any{{"name": rlsSentinel}, {"allowedHosts": []string{}}, {"password": f.password}} {
			assertSetRefused(t, method, run(map[string]any{"update": map[string]any{account: patch}, "destroy": []string{account}}), account)
		}
		if len(f.asked) != asked {
			t.Error("A signed in with B's account")
		}
	case "Calendar/set":
		assertSetRefused(t, method, run(map[string]any{"update": map[string]any{cal: map[string]any{"syncEnabled": false}}}), cal)
	case "CalendarEvent/between":
		for _, ids := range []any{nil, []string{cal}} {
			if res := run(map[string]any{"after": window["after"], "before": window["before"], "calendarIds": ids}); len(res["list"].([]any)) != 0 {
				t.Errorf("A sees %v", res)
			}
		}
	case "CalendarEvent/get":
		if hb.get(event) == nil {
			t.Fatal("B can't read it")
		}
		if res := run(map[string]any{"ids": []string{event}}); len(res["list"].([]any)) != 0 || !strInArr(res["notFound"], event) {
			t.Errorf("A sees %v", res)
		}
	case "CalendarEvent/set":
		version := hb.get(event)["version"]
		res := run(map[string]any{"create": map[string]any{"n": timed("calendarId", cal)}, "destroy": []string{event},
			"update": map[string]any{event: map[string]any{"version": version, "title": rlsSentinel}}})
		assertSetRefused(t, method, res, event)
		if res["notCreated"].(map[string]any)["n"] == nil {
			t.Errorf("A wrote to B's calendar: %v", res)
		}
	case "CalendarEvent/addInvite":
		if _, mErr := invokeAs(t, h, method, a.UserID, map[string]any{"emailId": b.MessageID.String(), "calendarId": cal, "partstat": "accepted"}); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("B's message: %+v", mErr)
		}
	default:
		t.Fatalf("no probe for %s", method)
	}
	if srv.n != 0 {
		t.Errorf("A wrote to B's server %d times", srv.n)
	}
	if now := look(); now != before {
		t.Errorf("B's calendars changed\nfrom %s\nto   %s", before, now)
	}
}
