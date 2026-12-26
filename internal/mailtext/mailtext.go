// SPDX-License-Identifier: AGPL-3.0-only

// Package mailtext turns a message into text for a language model: what a person would
// see, without what is hidden from them. The AI tools (internal/mcp) and AI help
// (internal/assist) share it.
package mailtext

import (
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// TEXT RETURNED TO A MODEL IS CLEANED (spec §13a, #49 design pass §5).
//
// Everything a tool returns — a sender's name, a subject, a body, an
// attachment name, a label, a contact's notes, an approval summary — passes
// through Clean before it leaves the server. Mail is third-party text,
// and a model reads code points a person never sees: a bidi override can make
// "invoice.exe" read as "exe.eciovni", and a zero-width character can split a
// word a filter or a reviewer was looking for, or hide text between visible
// letters. Clean removes:
//
//   - C0/C1 control characters, except \n and \t (line breaks are normalized
//     to \n, and U+2028/U+2029 become \n);
//   - the explicit directional formatting characters (embeddings, overrides,
//     isolates, LRM/RLM/ALM) — the same set store.isBidiControl names;
//   - every other Unicode format (Cf) character: zero-width space, joiner and
//     non-joiner, word joiner, BOM, soft hyphen, tag characters;
//   - the rest of Default_Ignorable_Code_Point (isIgnorable): Hangul fillers,
//     variation selectors, the combining grapheme joiner;
//   - U+FFFD, the decoder's mark for bytes that were not UTF-8.
//
// It mirrors store.cleanContactName's predicate (the #831 sanitizer for
// learned names) but keeps line breaks, which a body needs and a name must
// not have. The store's version is unexported and single-line, so it is
// restated here rather than imported; the predicates are the same.

// Clean is s with the characters above removed.
func Clean(s string) string {
	if s == "" {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '\r' || r == '\u2028' || r == '\u2029':
			return '\n'
		case r == utf8.RuneError, unicode.IsControl(r), isBidiControl(r), unicode.Is(unicode.Cf, r), isIgnorable(r):
			return -1
		}
		return r
	}, s)
}

// isIgnorable reports the Default_Ignorable_Code_Point characters that are
// NOT Cf (#853 review): the Hangul fillers (U+115F, U+1160, U+3164, U+FFA0),
// the combining grapheme joiner U+034F, U+17B4/U+17B5, U+2065, U+FFF0–FFF8,
// the E0000 block outside the tag characters, and every variation selector
// (U+180B–180D, U+180F, U+FE00–FE0F, U+E0100–E01EF). A renderer draws none of
// them, so they can hide text from a person exactly as a zero-width space
// does. DerivedCoreProperties defines Default_Ignorable as
// Other_Default_Ignorable_Code_Point + Cf + Variation_Selector (minus a few
// exceptions that are Cf, which the Cf rule removes anyway), and the standard
// library carries both tables, so this is the complete set.
func isIgnorable(r rune) bool {
	return unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r)
}

// isBidiControl reports the explicit directional formatting characters
// (store.isBidiControl's set). They are Cf, so Clean's Cf rule already
// removes them; naming them keeps the intent readable and the set testable.
func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F || r == 0x061C
}

