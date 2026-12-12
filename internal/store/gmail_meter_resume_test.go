// SPDX-License-Identifier: AGPL-3.0-only

package store

import "testing"

// The resume hour is the first hour whose window falls under the limit: the
// oldest buckets drop out first.
func TestRingResumeHour(t *testing.T) {
	ring := make([]int64, meterHours)
	now := int64(1000)
	// 400 bytes in each of the hours now-6 .. now-1; limit 1800 is spent at 2400.
	for h := now - 6; h < now; h++ {
		ring[h%meterHours] = 400
	}
	if _, ok := ringResumeHour(ring, now-1, now, 2500); ok {
		t.Error("2400 bytes against a 2500 limit is not paused")
	}
	h, ok := ringResumeHour(ring, now-1, now, 1800)
	if !ok {
		t.Fatal("2400 bytes against an 1800 limit should be paused")
	}
	// Window at hour H covers H-24 .. H. Hour now-6 leaves at now+19 (2000 left),
	// now-5 at now+20 (1600 < 1800).
	if want := now + 20; h != want {
		t.Errorf("resume hour = now%+d, want now+20", h-now)
	}
}
