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

	zone zone
}

type zone struct {
	loc *time.Location
	obs []observance
}

// Zones reads the times of one calendar. It looks up each zone once: a calendar can have
// thousands of times, and a zone of its own with hundreds of rules.
type Zones struct {
	cal   *Component
	known map[string]zone
}

// NewZones is for one use of cal, by one goroutine.
func NewZones(cal *Component) *Zones { return &Zones{cal: cal, known: map[string]zone{}} }

// Read reads a DTSTART-shaped property. Zones are resolved as in resolveTime.
func (z *Zones) Read(p *Property) (Wall, bool) {
	if p == nil {
		return Wall{}, false
	}
	return z.read(p.Value, p.Param("VALUE"), p.Param("TZID"))
}

// List reads a property that holds several times. Of a period, it is the start.
func (z *Zones) List(p Property) []Wall {
	kind := p.Param("VALUE")
	if strings.EqualFold(kind, "PERIOD") {
		kind = ""
	}
	var out []Wall
	for v := range strings.SplitSeq(p.Value, ",") {
		v, _, _ = strings.Cut(v, "/")
		if w, ok := z.read(v, kind, p.Param("TZID")); ok {
			out = append(out, w)
		}
	}
	return out
}

func (z *Zones) read(value, kind, tzid string) (Wall, bool) {
	t, isDate, isUTC, err := parseDateOrDateTime(value, kind)
	if err != nil {
		return Wall{}, false
	}
	w := Wall{Time: time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC), IsDate: isDate}
	switch {
	case isDate:
	case isUTC:
		w.zone.loc = time.UTC
	default:
		w.zone = z.find(strings.TrimSpace(tzid))
		w.Floating = w.zone.loc == nil && w.zone.obs == nil
	}
	return w, true
}

func (z *Zones) find(tzid string) zone {
	if tzid == "" || len(tzid) > maxTZIDLen || hasControl(tzid) {
		return zone{}
	}
	found, ok := z.known[tzid]
	if ok {
		return found
	}
	if found.loc, _ = ianaZone(tzid); found.loc == nil && z.cal != nil {
		for _, vtz := range z.cal.ChildrenNamed("VTIMEZONE") {
			if id := vtz.Prop("TZID"); id == nil || strings.TrimSpace(id.Value) != tzid {
				continue
			}
			obs := observances(vtz)
			if _, ok := offsetAt(obs, time.Now()); ok {
				found.obs = obs
				break
			}
		}
	}
	z.known[tzid] = found
	return found
}

// Cost is how much work Instant is, against 1 for a zone Mailroom knows.
func (w Wall) Cost() int {
	n := 1 + len(w.zone.obs)
	for _, o := range w.zone.obs {
		n += len(o.dates)
	}
	return n
}

// Instant is wall as an instant under w's zone. reader is the zone of a floating time.
//
// A time that the clocks skip is read with the offset from before the change, and one that
// comes twice is the first of the two (RFC 5545 section 3.3.5).
func (w Wall) Instant(wall time.Time, reader *time.Location) time.Time {
	if w.zone.obs != nil {
		off, _ := offsetAt(w.zone.obs, wall)
		return wall.Add(-off)
	}
	loc := w.zone.loc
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

// KnownZone: Mailroom has the rules of this zone, and uses them and not the calendar's own.
func KnownZone(tzid string) bool {
	loc, _ := ianaZone(tzid)
	return loc != nil
}
