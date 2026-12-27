// SPDX-License-Identifier: AGPL-3.0-only

// Package unsubscribe decides whether a message offers one-click unsubscribe
// (RFC 8058) that Mailroom may use, and sends the one request (ADR-070).
//
// The address in the header was chosen by a stranger. It is used only when a
// DKIM signature proves the sender wrote it, only on a person's request, and
// only through internal/egress, which refuses every address that is not public.
//
// The address itself is often a key to the subscription, so nothing here logs
// it or puts it in an error.
package unsubscribe

import (
	"context"
	"mime"
	"net/url"
	"strings"
	"time"

	"mailroom/internal/dkimverify"
	"mailroom/internal/ml"
)

const (
	headerTargets = "List-Unsubscribe"
	headerPost    = "List-Unsubscribe-Post"

	// oneClickBody is both the only value List-Unsubscribe-Post may have and the
	// body of the request (RFC 8058 section 3.2).
	oneClickBody = "List-Unsubscribe=One-Click"

	// maxTargets bounds the List-Unsubscribe value of a message one-click is
	// used for. Longer than any seen in ordinary mail.
	maxTargets = 8 << 10
)

// Reason is why one-click can't be used for a message; "" means it can. A
// closed set, part of the API.
type Reason string

const (
	// ReasonNotOffered: the message has no one-click headers.
	ReasonNotOffered Reason = "notOffered"
	// ReasonAmbiguous: more than one of either header, or more than one https
	// address. A signature could vouch for one while the request went to another.
	ReasonAmbiguous Reason = "ambiguous"
	// ReasonUnusableAddress: the https address has no plain host name, carries a
	// user name, or names a port other than 443.
	ReasonUnusableAddress Reason = "unusableAddress"
	// ReasonNotSigned: no DKIM signature covers both headers.
	ReasonNotSigned Reason = "notSigned"
	// ReasonNotVerified: such a signature exists, but it did not verify, or
	// could not be checked.
	ReasonNotVerified Reason = "notVerified"
)

// Offer is what a message's headers offer, read without the network.
type Offer struct {
	// Address is the one https address. ⚠ Never shown, logged or returned.
	Address *url.URL
	// Host is Address's host, for people to read.
	Host string
	// Signer is the domain that vouches for the address, when that is not the
	// sender's own: a mailing service, or someone who put their own address in.
	// "" when it is the sender's.
	Signer string
}

// DecodeHeader returns v with its RFC 2047 encoded words read. They aren't legal
// in these headers, and many mailing services write them all the same, as
// =?us-ascii?Q?=3Chttps=3A=2F=2F…?=. A signature covers the bytes as they came,
// and there is one way to read them, so this changes nothing about what a
// signature proves. A value without encoded words, or one that can't be read,
// comes back as it is.
func DecodeHeader(v string) string {
	if !strings.Contains(v, "=?") {
		return v
	}
	d, err := new(mime.WordDecoder).DecodeHeader(v)
	if err != nil || strings.TrimSpace(d) == "" {
		return v
	}
	return d
}

// ParseTargets reads List-Unsubscribe values: RFC 2369 URIs in angle brackets,
// separated by commas, in encoded words or not. malformed is true when a value holds no well-formed
// <...> item at all.
func ParseTargets(values []string) (uris []string, malformed bool) {
	for _, v := range values {
		v = DecodeHeader(v)
		found := false
		for {
			i := strings.IndexByte(v, '<')
			if i < 0 {
				break
			}
			j := strings.IndexByte(v[i:], '>')
			if j < 0 {
				break
			}
			if u := strings.TrimSpace(v[i+1 : i+j]); u != "" {
				uris = append(uris, u)
				found = true
			}
			v = v[i+j+1:]
		}
		if !found {
			malformed = true
		}
	}
	return uris, malformed
}

// IsOneClick reports whether a List-Unsubscribe-Post value is the one RFC 8058
// defines.
func IsOneClick(v string) bool {
	return strings.EqualFold(strings.TrimSpace(DecodeHeader(v)), oneClickBody)
}