var (
	blankLines = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`)
	spaceRuns  = regexp.MustCompile(`[ \t\r\n\f\v\x{00A0}]+`)
)

// FromHTML is the readable text of an HTML body: the visible text with block
// boundaries as line breaks, list items marked, and the subtrees a browser
// never renders as text (script, style, head, title, noscript) dropped
// entirely. Quoted replies are KEPT: this is "read the message", and the quote
// is part of what the message says.
//
// The input is the server's SANITIZED HTML (Email/get sanitizes every
// text/html body value). Mailroom has two other HTML-to-text helpers, and
// neither fits: ingest's htmlToText (unexported) makes a one-line preview, and
// nudge.HTMLText drops the quoted reply on purpose (it is looking for the new
// questions in a message). This one keeps both the lines and the quote.
func FromHTML(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	var b strings.Builder
	var walk func(n *html.Node, c palette)
	walk = func(n *html.Node, c palette) {
		if n.Type == html.ElementNode {
			style, perhaps := declarations(n)
			if hiddenElement(n, style, perhaps) {
				return
			}
			c = c.under(n, style, perhaps)
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Head, atom.Title, atom.Noscript, atom.Template:
				return
			case atom.Br:
				b.WriteByte('\n')
				return
			case atom.Li:
				b.WriteString("\n- ")
			case atom.Td, atom.Th:
				b.WriteByte(' ')
			default:
				if isBlock(n.DataAtom) {
					b.WriteByte('\n')
				}
			}
		}
		if n.Type == html.TextNode && !c.same() {
			// Source whitespace (indentation, wrapped lines) is not layout:
			// every run of it is one space; runs across nodes are collapsed
			// below.
			b.WriteString(spaceRuns.ReplaceAllString(n.Data, " "))
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, c)
		}
		if n.Type == html.ElementNode && isBlock(n.DataAtom) {
			b.WriteByte('\n')
		}
	}
	// The page is white, unless a style block could say otherwise.
	page := colors{back: css{r: 255, g: 255, b: 255}}
	if strings.Contains(strings.ToLower(s), "<style") {
		page.back = css{picture: true}
	}
	walk(doc, palette{page})
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaceRuns.ReplaceAllString(l, " "))
	}
	out := blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	return strings.TrimSpace(out)
}

// HIDDEN TEXT IS DROPPED (#853 review). Text a person never sees but a model
// reads is a prompt-injection channel: a sender writes instructions in a
// display:none span. The server's sanitizer keeps the `hidden` attribute,
// `aria-hidden` and these CSS properties (they are harmless to a browser), so
// they reach here, and the whole subtree of an element hidden by any of them
// is dropped:
//
//   - the hidden attribute, or aria-hidden="true";
//   - inline display:none, visibility:hidden|collapse, opacity:0, font-size:0
//     (any unit), color:transparent (or an rgba/hsla color with alpha 0);
//   - a zero height, max-height, width or max-width together with
//     overflow:hidden;
//   - a font under 3px, or a position or indent that puts it off the page;
//   - text in the color of what is behind it, or nearly so (colors, below).
//
// Where a color or a size can't be worked out, the text counts as hidden: leaving out
// something odd costs less than passing on what nobody saw.
//
// What it cannot see (ADR-044 §5): rules in a <style> block or a class, text over a
// picture, and text that something else covers. Those stay a residual risk, bounded by scopes,
// approvals and soft deletes, and for AI help by ADR-068 section 4.
func hiddenElement(n *html.Node, decl map[string]string, perhaps []declaration) bool {
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "aria-hidden":
			if strings.EqualFold(strings.TrimSpace(a.Val), "true") {
				return true
			}
		}
	}
	if hides(decl) {
		return true
	}
	for _, d := range perhaps {
		with := maps.Clone(decl)
		with[d.prop] = d.val
		if hides(with) {
			return true
		}
	}
	return false
}

// hides says whether nothing of an element with this style can be seen.
func hides(decl map[string]string) bool {
	switch {
	case decl["display"] == "none",
		decl["visibility"] == "hidden", decl["visibility"] == "collapse",
		faint(decl["opacity"]), isZero(decl["font-size"]), isZero(fontSize.FindString(decl["font"])),
		shrinks(decl["font-size"]), shrinks(decl["opacity"]), shrinks(mathPart.FindString(decl["font"])),
		transparentColor(decl["color"]),
		tinyFont(decl["font-size"]), tinyFont(fontSize.FindString(decl["font"])),
		offPage(decl["left"]), offPage(decl["top"]), offPage(decl["text-indent"]), offPage(decl["margin-left"]), offPage(decl["margin-top"]):
		return true
	}
	// Anything but visible cuts off, or scrolls in a box without a size.
	if clips(decl["overflow"]) || clips(decl["overflow-x"]) || clips(decl["overflow-y"]) {
		for _, p := range []string{"height", "max-height", "width", "max-width"} {
			if isZero(decl[p]) || shrinksBox(p, decl[p]) {
				return true
			}
		}
	}
	return false
}

var (
	cssComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	important  = regexp.MustCompile(`\s*!\s*important\s*$`)
	fontSize   = regexp.MustCompile(`(?:^| )[\d.]+(?:px|pt|em|rem|%)`)
	mathPart   = regexp.MustCompile(`(?:calc|min|max|clamp)\(.*\)`)
	anyNumber  = regexp.MustCompile(`\d+(?:\.\d+)?|\.\d+`)
)

// declarations is an element's style attribute, in lower case, as a browser reads it:
// the last value of a property counts, one marked important before any other, and a
// value that means nothing for its property is skipped. perhaps has the values some
// browsers take and others skip: the text counts as hidden if it is with any of them. A background is split into its
// color and its picture.
func declarations(n *html.Node) (decl map[string]string, perhaps []declaration) {
	decl = map[string]string{}
	fixed := map[string]bool{}
	set := func(prop, val string, imp, sure bool) {
		if !sure || !certain(prop, val) {
			_, has := decl[prop]
			perhaps = append(perhaps, declaration{prop, val, !has})
			if has {
				return
			}
		}
		if imp || !fixed[prop] {
			decl[prop], fixed[prop] = val, imp
		}
	}
	for _, a := range n.Attr {
		if !strings.EqualFold(a.Key, "style") {
			continue
		}
		for _, d := range strings.Split(cssComment.ReplaceAllString(a.Val, " "), ";") {
			odd := !ascii(d)
			if odd {
				// Only the name of a font or a picture can have such a letter. To a browser
				// none of them is a space, though Go says so of some.
				name, _, _ := strings.Cut(strings.ToLower(d), ":")
				if name = strings.TrimSpace(name); name != "font" && name != "background" {
					continue
				}
				d = strings.Map(func(r rune) rune {
					if r >= utf8.RuneSelf {
						return 'x'
					}
					return r
				}, d)
			}
			d = strings.ToLower(d)
			prop, val, ok := strings.Cut(d, ":")
			if !ok {
				continue
			}
			prop = strings.TrimSpace(prop)
			if strings.Contains(prop, `\`) || strings.Contains(val, `\`) && prop != "font-family" && prop != "font" && !strings.HasPrefix(prop, "mso-") {
				// Letters written as escapes, which nobody needs for a color or a size.
				return decl, []declaration{{prop: "display", val: "none"}}
			}
			imp := important.MatchString(val)
			val = strings.Join(strings.Fields(important.ReplaceAllString(val, "")), " ")
			if prop == "background" {
				color, picture, plain, known := background(val)
				if !known {
					return decl, []declaration{{prop: "display", val: "none"}} // counts as hidden
				}
				if odd || !plain {
					perhaps = append(perhaps, declaration{prop: "background", val: val})
					continue
				}
				set("background-color", color, imp, true)
				set("background-image", picture, imp, true)
				continue
			}
			if validFor(prop, val) {
				set(prop, val, imp, !odd)
			}
		}
	}
	return decl, perhaps
}

// declaration is one that a browser may skip. alone: decl has its value for want of
// another.
type declaration struct {
	prop, val string
	alone     bool
}

func clips(overflow string) bool { return overflow != "" && !plainlyVisible[overflow] }

var plainlyVisible = map[string]bool{
	"visible": true, "visible visible": true, "inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true,
}

// background splits the shorthand. known: it has no word that this code does not know.
// plain: it is one color or one picture. Only then is it
// certain that every browser takes it, and sees the same in it.
func background(v string) (color, picture string, plain, known bool) {
	color, picture, known = "transparent", "none", true
	depth, start, words := 0, 0, 0
	for i := 0; i <= len(v); i++ {
		if i < len(v) {
			switch v[i] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		if i == len(v) || v[i] == ' ' && depth == 0 {
			word := v[start:i]
			start = i + 1
			if word == "" {
				continue
			}
			words++
			if c, ok := parseColor(word); ok || word == "currentcolor" {
				color, plain = word, !c.unknown
			} else if oneURL.MatchString(word) {
				picture, plain = "picture", true
			} else if imageFunction.MatchString(word) {
				picture = "picture"
			} else if word == "none" {
				plain = true
			} else {
				known = known && (backgroundWords[word] || lengthUnit.MatchString(word))
			}
		}
	}
	return color, picture, plain && words == 1, known
}

var backgroundWords = map[string]bool{
	"/": true, "repeat": true, "repeat-x": true, "repeat-y": true, "no-repeat": true, "space": true, "round": true,
	"scroll": true, "fixed": true, "local": true, "top": true, "bottom": true, "left": true, "right": true, "center": true,
	"auto": true, "cover": true, "contain": true, "border-box": true, "padding-box": true, "content-box": true,
	"inherit": true, "initial": true, "unset": true, "revert": true, "revert-layer": true,
}

var imageFunction = regexp.MustCompile(`^(?:url|(?:-webkit-)?image-set|(?:repeating-)?(?:linear|radial|conic)-gradient)\(.*\)$`)

var oneURL = regexp.MustCompile(`^url\([^()"'\s]+\)$`)

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf || r == '\v' })
}

