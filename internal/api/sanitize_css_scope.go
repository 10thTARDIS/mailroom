// SPDX-License-Identifier: AGPL-3.0-only

package api

import "strings"

// SCOPING A QUOTED ORIGINAL'S STYLES TO ITS CONTAINER (ADR-051 section 8, #456).
//
// The original is attacker-controlled, and its <style> blocks travel in the same
// document as the user's own text and the attribution. Unscoped, `p{display:none}`,
// `*{color:transparent}`, `body{font-size:0}` or `[data-mailroom-original]~*{...}`
// would hide or restyle what the user wrote. So the forwarded-original policy
// rewrites every selector of every rule, including those inside @media and
// @supports, to sit under the original's own container:
//
//	p, .a > b          ->  .mailroom-original-body p, .mailroom-original-body .a > b
//	html, body, :root  ->  .mailroom-original-body
//
// The rightmost compound of a prefixed selector is always a descendant of the
// container, so no rule can match anything outside it (a combinator can only move
// the leftmost compound further inside, never out). A selector that begins with a
// combinator is not valid CSS and is dropped.
//
// Why rewrite the selectors rather than inline the rules onto the elements and
// drop the <style> blocks: inlining needs a selector matcher (specificity,
// pseudo-classes, media queries, :hover) that this package does not have, and
// every approximation of one loses rules silently. Prefixing needs only the
// token stream the CSS filter already produces, loses no rule, and keeps the
// recipient's mail app doing the cascade.

// originalBodyAttr marks the container the quoted original sits in. The server
// writes it (quote.go); no sanitizer policy but the read path keeps it, so
// neither the user's text nor a quoted original can forge one.
const originalBodyAttr = "data-mailroom-body"

// scopeSelectors rewrites one rule's selector list (a prelude) so that it only
// matches inside the container. It returns nil when no selector survives.
func scopeSelectors(prelude []cssToken, idem bool) []cssToken {
	var out []cssToken
	for _, sel := range splitSelectorList(prelude) {
		sel = cssTrimWhitespace(sel)
		if len(sel) == 0 || isCombinatorDelim(sel[0]) {
			continue
		}
		scoped := scopeOne(sel, idem)
		if len(out) > 0 {
			out = append(out, cssToken{kind: cssComma}, cssToken{kind: cssWhitespace})
		}
		out = append(out, scoped...)
	}
	return out
}

// originalBodyClass is the class of the container, and the scope's selector:
// `.mailroom-original-body`. A class, because attribute selectors are the least
// reliable selector form in mail engines (Gmail is the notable one). The
// forwarded-original and outbound sanitizers strip this class name from every
// element, so neither an original nor the user's HTML can forge it.
const originalBodyClass = "mailroom-original-body"

func scopeToken() []cssToken {
	return []cssToken{
		{kind: cssDelim, delim: '.'},
		{kind: cssIdent, value: originalBodyClass},
	}
}

func isCombinatorDelim(t cssToken) bool {
	return t.kind == cssDelim && (t.delim == '>' || t.delim == '+' || t.delim == '~')
}

// splitSelectorList splits on top-level commas (not those inside :not(a, b) or
// an attribute selector).
func splitSelectorList(toks []cssToken) [][]cssToken {
	var out [][]cssToken
	depth, start := 0, 0
	for i, t := range toks {
		switch t.kind {
		case cssFunction, cssLParen, cssLBracket:
			depth++
		case cssRParen, cssRBracket:
			if depth > 0 {
				depth--
			}
		case cssComma:
			if depth == 0 {
				out = append(out, toks[start:i])
				start = i + 1
			}
		}
	}
	return append(out, toks[start:])
}

// rootCompound returns how many tokens of toks are a leading `html`, `body` or
// `:root` type selector or pseudo-class, or 0.
func rootCompound(toks []cssToken) int {
	if len(toks) == 0 {
		return 0
	}
	switch t := toks[0]; {
	case t.kind == cssIdent && (cssASCIILower(t.value) == "html" || cssASCIILower(t.value) == "body"):
		return 1
	case t.kind == cssColon && len(toks) > 1 && toks[1].kind == cssIdent && cssASCIILower(toks[1].value) == "root":
		return 2
	}
	return 0
}

