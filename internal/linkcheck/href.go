// SPDX-License-Identifier: AGPL-3.0-only

package linkcheck

// IsHTTPHref reports whether an anchor's href is one ExtractHTML returns: an
// http or https URL, or a protocol-relative one. The render-time rewrite
// (#318) walks anchors itself, to keep the sanitiser's own bytes, and uses
// this so it numbers exactly the links ExtractHTML does.
func IsHTTPHref(raw string) bool {
	_, _, ok := httpScheme(normalizeHref(raw))
	return ok
}
