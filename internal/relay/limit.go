// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"net/netip"
	"sync"
	"time"
)

// hourly counts events for each key in the current clock hour. It is kept in memory only:
// the addresses it holds are gone with the hour.
type hourly struct {
	most int
	now  func() time.Time

	mu   sync.Mutex
	hour int64
	seen map[string]int
}

// maxLimitKeys bounds the memory of one hour. Past it, unknown keys are refused.
const maxLimitKeys = 200_000

func newHourly(most int, now func() time.Time) *hourly {
	return &hourly{most: most, now: now, seen: map[string]int{}}
}

// allow counts one event for key and reports whether it is within the limit.
func (h *hourly) allow(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hour := h.now().Unix() / 3600; hour != h.hour {
		h.hour, h.seen = hour, map[string]int{}
	}
	n := h.seen[key]
	if n >= h.most || (n == 0 && len(h.seen) >= maxLimitKeys) {
		return false
	}
	h.seen[key] = n + 1
	return true
}

// untilNextHour is what a refused caller is told to wait.
func (h *hourly) untilNextHour() time.Duration {
	return time.Duration(3600-h.now().Unix()%3600) * time.Second
}

// addressKey is what a limit counts an address by. One IPv6 customer has a whole /64, so
// counting single addresses would limit nobody.
func addressKey(addr string) string {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	ip = ip.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	p, err := ip.WithZone("").Prefix(64)
	if err != nil {
		return addr
	}
	return p.String()
}