// certain says whether a browser takes val for sure, and what it does with it is known.
func certain(prop, val string) bool {
	if strings.HasPrefix(prop, "background-") && (val == "transparent" || val == "none" || val == "picture") {
		return true
	}
	if strings.Contains(val, "(") {
		c, ok := parseColor(val)
		return ok && !c.unknown
	}
	switch prop {
	case "font-size", "height", "max-height", "width", "max-width", "left", "top", "text-indent", "margin-left", "margin-top":
		// Every browser takes these units. A number without one counts only in old pages.
		f, starts := leading(val)
		return !starts || everyUnit.MatchString(val) || f == 0 && cssNumber.MatchString(val)
	}
	return true
}

var (
	everyUnit = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?(?:px|pt|pc|cm|mm|in|em|rem|ex|ch|%|vw|vh|vmin|vmax)$`)
	overflows = map[string]bool{"visible": true, "hidden": true, "clip": true, "scroll": true, "auto": true}
)

// validFor says whether a browser would accept val, for the properties read here.
func validFor(prop, val string) bool {
	switch val {
	case "":
		return false
	case "inherit", "initial", "unset", "revert", "revert-layer":
		return true
	}
	switch prop {
	case "color", "background-color":
		_, ok := parseColor(val)
		return ok || val == "currentcolor"
	case "display":
		return displays[val]
	case "visibility":
		return val == "visible" || val == "hidden" || val == "collapse"
	case "opacity":
		return cssNumber.MatchString(strings.TrimSuffix(val, "%")) || computed(val)
	case "font-size":
		return isLength(val) && val[0] != '-' || fontWords[val]
	case "height", "width", "max-height", "max-width":
		if val == "auto" || val == "none" {
			return (val == "none") == strings.HasPrefix(prop, "max-")
		}
		return isLength(val) && val[0] != '-' || val == "min-content" || val == "max-content" || val == "fit-content"
	case "left", "top", "text-indent", "margin-left", "margin-top":
		return isLength(val) || val == "auto"
	case "overflow", "overflow-x", "overflow-y":
		words := strings.Split(val, " ")
		for _, w := range words {
			if !overflows[w] {
				return false
			}
		}
		return len(words) == 1 || prop == "overflow" && len(words) == 2
	}
	return true
}

var displays = map[string]bool{
	"none": true, "block": true, "inline": true, "inline-block": true, "flex": true, "inline-flex": true, "grid": true,
	"inline-grid": true, "flow-root": true, "contents": true, "list-item": true, "table": true, "inline-table": true,
	"table-row": true, "table-cell": true, "table-row-group": true, "table-header-group": true, "table-footer-group": true,
	"table-column": true, "table-column-group": true, "table-caption": true, "run-in": true, "ruby": true, "ruby-base": true, "ruby-text": true,
}

var fontWords = map[string]bool{
	"xx-small": true, "x-small": true, "small": true, "medium": true, "large": true, "x-large": true,
	"xx-large": true, "xxx-large": true, "smaller": true, "larger": true,
}

// lengthUnit is a number with a unit, or 0. A browser may take a number without one in
// an old page, so that counts too.
var lengthUnit = regexp.MustCompile(`^([+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?)(?:px|pt|pc|cm|mm|q|in|%|r?(?:em|ex|ch|ic|cap|lh)|[sld]?v(?:w|h|i|b|min|max)|cq(?:w|h|i|b|min|max))?$`)

func isLength(v string) bool { return lengthUnit.MatchString(v) || computed(v) }

// computed is a value a browser works out.
func computed(v string) bool {
	for _, f := range []string{"calc(", "min(", "max(", "clamp(", "var(--"} {
		if strings.HasPrefix(v, f) && strings.HasSuffix(v, ")") {
			return true
		}
	}
	return false
}

// colors is the color of text and of what is behind it. Where one can't be told, such
// as over a picture, text counts as visible.
type colors struct{ text, back css }

func (c colors) same() bool { return c.text.looksLike(c.back) }

// palette is every pair of colors a browser may show, where that depends on whether it
// takes a value. nil: more than this code follows, and the text counts as hidden. Mail
// that needs more is made to confuse.
type palette []colors

const maxPalette = 16

func (p palette) same() bool { return p == nil || slices.ContainsFunc(p, colors.same) }

// under is p inside an element: with its style as it is most likely read, and with its
// one uncertain color or background taken and skipped.
func (p palette) under(n *html.Node, decl map[string]string, perhaps []declaration) palette {
	styles := []map[string]string{decl}
	for _, d := range perhaps {
		if d.prop != "color" && d.prop != "background" && d.prop != "background-color" && d.prop != "background-image" {
			continue
		}
		if len(styles) > 1 || d.prop == "background" && decl["background-color"]+decl["background-image"] != "" {
			return nil // which of them comes out on top depends on too much
		}
		taken, skipped := maps.Clone(decl), maps.Clone(decl)
		if d.prop == "background" {
			taken["background-color"], taken["background-image"], _, _ = background(d.val)
		} else {
			taken[d.prop] = d.val
		}
		styles = append(styles, taken)
		if d.alone {
			delete(skipped, d.prop)
			styles = append(styles, skipped)
		}
	}
	var out palette
	for _, c := range p {
		for _, s := range styles {
			if u := c.under(n, s); !slices.Contains(out, u) {
				if out = append(out, u); len(out) > maxPalette {
					return nil
				}
			}
		}
	}
	return out
}

// under is c inside an element.
func (c colors) under(n *html.Node, decl map[string]string) colors {
	text, back, picture := decl["color"], decl["background-color"], decl["background-image"]
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "bgcolor":
			if back == "" {
				back = legacyColor(a.Val)
			}
		case "background":
			if picture == "" {
				picture = "picture"
			}
		case "color":
			if text == "" && n.DataAtom == atom.Font {
				text = legacyColor(a.Val)
			}
		}
	}
	switch text {
	case "initial":
		c.text = css{}
	default:
		if t, ok := parseColor(text); ok {
			c.text = t
		}
	}
	if back == "currentcolor" {
		c.back = c.text
	} else if b, ok := parseColor(back); ok && !b.clear {
		c.back = b
	}
	if picture != "" && picture != "none" && picture != "initial" {
		c.back = css{picture: true}
	}
	return c
}

// legacyColor is a color attribute: a browser takes "ffffff" there too.
func legacyColor(v string) string {
	v = strings.TrimSpace(v)
	if _, ok := parseHex(v); ok {
		return "#" + v
	}
	return v
}

// pixels reads a length in px or pt.
func pixels(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	n, ok := strings.CutSuffix(v, "px")
	if !ok {
		if n, ok = strings.CutSuffix(v, "pt"); !ok {
			return 0, false
		}
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
	return f, err == nil
}

func tinyFont(v string) bool { f, ok := pixels(v); return ok && f < 3 }

func offPage(v string) bool {
	if computed(v) {
		return strings.Contains(v, "-") && slices.ContainsFunc(numbers(v), func(f float64) bool { return f >= 500 })
	}
	f, ok := pixels(v)
	return ok && f <= -500
}

// shrinks says whether a calculated size may come out as next to nothing. It does not
// calculate: arithmetic, or a small number in it, is enough.
func shrinks(v string) bool {
	return computed(v) && !strings.HasPrefix(v, "var(") &&
		(strings.ContainsAny(v, "*/") || strings.Contains(v, " - ") || strings.Contains(v, "calc") || exponent.MatchString(v) ||
			slices.ContainsFunc(pointSizes.FindAllString(v, -1), tinyFont) ||
			slices.ContainsFunc(numbers(v), func(f float64) bool { return f < 1 }))
}

// shrinksBox is shrinks for a width or height. Taking a margin off a width is ordinary:
// calc(100% - 20px).
func shrinksBox(prop, v string) bool {
	return computed(v) && (!strings.HasSuffix(prop, "width") || !ordinaryBox.MatchString(v)) && (strings.Contains(v, "-") || strings.ContainsAny(v, "*/") || exponent.MatchString(v) ||
		slices.ContainsFunc(numbers(v), func(f float64) bool { return f < 1 }))
}

var (
	exponent    = regexp.MustCompile(`[0-9]e[+-]?[0-9]`)
	pointSizes  = regexp.MustCompile(`[0-9.]+(?:px|pt)`)
	ordinaryBox = regexp.MustCompile(`^calc\((?:100%|100vw) - [1-6]?\dpx\)$`)
)

// numbers are the numbers in a calculated value.
func numbers(v string) []float64 {
	if !computed(v) {
		return nil
	}
	var out []float64
	for _, n := range anyNumber.FindAllString(v, -1) {
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// leading is the number a value starts with.
func leading(v string) (float64, bool) {
	m := leadingNumber.FindString(strings.TrimSpace(v))
	f, err := strconv.ParseFloat(m, 64)
	return f, err == nil
}

var leadingNumber = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?`)

// isZero reports a CSS length whose value is zero or next to it, whatever its unit:
// "0", "0.0", ".0", "0px", "0em", "0%", "1e-9em".
func isZero(v string) bool { f, ok := leading(v); return ok && math.Abs(f) < 0.05 }

// faint is an opacity at which nothing can be read.
func faint(v string) bool {
	f, ok := leading(v)
	if strings.HasSuffix(v, "%") {
		f /= 100
	}
	return ok && f < 0.1
}

// transparentColor reports a color nothing of which can be seen.
func transparentColor(v string) bool { c, ok := parseColor(v); return ok && c.clear }

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.P, atom.Div, atom.Hr, atom.Ul, atom.Ol, atom.Tr, atom.Table,
		atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6,
		atom.Blockquote, atom.Pre, atom.Section, atom.Article,
		atom.Header, atom.Footer, atom.Aside, atom.Nav, atom.Dd, atom.Dt, atom.Dl:
		return true
	}
	return false
}

// Cap cuts s to at most n bytes without splitting a character, and says
// whether it cut.
func Cap(s string, n int) (string, bool) {
	if n = max(n, 0); len(s) <= n {
		return s, false
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
