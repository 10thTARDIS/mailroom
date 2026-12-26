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

// byAddress limits what one address may do, and for IPv6 also what the networks around
// it may. One customer has at least a /64, often a /56, and a /48 is easy to get: 65,536
// networks that would each have a limit of their own. A wider network may do more, since
// several people can be in it, and still far less than everyone together.
type byAddress struct {
	limits []*hourly
}

// addressWidths are the IPv6 networks that are counted, and how many times the limit of
// one address each may have.
var addressWidths = []struct{ bits, times int }{{64, 1}, {56, 4}, {48, 16}}

func newByAddress(most int, now func() time.Time) byAddress {
	var b byAddress
	for _, w := range addressWidths {
		b.limits = append(b.limits, newHourly(most*w.times, now))
	}
	return b
}

// allow counts one event. The narrowest network comes first, so one that is over its
// limit does not use up what its neighbors have.
func (b byAddress) allow(addr string) bool {
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return b.limits[0].allow(addr)
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return b.limits[0].allow(ip.String())
	}
	for i, w := range addressWidths {
		p, err := ip.Prefix(w.bits)
		if err != nil || !b.limits[i].allow(p.String()) {
			return false
		}
	}
	return true
}
