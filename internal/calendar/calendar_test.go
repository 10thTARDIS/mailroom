// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailroom/internal/ical"
)

func parsed(t *testing.T, lines string) *ical.Component {
	t.Helper()
	cal, err := ical.Parse([]byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" + strings.ReplaceAll(strings.TrimSpace(lines), "\n", "\r\n") + "\r\nEND:VCALENDAR\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return cal
}

func eventOf(lines string) string {
	return "BEGIN:VEVENT\nUID:a\nSUMMARY:Standup\n" + strings.TrimSpace(lines) + "\nEND:VEVENT\n"
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	for _, f := range []string{"2006-01-02T15:04", "2006-01-02"} {
		if v, err := time.Parse(f, s); err == nil {
			return v
		}
	}
	t.Fatalf("not a time: %s", s)
	return time.Time{}
}

// in gives the starts of a window, in UTC.
func in(t *testing.T, cal *ical.Component, from, to string) (string, Result) {
	t.Helper()
	res := Occurrences(cal, at(t, from), at(t, to), time.UTC)
	var out []string
	for _, o := range res.Occurrences {
		f := "2006-01-02T15:04"
		if o.AllDay {
			f = "2006-01-02"
		}
		out = append(out, o.Start.UTC().Format(f))
	}
	return strings.Join(out, " "), res
}

// What the rules give was worked out with another program, python-dateutil 2.8.2. Rules whose start
// that program leaves out are not here: the start always counts (RFC 5545 section 3.8.5.3).
func TestRulesAgreeWithAnotherProgram(t *testing.T) {
	raw, err := os.ReadFile("testdata/rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Rule, Start, From, To, Days string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 500 {
		t.Fatalf("only %d cases", len(cases))
	}
	day := func(s string) time.Time {
		d, err := time.Parse("20060102", s)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, c := range cases {
		cal := parsed(t, eventOf("DTSTART;VALUE=DATE:"+c.Start+"\nRRULE:"+c.Rule))
		res := Occurrences(cal, day(c.From), day(c.To), time.UTC)
		var got []string
		for _, o := range res.Occurrences {
			got = append(got, o.Start.Format("20060102"))
		}
		if strings.Join(got, " ") != c.Days || res.Incomplete {
			t.Errorf("%s from %s in %s to %s\n got %v\nwant %s", c.Rule, c.Start, c.From, c.To, got, c.Days)
		}
	}
}

func TestAnEventStaysAtItsTimeWhenTheClocksChange(t *testing.T) {
	for _, zone := range []struct{ name, tz string }{
		{"known", "DTSTART;TZID=America/New_York:"},
		{"from the file", "DTSTART;TZID=Eastern Standard Time:"},
	} {
		t.Run(zone.name, func(t *testing.T) {
			vtz := `BEGIN:VTIMEZONE
TZID:Eastern Standard Time
BEGIN:STANDARD
DTSTART:16010101T020000
TZOFFSETFROM:-0400
TZOFFSETTO:-0500
RRULE:FREQ=YEARLY;BYDAY=1SU;BYMONTH=11
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:16010101T020000
TZOFFSETFROM:-0500
TZOFFSETTO:-0400
RRULE:FREQ=YEARLY;BYDAY=2SU;BYMONTH=3
END:DAYLIGHT
END:VTIMEZONE
`
			cal := parsed(t, vtz+eventOf(zone.tz+"20260304T090000\nDURATION:PT30M\nRRULE:FREQ=WEEKLY;COUNT=3"))
			if got, _ := in(t, cal, "2026-03-01", "2026-04-01"); got != "2026-03-04T14:00 2026-03-11T13:00 2026-03-18T13:00" {
				t.Error(got)
			}
		})
	}
	// In each zone, a time that is skipped and one that comes twice.
	for _, c := range []struct{ zone, start, want string }{
		{"America/New_York", "20260307T023000", "2026-03-07T07:30 2026-03-08T07:30 2026-03-09T06:30"},
		{"America/New_York", "20261031T013000", "2026-10-31T05:30 2026-11-01T05:30 2026-11-02T06:30"},
		{"Europe/Berlin", "20260328T023000", "2026-03-28T01:30 2026-03-29T01:30 2026-03-30T00:30"},
		{"Europe/Berlin", "20261024T023000", "2026-10-24T00:30 2026-10-25T00:30 2026-10-26T01:30"},
		{"Australia/Lord_Howe", "20260404T014500", "2026-04-03T14:45 2026-04-04T14:45 2026-04-05T15:15"},
		{"Australia/Lord_Howe", "20261003T021500", "2026-10-02T15:45 2026-10-03T15:45 2026-10-04T15:15"},
	} {
		cal := parsed(t, eventOf("DTSTART;TZID="+c.zone+":"+c.start+"\nRRULE:FREQ=DAILY;COUNT=3"))
		if got, _ := in(t, cal, "2026-01-01", "2027-01-01"); got != c.want {
			t.Errorf("%s %s: %s", c.zone, c.start, got)
		}
	}
}

func TestFloatingTimesAreTheReadersOwn(t *testing.T) {
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	cal := parsed(t, eventOf("DTSTART:20260304T090000"))
	res := Occurrences(cal, at(t, "2026-03-01"), at(t, "2026-04-01"), tokyo)
	if len(res.Occurrences) != 1 || !res.Occurrences[0].Start.Equal(at(t, "2026-03-04T00:00")) {
		t.Errorf("%+v", res)
	}
}

func TestExceptionsAndMovedOccurrences(t *testing.T) {
	series := eventOf("DTSTART:20260302T090000Z\nDTEND:20260302T100000Z\nRRULE:FREQ=DAILY;COUNT=6\nRDATE:20260320T090000Z\nEXDATE:20260303T090000Z,20260304T090000Z")
	moved := eventOf("RECURRENCE-ID:20260305T090000Z\nDTSTART:20260315T120000Z\nDTEND:20260315T123000Z")
	gone := eventOf("RECURRENCE-ID:20260306T090000Z\nDTSTART:20260306T090000Z\nSTATUS:CANCELLED")
	cal := parsed(t, series+moved+gone)
	got, res := in(t, cal, "2026-03-01", "2026-04-01")
	if got != "2026-03-02T09:00 2026-03-07T09:00 2026-03-15T12:00 2026-03-20T09:00" {
		t.Error(got)
	}
	if o := res.Occurrences[2]; !o.Recurring || !o.Original.Equal(at(t, "2026-03-05T09:00")) || o.End.Sub(o.Start) != 30*time.Minute {
		t.Errorf("%+v", o)
	}
	// It is where it went, and no longer where it was.
	if got, _ := in(t, cal, "2026-03-05", "2026-03-06"); got != "" {
		t.Error(got)
	}
	// An exception by its day only.
	cal = parsed(t, eventOf("DTSTART:20260302T090000Z\nRRULE:FREQ=DAILY;COUNT=3\nEXDATE;VALUE=DATE:20260303"))
	if got, _ := in(t, cal, "2026-03-01", "2026-04-01"); got != "2026-03-02T09:00 2026-03-04T09:00" {
		t.Error(got)
	}
	cal = parsed(t, eventOf("DTSTART:20260302T090000Z\nSTATUS:CANCELLED\nRRULE:FREQ=DAILY"))
	if got, _ := in(t, cal, "2026-03-01", "2026-04-01"); got != "" {
		t.Error(got)
	}
}

func TestTheEdgesOfAWindow(t *testing.T) {
	for _, c := range []struct{ event, from, to, want string }{
		{"DTSTART:20260302T090000Z\nDTEND:20260302T100000Z", "2026-03-02T10:00", "2026-03-03", ""},
		{"DTSTART:20260302T090000Z\nDTEND:20260302T100000Z", "2026-03-02T09:59", "2026-03-03", "2026-03-02T09:00"},
		{"DTSTART:20260302T090000Z\nDTEND:20260302T100000Z", "2026-03-01", "2026-03-02T09:00", ""},
		{"DTSTART:20260302T090000Z", "2026-03-02T09:00", "2026-03-03", "2026-03-02T09:00"},
		{"DTSTART;VALUE=DATE:20260302", "2026-03-02", "2026-03-03", "2026-03-02"},
		{"DTSTART;VALUE=DATE:20260302", "2026-03-03", "2026-03-04", ""},
		{"DTSTART;VALUE=DATE:20260227\nDTEND;VALUE=DATE:20260305", "2026-03-04", "2026-03-05", "2026-02-27"},
		// A long one that repeats, and began before the window.
		{"DTSTART;VALUE=DATE:20250101\nDURATION:P10D\nRRULE:FREQ=MONTHLY", "2026-03-08", "2026-03-09", "2026-03-01"},
	} {
		if got, _ := in(t, parsed(t, eventOf(c.event)), c.from, c.to); got != c.want {
			t.Errorf("%q in %s to %s: %q, not %q", c.event, c.from, c.to, got, c.want)
		}
	}
}

func TestWhatCannotBeFollowedIsSaid(t *testing.T) {
	for v, want := range map[string]error{
		"FREQ=SECONDLY;COUNT=2000000000": ErrUnsupported, "FREQ=YEARLY;BYWEEKNO=20": ErrUnsupported, "FREQ=DAILY;BYHOUR=9,10": ErrUnsupported,
		"": ErrRule, "INTERVAL=2": ErrRule, "FREQ=NEVER": ErrRule, "FREQ=DAILY;INTERVAL=0": ErrRule, "FREQ=DAILY;INTERVAL=-1": ErrRule, "FREQ=DAILY;FREQ=DAILY": ErrRule,
		"FREQ=DAILY;COUNT=1;UNTIL=20260101": ErrRule, "FREQ=MONTHLY;BYMONTHDAY=0": ErrRule, "FREQ=MONTHLY;BYDAY=54MO": ErrRule, "FREQ=WEEKLY;BYDAY=1MO": ErrRule,
		"FREQ=DAILY;" + strings.Repeat("X", 1000): ErrRule,
	} {
		if _, err := parseRule(v); !errors.Is(err, want) {
			t.Errorf("%.40q: %v", v, err)
		}
		// The first one is a fact all the same.
		got, res := in(t, parsed(t, eventOf("DTSTART:20260302T090000Z\nRRULE:"+v)), "2026-03-01", "2026-04-01")
		if v != "" && (got != "2026-03-02T09:00" || !res.Incomplete) {
			t.Errorf("%.40q: %q %v", v, got, res.Incomplete)
		}
	}
	if _, res := in(t, parsed(t, eventOf("DTSTART:20260302T090000Z\nRRULE:FREQ=DAILY;UNTIL=soon")), "2026-03-01", "2026-04-01"); !res.Incomplete {
		t.Error("an end that can't be read was not reported")
	}
}

func TestHostileCalendarsCostLittle(t *testing.T) {
	never := "RRULE:FREQ=MONTHLY;BYMONTH=2;BYMONTHDAY=30;COUNT=5\n"
	for name, lines := range map[string]string{
		"many rules that give nothing":                "DTSTART:00010101T000000Z\n" + strings.Repeat(never, 3000),
		"counting from long ago":                      "DTSTART:00010101T000000Z\nRRULE:FREQ=DAILY;COUNT=2000000000\n",
		"far steps":                                   "DTSTART:00010101T000000Z\n" + strings.Repeat("RRULE:FREQ=DAILY;INTERVAL=2;BYMONTH=2;BYMONTHDAY=30;COUNT=9\n", 2800),
		"a zone of many rules, counted from long ago": "DTSTART;TZID=Own:00010101T000000\nRRULE:FREQ=DAILY;COUNT=2000000000\n",
		"a zone of many rules, many dates":            "DTSTART;TZID=Own:20260101T000000\nRDATE;TZID=Own:" + strings.TrimSuffix(strings.Repeat("20260101T000001,", 12000), ",") + "\n",
		"a zone of many rules, many exceptions":       "DTSTART;TZID=Own:20260101T000000\nRRULE:FREQ=DAILY\nEXDATE;TZID=Own:" + strings.TrimSuffix(strings.Repeat("20270101T000001,", 12000), ",") + "\n",
		"a zone of many rules, many properties":       "DTSTART;TZID=Own:20260101T000000\n" + strings.Repeat("EXDATE;TZID=Own:20260101T000001\n", 2800),
		"a year of many dates":                        "DTSTART:20260101T000000Z\nRDATE:" + strings.TrimSuffix(strings.Repeat("20260101T000000Z,", 12000), ",") + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			// 250 rules is about what the limits of a calendar leave room for.
			var own strings.Builder
			for i := range 250 {
				fmt.Fprintf(&own, "BEGIN:STANDARD\nDTSTART:16010101T%06d\nTZOFFSETFROM:-0400\nTZOFFSETTO:-0500\nRRULE:FREQ=YEARLY;BYDAY=1SU;BYMONTH=11\nEND:STANDARD\n", i%60)
			}
			cal := parsed(t, "BEGIN:VTIMEZONE\nTZID:Own\n"+own.String()+"END:VTIMEZONE\n"+eventOf(lines))
			begun := time.Now()
			_, res := in(t, cal, "2026-01-01", "2027-01-01")
			if took := time.Since(begun); took > time.Second {
				t.Errorf("took %v", took)
			}
			if name != "a year of many dates" && !strings.HasSuffix(name, "many properties") && !res.Incomplete {
				t.Error("what was cut off was not reported")
			}
		})
	}
	// More of them than one window may have.
	var b strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&b, "RDATE:%s\n", time.Date(2026, 1, 1, 0, i, 0, 0, time.UTC).Format("20060102T150405Z"))
	}
	_, res := in(t, parsed(t, eventOf("DTSTART:20260101T000000Z\n"+b.String())), "2026-01-01", "2027-01-01")
	if len(res.Occurrences) != MaxOccurrences || !res.Incomplete {
		t.Errorf("%d, %v", len(res.Occurrences), res.Incomplete)
	}
}

