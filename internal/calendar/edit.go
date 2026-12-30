// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mailroom/internal/ical"
)

// WRITING EVENTS (ADR-085 sections 7 and 8). An event is often the person's only record, and a
// change reaches their phone within minutes. So a change replaces the lines it is about and
// leaves all others as they are, and what could do more than was asked for is refused: an event
// that repeats, and one with guests, whom the server would write to.

// Why an event can't be changed here.
const (
	WhyReadOnly   = "readOnly" // the calendar can only be read, or this server only receives
	WhyRepeats    = "repeats"
	WhyGuests     = "guests"
	WhyUnreadable = "unreadable"
)

const (
	maxTitle      = 500
	maxPlace      = 1000
	maxNotes      = 20_000
	maxEventSpan  = 366 * 24 * time.Hour
	prodID        = "-//Mailroom//Mailroom Calendar//EN"
	scheduleAgent = "SCHEDULE-AGENT"
)

// Draft is an event as a person writes it.
type Draft struct {
	Title, Location, Notes string
	// Start and End are instants. For AllDay they are midnight in UTC, and End is the day after
	// the last one.
	Start, End time.Time
	AllDay     bool
}

// ErrDraft: the draft is not an event. Its text names the property.
type ErrDraft string

func (e ErrDraft) Error() string { return "calendar: not usable: " + string(e) }

// Check says what is wrong with d.
func (d Draft) Check() error {
	switch {
	case strings.TrimSpace(d.Title) == "" || !utf8.ValidString(d.Title) || utf8.RuneCountInString(d.Title) > maxTitle:
		return ErrDraft("title")
	case !utf8.ValidString(d.Location) || utf8.RuneCountInString(d.Location) > maxPlace:
		return ErrDraft("location")
	case !utf8.ValidString(d.Notes) || utf8.RuneCountInString(d.Notes) > maxNotes:
		return ErrDraft("notes")
	case d.Start.Year() < 1900 || d.Start.Year() > 2200 || d.AllDay && !midnight(d.Start.UTC()).Equal(d.Start):
		return ErrDraft("start")
	case d.End.Before(d.Start) || d.AllDay && !d.End.After(d.Start) || d.End.Sub(d.Start) > maxEventSpan || d.AllDay && !midnight(d.End.UTC()).Equal(d.End):
		return ErrDraft("end")
	}
	return nil
}

// times are UTC, not in the person's zone: that would need the zone's rules in the event, and
// one that doesn't repeat is at the same moment either way.
func (d Draft) times() []ical.Property {
	if d.AllDay {
		day := map[string][]string{"VALUE": {"DATE"}}
		return []ical.Property{{Name: "DTSTART", Params: day, Value: d.Start.UTC().Format("20060102")}, {Name: "DTEND", Params: day, Value: d.End.UTC().Format("20060102")}}
	}
	return []ical.Property{{Name: "DTSTART", Value: stamp(d.Start)}, {Name: "DTEND", Value: stamp(d.End)}}
}

// sequence is the version of an event, which is 0 when it has none.
func sequence(p *ical.Property) int {
	if p == nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(p.Value))
	return min(max(n, 0), 1<<30)
}

