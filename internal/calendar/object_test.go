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

	if got := feedName(crlf(feed)); got != "Team" {
		t.Errorf("the feed is called %q", got)
	}
	if got := feedName(crlf(strings.Replace(feed, "X-WR-CALNAME:Team\n", "", 1))); got != "" {
		t.Errorf("a feed without a name is called %q", got)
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

// Two events with one UID are both there, and the same one twice is there once.
func TestEventsThatShareAUID(t *testing.T) {
	one := func(day, summary string) string {
		return "BEGIN:VEVENT\nUID:same\nDTSTART:202601" + day + "T090000Z\nSUMMARY:" + summary + "\nEND:VEVENT\n"
	}
	all := func(s string) map[string]string {
		t.Helper()
		events, err := split(crlf("BEGIN:VCALENDAR\n" + s + "END:VCALENDAR\n"))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range events {
			cal, err := ical.Parse(e.raw())
			if err != nil {
				t.Fatal(err)
			}
			days, res := in(t, cal, "2026-01-01", "2026-02-01")
			if res.Incomplete {
				t.Errorf("%s is incomplete", days)
			}
			out[days] = e.Key
		}
		if len(out) != len(events) {
			t.Errorf("%d events, %d of them different", len(events), len(out))
		}
		return out
	}
	if got := all(one("05", "a") + one("06", "b") + one("05", "a") + one("06", "b") + one("07", "c")); len(got) != 3 {
		t.Errorf("%v", got)
	}
	// A changed day before or after its event belongs to it.
	changed := strings.Replace(one("05", "moved"), "DTSTART:20260105T09", "RECURRENCE-ID:20260105T090000Z\nDTSTART:20260105T11", 1)
	repeats := strings.Replace(one("05", "a"), "SUMMARY", "RRULE:FREQ=DAILY;COUNT=2\nSUMMARY", 1)
	for _, s := range []string{changed + repeats, repeats + changed} {
		if got := all(s); len(got) != 1 || got["2026-01-05T11:00 2026-01-06T09:00"] == "" {
			t.Errorf("%v", got)
		}
	}
	// On a server they come as one object, and only one of them is shown.
	cal := parsed(t, one("05", "a")+one("06", "b"))
	if days, res := in(t, cal, "2026-01-01", "2026-02-01"); !strings.HasPrefix(days, "2026-01-05") || !res.Incomplete {
		t.Errorf("%s, %v", days, res.Incomplete)
	}
}

// A zone that Mailroom has the rules of is not stored with each event.
func TestKnownZonesAreNotStored(t *testing.T) {
	for zone, stored := range map[string]bool{"Europe/Berlin": false, "Office": true} {
		events, err := split(crlf(strings.ReplaceAll(feed, "Office", zone)))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(events[0].raw()), "VTIMEZONE"); got != stored {
			t.Errorf("%s: stored %v", zone, got)
		}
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

// Letters whose upper case is longer or shorter, and bytes that are no letters.
func TestZoneOf(t *testing.T) {
	for in, want := range map[string]string{
		"DTSTART;TZID=Office:20260101T000000":                     "Office",
		"DTSTART;tzid=\"Office: 2;\";X=1:20260101T000000":         "Office: 2;",
		"DTSTART;X=" + strings.Repeat("\u0250", 50) + ";TZID=A:1": "A",
		"DTSTART;X=" + strings.Repeat("\xff", 50) + ";TZID=A:1":   "A",
		"DTSTART;X=" + strings.Repeat("\u017f", 50) + ";TZID=":    "",
		"DTSTART;X=" + strings.Repeat("\u0250", 50) + ";TZI:1":    "",
		"DTSTART;TZ\r\n ID=Office:1":                              "Office",
		"SUMMARY:a;TZID=Office":                                   "",
		"":                                                        "",
	} {
		if got := zoneOf([]byte(in)); got != want {
			t.Errorf("%q is in %q, want %q", in, got, want)
		}
	}
}

// Nothing in a feed may stop the server.
func FuzzSplit(f *testing.F) {
	f.Add([]byte(feed))
	f.Add([]byte("BEGIN:VCALENDAR\nBEGIN:VEVENT\nDTSTART;X=\u0250\u0250;TZID=A:20260101\nDTEND:99991231\nRRULE:FREQ=DAILY\nEND:VEVENT\nEND:VCALENDAR"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		start := time.Now()
		defer func() {
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v", took)
			}
		}()
		events, err := split(raw)
		if err != nil {
			return
		}
		feedName(raw)
		for _, e := range events {
			cal, err := ical.Parse(trim(e.raw()))
			if err != nil {
				continue
			}
			first, last, ok := Span(cal)
			if ok && last != nil && last.Before(first) {
				t.Errorf("a span from %v to %v", first, *last)
			}
			from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			if res := Occurrences(cal, from, from.AddDate(0, 0, 42), time.UTC); len(res.Occurrences) > 0 &&
				(!ok || first.After(from.AddDate(0, 0, 42)) || last != nil && last.Before(from)) {
				t.Errorf("happens outside of its span")
			}
		}
	})
}
