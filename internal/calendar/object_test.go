// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mailroom/internal/ical"
)

func crlf(s string) []byte {
	return []byte(strings.ReplaceAll(strings.TrimLeft(s, "\n"), "\n", "\r\n"))
}

const feed = `
BEGIN:VCALENDAR
VERSION:2.0
X-WR-CALNAME:Team
BEGIN:VEVENT
UID:a
DTSTAMP:20260101T000000Z
DTSTART;TZID=Office:20260105T090000
RRULE:FREQ=DAILY
SUMMARY:Standup
 , every day
BEGIN:VALARM
UID:not-the-event
TRIGGER:-PT5M
END:VALARM
END:VEVENT
BEGIN:VTODO
UID:t
SUMMARY:A task
END:VTODO
BEGIN:VEVENT
UID:b
DTSTART;VALUE=DATE:20260106
SUMMARY:Holiday
BEGIN:VALARM
TRIGGER:-PT5M
END:VALARM
END:VEVENT
BEGIN:VEVENT
UID:a
RECURRENCE-ID;TZID="Office":20260106T090000
DTSTART;TZID="Office":20260106T110000
SUMMARY:Standup later
END:VEVENT
BEGIN:VTIMEZONE
TZID:Office
BEGIN:STANDARD
DTSTART:19700101T000000
TZOFFSETFROM:+0200
TZOFFSETTO:+0200
END:STANDARD
END:VTIMEZONE
END:VCALENDAR
`

func TestSplittingAFeed(t *testing.T) {
	events, err := split(crlf(feed))
	if err != nil || len(events) != 2 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	// The event with its changed day, in the zone that the feed describes at its end.
	cal, err := ical.Parse(events[0].raw())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := in(t, cal, "2026-01-05", "2026-01-08"); got != "2026-01-05T07:00 2026-01-06T09:00 2026-01-07T07:00" {
		t.Errorf("the standup is at %s", got)
	}
	if res := Occurrences(cal, at(t, "2026-01-05"), at(t, "2026-01-06"), time.UTC); res.Occurrences[0].Summary != "Standup, every day" {
		t.Errorf("called %q", res.Occurrences[0].Summary)
	}
	if b := string(events[1].raw()); strings.Contains(b, "VTIMEZONE") || !strings.Contains(b, "BEGIN:VALARM") || strings.Contains(b, "VTODO") {
		t.Errorf("the holiday is\n%s", b)
	}

	// Marks: a feed made anew with other DTSTAMPs, or in another order of events, is the same.
	marks := func(s string) string {
		t.Helper()
		all, err := split(crlf(s))
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, e := range all {
			m[e.Key] = e.Mark
		}
		return m[events[0].Key] + " " + m[events[1].Key]
	}
	was := marks(feed)
	if marks(strings.Replace(feed, "DTSTAMP:2026", "DTSTAMP:2027", 1)) != was {
		t.Error("a new DTSTAMP counts as a change")
	}
	if now := strings.Fields(marks(strings.Replace(feed, "Standup later", "Standup, late", 1))); now[0] == strings.Fields(was)[0] || now[1] != strings.Fields(was)[1] {
		t.Error("a changed day doesn't count for its event, or counts for another")
	}
	if now := strings.Fields(marks(strings.Replace(feed, "TZOFFSETTO:+0200", "TZOFFSETTO:+0300", 1))); now[0] == strings.Fields(was)[0] {
		t.Error("a changed zone doesn't count")
	}
}

func TestWhatIsNotAFeed(t *testing.T) {
	whole := string(crlf(feed))
	for name, s := range map[string]string{
		"nothing":      "",
		"a web page":   "<!doctype html><html>Sign in</html>",
		"cut off":      whole[:len(whole)/2],
		"no end":       strings.TrimSuffix(whole, "END:VCALENDAR\r\n"),
		"wrong end":    "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VTODO\r\nEND:VCALENDAR\r\n",
		"too deep":     "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:VEVENT\r\n", 50) + strings.Repeat("END:VEVENT\r\n", 50) + "END:VCALENDAR\r\n",
		"a bare event": "BEGIN:VEVENT\r\nEND:VEVENT\r\n",
	} {
		if e, err := split([]byte(s)); !errors.Is(err, ErrNotACalendar) {
			t.Errorf("%s: %d events, %v", name, len(e), err)
		}
	}
	if e, err := split([]byte("\xef\xbb\xbfBEGIN:VCALENDAR\nEND:VCALENDAR\n\n")); err != nil || len(e) != 0 {
		t.Errorf("an empty calendar: %v, %v", e, err)
	}
	// Events that don't say who they are stay apart, and equal ones are one.
	none := "BEGIN:VEVENT\nDTSTART:20260101T000000Z\nSUMMARY:%s\nEND:VEVENT\n"
	if e, err := split([]byte("BEGIN:VCALENDAR\n" + fmt.Sprintf(none+none+none, "a", "b", "a") + "END:VCALENDAR\n")); err != nil || len(e) != 2 {
		t.Errorf("without UIDs: %d, %v", len(e), err)
	}
}

func TestLargeAndHostileFeeds(t *testing.T) {
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\n")
	for i := range 20_001 {
		fmt.Fprintf(&b, "BEGIN:VEVENT\nUID:%d\nDTSTART:20260101T000000Z\nEND:VEVENT\n", i)
	}
	b.WriteString("END:VCALENDAR\n")
	if _, err := split([]byte(b.String())); !errors.Is(err, ErrTooManyEvents) {
		t.Errorf("20,001 events: %v", err)
	}
	// One event that names a zone in each of its lines, and lines without an end.
	start := time.Now()
	b.Reset()
	b.WriteString("BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:x\nDTSTART:20260101T000000Z\n")
	for i := range 300_000 {
		fmt.Fprintf(&b, "RDATE;TZID=Z%d:20260101T000000\n", i)
	}
	b.WriteString("X:" + strings.Repeat("a\n ", 1_000_000) + "\nEND:VEVENT\nEND:VCALENDAR\n")
	events, err := split([]byte(b.String()))
	if err != nil || len(events) != 1 {
		t.Fatal(len(events), err)
	}
	if got := trim(events[0].raw()); got != nil {
		t.Errorf("kept %d bytes of an event that is too large", len(got))
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v", took)
	}
}

// A picture inside of an event doesn't cost the event.
func TestTrim(t *testing.T) {
	small := []byte(eventOf("DTSTART:20260105T090000Z"))
	if got := trim(small); string(got) != string(small) {
		t.Error("a small event was changed")
	}
	big := "BEGIN:VCALENDAR\r\n" + strings.Replace(string(crlf(eventOf("DTSTART:20260105T090000Z"))), "END:VEVENT",
		"ATTACH;ENCODING=BASE64;VALUE=BINARY:"+strings.Repeat("QUJD\r\n ", 100_000)+"\r\nEND:VEVENT", 1) + "END:VCALENDAR\r\n"
	cal, err := ical.Parse(trim([]byte(big)))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := in(t, cal, "2026-01-05", "2026-01-06"); got != "2026-01-05T09:00" {
		t.Errorf("found %q", got)
	}
}
