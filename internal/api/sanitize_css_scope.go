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
//	p, .a > b          ->  [data-mailroom-body] p, [data-mailroom-body] .a > b
//	html, body, :root  ->  [data-mailroom-body]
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
func scopeSelectors(prelude []cssToken) []cssToken {
	var out []cssToken
	for _, sel := range splitSelectorList(prelude) {
		sel = cssTrimWhitespace(sel)
		if len(sel) == 0 || isCombinatorDelim(sel[0]) {
			continue
		}
		scoped := scopeOne(sel)
		if len(out) > 0 {
			out = append(out, cssToken{kind: cssComma}, cssToken{kind: cssWhitespace})
		}
		out = append(out, scoped...)
	}
	return out
}

func scopeToken() []cssToken {
	return []cssToken{
		{kind: cssLBracket},
		{kind: cssIdent, value: originalBodyAttr},
		{kind: cssRBracket},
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
func scopeOne(sel []cssToken) []cssToken {
	if alreadyScoped(sel) {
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
// second pass must not nest the prefix). Only a selector that goes DOWN from the
// container (or stays on it) counts: a sibling combinator right after it would
// reach out of the container, so that one is prefixed again, which makes it match
// nothing.
func alreadyScoped(sel []cssToken) bool {
	sc := scopeToken()
	if len(sel) < len(sc) {
		return false
	}
	for i, t := range sc {
		if sel[i].kind != t.kind || sel[i].value != t.value {
			return false
		}
	}
	for _, t := range sel[len(sc):] {
		if t.kind == cssWhitespace {
			continue
		}
		return t.kind != cssDelim || (t.delim != '+' && t.delim != '~')
	}
	return true
}
