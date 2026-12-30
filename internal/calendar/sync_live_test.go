// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration && carddavlive

package calendar

import (
	"os"
	"testing"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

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
	url := d.Books[0].URL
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
