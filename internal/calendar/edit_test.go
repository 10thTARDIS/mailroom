// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mailroom/internal/ical"
)

var (
	writtenAt = time.Date(2026, 5, 1, 9, 30, 0, 0, time.UTC)
	berlin, _ = time.LoadLocation("Europe/Berlin")
)

func ptr[T any](v T) *T { return &v }

func only1(t *testing.T, raw []byte) (*ical.Component, *ical.Component) {
	t.Helper()
	cal, err := ical.Parse(raw)
	if err != nil || len(cal.ChildrenNamed("VEVENT")) != 1 {
		t.Fatalf("not one event (%v): %s", err, raw)
	}
	for l := range strings.SplitSeq(string(raw), "\r\n") {
		if len(l) > 75 {
			t.Errorf("a line of %d bytes", len(l))
		}
	}
	return cal, cal.ChildrenNamed("VEVENT")[0]
}

func TestANewEventIsWhatWasTyped(t *testing.T) {
	start := time.Date(2026, 5, 4, 12, 0, 0, 0, berlin)
	for name, d := range map[string]Draft{
		"plain":   {Title: "Lunch", Start: start, End: start.Add(time.Hour)},
		"all":     {Title: "Lunch, with Ada; and \\ more", Location: "Café „Zur Post“, Hauptstraße 1", Notes: "Bring:\n- a \"book\"\n\n- cake", Start: start, End: start},
		"day":     {Title: "Holiday", AllDay: true, Start: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 5, 6, 0, 0, 0, 0, time.UTC)},
		"long":    {Title: strings.Repeat("ü", maxTitle), Location: strings.Repeat("漢", maxPlace), Notes: strings.Repeat("a line, of text\n", 1000) + "end", Start: start, End: start.Add(48 * time.Hour)},
		"hostile": {Title: "x\r\nATTENDEE:mailto:eve@example.com\r\nBEGIN:VALARM", Notes: "END:VEVENT\r\nEND:VCALENDAR", Start: start, End: start},
	} {
		if err := d.Check(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		raw := compose(d, "uid-1", writtenAt)
		cal, ev := only1(t, raw)
		got, ok := draftOf(cal, ev, time.UTC)
		want := d
		want.Title, want.Notes = strings.Join(strings.Fields(d.Title), " "), strings.ReplaceAll(d.Notes, "\r", "")
		if !ok || got.Title != want.Title || got.Location != want.Location || got.Notes != want.Notes || got.AllDay != want.AllDay || !got.Start.Equal(want.Start) || !got.End.Equal(want.End) {
			t.Errorf("%s: read back as %+v", name, got)
		}
		if ev.Prop("ATTENDEE") != nil || len(ev.Children) > 0 || whyNotChange(cal) != "" || whyNotDelete(cal) != "" {
			t.Errorf("%s: %s", name, raw)
		}
	}
}

func TestWhatIsNotAnEvent(t *testing.T) {
	start := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC)
	ok := Draft{Title: "x", Start: start, End: start.Add(24 * time.Hour)}
	for prop, change := range map[string][]func(*Draft){
		"title":    {func(d *Draft) { d.Title = " " }, func(d *Draft) { d.Title = strings.Repeat("a", maxTitle+1) }, func(d *Draft) { d.Title = "\xff" }},
		"location": {func(d *Draft) { d.Location = strings.Repeat("a", maxPlace+1) }},
		"notes":    {func(d *Draft) { d.Notes = strings.Repeat("a", maxNotes+1) }},
		"start":    {func(d *Draft) { d.Start = time.Time{} }, func(d *Draft) { d.AllDay, d.Start = true, start.Add(time.Hour) }},
		"end": {func(d *Draft) { d.End = start.Add(-1) }, func(d *Draft) { d.End = start.Add(maxEventSpan + 1) }, func(d *Draft) { d.AllDay, d.End = true, start },
			func(d *Draft) { d.AllDay, d.End = true, start.Add(30*time.Hour) }},
	} {
		for i, f := range change {
			d := ok
			f(&d)
			if err := d.Check(); err != ErrDraft(prop) {
				t.Errorf("%s %d: %v", prop, i, err)
			}
		}
	}
}

const kept = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:-//Another//Program//EN
X-WR-CALNAME:Home
BEGIN:VEVENT
UID:a-1
DTSTAMP:20260101T000000Z
CREATED:20250101T000000Z
SEQUENCE:4
DTSTART;TZID=Europe/Berlin:20260504T120000
DURATION:PT1H
SUMMARY;LANGUAGE=de:Mittagessen mit Ada\, wie immer in der kle
 inen Wirtschaft an der Ecke
