// SPDX-License-Identifier: AGPL-3.0-only

package weekly

import (
	"testing"
	"time"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	x, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestNext(t *testing.T) {
	const berlin, ny, lh = "Europe/Berlin", "America/New_York", "Australia/Lord_Howe"
	sunday, friday := uint8(1), uint8(1<<5)
	for _, c := range []struct {
		name        string
		w           Time
		after, want string
	}{
		{"later today", Time{18 * 60, AllDays, berlin}, "2026-07-01T10:00:00+02:00", "2026-07-01T18:00:00+02:00"},
		{"exactly then is over", Time{18 * 60, AllDays, berlin}, "2026-07-01T18:00:00+02:00", "2026-07-02T18:00:00+02:00"},
		{"the date is the zone's, not UTC's", Time{60, AllDays, ny}, "2026-07-02T03:00:00Z", "2026-07-02T01:00:00-04:00"},
		{"the next chosen day", Time{8 * 60, friday, berlin}, "2026-07-01T10:00:00+02:00", "2026-07-03T08:00:00+02:00"},
		{"the only day is today and it is over", Time{8 * 60, friday, berlin}, "2026-07-03T08:00:00+02:00", "2026-07-10T08:00:00+02:00"},
		{"18:00 stays 18:00 when the clock goes forward", Time{18 * 60, AllDays, berlin}, "2026-03-28T18:00:00+01:00", "2026-03-29T18:00:00+02:00"},
		{"18:00 stays 18:00 when the clock goes back", Time{18 * 60, AllDays, berlin}, "2026-10-24T18:00:00+02:00", "2026-10-25T18:00:00+01:00"},
		{"a skipped time is the first minute after it", Time{2*60 + 30, sunday, berlin}, "2026-03-28T12:00:00+01:00", "2026-03-29T03:00:00+02:00"},
		{"the same in New York", Time{2*60 + 30, sunday, ny}, "2026-03-07T12:00:00-05:00", "2026-03-08T03:00:00-04:00"},
		{"a time that comes twice is the first", Time{2*60 + 30, sunday, berlin}, "2026-10-24T12:00:00+02:00", "2026-10-25T02:30:00+02:00"},
		{"and only once", Time{2*60 + 30, AllDays, berlin}, "2026-10-25T02:30:00+02:00", "2026-10-26T02:30:00+01:00"},
		{"a half-hour change", Time{105, sunday, lh}, "2026-04-04T12:00:00+11:00", "2026-04-05T01:45:00+11:00"},
		{"midnight", Time{0, AllDays, berlin}, "2026-12-31T23:59:00+01:00", "2027-01-01T00:00:00+01:00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.w.Next(at(t, c.after))
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(at(t, c.want)) {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

// Every day of two years in zones with every kind of change: once a day, never twice, never
// skipped.
func TestNextOncePerDay(t *testing.T) {
	for _, zone := range []string{"Europe/Berlin", "America/Havana", "Australia/Lord_Howe", "Asia/Beirut", "UTC"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		for _, minute := range []int{0, 30, 90, 150, 1439} {
			now := time.Date(2025, 12, 31, 23, 59, 30, 0, loc)
			for d := 1; d <= 730; d++ {
				next, err := Time{minute, AllDays, zone}.Next(now)
				if err != nil {
					t.Fatal(err)
				}
				want := time.Date(2025, 12, 31+d, 12, 0, 0, 0, loc)
				if got := next.In(loc); got.YearDay() != want.YearDay() || got.Year() != want.Year() {
					t.Fatalf("%s %d: after %s got %s, want a time on %s", zone, minute, now, got, want.Format(time.DateOnly))
				}
				now = next
			}
		}
	}
}

func TestValidate(t *testing.T) {
	for _, w := range []Time{{-1, AllDays, "UTC"}, {1440, AllDays, "UTC"}, {0, 0, "UTC"}, {0, 0x80, "UTC"}, {0, 1, ""}, {0, 1, "Nowhere/Atall"}} {
		if w.Validate() == nil {
			t.Errorf("%+v was accepted", w)
		}
		if _, err := w.Next(time.Now()); err == nil {
			t.Errorf("%+v: Next answered", w)
		}
	}
}
