// SPDX-License-Identifier: AGPL-3.0-only

package linkcheck

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/publicsuffix"
)

// parsedURL is the part of a URL the signals read.
type parsedURL struct {
	scheme      string // "http" or "https"
	userinfo    string
	display     string // host, xn-- labels decoded
	ascii       string // host, A-label form
	registrable string
	ip          bool
}

// normalizeHref applies the WHATWG pre-parse stripping the sanitizer does
// (internal/api normalizeURL), WITHOUT lowercasing: leading and trailing C0
// controls and spaces go, and a tab, LF or CR anywhere inside is removed.
func normalizeHref(raw string) string {
	raw = strings.TrimFunc(raw, func(r rune) bool { return r <= 0x20 })
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, raw)
}

// httpScheme returns the lowercase scheme of s when it is http or https, and
// the text after the colon. A protocol-relative URL is https, as the sanitizer
// pins it (safeLinkURL).
func httpScheme(s string) (scheme, rest string, ok bool) {
	if strings.HasPrefix(s, "//") {
		return "https", s, true
	}
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return "", "", false
	}
	switch strings.ToLower(s[:i]) {
	case "http":
		return "http", s[i+1:], true
	case "https":
		return "https", s[i+1:], true
	}
	return "", "", false
}

// parseHTTPURL parses an http(s) href the way a browser reads its authority:
// any run of '/' and '\' after the scheme introduces it, and it ends at the
// first '/', '\', '?' or '#'. Userinfo is everything before the LAST '@'.
func parseHTTPURL(raw string) (parsedURL, bool) {
	var p parsedURL
	s := normalizeHref(raw)
	scheme, rest, ok := httpScheme(s)
	if !ok {
		return p, false
	}
	p.scheme = scheme
	rest = strings.TrimLeft(rest, `/\`)
	end := strings.IndexAny(rest, `/\?#`)
	if end < 0 {
		end = len(rest)
	}
	authority := rest[:end]
	if at := strings.LastIndexByte(authority, '@'); at >= 0 {
		p.userinfo = authority[:at]
		authority = authority[at+1:]
	}
	host := authority
	if strings.HasPrefix(host, "[") {
		end2 := strings.IndexByte(host, ']')
		if end2 < 0 {
			return p, false
		}
		addr, err := netip.ParseAddr(host[1:end2])
		if err != nil {
			return p, false
		}
		p.ip = true
		p.display = "[" + addr.String() + "]"
		p.ascii = p.display
		return p, true
	}
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		port := host[i+1:]
		if _, err := strconv.Atoi(port); err != nil && port != "" {
			return p, false
		}
		host = host[:i]
	}
	host, err := url.PathUnescape(host)
	if err != nil {
		return p, false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || strings.ContainsAny(host, " <>^|%\x7f") || strings.ContainsFunc(host, func(r rune) bool { return r < 0x20 }) {
		return p, false
	}
	if _, ok := browserIPv4(host); ok {
		p.ip = true
		p.display, p.ascii = host, host
		return p, true
	}
	p.ascii = toASCII(host)
	p.display = toUnicode(p.ascii)
	p.registrable = registrableOf(p.ascii)
	return p, true
}

// browserIPv4 reports whether host is an IPv4 address in any form a browser
// accepts: one to four dot-separated numbers, each decimal, 0x-hex or
// leading-zero octal, the last filling the remaining bytes (2130706433,
// 0x7f.1, 0177.0.0.1). A browser treats a host whose LAST label is numeric as
// an address, so "123.example" is a name and "example.123" is not.
func browserIPv4(host string) (uint32, bool) {
	parts := strings.Split(host, ".")
	if len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 || len(parts) > 4 {
		return 0, false
	}
	var nums []uint64
	for _, p := range parts {
		n, ok := parseIPv4Number(p)
		if !ok {
			return 0, false
		}
		nums = append(nums, n)
	}
	var addr uint64
	for i, n := range nums {
		if i == len(nums)-1 {
			if n >= 1<<(8*uint(5-len(nums))) {
				return 0, false
			}
			addr += n
		} else {
			if n > 255 {
				return 0, false
			}
			addr += n << (8 * uint(3-i))
		}
	}
	return uint32(addr), true
}

func parseIPv4Number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	base := 10
	switch {
	case len(s) >= 2 && (strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X")):
		base, s = 16, s[2:]
		if s == "" {
			return 0, true
		}
	case len(s) >= 2 && s[0] == '0':
		base, s = 8, s[1:]
	}
	n, err := strconv.ParseUint(s, base, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// textRegistrable reports the registrable domain of anchor text that is itself
// a URL or bare host ("www.example.com/offers", "https://example.com"). Ordinary
// words, anything with whitespace inside, an address with '@', a text with no
// dot, an IP, or a host whose suffix is not in the ICANN list are not.
func textRegistrable(text string) (string, bool) {
	t := strings.TrimSpace(text)
	if t == "" || strings.ContainsFunc(t, unicode.IsSpace) {
		return "", false
	}
	if i := strings.IndexAny(t, "/?#"); (i < 0 && strings.Contains(t, "@")) || (i >= 0 && strings.Contains(t[:i], "@")) {
		return "", false
	}
	cand := t
	if !strings.Contains(t, "://") {
		cand = "http://" + t
	}
	p, ok := parseHTTPURL(cand)
	if !ok || p.ip || p.registrable == "" || !strings.Contains(p.ascii, ".") {
		return "", false
	}
	if _, icann := publicsuffix.PublicSuffix(p.ascii); !icann {
		return "", false
	}
	return p.registrable, true
}
