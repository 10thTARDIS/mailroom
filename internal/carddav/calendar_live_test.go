// SPDX-License-Identifier: AGPL-3.0-only

//go:build carddavlive

package carddav

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const liveEvent = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Mailroom//Test//EN\r\nBEGIN:VEVENT\r\nUID:live-1\r\nDTSTAMP:20260101T000000Z\r\n" +
	"DTSTART;TZID=Europe/Berlin:20260302T090000\r\nDTEND;TZID=Europe/Berlin:20260302T093000\r\nRRULE:FREQ=WEEKLY;COUNT=5\r\nSUMMARY:Standup\r\nX-OURS:kept\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

// The whole life of an event: found, made, seen by another connection, changed and deleted.
func TestLiveCalendar(t *testing.T) {
	ctx := context.Background()
	server := liveServer(t)
	connect := func(password string) *Client {
		t.Helper()
		c, err := NewCalendarClient(NewTransport([]string{"radicale"}), server, "ada", password, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if _, err := connect("wrong-password").Discover(ctx); !errors.Is(err, ErrPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	c := connect("right-password")
	d, err := c.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	home := "https://" + server + "/ada/calendar/"
	// Not the address books, and not the list of tasks.
	if want := []Book{{URL: home, Name: "Calendar", Color: "#ff8800"}}; !slices.Equal(d.Books, want) {
		t.Fatalf("found %+v, not %+v", d.Books, want)
	}
	before, err := c.Changes(ctx, home, "")
	if err != nil || !before.Complete || len(before.Cards) != 0 {
		t.Fatalf("%+v, %v", before, err)
	}
	made, err := c.Create(ctx, home, "live-1.ics", []byte(liveEvent))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(made.Raw), "X-OURS:kept") || made.ETag == "" {
		t.Errorf("made %+v", made)
	}
	if _, err := c.Create(ctx, home, "live-1.ics", []byte(liveEvent)); !errors.Is(err, ErrChanged) {
		t.Errorf("made twice: %v", err)
	}
	now, err := connect("right-password").Changes(ctx, home, before.Token)
	if err != nil || len(now.Cards) != 1 || now.Cards[0].URL != made.URL {
		t.Fatalf("%+v, %v", now, err)
	}
	seen := 0
	if err := c.Cards(ctx, home, []string{made.URL}, func(x Card) error {
		seen++
		if x.Err != nil || !strings.Contains(string(x.Raw), "RRULE:FREQ=WEEKLY;COUNT=5") {
			t.Errorf("%+v", x)
		}
		return nil
	}); err != nil || seen != 1 {
		t.Fatal(err, seen)
	}
	saved, err := c.Save(ctx, made, []byte(strings.Replace(string(made.Raw), "SUMMARY:Standup", "SUMMARY:Later", 1)))
	if err != nil || !strings.Contains(string(saved.Raw), "SUMMARY:Later") {
		t.Fatalf("%+v, %v", saved, err)
	}
	// The version from before the change is not good for another one.
	if _, err := c.Save(ctx, made, made.Raw); !errors.Is(err, ErrChanged) {
		t.Errorf("written over a newer version: %v", err)
	}
	if err := c.Delete(ctx, made); !errors.Is(err, ErrChanged) {
		t.Errorf("deleted a newer version: %v", err)
	}
	if err := c.Delete(ctx, saved); err != nil {
		t.Fatal(err)
	}
	after, err := c.Changes(ctx, home, now.Token)
	if err != nil || !slices.Contains(after.Gone, made.URL) {
		t.Errorf("%+v, %v", after, err)
	}
}
