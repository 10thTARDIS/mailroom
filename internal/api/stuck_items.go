// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"sort"

	"mailroom/internal/store"
)

// stuckItemsOf lists dead intents newest failure first, bounded at
// healthMaxStuckItems.
func stuckItemsOf(dead []store.Intent) []healthStuckItem {
	sorted := append([]store.Intent(nil), dead...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].FailedAt.After(sorted[j].FailedAt) })
	if len(sorted) > healthMaxStuckItems {
		sorted = sorted[:healthMaxStuckItems]
	}
	items := make([]healthStuckItem, 0, len(sorted))
	for _, in := range sorted {
		items = append(items, healthStuckItem{
			ID: in.ID.String(), Op: string(in.Op), Reason: in.DeadReason,
			FailedAt: jmapDate(in.FailedAt), Attempts: in.Attempts,
		})
	}
	return items
}
