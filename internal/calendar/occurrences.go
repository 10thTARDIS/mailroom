// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"slices"
	"strings"
	"time"

	"mailroom/internal/ical"
)

// MaxOccurrences is how many occurrences of one event a window may have.
const MaxOccurrences = 1000

const maxText = 500

// Occurrence is one time that an event happens.
type Occurrence struct {
	UID      string
	Summary  string
	Location string
	// Start and End are instants. For AllDay they are midnight in UTC, and End is the day
	// after the last one.
	Start, End time.Time
	AllDay     bool
	// Recurring: it is one of several. Original is when the rule put it, which names it even
	// when it was moved.
	Recurring bool
	Original  time.Time
	// Free: it does not make the person busy.
	Free bool
}

// Result is what a calendar object has in a window.
type Result struct {
	Occurrences []Occurrence
	// Incomplete: there are more, or there may be. A ceiling was reached, or a rule is of a
	// kind that can't be followed. The first occurrence is there in any case.
	Incomplete bool
}

type event struct {
	component *ical.Component
	start     ical.Wall
	length    time.Duration
}

// Occurrences gives everything in cal that touches the time from (included) to to (not
// included). reader is the zone for times that have none.
func Occurrences(cal *ical.Component, from, to time.Time, reader *time.Location) Result {
	var res Result
	budget := maxDays
	masters := map[string]event{}
	changed := map[string][]event{}
	var order []string
	for _, c := range cal.ChildrenNamed("VEVENT") {
		start, ok := ical.ReadWall(c.Prop("DTSTART"), cal)
		if !ok {
			continue
		}
		uid := ical.Text(c.Prop("UID"), maxText)
		e := event{c, start, length(c, start, cal, reader)}
		if !slices.Contains(order, uid) {
			order = append(order, uid)
		}
		if c.Prop("RECURRENCE-ID") != nil {
			changed[uid] = append(changed[uid], e)
		} else if _, twice := masters[uid]; !twice {
			masters[uid] = e
		}
	}
	add := func(e event, start, original time.Time, recurring bool) {
		if cancelled(e.component) || !touches(start, start.Add(e.length), from, to) {
			return
		}
		c := e.component
		res.Occurrences = append(res.Occurrences, Occurrence{
			UID: ical.Text(c.Prop("UID"), maxText), Summary: ical.Text(c.Prop("SUMMARY"), maxText), Location: ical.Text(c.Prop("LOCATION"), maxText),
			Start: start, End: start.Add(e.length), AllDay: e.start.IsDate, Recurring: recurring, Original: original,
			Free: strings.EqualFold(ical.Text(c.Prop("TRANSP"), 20), "TRANSPARENT"),
		})
	}
	for _, uid := range order {
		moved := map[time.Time]bool{}
		for _, e := range changed[uid] {
			id, ok := ical.ReadWall(e.component.Prop("RECURRENCE-ID"), cal)
			if !ok {
				continue
			}
			at := instant(id, id.Time, reader)
			moved[at] = true
			add(e, instant(e.start, e.start.Time, reader), at, true)
		}
		if m, ok := masters[uid]; ok && !cancelled(m.component) {
			starts, recurring, whole := times(&budget, m, cal, from, to, reader)
			res.Incomplete = res.Incomplete || !whole
			for _, s := range starts {
				if !moved[s] {
					add(m, s, s, recurring)
				}
			}
		}
	}
	slices.SortStableFunc(res.Occurrences, func(a, b Occurrence) int { return a.Start.Compare(b.Start) })
	return res
}

func instant(w ical.Wall, at time.Time, reader *time.Location) time.Time {
	if w.IsDate {
		return at
	}
	return w.Instant(at, reader)
}

func cancelled(c *ical.Component) bool {
	return strings.EqualFold(ical.Text(c.Prop("STATUS"), 20), "CANCELLED")
}

// touches: an event without a length is there at its start.
func touches(start, end, from, to time.Time) bool {
	return start.Before(to) && (end.After(from) || start.Equal(from))
}