// Days that only have to be counted cost no more than that, so an old event is still whole.
func TestAnOldEventIsWhole(t *testing.T) {
	rule := "BEGIN:STANDARD\nDTSTART:16010101T020000\nTZOFFSETFROM:-0400\nTZOFFSETTO:-0500\nRRULE:FREQ=YEARLY;BYDAY=1SU;BYMONTH=11\nEND:STANDARD\n"
	cal := parsed(t, "BEGIN:VTIMEZONE\nTZID:Own\n"+strings.Repeat(rule, 40)+"END:VTIMEZONE\n"+eventOf("DTSTART;TZID=Own:19900101T090000\nRRULE:FREQ=DAILY;COUNT=20000"))
	if got, res := in(t, cal, "2026-03-01", "2026-03-03"); got != "2026-03-01T14:00 2026-03-02T14:00" || res.Incomplete {
		t.Error(got, res.Incomplete)
	}
}

func TestWhatAnOccurrenceSays(t *testing.T) {
	_, res := in(t, parsed(t, "BEGIN:VEVENT\nUID:b\nSUMMARY:Lunch\\, with\\nBcc: x\nLOCATION:Room 1\nTRANSP:TRANSPARENT\nDTSTART:20260302T120000Z\nDTEND:20260302T110000Z\nEND:VEVENT"), "2026-03-01", "2026-04-01")
	if len(res.Occurrences) != 1 {
		t.Fatal(res)
	}
	o := res.Occurrences[0]
	if o.UID != "b" || o.Summary != "Lunch, with Bcc: x" || o.Location != "Room 1" || !o.Free || o.Recurring || o.End.Before(o.Start) {
		t.Errorf("%+v", o)
	}
}

func TestNothingIsFetched(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) < 3 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range f.Imports {
			if !strings.HasSuffix(name, "_test.go") && strings.HasPrefix(i.Path.Value, `"net`) {
				t.Errorf("%s imports %s", name, i.Path.Value)
			}
		}
	}
}