// Read reads the offer in raw. A nil Offer comes with the reason. It checks the
// form only: nothing here says the sender wrote it.
func Read(raw []byte) (*Offer, Reason) {
	targets, okT := dkimverify.HeaderValues(raw, headerTargets)
	posts, okP := dkimverify.HeaderValues(raw, headerPost)
	if len(targets) == 0 || len(posts) == 0 {
		return nil, ReasonNotOffered
	}
	if !okT || !okP || len(targets) > 1 || len(posts) > 1 {
		return nil, ReasonAmbiguous
	}
	if !IsOneClick(posts[0]) || len(targets[0]) > maxTargets {
		return nil, ReasonNotOffered
	}
	uris, _ := ParseTargets(targets)
	var https []string
	for _, u := range uris {
		if len(u) >= len("https:") && strings.EqualFold(u[:len("https:")], "https:") {
			https = append(https, u)
		}
	}
	switch len(https) {
	case 0:
		return nil, ReasonNotOffered
	case 1:
	default:
		return nil, ReasonAmbiguous
	}
	// In an encoded word an underscore is a space. A service that forgot to encode
	// the underscores of its address would have the request go to another one.
	if DecodeHeader(targets[0]) != targets[0] && strings.ContainsAny(https[0], " \t") {
		return nil, ReasonUnusableAddress
	}
	u, err := url.Parse(https[0])
	if err != nil || checkAddress(u) != nil || !plainHost(u.Hostname()) {
		return nil, ReasonUnusableAddress
	}
	u.Fragment, u.RawFragment = "", ""
	return &Offer{Address: u, Host: strings.ToLower(u.Hostname())}, ""
}

// plainHost accepts the characters of a host name as DNS has it. The host is
// what the person is asked about, so one that could be drawn as another name is
// refused rather than shown.
func plainHost(h string) bool {
	for i := 0; i < len(h); i++ {
		c := h[i] | 0x20
		if (c < 'a' || c > 'z') && (h[i] < '0' || h[i] > '9') && h[i] != '-' && h[i] != '.' && h[i] != '_' {
			return false
		}
	}
	return len(h) <= 253
}

// Covering returns the signatures of raw that say they cover both headers.
func Covering(raw []byte) []dkimverify.Signature {
	var out []dkimverify.Signature
	for _, s := range dkimverify.Signatures(raw) {
		if s.Covers(headerTargets) && s.Covers(headerPost) {
			out = append(out, s)
		}
	}
	return out
}

// vouching returns the covering signatures that count for a message shown as being
// from the address from, and Offer.Signer for them. If the sender's own domain
// signed, only its signature counts, so that another one can't stand in for it when
// it fails. Otherwise it is the first signer's.
func vouching(raw []byte, from string) (sigs []dkimverify.Signature, signer string) {
	covering := Covering(raw)
	for _, s := range covering {
		if ownDomain(s.Domain, from) {
			sigs = append(sigs, s)
		}
	}
	if len(sigs) > 0 {
		return sigs, ""
	}
	for _, s := range covering {
		if s.Domain == "" || !plainHost(s.Domain) {
			continue // it is shown, as a host is
		}
		if signer == "" {
			signer = s.Domain
		}
		if s.Domain == signer {
			sigs = append(sigs, s)
		}
	}
	return sigs, signer
}

// ownDomain: d and the domain of the address from are one organization's.
func ownDomain(d, from string) bool {
	at := strings.LastIndexByte(from, '@')
	if at < 0 || d == "" {
		return false
	}
	theirs := strings.ToLower(from[at+1:])
	if d == theirs {
		return true
	}
	a, okA := ml.OrgDomain(d)
	b, okB := ml.OrgDomain(theirs)
	return okA && okB && a == b
}

// StoredVerdict is what the receiving server's own check said about a covering
// signature.
type StoredVerdict int

