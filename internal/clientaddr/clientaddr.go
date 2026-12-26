// SPDX-License-Identifier: AGPL-3.0-only

// Package clientaddr says which address a request came from when a reverse proxy may
// stand in between. It is one rule, shared by the server's devices list and the
// notification relay's limits.
package clientaddr

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// MaxForwardedHops bounds how many X-Forwarded-For entries are examined, so a
// hostile header cannot make the walk long. A chain this deep is not a real
// proxy chain; the walk gives up and the connection's own address is used.
const MaxForwardedHops = 16

// Of returns the connection's address, except when that address
// is in trusted: then X-Forwarded-For is walked right to left and the first hop
// NOT in trusted is returned (the rightmost entries are the ones our own proxies
// appended; everything left of them is client-supplied, and only believed up to
// the first untrusted hop).
//
// It falls back to the connection's address, never to a guess, when:
//   - the connection is not from a trusted proxy (the header is attacker-written
//     and ignored, which is the spoofing case);
//   - an entry is malformed (empty, not an IP, carries a port or a zone): the walk
//     stops, and the trusted hop it reached is NOT returned, since that would
//     report a proxy as the client;
//   - every entry is trusted, or there are more than MaxForwardedHops.
func Of(r *http.Request, trusted []netip.Prefix) string {
	remote := Remote(r)
	if len(trusted) == 0 {
		return remote
	}
	remoteIP, err := netip.ParseAddr(remote)
	if err != nil || !in(trusted, remoteIP) {
		return remote
	}
	header := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if header == "" {
		return remote
	}
	hops := strings.Split(header, ",")
	if len(hops) > MaxForwardedHops {
		return remote
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil || ip.Zone() != "" {
			return remote
		}
		if !in(trusted, ip) {
			return ip.Unmap().String()
		}
	}
	return remote
}

// Remote is the address the connection itself came from, without its port.
func Remote(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func in(prefixes []netip.Prefix, ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range prefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
