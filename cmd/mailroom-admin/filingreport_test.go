// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
)

func TestFilingReport(t *testing.T) {
	day := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	bills, news := ulid.ULID{1}, ulid.ULID{2}
	names := map[ulid.ULID]string{bills: "Bills", news: "News\x1b[31m"}
	var raw []filingeval.Filing
	add := func(sender, by string, area ulid.ULID, d int) {
		at := day.AddDate(0, 0, d)
		raw = append(raw, filingeval.Filing{Message: ulid.ULID{9, byte(len(raw))}, Sender: sender, Area: area, By: by, At: at.Add(time.Hour), Arrived: at})
	}
	print := func() string {
		var b strings.Builder
		if err := printFilingReport(&b, filingeval.NewSet(raw), names, day); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	want := func(out string, lines ...string) {
		t.Helper()
		flat := strings.Join(strings.Fields(out), " ")
		for _, l := range lines {
			if !strings.Contains(flat, l) {
				t.Errorf("the report does not say %q:\n%s", l, out)
			}
		}
		if strings.Contains(out, "@") || strings.Contains(out, "\x1b") {
			t.Errorf("an address or a control character is printed:\n%s", out)
		}
	}

	want(print(), "nothing to score: 0 later messages, from 0 filed in all")

	for i := range 30 {
		add(fmt.Sprintf("s%d@x.example", i%3), "user", bills, i-30)
		add(fmt.Sprintf("s%d@x.example", i%3), "user", bills, i)
	}
	add("s0@x.example", "learned", bills, 1)
	want(print(), "60 message(s) you filed", "learned 1", "split day D = 2026-06-01: 30 filing(s) before it teach, 30 message(s)",
		"taught shuffled areas: passed", "taught the answers: passed", "LEFT OVER: zero, from 30 examined.", "good enough to act on")

	add("s0@x.example", "user", news, 40)
	add("s0@x.example", "user", bills, 41)
	add("new@z.example", "user", news, 42)
	want(print(), "LEFT OVER: 2 of 33 (6.1%)", "ALL 33 31 93.9% | 0 1 1 0", "4 sender(s): 3 always to one area · 0 moved to another area once and stayed · 1 back and forth",
		"1 of them outside the sender's usual area")
}
