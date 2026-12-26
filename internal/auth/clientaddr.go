// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"net/http"
	"net/netip"

	"mailroom/internal/clientaddr"
)

// displayAddr is the address a session's devices-list entry shows ("where it last
// connected from"), behind a reverse proxy if one is trusted.
//
// ⚠ IT IS DISPLAY DATA ONLY. NEVER USE IT FOR A SECURITY DECISION: a rate limit, an
// allow-list, a lockout. Even with the right trusted set the answer is the
// proxy's claim about the client, and the bearer rate limiter keeps using
// RemoteAddr (clientAddr) for exactly that reason.
func (a *Authenticator) displayAddr(r *http.Request) string {
	return forwardedClientAddr(r, a.cfg.TrustedProxies)
}

// forwardedClientAddr is clientaddr.Of: the shared rule for a proxy in between.
func forwardedClientAddr(r *http.Request, trusted []netip.Prefix) string {
	return clientaddr.Of(r, trusted)
}