const (
	// VerdictNone: no trusted verdict about DKIM.
	VerdictNone StoredVerdict = iota
	// VerdictNoPass: a trusted verdict, and no signature passed.
	VerdictNoPass
	// VerdictOtherDomain: what passed was signed by another domain.
	VerdictOtherDomain
	// VerdictPass: a covering signature passed.
	VerdictPass
	// VerdictPassUnnamed: a signature passed and the server did not say whose,
	// so whether it is the covering one is an assumption.
	VerdictPassUnnamed
)

// Judge reads the topmost trusted Authentication-Results header (the rule
// learned placement uses) for a pass of one of the covering signatures.
func Judge(covering []dkimverify.Signature, authResults []string, received time.Time, trusted []string) StoredVerdict {
	ar := ml.TopmostTrustedAuthResults(authResults, ml.TrustedAt(trusted, received))
	seen, unnamed, passed := false, false, false
	for _, c := range ar.Clauses {
		if c.Method != "dkim" {
			continue
		}
		seen = true
		if c.Result != "pass" {
			continue
		}
		passed = true
		doms := passDomains(c)
		if len(doms) == 0 {
			unnamed = true
			continue
		}
		for _, s := range covering {
			for _, d := range doms {
				if d == s.Domain {
					return VerdictPass
				}
			}
		}
	}
	switch {
	case unnamed:
		return VerdictPassUnnamed
	case passed:
		return VerdictOtherDomain
	case seen:
		return VerdictNoPass
	}
	return VerdictNone
}

// passDomains is the signing domain(s) a dkim clause names: header.d, else the
// domain of header.i and each of its parents (an i= domain is the d= domain or a
// subdomain of it).
func passDomains(c ml.ResultClause) []string {
	var out []string
	for _, d := range c.Props["header.d"] {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, i := range c.Props["header.i"] {
		i = strings.ToLower(strings.TrimSpace(i))
		if at := strings.LastIndexByte(i, '@'); at >= 0 {
			i = i[at+1:]
		}
		for strings.Contains(i, ".") {
			out = append(out, i)
			_, i, _ = strings.Cut(i, ".")
		}
	}
	return out
}

// Look decides, without the network, whether to OFFER one-click for raw, a message
// shown as being from the address from. A
// trusted verdict that contradicts the signature withholds the offer; no
// verdict at all does not, because Prove checks the signature itself before
// anything is sent.
func Look(raw []byte, from string, authResults []string, received time.Time, trusted []string) (*Offer, Reason) {
	o, why := Read(raw)
	if o == nil {
		return nil, why
	}
	covering, signer := vouching(raw, from)
	if len(covering) == 0 {
		return nil, ReasonNotSigned
	}
	o.Signer = signer
	switch Judge(covering, authResults, received, trusted) {
	case VerdictNoPass, VerdictOtherDomain:
		return nil, ReasonNotVerified
	}
	return o, ""
}

// Prover checks DKIM signatures. *dkimverify.Verifier satisfies it.
type Prover interface {
	Verify(ctx context.Context, raw []byte) []dkimverify.Result
}

// Prove reads the offer and verifies, now, that a signature covering both
// headers is valid, made by the sender's domain or by the Signer it names, which is
// the one Look names. Only an Offer from here may be sent to. The stored verdict
// plays no part.
func Prove(ctx context.Context, p Prover, raw []byte, from string) (*Offer, Reason) {
	o, why := Read(raw)
	if o == nil {
		return nil, why
	}
	sigs, signer := vouching(raw, from)
	if len(sigs) == 0 {
		return nil, ReasonNotSigned
	}
	o.Signer = signer
	for _, r := range p.Verify(ctx, raw) {
		s := dkimverify.Signature{Headers: r.SignedHeaders}
		counts := signer == "" && ownDomain(r.Domain, from) || signer != "" && r.Domain == signer
		if counts && r.Status == dkimverify.StatusPass && s.Covers(headerTargets) && s.Covers(headerPost) {
			return o, ""
		}
	}
	return nil, ReasonNotVerified
}
