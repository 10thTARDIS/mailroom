// SPDX-License-Identifier: AGPL-3.0-only

// Package linkcheck judges the links in a message (ADR-063). It is the ONE
// implementation of the link signals: `mailroom-admin link-report` (#317)
// measures with it and the render-time analysis (#318) calls it, so the
// report and the renderer cannot disagree about what a link is.
//
// Nothing here fetches, resolves or looks anything up. Every signal is computed
// from the link's own bytes and, for the two that compare against what the user
// knows, a set of domains the caller supplies (Known).
//
// ⚠ PRECISION DECIDES THIS DESIGN. Ordinary commercial mail routes nearly every
// link through a click-tracking host, so "the text says one domain and the link
// goes to another" is the NORMAL case, and plain http links and legitimate
// internationalised domains are common. A signal that fires on those trains
// people to click through. Each signal below says what it deliberately does not
// fire on.
package linkcheck

import (
	"sort"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"mailroom/internal/senderwarn"
)

// Signal names a finding about a link. The strings are part of the report and,
// from #318, the API.
type Signal string

const (
	// UserInfo: the URL carries a userinfo part (https://bank.example@evil.example/).
	UserInfo Signal = "userinfo"
	// LookalikeKnown: the host's registrable domain has the same
	// senderwarn.Skeleton as a known domain and is not that domain.
	LookalikeKnown Signal = "lookalikeKnown"
	// TextMismatch, NARROW FORM ONLY: the anchor text is itself a URL or bare
	// host whose registrable domain is a KNOWN domain, and the href's is not.
	// The broad form (any differing domain) fires on every click-tracked
	// newsletter and is reported only as TextMismatchBroad, for measurement.
	TextMismatch Signal = "textMismatch"
	// ConfusableHost: a label mixes scripts, or is wholly made of characters
	// that render as Latin letters. Single-script IDNs are never flagged.
	ConfusableHost Signal = "confusableHost"
	// Punycode: the host has an xn-- label. Informational, never accusing.
	Punycode Signal = "punycode"
	// IPLiteral: the host is an IPv4 or IPv6 literal, in any form a browser accepts.
	IPLiteral Signal = "ipLiteral"
	// Insecure: the scheme is http.
	Insecure Signal = "insecure"

	// TextMismatchBroad is MEASUREMENT ONLY: anchor text that is a URL or bare
	// host on a different registrable domain than the href, known or not. It is
	// not an ADR-063 signal and must never be promoted; it exists so the report
	// shows how much of the traffic the narrow form is carved out of.
	TextMismatchBroad Signal = "textMismatchBroad"
)

// Signals lists every signal in report order.
var Signals = []Signal{
	UserInfo, LookalikeKnown, TextMismatch, ConfusableHost, Punycode, IPLiteral, Insecure, TextMismatchBroad,
}

// Link is one link as found in a body part.
type Link struct {
	// Href is the destination exactly as the message wrote it.
	Href string
	// Text is the anchor's visible text, whitespace-collapsed. Empty for a
	// plain-text URL.
	Text string
	// Anchor is true for an HTML anchor, false for a URL in plain text.
	Anchor bool
}

// Finding is one signal that fired on a link.
type Finding struct {
	Signal Signal
	// Resembles is the known domain a LookalikeKnown host collides with.
	Resembles string
}

// Result is the judgement of one link.
type Result struct {
	// Parsed is false when the href is not an http(s) URL with a usable host;
	// such a link carries no findings.
	Parsed bool
	// Host is the host for display: an xn-- host decoded, lowercase.
	Host string
	// ASCIIHost is the host in its wire (A-label) form.
	ASCIIHost string
	// Registrable is the registrable domain (public suffix plus one label) of
	// ASCIIHost, "" for an IP literal or a host with no registrable domain.
	Registrable string
	Findings    []Finding
}

// Has reports whether the result carries a finding for s.
func (r Result) Has(s Signal) bool {
	for _, f := range r.Findings {
		if f.Signal == s {
			return true
		}
	}
	return false
}

// Checker evaluates links. The zero value works and has no known domains, so
// LookalikeKnown and TextMismatch stay silent (they are defined against what
// the user knows).
type Checker struct {
	// Known is the user's known domains; nil means none.
	Known *Known
	// Skip disables detectors. It exists for the negative control that proves
	// the report can observe a missing detector (#317); production passes nil.
	Skip map[Signal]bool
}

