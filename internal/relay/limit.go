// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"net/netip"
	"sync"
	"time"
)

// hourly counts events for each key in the current clock hour. It is kept in memory only:
// the addresses it holds are gone with the hour.
//
// NOTHING REFUSED IS COUNTED OR KEPT. An event has one or more limits, and it takes a
// place in each of them or in none. So the memory of an hour is as large as what was
// allowed in it, and needs no bound of its own: one that is reached would shut out
// everyone who has not been here yet.
type hourly struct {
	now func() time.Time

	mu   sync.Mutex
	hour int64
	seen map[string]int
}

// limit is one of the limits of an event: at most this many for this key.
type limit struct {
	key  string
	most int
}

func newHourly(now func() time.Time) *hourly {
	return &hourly{now: now, seen: map[string]int{}}
}

// allow counts one event when every limit has room. Otherwise it changes nothing and
// returns the limit that has none.
func (h *hourly) allow(limits ...limit) (full limit, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if hour := h.now().Unix() / 3600; hour != h.hour {
		h.hour, h.seen = hour, map[string]int{}
	}
	for _, l := range limits {
		if h.seen[l.key] >= l.most {
			return l, false
		}
	}
	for _, l := range limits {
		h.seen[l.key]++
	}
	return limit{}, true
}

// untilNextHour is what a refused caller is told to wait.
func (h *hourly) untilNextHour() time.Duration {
	return time.Duration(3600-h.now().Unix()%3600) * time.Second
}

// everyone is the key of what all addresses may do together.
const everyone = "everyone"

// addressWidths are the IPv6 networks that are counted, and how many times the limit of
// one address each may have. One customer has at least a /64, often a /56; a /48 is easy
// to get, and a /32 is a whole provider. A wider network may do more, since more people
// can be in it, and still less than everyone together.
var addressWidths = []struct{ bits, times int }{{64, 1}, {56, 4}, {48, 16}, {32, 64}}

// newEndpointLimits are the limits of a new endpoint for a phone at this address.
func newEndpointLimits(addr string, l Limits) []limit {
	out := []limit{{everyone, l.NewEndpointsAll}}
	ip, err := netip.ParseAddr(addr)
	if err != nil {
		return append(out, limit{addr, l.NewEndpoints})
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return append(out, limit{ip.String(), l.NewEndpoints})
	}
	for _, w := range addressWidths {
		if p, err := ip.Prefix(w.bits); err == nil {
			out = append(out, limit{p.String(), l.NewEndpoints * w.times})
		}
	}
	return out
}