// scopeOne scopes a single complex selector. A leading html/body/:root (and a
// chain of them, `html body`, `html > body`) becomes the container itself; any
// other selector becomes a descendant of it.
func scopeOne(sel []cssToken, idem bool) []cssToken {
	// ONLY a later pass over our own output may trust a leading scope class. On the
	// first pass the input is the original's, which may itself be a Mailroom reply
	// or forward whose stylesheet already holds `.mailroom-original-body p{...}`
	// written by its own, hostile, innermost author: left alone, that rule would
	// match the NEW container's descendants (the middle author's text). Prefixed, it
	// becomes `.c .c p`, which matches nothing, because the inner class is stripped
	// from the markup.
	if idem && alreadyScoped(sel) {
		return sel
	}
	pos := 0
	replaced := false
	for {
		n := rootCompound(sel[pos:])
		if n == 0 {
			break
		}
		pos += n
		replaced = true
		j := pos
		for j < len(sel) && sel[j].kind == cssWhitespace {
			j++
		}
		if j < len(sel) && sel[j].kind == cssDelim && sel[j].delim == '>' {
			j++
			for j < len(sel) && sel[j].kind == cssWhitespace {
				j++
			}
		}
		if rootCompound(sel[j:]) == 0 {
			break
		}
		pos = j
	}
	out := scopeToken()
	if replaced {
		return append(out, sel[pos:]...)
	}
	out = append(out, cssToken{kind: cssWhitespace})
	return append(out, sel...)
}

// THE ORIGINAL'S LAYOUT CANNOT LEAVE ITS WRAPPER (ADR-051 section 8).
//
// Scoped selectors keep a rule from MATCHING the user's text, but an element of
// the original can still be moved ONTO it: a negative margin, a transform, an
// absolute position. For a quoted original, in <style> rules and inline styles
// alike, forwardedLayoutBad drops those declarations. The reader's allowlist
// already refuses position, z-index, transform, translate and inset (they are
// absent from cssAllowedProperties, and a test pins that); they are named here
// as well so that adding one to that list later cannot reopen this.
//
// Beyond that the server-written wrapper clips whatever remains
// (quoteWrapperStyle), and no scoped selector can match the wrapper (every one
// starts at the container INSIDE it), so an `!important` in the original cannot
// beat the wrapper's inline style: there is nothing to apply it to.
func forwardedLayoutBad(prop string, value []cssToken) bool {
	switch {
	case prop == "position":
		if len(value) != 1 || value[0].kind != cssIdent {
			return true
		}
		v := cssASCIILower(value[0].value)
		return v != "static" && v != "relative"
	case prop == "z-index", prop == "translate", prop == "rotate", prop == "scale",
		prop == "perspective", prop == "offset", strings.HasPrefix(prop, "transform"),
		strings.HasPrefix(prop, "inset"), strings.HasPrefix(prop, "offset-"):
		return true
	case prop == "top", prop == "left", prop == "right", prop == "bottom",
		strings.HasPrefix(prop, "margin"):
		for _, t := range value {
			// A negative number, or any function (calc(), min(), max(), clamp(),
			// var() ... can evaluate to a negative length).
			if t.kind == cssFunction || (t.kind == cssNumber && strings.HasPrefix(t.value, "-")) {
				return true
			}
			if t.kind == cssDelim && t.delim == '-' {
				return true
			}
		}
	}
	return false
}

// quoteWrapperStyle is the inline style of the server-written wrapper: it clips
// the original to the box it was given and gives it its own stacking context.
const quoteWrapperStyle = "overflow:hidden;position:relative;isolation:isolate;contain:paint"

// alreadyScoped reports whether sel already starts at the container, so that
// scoping is idempotent (the quoted HTML is sanitized to a fixed point, and a
// second pass must not nest the prefix). It scans the WHOLE leading compound
// (the class, then any `.x`, `#x`, `[..]`, `:pseudo` and `:fn(..)` with balanced
// brackets) to the first top-level combinator, and accepts only a selector whose
// combinator goes DOWN from the container (descendant whitespace or `>`) or that
// has none. A sibling combinator after the compound (`.c:not(.x) ~ p`) would reach
// out of the container, so that selector is prefixed again, which matches nothing.
func alreadyScoped(sel []cssToken) bool {
	sc := scopeToken()
	if len(sel) < len(sc) {
		return false
	}
	for i, t := range sc {
		if sel[i].kind != t.kind || sel[i].value != t.value || sel[i].delim != t.delim {
			return false
		}
	}
	depth := 0
	for i := len(sc); i < len(sel); i++ {
		t := sel[i]
		switch t.kind {
		case cssFunction, cssLParen, cssLBracket:
			depth++
			continue
		case cssRParen, cssRBracket:
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		switch {
		case t.kind == cssWhitespace:
			// Descendant, unless an explicit combinator follows the whitespace.
			j := i
			for j < len(sel) && sel[j].kind == cssWhitespace {
				j++
			}
			if j < len(sel) && isCombinatorDelim(sel[j]) {
				return sel[j].delim == '>'
			}
			return true
		case isCombinatorDelim(t):
			return t.delim == '>'
		}
	}
	return true
}
