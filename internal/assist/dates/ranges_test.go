// SPDX-License-Identifier: AGPL-3.0-only

package dates

import (
	"strings"
	"testing"
	"time"
)

func TestSeveralDays(t *testing.T) {
	sent := time.Date(2026, 4, 20, 15, 45, 0, 0, time.UTC)
	for text, want := range map[string]string{
		"from Monday 11th to Wednesday 13th May":        "2026-05-11> 2026-05-13",
		"from Monday, 11 May to Wednesday, 13 May 2026": "2026-05-11> 2026-05-13",
		"11-13 May 2027": "2027-05-11> 2027-05-13",
		"11–13 May":      "2026-05-11> 2026-05-13",
		"on Saturday 13th and Sunday 14th June at 10:00": "2026-06-13> 2026-06-14T10:00",
		"30 to 2 May":              "2026-04-30> 2026-05-02",
		"30 December to 2 January": "2025-12-30> 2026-01-02",
		"May 11 to 13, 2027":       "2027-05-11> 2027-05-13",
		"May 11-13":                "2026-05-11> 2026-05-13",
		"vom 11. bis 13. Mai":      "2026-05-11> 2026-05-13",
		"du 11 au 13 mai":          "2026-05-11> 2026-05-13",
		"del 11 al 13 de mayo":     "2026-05-11> 2026-05-13",
		"pay by 1 April and 2 May": "2026-04-01 2026-05-02",
		"1 April or 2 April":       "2026-04-01 2026-04-02",
		"rooms 4 and 13 May":       "2026-05-04> 2026-05-13", // reads as days; nobody can tell
		"10 and 45 May":            "",
		"31 to 2 March":            "2026-03-02", // there is no 31 February
		"version 2.11 to 13 May":   "2026-05-13",
	} {
		var got []string
		for _, f := range Find(text, sent) {
			s := f.Day.Format("2006-01-02")
			if f.HasTime {
				s = f.Day.Format("2006-01-02T15:04")
			}
			if f.First {
				s += ">"
			}
			got = append(got, s)
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%q: %s, want %s", text, s, want)
		}
	}
}
