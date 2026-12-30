// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"time"

	"mailroom/internal/ical"
)

// slack is how far a time on the wall can be from the same time in UTC.
const slack = 24 * time.Hour

// Span is the time outside of which nothing in cal happens, so that a window needs to look only
// at the objects that can be in it. It is up to a few days too wide, and never too narrow. A nil
// last is no end, or none that is known. ok is false when no event in cal has a start that can
// be read.
//
// An event with a rule that can't be followed has no end here: Occurrences says for every later
// window that it may be incomplete.
func Span(cal *ical.Component) (first time.Time, last *time.Time, ok bool) {
	zones := ical.NewZones(cal)
	var end time.Time
	endless := false
	cover := func(from, to time.Time) {
		from, to = from.Add(-slack), to.Add(slack)
		if !ok || from.Before(first) {
			first = from
		}
		if !ok || to.After(end) {
			end = to
		}
		ok = true
	}
	for _, c := range cal.ChildrenNamed("VEVENT") {
		start, readable := zones.Read(c.Prop("DTSTART"))
		if !readable {
			continue
		}
		long := wallLength(c, start, zones)
		if long > maxLength { // more than Occurrences follows, or than can be added up
			long, endless = maxLength, true
		}
		cover(start.Time, start.Time.Add(long))
		for _, p := range c.Props("RDATE") {
			for _, w := range zones.List(p) {
				cover(w.Time, w.Time.Add(long))
			}
		}
		for _, p := range c.Props("RRULE") {
			r, err := parseRule(p.Value)
			if err != nil || r.until == "" {
				endless = true
				continue
			}
			until, readable := zones.Read(&ical.Property{Name: "UNTIL", Value: r.until})
			if !readable {
				endless = true
				continue
			}
			// The whole last day, and the start's zone can be another one than UTC.
			cover(start.Time, until.Time.Add(long+slack))
		}
	}
	if ok && !endless {
		last = &end
	}
	return first, last, ok
}

// wallLength is at least as long as the event is: its start and its end can be in two zones.
func wallLength(c *ical.Component, start ical.Wall, zones *ical.Zones) time.Duration {
	if end, ok := zones.Read(c.Prop("DTEND")); ok {
		return min(max(end.Time.Sub(start.Time), 0), 2*maxLength) + 2*slack
	}
	var d time.Duration
	if p := c.Prop("DURATION"); p != nil {
		d, _ = ical.ParseDuration(p.Value)
	}
	return max(d, slack)
}