func length(c *ical.Component, start ical.Wall, cal *ical.Component, reader *time.Location) time.Duration {
	var d time.Duration
	if end, ok := ical.ReadWall(c.Prop("DTEND"), cal); ok && end.IsDate == start.IsDate {
		d = instant(end, end.Time, reader).Sub(instant(start, start.Time, reader))
	} else if p := c.Prop("DURATION"); p != nil {
		d, _ = ical.ParseDuration(p.Value)
	}
	if start.IsDate {
		return max(d.Truncate(24*time.Hour), 24*time.Hour)
	}
	return max(d, 0)
}

// times gives the starts of an event that can touch the window, and maybe some around it.
func times(budget *int, e event, cal *ical.Component, from, to time.Time, reader *time.Location) (starts []time.Time, recurring, whole bool) {
	c, wall := e.component, e.start.Time
	whole = true
	rules, dates := c.Props("RRULE"), c.Props("RDATE")
	if len(rules) == 0 && len(dates) == 0 {
		return []time.Time{instant(e.start, wall, reader)}, false, true
	}
	seen := map[time.Time]bool{}
	left, leftDays := exceptions(c, cal, reader)
	add := func(at time.Time, day time.Time) bool {
		if seen[at] || left[at] || leftDays[day] || !touches(at, at.Add(e.length), from, to) {
			return true
		}
		if len(starts) >= MaxOccurrences {
			whole = false
			return false
		}
		seen[at] = true
		starts = append(starts, at)
		return true
	}
	add(instant(e.start, wall, reader), midnight(wall))
	// A day of room on both sides: the window is in instants, and the rule in days of a zone.
	low, high := from.Add(-e.length-48*time.Hour), to.Add(48*time.Hour)
	clock := wall.Sub(midnight(wall))
	for _, p := range rules {
		r, err := parseRule(p.Value)
		if err != nil {
			whole = false
			continue
		}
		until, dateOnly, err := e.until(r, cal, reader)
		if err != nil {
			whole = false
			continue
		}
		if !r.each(budget, wall, low, high, func(day time.Time) bool {
			at := instant(e.start, day.Add(clock), reader)
			if !until.IsZero() && ((dateOnly && day.After(until)) || (!dateOnly && at.After(until))) {
				return false
			}
			return add(at, day)
		}) {
			whole = false
		}
	}
	for _, w := range list(dates, cal) {
		if w.IsDate == e.start.IsDate && !add(instant(w, w.Time, reader), midnight(w.Time)) {
			break
		}
	}
	return starts, true, whole
}

// until reads a rule's end: a day, or an instant.
func (e event) until(r *rule, cal *ical.Component, reader *time.Location) (at time.Time, dateOnly bool, err error) {
	if r.until == "" {
		return at, false, nil
	}
	w, ok := ical.ReadWall(&ical.Property{Name: "UNTIL", Value: r.until}, cal)
	if !ok {
		return at, false, ErrRule
	}
	if w.IsDate || e.start.IsDate {
		return midnight(w.Time), true, nil
	}
	if w.Floating { // it means the event's own zone
		return instant(e.start, w.Time, reader), false, nil
	}
	return instant(w, w.Time, reader), false, nil
}

// exceptions are the occurrences that were taken out, by their instant or by their day.
func exceptions(c *ical.Component, cal *ical.Component, reader *time.Location) (at, days map[time.Time]bool) {
	at, days = map[time.Time]bool{}, map[time.Time]bool{}
	for _, w := range list(c.Props("EXDATE"), cal) {
		if w.IsDate {
			days[w.Time] = true
		} else {
			at[instant(w, w.Time, reader)] = true
		}
	}
	return at, days
}

// list reads properties that hold several times. Of a period, it is the start.
func list(props []ical.Property, cal *ical.Component) []ical.Wall {
	var out []ical.Wall
	for _, p := range props {
		for _, v := range strings.Split(p.Value, ",") {
			v, _, _ = strings.Cut(v, "/")
			one := ical.Property{Name: p.Name, Params: p.Params, Value: v}
			if strings.EqualFold(p.Param("VALUE"), "PERIOD") {
				one.Params = map[string][]string{"TZID": p.Params["TZID"]}
			}
			if w, ok := ical.ReadWall(&one, cal); ok {
				out = append(out, w)
			}
		}
	}
	return out
}
