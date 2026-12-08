// SPDX-License-Identifier: AGPL-3.0-only

package metrics

import "sync"

// IndexStateTracker publishes the instance-wide search-index state (#207): how
// many users are mid-rebuild, and the lowest and highest schema version across
// the users that have reported one. Reports arrive concurrently per user, so it
// keeps the latest state of each and recomputes the aggregate. The gauges carry
// no user id; per-user detail is in the rebuild log lines.
type IndexStateTracker struct {
	mu     sync.Mutex
	m      *Metrics
	byUser map[string]indexState
}

type indexState struct {
	version    int
	rebuilding bool
}

// NewIndexStateTracker returns a tracker that drives m's search-index gauges.
func NewIndexStateTracker(m *Metrics) *IndexStateTracker {
	return &IndexStateTracker{m: m, byUser: map[string]indexState{}}
}

// Set records one user's index schema version and rebuild state, then
// republishes the aggregate gauges. The user key is never exported.
func (t *IndexStateTracker) Set(user string, version int, rebuilding bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byUser[user] = indexState{version: version, rebuilding: rebuilding}
	n, lo, hi := 0, 0, 0
	first := true
	for _, v := range t.byUser {
		if v.rebuilding {
			n++
		}
		if first || v.version < lo {
			lo = v.version
		}
		if first || v.version > hi {
			hi = v.version
		}
		first = false
	}
	t.m.SearchIndexRebuilding.Set(float64(n))
	t.m.SearchIndexSchemaVersion.WithLabelValues("min").Set(float64(lo))
	t.m.SearchIndexSchemaVersion.WithLabelValues("max").Set(float64(hi))
}
