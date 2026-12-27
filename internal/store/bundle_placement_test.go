// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"testing"

	"github.com/oklog/ulid/v2"
)

// Quiet is the push decision (ADR-065 section 4): a message that went into a
// bundle stays out of the push only when the bundle's Notify is off and the
// sender is no VIP. Every other row notifies.
func TestBundlePlacementQuiet(t *testing.T) {
	area := ulid.Make()
	cases := []struct {
		name string
		p    BundlePlacement
		want bool
	}{
		{"placed, notify off, not a VIP", BundlePlacement{Reason: BundlePlaced, AreaID: &area}, true},
		{"placed, notify on", BundlePlacement{Reason: BundlePlaced, AreaID: &area, Notify: true}, false},
		{"placed, notify off, a VIP", BundlePlacement{Reason: BundlePlaced, AreaID: &area, VIP: true}, false},
		{"placed, notify on, a VIP", BundlePlacement{Reason: BundlePlaced, AreaID: &area, Notify: true, VIP: true}, false},
		{"not a member (mail that did not enter a bundle)", BundlePlacement{Reason: BundleNotMember}, false},
		{"a rule's label decided (it did not enter a bundle)", BundlePlacement{Reason: BundleLabelDecided}, false},
		// A NOT-placed result with the other fields set must still not be quiet:
		// Quiet is about a message that WENT INTO a bundle.
		{"not placed even with notify off", BundlePlacement{Reason: BundleNotMember, Notify: false, VIP: false}, false},
	}
	for _, tc := range cases {
		if got := tc.p.Quiet(); got != tc.want {
			t.Errorf("%s: Quiet() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