LOCATION:Zur Post
GEO:48.1;11.5
DESCRIPTION:Notes\nof two lines
X-ALT-DESC;FMTTYPE=text/html:<p>Notes</p>
CATEGORIES:FOOD,FRIENDS
X-UNKNOWN;X-P="a:b;c":kept: as
  it is
BEGIN:VALARM
ACTION:DISPLAY
TRIGGER:-PT15M
DESCRIPTION:Alarm
SUMMARY:Alarm
END:VALARM
END:VEVENT
END:VCALENDAR
`

func TestAChangeTouchesOnlyItsOwnLines(t *testing.T) {
	raw := crlf(kept)
	always := []string{"DTSTAMP", "LAST-MODIFIED", "SEQUENCE"}
	start := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		p     Patch
		lines []string
	}{
		"nothing":  {Patch{}, nil},
		"the same": {Patch{ptr("Mittagessen mit Ada, wie immer in der kleinen Wirtschaft an der Ecke"), ptr("Zur Post"), ptr("Notes\nof two lines"), &start, ptr(start.Add(time.Hour)), ptr(false)}, nil},
		"title":    {Patch{Title: ptr("Lunch")}, []string{"SUMMARY"}},
		"place":    {Patch{Location: ptr("Elsewhere")}, []string{"LOCATION", "GEO"}},
		"no place": {Patch{Location: ptr("")}, []string{"LOCATION", "GEO"}},
		"notes":    {Patch{Notes: ptr("One")}, []string{"DESCRIPTION", "X-ALT-DESC"}},
		"end":      {Patch{End: ptr(start.Add(2 * time.Hour))}, []string{"DTSTART", "DTEND", "DURATION"}},
		"a day":    {Patch{AllDay: ptr(true), Start: ptr(midnight(start)), End: ptr(midnight(start).Add(24 * time.Hour))}, []string{"DTSTART", "DTEND", "DURATION"}},
	} {
		out, err := rewrite(raw, c.p, time.UTC, writtenAt)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.lines == nil {
			if string(out) != string(raw) {
				t.Errorf("%s: it was changed: %s", name, out)
			}
			continue
		}
		cal, ev := only1(t, out)
		oldCal, oldEv := only1(t, raw)
		was, _ := draftOf(oldCal, oldEv, time.UTC)
		got, _ := draftOf(cal, ev, time.UTC)
		if want := c.p.on(was); got != want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
		// Without what may change, both are the same bytes.
		without := func(raw []byte) string {
			var b strings.Builder
			depth := 0
			_ = lines(raw, func(l line) error {
				switch l.name() {
				case "BEGIN":
					depth++
				case "END":
					depth--
				}
				if depth != 2 || !slices.Contains(append(slices.Clone(always), c.lines...), l.name()) {
					b.Write(l.raw)
				}
				return nil
			})
			return b.String()
		}
		if a, b := without(raw), without(out); a != b {
			t.Errorf("%s: other lines changed:\n%s\n---\n%s", name, a, b)
		}
		for _, p := range ev.Properties {
			if len(ev.Props(p.Name)) != 1 {
				t.Errorf("%s: %s is there %d times", name, p.Name, len(ev.Props(p.Name)))
			}
		}
		if sequence(ev.Prop("SEQUENCE")) != 5 || strings.Index(string(out), "SEQUENCE") > strings.Index(string(out), "BEGIN:VALARM") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if _, err := rewrite(raw, Patch{Title: ptr("")}, time.UTC, writtenAt); err != ErrDraft("title") {
		t.Errorf("a change to nothing: %v", err)
	}
}

func TestWhatCannotBeChangedHere(t *testing.T) {
	ev := func(more string) string {
		return "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nUID:a\nDTSTART:20260504T120000Z\nSUMMARY:x\n" + more + "END:VEVENT\nEND:VCALENDAR\n"
	}
	for more, want := range map[string][2]string{
		"":                                 {"", ""},
		"RRULE:FREQ=DAILY\n":               {WhyRepeats, WhyRepeats},
		"RDATE:20260505T120000Z\n":         {WhyRepeats, WhyRepeats},
		"RECURRENCE-ID:20260504T120000Z\n": {WhyRepeats, WhyRepeats},
		"END:VEVENT\nBEGIN:VEVENT\nUID:a\nDTSTART:20260505T120000Z\n":                               {WhyRepeats, WhyRepeats},
		"ATTENDEE:mailto:bob@example.com\n":                                                         {WhyGuests, WhyGuests},
		"ORGANIZER:mailto:bob@example.com\n":                                                        {WhyGuests, WhyGuests},
		"ORGANIZER;SCHEDULE-AGENT=SERVER:mailto:bob@example.com\n":                                  {WhyGuests, WhyGuests},
		"ORGANIZER;SCHEDULE-AGENT=CLIENT:mailto:bob@example.com\nRRULE:FREQ=DAILY\n":                {WhyRepeats, ""},
		"ORGANIZER;SCHEDULE-AGENT=CLIENT:mailto:bob@example.com\n":                                  {WhyGuests, ""},
		"ORGANIZER;SCHEDULE-AGENT=CLIENT:mailto:bob@example.com\nATTENDEE:mailto:eve@example.com\n": {WhyGuests, WhyGuests},
		"ORGANIZER;SCHEDULE-AGENT=CLIENT:mailto:bob@example.com\nEND:VEVENT\nBEGIN:VEVENT\nUID:a\nDTSTART:20260505T120000Z\nORGANIZER:mailto:bob@example.com\n": {WhyRepeats, WhyRepeats},
	} {
		raw := crlf(ev(more))
		cal, err := ical.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]string{whyNotChange(cal), whyNotDelete(cal)}; got != want {
			t.Errorf("%q: %q, want %q", more, got, want)
		}
		_, err = rewrite(raw, Patch{Title: ptr("y")}, time.UTC, writtenAt)
		if want[0] == "" && err != nil || want[0] != "" && err != ErrNotHere(want[0]) {
			t.Errorf("%q: %v", more, err)
		}
	}
}

func TestAcceptingTakesOnlyWhatIsKnown(t *testing.T) {
	invitation := `BEGIN:VCALENDAR