// Check judges one link. It never panics and never touches the network.
func (c Checker) Check(l Link) Result {
	u, ok := parseHTTPURL(l.Href)
	if !ok {
		return Result{}
	}
	r := Result{Parsed: true, Host: u.display, ASCIIHost: u.ascii, Registrable: u.registrable}
	add := func(s Signal, resembles string) {
		if !c.Skip[s] {
			r.Findings = append(r.Findings, Finding{Signal: s, Resembles: resembles})
		}
	}

	if u.userinfo != "" {
		add(UserInfo, "")
	}
	if !u.ip {
		if known, ok := c.Known.lookalike(u.registrable, u.display); ok {
			add(LookalikeKnown, known)
		}
		if confusableLabels(u.display) {
			add(ConfusableHost, "")
		}
		if hasPunycodeLabel(u.ascii) {
			add(Punycode, "")
		}
	} else {
		add(IPLiteral, "")
	}
	if u.scheme == "http" {
		add(Insecure, "")
	}

	if l.Anchor {
		if textReg, ok := textRegistrable(l.Text); ok && u.registrable != "" && textReg != u.registrable {
			add(TextMismatchBroad, "")
			if c.Known.has(textReg) && !c.Known.has(u.registrable) {
				add(TextMismatch, "")
			}
		}
	}
	return r
}

// registrableOf is the public suffix plus one label of an ASCII host.
func registrableOf(ascii string) string {
	reg, err := publicsuffix.EffectiveTLDPlusOne(ascii)
	if err != nil {
		return ""
	}
	return reg
}

// toASCII converts a host to its A-label form. On an IDNA error the lowercase
// input is kept: a link is still examined, and a host the converter dislikes
// must not drop out of the measurement.
func toASCII(host string) string {
	if a, err := idna.Lookup.ToASCII(host); err == nil {
		return strings.ToLower(a)
	}
	return strings.ToLower(host)
}

func toUnicode(ascii string) string {
	u, _ := idna.Lookup.ToUnicode(ascii)
	return strings.ToLower(u)
}

func hasPunycodeLabel(ascii string) bool {
	for _, label := range strings.Split(ascii, ".") {
		if strings.HasPrefix(label, "xn--") {
			return true
		}
	}
	return false
}

// Known is the user's known-domain set, keyed by registrable domain.
//
// "Known" is #320's rule: a domain the user has written to, or has a contact
// at, never one that merely sent them mail (receiving from a domain would make
// the very lookalike it is meant to catch "known").
type Known struct {
	exact  map[string]bool
	bySkel map[string][]string
}

// NewKnown builds the set from domain names (any case, A-label or Unicode,
// registrable or a subdomain of one). Deterministic: the same input in any
// order gives the same answers.
func NewKnown(domains []string) *Known {
	k := &Known{exact: map[string]bool{}, bySkel: map[string][]string{}}
	for _, d := range domains {
		d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
		if d == "" {
			continue
		}
		ascii := toASCII(d)
		reg := registrableOf(ascii)
		if reg == "" {
			reg = ascii
		}
		if k.exact[reg] {
			continue
		}
		k.exact[reg] = true
		sk := senderwarn.Skeleton(toUnicode(reg))
		k.bySkel[sk] = append(k.bySkel[sk], reg)
	}
	for _, v := range k.bySkel {
		sort.Strings(v)
	}
	return k
}

// Len is the number of distinct known registrable domains.
func (k *Known) Len() int {
	if k == nil {
		return 0
	}
	return len(k.exact)
}

func (k *Known) has(reg string) bool { return k != nil && reg != "" && k.exact[reg] }

// lookalike reports the known domain a host's registrable domain imitates.
// A domain that is itself known is never a lookalike of another known one.
func (k *Known) lookalike(reg, display string) (string, bool) {
	if k == nil || reg == "" || k.exact[reg] {
		return "", false
	}
	// display is the Unicode host; its registrable form is the same number of
	// labels as reg.
	regUnicode := reg
	n := strings.Count(reg, ".") + 1
	if parts := strings.Split(display, "."); len(parts) >= n {
		regUnicode = strings.Join(parts[len(parts)-n:], ".")
	}
	if cands := k.bySkel[senderwarn.Skeleton(regUnicode)]; len(cands) > 0 {
		return cands[0], true
	}
	return "", false
}
