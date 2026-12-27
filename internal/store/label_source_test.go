// SPDX-License-Identifier: AGPL-3.0-only

package store

import "testing"

// A bundle label is DECIDED wherever a rule's is (ADR-065 section 3): it is not
// an automatic placement, so learned placement's backfill and report treat a
// message carrying one as already placed. Only a move into another area may
// swap it, and never a user's or a rule's label.
//
// PROBE: add LabelByBundle to AutomaticAreaPlacement and the first loop goes
// red (the bundle would read as tentative and learned placement could override it).
func TestBundleLabelIsDecided(t *testing.T) {
	for _, by := range []string{LabelByUser, LabelByRule, LabelByBundle, LabelByLearned, LabelByAgent, LabelByML} {
		if AutomaticAreaPlacement(by) {
			t.Errorf("AutomaticAreaPlacement(%q) = true: it is a decision, learned placement must not replace it", by)
		}
	}
	for _, by := range []string{LabelByDesk, LabelBySetup} {
		if !AutomaticAreaPlacement(by) {
			t.Errorf("AutomaticAreaPlacement(%q) = false, want true (the control)", by)
		}
	}
	for _, by := range automaticAreaPlacements {
		if !AutomaticAreaPlacement(by) {
			t.Errorf("automaticAreaPlacements has %q, which AutomaticAreaPlacement refuses", by)
		}
	}
	if got := BundleLabelSource().Kind; got != LabelByBundle {
		t.Errorf("BundleLabelSource kind = %q", got)
	}
}

func TestSwappableAreaLabel(t *testing.T) {
	for by, want := range map[string]bool{
		LabelByDesk: true, LabelBySetup: true, LabelByBundle: true,
		LabelByUser: false, LabelByRule: false, LabelByLearned: false, LabelByAgent: false, LabelByML: false,
	} {
		if got := SwappableAreaLabel(by); got != want {
			t.Errorf("SwappableAreaLabel(%q) = %v, want %v", by, got, want)
		}
	}
}
