// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
	"mailroom/internal/kind"
)

func TestFilingMeaningReport(t *testing.T) {
	news, updates := ulid.Make(), ulid.Make()
	names := map[ulid.ULID]string{news: "News", updates: "Updates"}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	facts := map[ulid.ULID]kind.Facts{}
	var raw []filingeval.Filing
	vectors := map[ulid.ULID][]float32{}
	add := func(sender string, i int, area ulid.ULID, by, subject string, v []float32) {
		f := filingeval.Filing{Message: ulid.Make(), Sender: sender, Area: area, By: by,
			Arrived: start.AddDate(0, 0, i), At: start.AddDate(0, 0, i).Add(time.Hour)}
		facts[f.Message] = kind.Facts{FromAddress: sender, Subject: subject}
		vectors[f.Message] = v
		raw = append(raw, f)
	}
	for i := range 60 {
		if i%2 == 0 {
			add("paper@news.example", i, news, "user", "Gardens in spring", []float32{1, 0})
		} else {
			add("paper@news.example", i, updates, "user", "Our office moves", []float32{0, 1})
		}
		add("one@area.example", i, news, "user", "Hello", []float32{1, 0})
	}
	add("paper@news.example", 61, news, "desk", "Trees in spring", []float32{1, 0})
	add("paper@news.example", 62, news, "desk", "Our office is closed", []float32{0, 1})

	placed := placedMail(raw, facts, start)
	if len(placed) != 62 {
		t.Fatalf("%d messages, want only those of the sender with two areas", len(placed))
	}
	for i := range placed {
		placed[i].Content = &filingeval.Content{Vector: vectors[placed[i].Message]}
	}
	print := func(samples int) string {
		var b strings.Builder
		printFilingMeaningReport(&b, placed, names, contentRead{messages: 62}, 90, start, samples, func(id ulid.ULID) string { return facts[id].Subject })
		return b.String()
	}
	got := strings.Join(strings.Fields(print(0)), " ")
	for _, want := range []string{
		"1 sender(s) whose mail you filed into more than one area", "58 asked about: you filed 56 of them yourself, and left 2",
		"shuffled among each sender's mail: passed", "as it is now answered 0, right 0", "whenever it can 56 56 1.00", "1 / 1", "nothing was moved or written",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, print(0))
		}
	}
	for _, private := range []string{"news.example", "spring", "office"} {
		if strings.Contains(got, private) {
			t.Errorf("the counts name %q", private)
		}
	}
	if got := print(1); !strings.Contains(got, `"Our office is closed" → Updates, like "Our office moves"; you left it in News`) {
		t.Errorf("no reason in:\n%s", got)
	}
}
