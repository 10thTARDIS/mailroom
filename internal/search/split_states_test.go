// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"reflect"
	"testing"
	"time"
)

func TestSplitStates(t *testing.T) {
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	for q, want := range map[string]int{ // how many clauses the store takes
		"is:unread": 1, "-is:unread": 1, "after:2026-01-01 is:starred": 2, "(is:draft OR has:attachment)": 1, "newer_than:2d": 1,
		"from:a@example.com": 0, "(is:unread OR from:a@example.com)": 0, "has:pdf": 0, "is:junk": 0, "is:trashed": 0, "keyword:read": 0,
		"subject:unread": 0, "larger:1mb": 0, "label:Work is:unread": 1,
	} {
		root := Parse(q, ParseOptions{Now: now}).Root
		all := flattenAnd(root)
		rest, states := SplitStates(root)
		got := 0
		if states != nil {
			got = len(flattenAnd(states))
		}
		left := len(flattenAnd(rest))
		if _, none := rest.(All); none {
			left = 0
		}
		if got != want || got+left != len(all) {
			t.Errorf("%s: the store takes %d and leaves %d of %d, want %d", q, got, left, len(all), want)
		}
	}
	if got := (DateRange{From: now}).Days(); !reflect.DeepEqual(got, DateRange{From: time.Date(2026, 5, 6, 0, 0, 0, 0, time.UTC)}) {
		t.Errorf("%+v", got)
	}
}
