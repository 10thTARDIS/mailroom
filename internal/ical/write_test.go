// SPDX-License-Identifier: AGPL-3.0-only

package ical

import (
	"strings"
	"testing"
)

// Whatever a value or a parameter holds, it stays one line, and reads back as one property.
func TestAPropertyStaysOneLine(t *testing.T) {
	const bad = "a\r\nBEGIN:VALARM\rX:1\nY:2\x00\u0085Z"
	for _, p := range []Property{
		{Name: "SUMMARY", Value: bad},
		TextProperty("SUMMARY", bad),
		{Name: "SUMMARY", Params: map[string][]string{"CN": {bad + `";X="b`, "two: 2"}, "TZID": {"Europe/Berlin"}}, Value: "x"},
	} {
		raw := string(AppendProperty(nil, p))
		one := strings.ReplaceAll(raw, "\r\n ", "")
		if strings.Count(one, "\r\n") != 1 || strings.ContainsAny(strings.TrimSuffix(one, "\r\n"), "\r\n\x00\u0085") {
			t.Errorf("%q", raw)
		}
		cal, err := Parse([]byte("BEGIN:VCALENDAR\r\n" + raw + "END:VCALENDAR\r\n"))
		if err != nil || len(cal.Properties) != 1 || len(cal.Children) != 0 || len(cal.Properties[0].Params) != len(p.Params) {
			t.Errorf("%q: %+v, %v", raw, cal, err)
		}
	}
}
