// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration && carddavlive

package calendar

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

// liveCalendar is the one the script made. Nextcloud puts an example event into its own.
func liveCalendar(d carddav.Discovery) string {
	for _, b := range d.Books {
		if strings.HasSuffix(b.URL, "/home/") {
			return b.URL
		}
	}
	return d.Books[0].URL
}

// Mailroom's copy follows a real server (scripts/carddav-live-test.sh).
func TestLiveCalendarSync(t *testing.T) {
	server, password := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER"), os.Getenv("MAILROOM_TEST_CARDDAV_PASSWORD")
	if server == "" {
		t.Skip("no live server")
	}
	f := newFixture(t, store.CalendarServer, password)
	c := &Connector{Keys: fixedKey{}, Transport: carddav.NewTransport([]string{"radicale", "nextcloud"})}
	d, err := c.Discover(f.ctx, server, "ada", password, nil)
	if err != nil || len(d.Books) == 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	url := liveCalendar(d)
	cal := f.calendar()
	cal.Href = url
	f.a.ServerURL = "https://" + server + "/"
	cl, err := carddav.NewCalendarClient(c.Transport, server, "ada", password, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := func(name string, saved, removed int, events string) {
		t.Helper()
		r, err := c.Sync(f.ctx, f.st, f.user, f.a, cal)
		if err != nil || r.Saved != saved || r.Removed != removed || r.NotFetched+r.Unreadable != 0 {
			t.Errorf("%s: %+v, %v; want %d saved, %d removed", name, r, err, saved, removed)
		}
		if got := f.january(); got != events {
			t.Errorf("%s: %q, want %q", name, got, events)
		}
	}
	event := func(uid, summary string) []byte {
		return crlf("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Mailroom//Test//EN\nBEGIN:VEVENT\nUID:" + uid +
			"\nDTSTAMP:20260101T000000Z\nDTSTART:20260105T090000Z\nDTEND:20260105T093000Z\nSUMMARY:" + summary + "\nEND:VEVENT\nEND:VCALENDAR\n")
	}
	want("an empty calendar", 0, 0, "")
	a, err := cl.Create(f.ctx, url, "sync-a.ics", event("sync-a", "Standup"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := cl.Create(f.ctx, url, "sync-b.ics", event("sync-b", "Review"))
	if err != nil {
		t.Fatal(err)
	}
	want("two new", 2, 0, "Review Standup")
	want("nothing new", 0, 0, "Review Standup")
	if a, err = cl.Save(f.ctx, a, event("sync-a", "Later")); err != nil {
		t.Fatal(err)
	}
	if err := cl.Delete(f.ctx, b); err != nil {
		t.Fatal(err)
	}
	want("one changed, one deleted", 1, 1, "Later")
	if err := cl.Delete(f.ctx, a); err != nil {
		t.Fatal(err)
	}
	want("none left", 0, 1, "")
}

// Writing at a real server, and the one answer to an invitation: a server that takes part in
// invitations notes on the organizer what became of the answer it sent.
func TestLiveWriting(t *testing.T) {
	server, password := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER"), os.Getenv("MAILROOM_TEST_CARDDAV_PASSWORD")
	if server == "" {
		t.Skip("no live server")
	}
	f := newFixture(t, store.CalendarServer, password)
	c := &Connector{Keys: fixedKey{}, Transport: carddav.NewTransport([]string{"radicale", "nextcloud"})}
	d, err := c.Discover(f.ctx, server, "ada", password, nil)
	if err != nil || len(d.Books) == 0 {
		t.Fatalf("%+v, %v", d, err)
	}
	url := liveCalendar(d)
	if _, err := f.super.Exec(f.ctx, `UPDATE app.calendars SET href = $2 WHERE user_id = $1`, f.user.String(), url); err != nil {
		t.Fatal(err)
	}
	if _, err := f.super.Exec(f.ctx, `UPDATE app.calendar_accounts SET server_url = $2 WHERE user_id = $1`, f.user.String(), "https://"+server+"/"); err != nil {
		t.Fatal(err)
	}
	w := &writing{f, c, nil}
	cal := f.calendar().ID
	cl, err := carddav.NewCalendarClient(c.Transport, server, "ada", password, nil)
	if err != nil {
		t.Fatal(err)
	}
	card := func(id ulid.ULID) string {
		t.Helper()
		var o store.CalendarObject
		f.tx(func(tx *store.UserTx) (err error) { o, _, err = tx.GetCalendarObject(f.ctx, id); return err })
		now, err := cl.Card(f.ctx, o.Href)
		if err != nil || now.Gone || now.Err != nil {
			t.Fatalf("%+v, %v", now, err)
		}
		return strings.ReplaceAll(string(now.Raw), "\r\n ", "")
	}

	id, err := c.AddEvent(f.ctx, f.st, f.user, cal, "form", draft("Lunch; with, Ada"))
	if err != nil || f.january() != "Lunch; with, Ada" {
		t.Fatalf("%v: %q", err, f.january())
	}
	if again, err := c.AddEvent(f.ctx, f.st, f.user, cal, "form", draft("Lunch")); err != nil || again != id || f.january() != "Lunch" {
		t.Errorf("the same form again: %v, %q", err, f.january())
	}
	old := w.mustRead(id).Version
	if err := c.ChangeEvent(f.ctx, f.st, f.user, id, old, Patch{Notes: ptr("Zwei\nZeilen: ü")}, time.UTC); err != nil || w.mustRead(id).Notes != "Zwei\nZeilen: ü" {
		t.Errorf("%v: %+v", err, w.mustRead(id))
	}
	if err := c.ChangeEvent(f.ctx, f.st, f.user, id, old, Patch{Title: ptr("x")}, time.UTC); !errors.Is(err, ErrEventChanged) {
		t.Errorf("an old version: %v", err)
	}
	if err := c.RemoveEvent(f.ctx, f.st, f.user, id); err != nil || f.january() != "" {
		t.Errorf("%v: %q", err, f.january())
	}

	in := Invited{Calendar: invitationOf(t, 1, "Plan", "alice@example.com"), Me: "me@example.net", Answer: ical.PartStatAccepted, Verified: true}
	id, outcome, err := c.AddInvite(f.ctx, f.st, f.user, cal, in)
	if err != nil || outcome != InviteAdded || f.january() != "Plan" {
		t.Fatalf("%q, %v: %q", outcome, err, f.january())
	}
	if raw := card(id); strings.Contains(raw, "SCHEDULE-STATUS") || !strings.Contains(raw, "SCHEDULE-AGENT=CLIENT") {
		t.Errorf("the server answered as well, or dropped the mark:\n%s", raw)
	}
	in.Answer = ical.PartStatTentative
	if _, outcome, err := c.AddInvite(f.ctx, f.st, f.user, cal, in); err != nil || outcome != InviteUpdated || strings.Contains(card(id), "SCHEDULE-STATUS") {
		t.Errorf("another answer: %q, %v", outcome, err)
	}
	if err := c.RemoveEvent(f.ctx, f.st, f.user, id); err != nil || f.january() != "" {
		t.Errorf("%v: %q", err, f.january())
	}

	if !strings.HasPrefix(server, "nextcloud") {
		return
	}
	// It answers when the person's own answer changes in an event that is still to come. With the
	// mark it doesn't, and without it does: so the mark is what keeps it from answering.
	next := time.Now().AddDate(0, 1, 0).UTC().Format("20060102")
	coming := parsed(t, "METHOD:REQUEST\nBEGIN:VEVENT\nUID:meeting-2\nSEQUENCE:1\nDTSTAMP:20260101T000000Z\nDTSTART:"+next+"T100000Z\nDTEND:"+next+"T110000Z\nSUMMARY:Next\nORGANIZER:mailto:alice@example.com\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:me@example.net\nEND:VEVENT")
	// The same for a stranger's list of guests with ada as the one who invites them.
	named := parsed(t, "METHOD:REQUEST\nBEGIN:VEVENT\nUID:meeting-3\nSEQUENCE:1\nDTSTAMP:20260101T000000Z\nDTSTART:"+next+"T100000Z\nDTEND:"+next+"T110000Z\nSUMMARY:Trap\nORGANIZER:mailto:me@example.net\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:bob@example.com\nATTENDEE:mailto:team@example.net\nEND:VEVENT")
	for name, marked := range map[string]bool{"guests": true, "guests-control": false} {
		raw, err := accept(named, "team@example.net", ical.PartStatAccepted, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !marked {
			raw = []byte(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n ", ""), ";SCHEDULE-AGENT=CLIENT", ""))
		}
		made, err := cl.Create(f.ctx, url, name+".ics", raw)
		if err != nil {
			t.Fatal(name, err)
		}
		if invited := strings.Contains(string(made.Raw), "SCHEDULE-STATUS"); invited == marked {
			t.Errorf("%s: the server invited them: %v\n%s", name, invited, made.Raw)
		}
		if err := cl.Delete(f.ctx, made); err != nil {
			t.Error(name, err)
		}
	}
	for name, marked := range map[string]bool{"marked": true, "control": false} {
		event := func(answer string) []byte {
			raw, err := accept(coming, "me@example.net", answer, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if marked {
				return raw
			}
			return []byte(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n ", ""), ";SCHEDULE-AGENT=CLIENT", ""))
		}
		made, err := cl.Create(f.ctx, url, name+".ics", event(ical.PartStatTentative))
		if err != nil {
			t.Fatal(name, err)
		}
		if made, err = cl.Save(f.ctx, made, event(ical.PartStatAccepted)); err != nil {
			t.Fatal(name, err)
		}
		if answered := strings.Contains(string(made.Raw), "SCHEDULE-STATUS"); answered == marked {
			t.Errorf("%s: the server answered: %v\n%s", name, answered, made.Raw)
		}
		if err := cl.Delete(f.ctx, made); err != nil {
			t.Error(name, err)
		}
	}
}
