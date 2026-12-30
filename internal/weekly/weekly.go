// SPDX-License-Identifier: AGPL-3.0-only

// Package weekly works out when something that happens at one local time on chosen days
// happens next. It has no clock of its own.
//
// THE TIME IS ON THE CLOCK ON THE WALL, as quiet hours are (internal/notify), so 18:00 is
// 18:00 on both sides of a daylight-saving change. A time the clock skips happens at the
// first minute after the gap; a time that comes twice happens once.
package weekly

import (
	"fmt"
	"time"
	_ "time/tzdata" // the runtime image has no tzdata package
)

// AllDays is every day of the week.
const AllDays uint8 = 0x7f

// Time is one local time on some days of the week.
type Time struct {
	// Minute is the minute after local midnight, 0 to 1439.
	Minute int
	// Days is a bitmask, bit 0 = Sunday (time.Weekday).
	Days uint8
	// Zone is an IANA time zone name.
	Zone string
}

// Validate reports what is wrong with t, or nil.
func (t Time) Validate() error {
	if t.Minute < 0 || t.Minute > 1439 {
		return fmt.Errorf("the time must be 0 to 1439 minutes after midnight")
	}
	if t.Days == 0 || t.Days&^AllDays != 0 {
		return fmt.Errorf("choose at least one day of the week")
	}
	if t.Zone == "" {
		return fmt.Errorf("the time zone is missing")
	}
	if _, err := time.LoadLocation(t.Zone); err != nil {
		return fmt.Errorf("unknown time zone %q", t.Zone)
	}
	return nil
}

// Next is the first moment after `after` that t names.
func (t Time) Next(after time.Time) (time.Time, error) {
	if err := t.Validate(); err != nil {
		return time.Time{}, fmt.Errorf("weekly: %w", err)
	}
	loc, err := time.LoadLocation(t.Zone)
	if err != nil {
		return time.Time{}, fmt.Errorf("weekly: %w", err)
	}
	local := after.In(loc)
	// Eight days: today's may be over, and the only day chosen may be today's.
	for d := 0; d <= 8; d++ {
		// Noon, so that adding days can never land on another date.
		day := time.Date(local.Year(), local.Month(), local.Day()+d, 12, 0, 0, 0, loc)
		if t.Days&(1<<uint(day.Weekday())) == 0 {
			continue
		}
		if at := onDay(day, t.Minute, loc); at.After(after) {
			return at, nil
		}
	}
	return time.Time{}, fmt.Errorf("weekly: no time found after %s", after)
}

// onDay is the first moment of day's date whose clock shows minute or later.
func onDay(day time.Time, minute int, loc *time.Location) time.Time {
	at := time.Date(day.Year(), day.Month(), day.Day(), minute/60, minute%60, 0, 0, loc)
	shown := func(x time.Time) int { return x.Hour()*60 + x.Minute() }
	if at.Day() == day.Day() && shown(at) == minute {
		// A time that comes twice: take the first. No zone moves by more than three hours.
		for _, back := range []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 3 * time.Hour} {
			if e := at.Add(-back); e.Day() == day.Day() && shown(e) == minute {
				return e
			}
		}
		return at
	}
	// The clock skips it. Go answers with a time on one side of the gap or the other.
	for x := at.Add(-4 * time.Hour); ; x = x.Add(time.Minute) {
		if x.Day() == day.Day() && x.Month() == day.Month() && shown(x) >= minute {
			return x
		}
	}
}
