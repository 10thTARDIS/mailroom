// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"testing"
	"time"
)

// The extraction slot cap is enforced: with every slot taken a request gives up
// after the wait with ok=false instead of queueing for ever, and a freed slot is
// usable again.
func TestOfficeExtractionSlotsAreCapped(t *testing.T) {
	oldWait := officeSlotWait
	officeSlotWait = 50 * time.Millisecond
	defer func() { officeSlotWait = oldWait }()

	var releases []func()
	for i := 0; i < cap(officeExtractSlots); i++ {
		rel, ok := acquireOfficeSlot(context.Background())
		if !ok {
			t.Fatalf("slot %d of %d was refused while slots were free", i+1, cap(officeExtractSlots))
		}
		releases = append(releases, rel)
	}
	start := time.Now()
	if _, ok := acquireOfficeSlot(context.Background()); ok {
		t.Fatalf("a %dth slot was granted: the cap is not enforced", cap(officeExtractSlots)+1)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("waited %s for a slot; the wait must be bounded by officeSlotWait", d)
	}
	// A cancelled request does not wait the full time either.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	officeSlotWait = time.Hour
	if _, ok := acquireOfficeSlot(ctx); ok {
		t.Errorf("a cancelled request was granted a slot")
	}
	officeSlotWait = 50 * time.Millisecond

	// Control: freeing one slot makes exactly one available.
	releases[0]()
	rel, ok := acquireOfficeSlot(context.Background())
	if !ok {
		t.Fatalf("a freed slot was not reusable")
	}
	rel()
	for _, r := range releases[1:] {
		r()
	}
	if len(officeExtractSlots) != 0 {
		t.Errorf("%d slots leaked", len(officeExtractSlots))
	}
}