func stamp(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

// compose writes d as a new event.
func compose(d Draft, uid string, now time.Time) []byte {
	ev := &ical.Component{Name: "VEVENT", Properties: append([]ical.Property{
		ical.TextProperty("UID", uid), {Name: "DTSTAMP", Value: stamp(now)}, {Name: "CREATED", Value: stamp(now)}, {Name: "LAST-MODIFIED", Value: stamp(now)},
	}, d.times()...)}
	for _, p := range [][2]string{{"SUMMARY", d.Title}, {"LOCATION", d.Location}, {"DESCRIPTION", d.Notes}} {
		if p[1] != "" {
			ev.Properties = append(ev.Properties, ical.TextProperty(p[0], p[1]))
		}
	}
	return calendarOf(nil, ev)
}

func calendarOf(zones []*ical.Component, events ...*ical.Component) []byte {
	return ical.AppendComponent(nil, &ical.Component{Name: "VCALENDAR",
		Properties: []ical.Property{{Name: "VERSION", Value: "2.0"}, {Name: "PRODID", Value: prodID}}, Children: append(zones, events...)})
}

// whyNotChange says why the event in cal can't be changed, or "".
func whyNotChange(cal *ical.Component) string {
	events := cal.ChildrenNamed("VEVENT")
	if len(events) != 1 || events[0].Prop("RRULE") != nil || events[0].Prop("RDATE") != nil || events[0].Prop("RECURRENCE-ID") != nil {
		return WhyRepeats
	}
	if events[0].Prop("ATTENDEE") != nil || events[0].Prop("ORGANIZER") != nil {
		return WhyGuests
	}
	return ""
}

// guarded are the lines that decide what may be done with an event.
var guarded = []string{"BEGIN", "ATTENDEE", "ORGANIZER", "RRULE", "RDATE", "RECURRENCE-ID"}

// agrees: the lines of raw say the same about that as cal, which was read from it. The reader
// passes over what is badly made, and a guest it passed over would still get mail.
func agrees(raw []byte, cal *ical.Component) bool {
	n := map[string]int{}
	_ = lines(raw, func(l line) error {
		if name := l.name(); name == "BEGIN" {
			n["BEGIN "+l.block()]++
		} else if slices.Contains(guarded, name) {
			n[name]++
		}
		return nil
	})
	var count func(c *ical.Component)
	count = func(c *ical.Component) {
		n["BEGIN "+c.Name]--
		for _, p := range c.Properties {
			if slices.Contains(guarded, p.Name) {
				n[p.Name]--
			}
		}
		for _, ch := range c.Children {
			count(ch)
		}
	}
	count(cal)
	for _, left := range n {
		if left != 0 {
			return false
		}
	}
	return true
}

// whyNotDelete is the same for deleting it. An invitation that Mailroom put there goes as a
// whole, and without a word to anybody.
func whyNotDelete(cal *ical.Component) string {
	loud := func(p ical.Property) bool { return !strings.EqualFold(p.Param(scheduleAgent), "CLIENT") }
	if events := cal.ChildrenNamed("VEVENT"); len(events) > 0 && !slices.ContainsFunc(events, func(e *ical.Component) bool {
		o := e.Prop("ORGANIZER")
		return o == nil || loud(*o) || slices.ContainsFunc(e.Props("ATTENDEE"), loud)
	}) {
		return ""
	}
	return whyNotChange(cal)
}

// Patch is what a person changed about an event. What is nil stays.
type Patch struct {
	Title, Location, Notes *string
	Start, End             *time.Time
	AllDay                 *bool
}

// draftOf is an event as the person was shown it. reader is the zone for times that have none.
func draftOf(cal, ev *ical.Component, reader *time.Location) (Draft, bool) {
	zones := ical.NewZones(cal)
	start, ok := zones.Read(ev.Prop("DTSTART"))
	if !ok {
		return Draft{}, false
	}
	from := instant(start, start.Time, reader)
	return Draft{
		Title: ical.Text(ev.Prop("SUMMARY"), maxTitle), Location: ical.Text(ev.Prop("LOCATION"), maxPlace), Notes: ical.LongText(ev.Prop("DESCRIPTION"), maxNotes),
		Start: from, End: from.Add(length(ev, start, zones, reader)), AllDay: start.IsDate,
	}, true
}

func (p Patch) on(d Draft) Draft {
	for to, v := range map[*string]*string{&d.Title: p.Title, &d.Location: p.Location, &d.Notes: p.Notes} {
		if v != nil {
			*to = *v
		}
	}
	for to, v := range map[*time.Time]*time.Time{&d.Start: p.Start, &d.End: p.End} {
		if v != nil {
			*to = *v
		}
	}
	if p.AllDay != nil {
		d.AllDay = *p.AllDay
	}
	return d
}

// rewrite is raw with what is different after p. Every other line stays as it is, also those
// that Mailroom doesn't know, and raw itself comes back when nothing is.
func rewrite(raw []byte, p Patch, reader *time.Location, now time.Time) ([]byte, error) {
	cal, err := ical.Parse(trim(raw))
	if err != nil {
		return nil, err
	}
	if why := whyNotChange(cal); why != "" {
		return nil, ErrNotHere(why)
	}
	if !agrees(raw, cal) {
		return nil, ErrNotHere(WhyUnreadable)
	}
	ev := cal.ChildrenNamed("VEVENT")[0]
	was, ok := draftOf(cal, ev, reader)
	if !ok {
		return nil, ErrNotHere(WhyUnreadable)
	}
	d := p.on(was)
	var fresh []ical.Property
	drop := map[string]bool{}
	replace := func(changed bool, name, text string, also ...string) {
		if !changed {
			return
		}
		drop[name] = true
		for _, n := range also {
			drop[n] = true
		}
		if text != "" {
			fresh = append(fresh, ical.TextProperty(name, text))
		}
	}
	if was.AllDay != d.AllDay || !was.Start.Equal(d.Start) || !was.End.Equal(d.End) {
		drop["DTSTART"], drop["DTEND"], drop["DURATION"] = true, true, true
		fresh = append(fresh, d.times()...)
	}
	replace(was.Title != d.Title, "SUMMARY", d.Title)
	// With what maps and phones know of the old place, and the same notes in HTML.
	replace(was.Location != d.Location, "LOCATION", d.Location, "GEO", "X-APPLE-STRUCTURED-LOCATION")
	replace(was.Notes != d.Notes, "DESCRIPTION", d.Notes, "X-ALT-DESC", "STYLED-DESCRIPTION")
	if len(drop) == 0 {
		return raw, nil
	}
	// What was there already may be more than a person could write here.
	check := d
	if !drop["SUMMARY"] {
		check.Title = "x"
	}
	if !drop["LOCATION"] {
		check.Location = ""
	}
	if !drop["DESCRIPTION"] {
		check.Notes = ""
	}
	if !drop["DTSTART"] {
		check.AllDay, check.End = false, check.Start
	}
	if err := check.Check(); err != nil {
		return nil, err
	}
	drop["SEQUENCE"], drop["DTSTAMP"], drop["LAST-MODIFIED"] = true, true, true
	fresh = append(fresh, ical.Property{Name: "SEQUENCE", Value: strconv.Itoa(sequence(ev.Prop("SEQUENCE")) + 1)},
		ical.Property{Name: "DTSTAMP", Value: stamp(now)}, ical.Property{Name: "LAST-MODIFIED", Value: stamp(now)})

	var out []byte
	var stack []string
	err = lines(raw, func(l line) error {
		name := l.name()
		inEvent := len(stack) == 2 && stack[1] == "VEVENT"
		switch {
		case name == "BEGIN" || name == "END":
			if inEvent { // an event's own lines come before its alarms
				for _, p := range fresh {
					out = ical.AppendProperty(out, p)
				}
				fresh = nil
			}
			if name == "BEGIN" {
				stack = append(stack, l.block())
			} else if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case inEvent && drop[name]:
			return nil
		}
		out = append(out, l.raw...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// It goes to the only copy there may be, so it has to read as it was meant.
	if back, err := ical.Parse(trim(out)); err != nil || fresh != nil || whyNotChange(back) != "" || !agrees(out, back) {
		return nil, ErrNotHere(WhyUnreadable)
	} else if got, ok := draftOf(back, back.ChildrenNamed("VEVENT")[0], reader); !ok || !got.same(d.asRead()) {
		return nil, ErrNotHere(WhyUnreadable)
	}
	return out, nil
}

// asRead is d without what a text loses on its way through a file.
func (d Draft) asRead() Draft {
	text := func(s string) *ical.Property { p := ical.TextProperty("", s); return &p }
	d.Title, d.Location, d.Notes = ical.Text(text(d.Title), maxTitle), ical.Text(text(d.Location), maxPlace), ical.LongText(text(d.Notes), maxNotes)
	return d
}

// same compares to the second, which is all that a file has.
func (d Draft) same(o Draft) bool {
	return d.Title == o.Title && d.Location == o.Location && d.Notes == o.Notes && d.AllDay == o.AllDay &&
		d.Start.Unix() == o.Start.Unix() && d.End.Unix() == o.End.Unix()
}

// ErrNotHere: the event can't be changed in Mailroom. Its text is one of the reasons above.
type ErrNotHere string

func (e ErrNotHere) Error() string { return "calendar: can't be changed here: " + string(e) }

// ErrInvitation: the invitation can't be put into a calendar.
var ErrInvitation = errors.New("calendar: not an invitation that can be put into a calendar")

// What is taken over from an invitation. It comes from anybody and goes to the person's phone,
// so an alarm, an attachment, a link or anything unknown stays behind.
var (
	invited = map[string][]string{
		"UID": nil, "DTSTART": {"TZID", "VALUE"}, "DTEND": {"TZID", "VALUE"}, "DURATION": nil, "RRULE": nil, "RDATE": {"TZID", "VALUE"}, "EXDATE": {"TZID", "VALUE"},
		"RECURRENCE-ID": {"TZID", "VALUE"}, "SUMMARY": nil, "LOCATION": nil, "DESCRIPTION": nil, "SEQUENCE": nil, "STATUS": nil, "TRANSP": nil, "CLASS": nil,
	}
	invitedPeople = []string{"CN", "ROLE", "PARTSTAT", "CUTYPE"}
	invitedZone   = map[string][]string{"TZID": nil, "DTSTART": nil, "RRULE": nil, "RDATE": nil, "TZOFFSETFROM": nil, "TZOFFSETTO": nil, "TZNAME": nil}
)

// accept is an invitation as an event in the calendar of the person at me, with their answer.
// SCHEDULE-AGENT keeps the calendar's server from sending the organizer a second one (RFC 6638
// section 7.1). It is on every guest, too: with the person as the organizer the server would
// invite all of them, and it knows addresses of theirs that Mailroom doesn't.
func accept(cal *ical.Component, me, answer string, now time.Time) ([]byte, error) {
	inv, err := ical.InviteFrom(cal)
	if err != nil || inv.Method != ical.MethodRequest || inv.Status == "CANCELLED" || inv.UID == "" || inv.RecurrenceID != nil || inv.Organizer == nil || !ical.ReplyPartStat(answer) || answer == ical.PartStatDeclined {
		return nil, ErrInvitation
	}
	var events, zones []*ical.Component
	used := map[string]bool{}
	for _, c := range cal.ChildrenNamed("VEVENT") {
		if ical.Text(c.Prop("UID"), maxText) != inv.UID {
			continue
		}
		ev := taken(c, invited)
		ev.Properties = append(ev.Properties, ical.Property{Name: "DTSTAMP", Value: stamp(now)},
			person("ORGANIZER", inv.Organizer.Email, map[string][]string{"CN": {inv.Organizer.Name}, scheduleAgent: {"CLIENT"}}))
		mine := false
		for i, p := range c.Props("ATTENDEE") {
			addr := ical.MailAddress(p)
			if addr == "" || i >= ical.MaxAttendees && !strings.EqualFold(addr, me) {
				continue
			}
			params := only(p.Params, invitedPeople)
			if strings.EqualFold(addr, me) {
				params["PARTSTAT"], mine = []string{answer}, true
			}
			params[scheduleAgent] = []string{"CLIENT"}
			ev.Properties = append(ev.Properties, person("ATTENDEE", addr, params))
		}
		if !mine { // through a list, or an address of the person that the organizer didn't write
			ev.Properties = append(ev.Properties, person("ATTENDEE", me, map[string][]string{"PARTSTAT": {answer}, scheduleAgent: {"CLIENT"}}))
		}
		for _, p := range ev.Properties {
			used[p.Param("TZID")] = true
		}
		events = append(events, ev)
	}
	for _, z := range cal.ChildrenNamed("VTIMEZONE") {
		if id := ical.Text(z.Prop("TZID"), maxText); used[id] {
			used[id] = false
			zone := taken(z, invitedZone)
			for _, part := range z.Children {
				if part.Name == "STANDARD" || part.Name == "DAYLIGHT" {
					zone.Children = append(zone.Children, taken(part, invitedZone))
				}
			}
			zones = append(zones, zone)
		}
	}
	raw := calendarOf(zones, events...)
	if back, err := ical.Parse(raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvitation, err)
	} else if _, _, ok := Span(back); !ok {
		return nil, ErrInvitation
	}
	return raw, nil
}

// taken is c with only what is allowed, and nothing within it.
func taken(c *ical.Component, allowed map[string][]string) *ical.Component {
	out := &ical.Component{Name: c.Name}
	for _, p := range c.Properties {
		if params, ok := allowed[p.Name]; ok {
			out.Properties = append(out.Properties, ical.Property{Name: p.Name, Params: only(p.Params, params), Value: p.Value})
		}
	}
	return out
}

func only(params map[string][]string, names []string) map[string][]string {
	out := map[string][]string{}
	for _, n := range names {
		if v := params[n]; len(v) > 0 && v[0] != "" {
			out[n] = v[:1]
		}
	}
	return out
}

func person(name, address string, params map[string][]string) ical.Property {
	if len(params["CN"]) > 0 && params["CN"][0] == "" {
		delete(params, "CN")
	}
	return ical.Property{Name: name, Params: params, Value: "mailto:" + address}
}
