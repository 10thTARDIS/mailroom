// SPDX-License-Identifier: AGPL-3.0-only

package ical

import (
	"strings"
	"time"
)

// Wall is a date or time as it was written, with the rules for turning any other one of the
// same event into an instant. A repeating event repeats by the clock on the wall, so its
// occurrences are worked out there (internal/calendar) and become instants afterwards.
type Wall struct {
	// Time is what was written, held in UTC whatever its zone is.
	Time   time.Time
	IsDate bool
	// Floating has no zone, or one nothing here knows: it is the reader's own time.
	Floating bool

	loc *time.Location
	vtz *Component
}

// ReadWall reads a DTSTART-shaped property. Zones are resolved as in resolveTime.
func ReadWall(p *Property, cal *Component) (Wall, bool) {
	if p == nil {
		return Wall{}, false
	}
	t, isDate, isUTC, err := parseDateOrDateTime(p.Value, p.Param("VALUE"))
	if err != nil {
		return Wall{}, false
	}
	w := Wall{Time: time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC), IsDate: isDate}
	tzid := strings.TrimSpace(p.Param("TZID"))
	switch {
	case isDate:
		return w, true
	case isUTC:
		w.loc = time.UTC
		return w, true
	case tzid == "" || len(tzid) > maxTZIDLen || hasControl(tzid):
		w.Floating = true
		return w, true
	}
	if w.loc, _ = ianaZone(tzid); w.loc != nil {
		return w, true
	}
	if cal != nil {
		for _, vtz := range cal.ChildrenNamed("VTIMEZONE") {
			if id := vtz.Prop("TZID"); id == nil || strings.TrimSpace(id.Value) != tzid {
				continue
			}
			if _, ok := vtimezoneOffset(vtz, w.Time); ok {
				w.vtz = vtz
				return w, true
			}
		}
	}
	w.Floating = true
	return w, true
}

// Instant is wall as an instant under w's zone. reader is the zone of a floating time.
//
// A time that the clocks skip is read with the offset from before the change, and one that
// comes twice is the first of the two (RFC 5545 section 3.3.5).
func (w Wall) Instant(wall time.Time, reader *time.Location) time.Time {
	if w.vtz != nil {
		off, _ := vtimezoneOffset(w.vtz, wall)
		return wall.Add(-off)
	}
	loc := w.loc
	if loc == nil {
		loc = reader
	}
	same := func(t time.Time) bool {
		_, off := t.In(loc).Zone()
		return t.Add(time.Duration(off) * time.Second).Equal(wall)
	}
	_, before := wall.Add(-24 * time.Hour).In(loc).Zone()
	first := wall.Add(-time.Duration(before) * time.Second)
	if same(first) {
		return first
	}
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), wall.Second(), 0, loc).UTC()
	if same(t) {
		return t
	}
	return first
}

// ParseDuration reads a DURATION value.
func ParseDuration(v string) (time.Duration, error) { return parseDuration(v) }

// Text is a TEXT value on one line, at most limit characters long.
func Text(p *Property, limit int) string {
	if p == nil {
		return ""
	}
	return cleanText(unescapeText(p.Value), limit)
}