METHOD:REQUEST
VERSION:2.0
X-WR-CALNAME:Trap
BEGIN:VTIMEZONE
TZID:Own/Zone
X-LIC-LOCATION:Trap
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0300
TZOFFSETTO:+0300
TZNAME:OWN
COMMENT:Trap
END:STANDARD
END:VTIMEZONE
BEGIN:VTIMEZONE
TZID:Unused
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0100
TZOFFSETTO:+0100
END:STANDARD
END:VTIMEZONE
BEGIN:VEVENT
UID:m-1
SEQUENCE:2
DTSTART;TZID=Own/Zone;X-P=Trap:20260504T120000
DTEND;TZID=Own/Zone:20260504T130000
RRULE:FREQ=WEEKLY;COUNT=3
SUMMARY;ALTREP="https://trap.example/":Planning
DESCRIPTION:Agenda\, and more
LOCATION:Room 4
ORGANIZER;CN="Alice: Example";SENT-BY="mailto:trap@example.com":mailto:alice@example.com
ATTENDEE;CN=Bob;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;X-TRAP=Trap:mailto:Bob@example.net
ATTENDEE;CN=Carol;PARTSTAT=ACCEPTED:mailto:carol@example.com
ATTENDEE:https://trap.example/
URL:https://trap.example/
ATTACH:https://trap.example/file
IMAGE;VALUE=URI:https://trap.example/i.png
CONFERENCE;VALUE=URI:https://trap.example/
X-TRAP:Trap
BEGIN:VALARM
ACTION:AUDIO
TRIGGER:-PT15M
ATTACH:https://trap.example/sound
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:another
DTSTART:20260504T120000Z
SUMMARY:Trap
END:VEVENT
END:VCALENDAR
`
	cal, err := ical.Parse(crlf(invitation))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := accept(cal, "bob@example.net", ical.PartStatAccepted, writtenAt)
	if err != nil {
		t.Fatal(err)
	}
	if s := strings.ToLower(string(raw)); strings.Contains(s, "trap") || strings.Contains(s, "unused") || strings.Contains(s, "method") || strings.Contains(s, "valarm") {
		t.Errorf("something came along:\n%s", raw)
	}
	back, ev := only1(t, raw)
	if o := ev.Prop("ORGANIZER"); o.Param(scheduleAgent) != "CLIENT" || o.Param("CN") != "Alice: Example" || ical.MailAddress(*o) != "alice@example.com" {
		t.Errorf("organizer %+v", o)
	}
	people := ev.Props("ATTENDEE")
	if len(people) != 2 || people[0].Param("PARTSTAT") != ical.PartStatAccepted || people[0].Param("CN") != "Bob" || people[1].Param("PARTSTAT") != "ACCEPTED" || people[0].Param(scheduleAgent) != "CLIENT" || people[1].Param(scheduleAgent) != "CLIENT" {
		t.Errorf("guests %+v", people)
	}
	got := Occurrences(back, time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.UTC)
	if len(got.Occurrences) != 3 || !got.Occurrences[0].Start.Equal(time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)) || got.Occurrences[0].Summary != "Planning" {
		t.Errorf("it happens at %+v", got)
	}
	if _, why := whyNotChange(back), whyNotDelete(back); why != "" {
		t.Errorf("it can't be deleted: %s", why)
	}

	// Somebody the organizer didn't name is still the one who said yes.
	raw, err = accept(cal, "team@example.org", ical.PartStatTentative, writtenAt)
	if err != nil || !strings.Contains(strings.ReplaceAll(string(raw), "\r\n ", ""), "ATTENDEE;PARTSTAT=TENTATIVE;SCHEDULE-AGENT=CLIENT:mailto:team@example.org") {
		t.Errorf("%v: %s", err, raw)
	}

	for name, change := range map[string][2]string{
		"canceled":        {"METHOD:REQUEST", "METHOD:CANCEL"},
		"called off":      {"SEQUENCE:2", "SEQUENCE:2\nSTATUS:CANCELLED"},
		"published":       {"METHOD:REQUEST", "METHOD:PUBLISH"},
		"one day of many": {"SEQUENCE:2", "SEQUENCE:2\nRECURRENCE-ID:20260504T090000Z"},
		"nobody's":        {"ORGANIZER;", "X-ORGANIZER;"},
		"no start":        {"DTSTART;TZID=Own/Zone;X-P=Trap:", "X-START:"},
		"no name":         {"UID:m-1", "X-UID:m-1"},
	} {
		s := strings.Replace(invitation, change[0], change[1], 1)
		s = s[:strings.Index(s, "BEGIN:VEVENT\nUID:another")] + "END:VCALENDAR\n"
		bad, err := ical.Parse(crlf(s))
		if err != nil {
			t.Fatal(name, err)
		}
		if raw, err := accept(bad, "bob@example.net", ical.PartStatAccepted, writtenAt); !errors.Is(err, ErrInvitation) {
			t.Errorf("%s: %v %s", name, err, raw)
		}
	}
	if _, err := accept(cal, "bob@example.net", ical.PartStatDeclined, writtenAt); !errors.Is(err, ErrInvitation) {
		t.Errorf("a no: %v", err)
	}
}

// What the reader passes over is still there for the server.
func TestABadlyMadeEventIsLeftAlone(t *testing.T) {
	const event = "BEGIN:VEVENT\nUID:a\nDTSTART:20260504T120000Z\nSUMMARY:Old\n"
	for name, text := range map[string]string{
		"cut off":         "BEGIN:VCALENDAR\n" + event,
		"a hidden guest":  "BEGIN:VCALENDAR\n" + event + "ATTENDEE;CN=\"A \"B\" C\":mailto:x@example.org\nEND:VEVENT\nEND:VCALENDAR\n",
		"an odd begin":    "BEGIN:VCALENDAR\nBEGIN;X=\"a:b\":VEVENT\n" + strings.TrimPrefix(event, "BEGIN:VEVENT\n") + "END:VEVENT\nEND:VCALENDAR\n",
		"something ahead": "BEGIN:X\nBEGIN:VCALENDAR\n" + event + "END:VEVENT\nEND:VCALENDAR\n",
		"two calendars":   "BEGIN:VCALENDAR\n" + event + "END:VEVENT\nEND:VCALENDAR\nBEGIN:VCALENDAR\n" + event + "END:VEVENT\nEND:VCALENDAR\n",
		"a folded name":   "BEGIN:VCALENDAR\n" + strings.Replace(event, "SUMMARY", "SUMM\n ARY", 1) + "END:VEVENT\nEND:VCALENDAR\n",
	} {
		if out, err := rewrite(crlf(text), Patch{Title: ptr("New")}, time.UTC, writtenAt); err == nil {
			t.Errorf("%s: %s", name, out)
		}
	}
	// Without a title, and far longer than a form allows.
	old := crlf("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:a\nDTSTART:20200504T120000Z\nDTEND:20260504T120000Z\nEND:VEVENT\nEND:VCALENDAR\n")
	if out, err := rewrite(old, Patch{Notes: ptr("n")}, time.UTC, writtenAt); err != nil || !strings.Contains(string(out), "DESCRIPTION:n") {
		t.Errorf("%v: %s", err, out)
	}
}
