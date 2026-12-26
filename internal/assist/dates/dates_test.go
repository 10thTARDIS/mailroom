// SPDX-License-Identifier: AGPL-3.0-only

package dates

import (
	"strings"
	"testing"
	"time"
)

func TestFind(t *testing.T) {
	auckland, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	wed := time.Date(2026, 3, 4, 9, 30, 0, 0, time.UTC) // a Wednesday
	for _, c := range []struct {
		text string
		sent time.Time
		want string
	}{
		{"by 2026-03-06.", wed, "2026-03-06"},
		{"on 6 March 2026", wed, "2026-03-06"},
		{"on the 6th of March", wed, "2026-03-06"},
		{"March 6, 2026 and March 9th", wed, "2026-03-06 2026-03-09"},
		{"am 6. März 2026", wed, "2026-03-06"},
		{"le 1er mars 2026", wed, "2026-03-01"},
		{"el 6 de marzo de 2026", wed, "2026-03-06"},
		{"bis 06.03.2026", wed, "2026-03-06"},
		{"am 6.3. um 14 Uhr", wed, "2026-03-06T14:00"},
		{"13/03/2026 or 03/14/2026", wed, "2026-03-13 2026-03-14"},
		{"04/03/2026", wed, ""}, // March or April: nobody can tell
		{"31 February", wed, ""},
		{"28 December", time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), "2025-12-28"},
		{"3 January", time.Date(2025, 12, 28, 0, 0, 0, 0, time.UTC), "2026-01-03"},
		{"29 February", time.Date(2027, 11, 1, 0, 0, 0, 0, time.UTC), "2028-02-29"},
		{"Friday", wed, "2026-03-06"},
		{"this Friday at 3pm", wed, "2026-03-06T15:00"},
		{"Wednesday", wed, "2026-03-04?"},
		{"next Friday", wed, "2026-03-13?"},
		{"next Friday", time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC), "2026-03-13?"}, // a Sunday
		{"last Friday", wed, "2026-02-27"},
		{"vendredi prochain", wed, "2026-03-13?"},
		{"nächsten Montag", wed, "2026-03-09?"},
		{"tomorrow at noon", wed, "2026-03-05T12:00"},
		{"the day after tomorrow", wed, "2026-03-06"},
		{"bis morgen", wed, "2026-03-05"},
		{"Guten Morgen", wed, ""},
		{"para mañana", wed, "2026-03-05"},
		{"por la mañana", wed, ""},
		{"yesterday", wed, "2026-03-03"},
		{"within 14 days", wed, "2026-03-18"},
		{"in two weeks", wed, "2026-03-18"},
		{"in three months", wed, "2026-06-04"},
		{"dans 3 jours", wed, "2026-03-07"},
		{"innerhalb von 14 Tagen", wed, "2026-03-18"},
		{"dentro de dos semanas", wed, "2026-03-18"},
		{"by the end of the month", wed, "2026-03-31"},
		{"by the end of the week", wed, "2026-03-06?"},
		// Where the reader is decides what "tomorrow" is.
		{"tomorrow", time.Date(2026, 3, 4, 23, 0, 0, 0, time.UTC).In(auckland), "2026-03-06"},
		{"Friday 6 March, 10:30", wed, "2026-03-06 2026-03-06T10:30"},
		{"You may have 5 of them. Order 1234-56-78, version 2.4.1. Call 555-0199", wed, ""},
		{"room 2026-030-1", wed, ""},
		{"", wed, ""},
	} {
		var got []string
		for _, f := range Find(c.text, c.sent) {
			s := f.Day.Format("2006-01-02")
			if f.HasTime {
				s = f.Day.Format("2006-01-02T15:04")
			}
			if f.Unsure {
				s += "?"
			}
			got = append(got, s)
			if f.End > len(c.text) || strings.TrimSpace(c.text[f.Start:f.End]) == "" {
				t.Errorf("%q: offsets %d to %d", c.text, f.Start, f.End)
			}
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%q\n got %s\nwant %s", c.text, s, c.want)
		}
	}
}

func TestClocks(t *testing.T) {
	for text, want := range map[string]string{
		"3pm":                  "15:00",
		"at 3:30 p.m. sharp":   "15:30",
		"12am and 12pm":        "00:00 12:00",
		"15:00":                "15:00",
		"um 14 Uhr 30":         "14:30",
		"à 9h15, puis 18h":     "09:15 18:00",
		"noon":                 "12:00",
		"25:00, 1:2, 10:30:15": "",
		"13pm":                 "",
		"$3 per month":         "",
	} {
		var got []string
		for _, c := range Clocks(text) {
			got = append(got, time.Date(1, 1, 1, c.Hour, c.Minute, 0, 0, time.UTC).Format("15:04"))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%q: got %q, want %q", text, s, want)
		}
	}
}
