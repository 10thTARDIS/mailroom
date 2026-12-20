// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"testing"

	"mailroom/internal/senderwarn"
)

// The report counts a seeded lookalike exactly once and ordinary mail zero,
// under the #320 known set (written-to / saved / own; the attacker is not in it
// even though it sent mail).
func TestSenderReportCountsLookalikeOnceAndOrdinaryMailZero(t *testing.T) {
	ix := senderwarn.NewIndex([]string{"me.example"}, []string{"paypal.example", "shop.example"})
	a := newSenderAgg()
	for i, m := range []struct{ from, domain string }{
		{"a@shop.example", "shop.example"},
		{"b@paypal.example", "paypal.example"},
		{"c@me.example", "me.example"},
		{"d@unrelated.example", "unrelated.example"},
		{"e@shops.example", "shops.example"}, // one-character neighbour, not a lookalike
	} {
		a.addLookalike(ix, string(rune('a'+i)), m.from, m.domain, true)
	}
	if a.lookalikeMessages != 0 || len(a.lookalikePairs) != 0 {
		t.Fatalf("ordinary mail counted: %d messages, %v", a.lookalikeMessages, a.lookalikePairs)
	}
	a.addLookalike(ix, "x", "evil@paypa1.example", "paypa1.example", true)
	if a.lookalikeMessages != 1 || a.lookalikePairs["paypa1.example -> paypal.example"] != 1 || len(a.lookalikeSamples) != 1 {
		t.Fatalf("seeded lookalike: %d messages, pairs %v, samples %v", a.lookalikeMessages, a.lookalikePairs, a.lookalikeSamples)
	}
	// A second message from the same pair is a second message, the same pair.
	a.addLookalike(ix, "y", "evil@paypa1.example", "paypa1.example", false)
	if a.lookalikeMessages != 2 || len(a.lookalikePairs) != 1 {
		t.Errorf("repeat: %d messages, %d pairs", a.lookalikeMessages, len(a.lookalikePairs))
	}
}
