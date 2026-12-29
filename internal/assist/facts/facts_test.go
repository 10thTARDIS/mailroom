// SPDX-License-Identifier: AGPL-3.0-only

package facts

import (
	"strings"
	"testing"
	"time"
)

var source = []Source{
	{Sent: time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC), Text: "Ann Reyes\nBoiler\nThe repair costs 1,240.50 euros. Can you do Friday at 3pm? Otherwise tomorrow."},
	{Sent: time.Date(2026, 3, 9, 8, 0, 0, 0, time.UTC), Text: "Bo Lind\nRe: Boiler\nNext Friday then. Ring O’Brien’s office, two keys, version 2.4.1. Pay by 1 April, half (50 %) now. Closed on Sundays."},
}

func TestFigures(t *testing.T) {
	for answer, want := range map[string]string{
		"It costs €1.240,50, half of it (50%) now.": "",
		"It costs 1240.5 euros.":                    "",
		"It costs 1,250.50 euros.":                  "number 1,250.50",
		"Friday 6 March at 15:00":                   "",
		"Friday 6 March at 4pm":                     "time 4pm",
		"The repair is tomorrow.":                   "", // as Ann wrote it
		"The repair was planned for 3 March 2026.":  "",
		"The repair is on 5 March.":                 "date 5 March",
		"Moved to 20 March, or 13 March.":           "", // "next Friday" either way
		"Pay by April 1, 2026.":                     "",
		"Pay by April 2.":                           "date April 2",
		"On Wednesday.":                             "", // 1 April is one
		"Is it open on a Sunday?":                   "",
		"On Saturday.":                              "date Saturday",
		"Bring 2 keys.":                             "",
		"Bring 3 keys.":                             "number 3",
		"Version 2.4.1, not 2.4.2":                  "number 2.4.2",
		"Written on 2 March at 9:30.":               "",
	} {
		if got := list(Figures(answer, source)); got != want {
			t.Errorf("%q: got %q, want %q", answer, got, want)
		}
	}
	if got := list(Figures("On 5 May, 12 people", nil)); got != "date 5 May, number 12" {
		t.Errorf("without a source: %q", got)
	}
}

func TestNames(t *testing.T) {
	for answer, want := range map[string]string{
		"Ann asks Bo to call O'Brien. Someone else can't.": "",
		"The repair is Ann's. I think Friday is OK.":       "",
		"The plumber is Carla.":                            "name Carla",
		"Ask Ann-Marie.":                                   "name Ann-Marie",
		"Carla is first here.":                             "", // not looked at
	} {
		if got := list(Names(answer, source)); got != want {
			t.Errorf("%q: got %q, want %q", answer, got, want)
		}
	}
}

func TestPlainNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"1,200.50": "1200.5", "1.200,50": "1200.5", "1200": "1200", "1.200": "1200", "1,200,000": "1200000",
		"1'200.00": "1200", "0.125": "0.125", "3.5": "3.5", "3,50": "3.5", "007": "7", "0": "0", "192.0.2.1": "192.0.2.1",
	} {
		if got := plain(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func list(in []Invention) string {
	var out []string
	for _, i := range in {
		out = append(out, string(i.Kind)+" "+i.Text)
	}
	return strings.Join(out, ", ")
}
