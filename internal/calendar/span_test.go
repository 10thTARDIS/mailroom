// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"encoding/json"
	"os"
	"testing"
	"time"
	_ "time/tzdata"

	"mailroom/internal/ical"
)

// holds checks that a window outside of the span is empty, and reports the span.
func holds(t *testing.T, name string, cal *ical.Component) (time.Time, *time.Time) {
	t.Helper()
	first, last, ok := Span(cal)
	if !ok {
		t.Fatalf("%s: no span", name)
	}
	for _, zone := range []*time.Location{time.UTC, time.FixedZone("", 14*3600), time.FixedZone("", -12*3600)} {
		if res := Occurrences(cal, first.AddDate(-60, 0, 0), first, zone); len(res.Occurrences) > 0 {
			t.Errorf("%s: %v is before the span, which starts at %v", name, res.Occurrences[0].Start, first)
		}
		if last == nil {
			continue
		}
		if res := Occurrences(cal, last.Add(time.Second), last.AddDate(60, 0, 0), zone); len(res.Occurrences) > 0 || res.Incomplete {
			t.Errorf("%s: %+v is after the span, which ends at %v", name, res, *last)
		}
	}
	return first, last
}

// A span that is too narrow hides an event without a word, so every rule of the other
// program's list is tried, with ends of its own.
func TestNothingHappensOutsideTheSpan(t *testing.T) {
	raw, err := os.ReadFile("testdata/rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Rule, Start string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	ended := 0
	for _, c := range cases {
		for _, kind := range []struct{ name, start string }{
			{"zone", "DTSTART;TZID=Pacific/Kiritimati:" + c.Start + "T233000\nDTEND;TZID=Pacific/Pago_Pago:" + c.Start + "T234500"},
			{"date", "DTSTART;VALUE=DATE:" + c.Start},
			{"floating", "DTSTART:" + c.Start + "T003000\nDURATION:P3D"},
		} {
			cal := parsed(t, eventOf(kind.start+"\nRRULE:"+c.Rule))
			if _, last := holds(t, kind.name+" "+c.Rule, cal); last != nil {
				ended++
			}
		}
	}
	if ended == 0 {
		t.Error("no rule with an end was tried")
	}
}

func TestSpans(t *testing.T) {
	for _, c := range []struct {
		name, event string
		first, last string // "" for no end
	}{
		{"one", eventOf("DTSTART:20260105T090000Z\nDTEND:20260105T100000Z"), "2026-01-04T09:00", "2026-01-08T10:00"},
		{"a day", eventOf("DTSTART;VALUE=DATE:20260105"), "2026-01-04", "2026-01-07"},
		{"for ever", eventOf("DTSTART:20260105T090000Z\nRRULE:FREQ=DAILY"), "2026-01-04T09:00", ""},
		{"counted", eventOf("DTSTART:20260105T090000Z\nRRULE:FREQ=DAILY;COUNT=3"), "2026-01-04T09:00", ""},
		{"a rule not followed", eventOf("DTSTART:20260105T090000Z\nRRULE:FREQ=HOURLY;UNTIL=20260106T000000Z"), "2026-01-04T09:00", ""},
		{"until", eventOf("DTSTART:20260105T090000Z\nRRULE:FREQ=DAILY;UNTIL=20260110T090000Z"), "2026-01-04T09:00", "2026-01-13T09:00"},
		{"dates of its own", eventOf("DTSTART:20260105T090000Z\nRDATE:20250101T090000Z,20270101T090000Z"), "2024-12-31T09:00", "2027-01-03T09:00"},
		{"moved far away", eventOf("DTSTART:20260105T090000Z\nRRULE:FREQ=DAILY;UNTIL=20260110T090000Z") +
			"BEGIN:VEVENT\nUID:a\nRECURRENCE-ID:20260106T090000Z\nDTSTART:20280106T090000Z\nEND:VEVENT\n" +
			"BEGIN:VEVENT\nUID:a\nRECURRENCE-ID:20260107T090000Z\nDTSTART:20240106T090000Z\nEND:VEVENT\n", "2024-01-05T09:00", "2028-01-08T09:00"},
	} {
		first, last := holds(t, c.name, parsed(t, c.event))
		if !first.Equal(at(t, c.first)) {
			t.Errorf("%s: starts %v, want %s", c.name, first, c.first)
		}
		if (last == nil) != (c.last == "") || last != nil && !last.Equal(at(t, c.last)) {
			t.Errorf("%s: ends %v, want %q", c.name, last, c.last)
		}
	}
	if _, _, ok := Span(parsed(t, eventOf("DTSTART:nonsense"))); ok {
		t.Error("an event without a start has a span")
	}
	if _, _, ok := Span(parsed(t, "BEGIN:VTODO\nUID:a\nEND:VTODO")); ok {
		t.Error("a task has a span")
	}
}
