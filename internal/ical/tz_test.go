// SPDX-License-Identifier: AGPL-3.0-only

package ical

import (
	"strings"
	"testing"
	"time"
)

// Zones that a calendar describes itself, under names nobody knows.
func TestTheCalendarsOwnZones(t *testing.T) {
	block := func(kind, start, from, to, rule string) string {
		if rule != "" {
			rule = "RRULE:" + rule + "\n"
		}
		return "BEGIN:" + kind + "\nDTSTART:" + start + "\nTZOFFSETFROM:" + from + "\nTZOFFSETTO:" + to + "\n" + rule + "END:" + kind + "\n"
	}
	for _, c := range []struct{ name, blocks, wall, want string }{
		// Outlook writes 1601.
		{"one that never changes", block("STANDARD", "16010101T000000", "+0553", "+0530", ""), "20260705T090000", "2026-07-05T03:30"},
		{"summer time given up", block("DAYLIGHT", "19920329T020000", "+0300", "+0400", "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU;UNTIL=20100327T230000Z") +
			block("STANDARD", "19961027T030000", "+0400", "+0300", "FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU;UNTIL=20101030T230000Z") +
			block("STANDARD", "20141026T020000", "+0400", "+0300", ""), "20260705T090000", "2026-07-05T06:00"},
		{"still on the last change of a rule that ended", block("DAYLIGHT", "19920329T020000", "+0300", "+0400", "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU;UNTIL=20110326T230000Z") +
			block("STANDARD", "19961027T030000", "+0400", "+0300", "FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU;UNTIL=20101030T230000Z"), "20130105T090000", "2013-01-05T05:00"},
		{"before all of them", block("STANDARD", "20200101T000000", "+0100", "+0200", ""), "20190705T090000", "2019-07-05T08:00"},
		{"between two single changes", block("STANDARD", "20200101T000000", "+0100", "+0200", "") + block("STANDARD", "20220101T000000", "+0200", "+0500", ""),
			"20210705T090000", "2021-07-05T07:00"},
		{"changes listed one by one, summer", strings.ReplaceAll(block("DAYLIGHT", "20260329T020000", "+0100", "+0200", "")+block("STANDARD", "20261025T030000", "+0200", "+0100", ""),
			"END:DAYLIGHT", "RDATE:20270328T020000,20280326T020000\nEND:DAYLIGHT"), "20280701T120000", "2028-07-01T10:00"},
		{"changes listed one by one, winter", strings.ReplaceAll(block("DAYLIGHT", "20260329T020000", "+0100", "+0200", "")+block("STANDARD", "20261025T030000", "+0200", "+0100", ""),
			"END:STANDARD", "RDATE:20271031T030000\nRDATE:20281029T030000\nEND:STANDARD"), "20281201T120000", "2028-12-01T11:00"},
		{"summer", twoRules(block), "20260705T090000", "2026-07-05T07:00"},
		{"winter", twoRules(block), "20260105T090000", "2026-01-05T08:00"},
	} {
		cal, err := Parse([]byte(strings.ReplaceAll("BEGIN:VCALENDAR\nBEGIN:VTIMEZONE\nTZID:Office\n"+c.blocks+
			"END:VTIMEZONE\nBEGIN:VEVENT\nDTSTART;TZID=Office:"+c.wall+"\nEND:VEVENT\nEND:VCALENDAR\n", "\n", "\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		start := cal.ChildrenNamed("VEVENT")[0].Prop("DTSTART")
		w, ok := NewZones(cal).Read(start)
		if !ok || w.Floating {
			t.Errorf("%s: %+v, %v", c.name, w, ok)
			continue
		}
		if got := w.Instant(w.Time, time.UTC).UTC().Format("2006-01-02T15:04"); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		// An invitation says the same.
		if at, ok := resolveTime(start, cal); !ok || at.Kind != TimeUTC || at.UTC.Format("2006-01-02T15:04") != c.want {
			t.Errorf("%s, in an invitation: %+v", c.name, at)
		}
	}
}

func twoRules(block func(kind, start, from, to, rule string) string) string {
	return block("STANDARD", "16010101T030000", "+0200", "+0100", "FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU") +
		block("DAYLIGHT", "16010101T020000", "+0100", "+0200", "FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU")
}
