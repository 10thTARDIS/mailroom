// SPDX-License-Identifier: AGPL-3.0-only

package gmailfilter

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"mailroom/internal/rules"
)

// Why a filter doesn't fit. Codes, because the client writes the sentences.
const (
	WhyNot        = "not"        // it leaves mail out by a word
	WhyText       = "text"       // it looks in the message's text
	WhySearch     = "search"     // a search operator with nothing like it in a rule
	WhyAttachment = "attachment" // it asks for an attachment
	WhySize       = "size"       // it asks for a size
	WhyMe         = "me"         // it says "me", which is another address in each account
	WhyUnclear    = "unclear"    // it can be read in more than one way
	WhyTooLong    = "tooLong"    // more conditions than a rule should have
	WhyEmpty      = "empty"      // it has no condition
	WhyUnknown    = "unknown"    // a property that isn't known
	WhyNoAction   = "noAction"   // nothing it does is something a rule can do
)

// Reason is one of those, with the word of the filter it is about, if there is one.
type Reason struct {
	Code   string
	Detail string
}

const (
	maxNesting = 10
	maxLeaves  = 500   // in a filter
	maxBox     = 20000 // bytes in one of its boxes. Gmail stops at about 1,500
)

// The operators of Gmail's search. Other words before a colon are words.
var operators = map[string]bool{
	"from": true, "to": true, "cc": true, "bcc": true, "subject": true, "list": true, "deliveredto": true,
	"after": true, "before": true, "older": true, "newer": true, "older_than": true, "newer_than": true,
	"label": true, "category": true, "has": true, "filename": true, "in": true, "is": true, "size": true,
	"larger": true, "smaller": true, "larger_than": true, "smaller_than": true, "rfc822msgid": true,
}

// The fields a query's words can be about: a rule's, and two that become headers.
const (
	fieldText      = "" // the "Has the words" box: anywhere in the message
	fieldCc        = "cc"
	fieldDelivered = "deliveredto"
)

type parser struct {
	in     string
	at     int
	leaves int
	why    []Reason
}

// no notes a reason, once: twenty words in the text are one reason.
func (p *parser) no(code, detail string) {
	if !slices.ContainsFunc(p.why, func(had Reason) bool { return had.Code == code }) {
		p.why = append(p.why, Reason{code, clip(detail, maxShown)})
	}
}

// parse reads one of a filter's boxes. The condition counts only if p.why stays empty.
func (p *parser) parse(text, field string) rules.Condition {
	if len(text) > maxBox {
		p.no(WhyTooLong, "")
		return rules.Condition{}
	}
	p.in, p.at = text, 0
	c := p.group(field, 0, 0)
	if p.at < len(p.in) {
		p.no(WhyUnclear, text) // a bracket too many
	}
	return c
}

func (p *parser) space() {
	for p.at < len(p.in) {
		r, n := utf8.DecodeRuneInString(p.in[p.at:])
		if !unicode.IsSpace(r) {
			return
		}
		p.at += n
	}
}

// word returns what comes up to the next space, bracket or quote, without going there.
func (p *parser) word() string {
	rest := p.in[p.at:]
	if i := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`(){}"`, r) }); i >= 0 {
		return rest[:i]
	}
	return rest
}

// group reads terms up to `until`, or to the end of the text when that is 0. Terms
// beside each other must all match, and OR ties its two neighbors closer than that. In
// {braces} any of them is enough.
func (p *parser) group(field string, until byte, depth int) rules.Condition {
	if depth > maxNesting {
		p.no(WhyUnclear, "")
		p.at = len(p.in)
		return rules.Condition{}
	}
	var (
		all          [][]rules.Condition // each holds the terms that OR ties
		or, and      bool                // the word before the next term
		sawOr, sawAn bool
	)
	for {
		p.space()
		if p.at == len(p.in) {
			if until != 0 {
				p.no(WhyUnclear, p.in)
			}
			break
		}
		if ch := p.in[p.at]; ch == ')' || ch == '}' {
			if ch == until {
				p.at++
			} else if until != 0 {
				p.no(WhyUnclear, p.in)
				p.at = len(p.in)
			}
			break
		}
		if w := p.word(); w == "OR" || w == "|" || w == "AND" {
			p.at += len(w)
			if len(all) == 0 || or || and {
				p.no(WhyUnclear, p.in)
			}
			or, and = w != "AND", w == "AND"
			sawOr, sawAn = sawOr || or, sawAn || and
			continue
		}
		c := p.term(field, depth)
		if or && len(all) > 0 {
			all[len(all)-1] = append(all[len(all)-1], c)
		} else {
			all = append(all, []rules.Condition{c})
		}
		or, and = false, false
	}
	// "a AND b OR c" is not defined anywhere. Neither is AND in braces.
	if or || and || len(all) == 0 || sawAn && (sawOr || until == '}') {
		p.no(WhyUnclear, p.in)
		return rules.Condition{}
	}
	parts := make([]rules.Condition, len(all))
	for i, terms := range all {
		parts[i] = join(terms, true)
	}
	return join(parts, until == '}')
}

// join makes one condition of several, without a group in a group of the same kind.
func join(cs []rules.Condition, any bool) rules.Condition {
	var flat []rules.Condition
	for _, c := range cs {
		switch {
		case any && len(c.Any) > 0:
			flat = append(flat, c.Any...)
		case !any && len(c.All) > 0:
			flat = append(flat, c.All...)
		default:
			flat = append(flat, c)
		}
	}
	switch {
	case len(flat) == 1:
		return flat[0]
	case any:
		return rules.Condition{Any: flat}
	}
	return rules.Condition{All: flat}
}

func (p *parser) term(field string, depth int) rules.Condition {
	if strings.HasPrefix(p.in[p.at:], "-") {
		p.at++
		p.no(WhyNot, p.word())
		if p.at == len(p.in) || unicode.IsSpace(rune(p.in[p.at])) {
			return rules.Condition{} // a lone dash
		}
		return p.term(field, depth+1)
	}
	if depth > maxNesting { // dashes, or operators, one after the other
		p.no(WhyUnclear, "")
		p.at = len(p.in)
		return rules.Condition{}
	}
	switch p.in[p.at] {
	case '(':
		p.at++
		return p.group(field, ')', depth+1)
	case '{':
		p.at++
		return p.group(field, '}', depth+1)
	case '"':
		p.at++
		end := strings.IndexByte(p.in[p.at:], '"')
		if end < 0 {
			p.no(WhyUnclear, p.in)
			p.at = len(p.in)
			return rules.Condition{}
		}
		text := p.in[p.at : p.at+end]
		p.at += end + 1
		return p.leaf(field, text, true)
	}
	w := p.word()
	if name, rest, ok := strings.Cut(w, ":"); ok && operators[strings.ToLower(name)] {
		p.at += len(name) + 1
		if rest == "" && (p.at == len(p.in) || !strings.ContainsRune(`({"`, rune(p.in[p.at]))) {
			// "subject: sale" with a space: what it is about can't be told.
			p.no(WhyUnclear, w)
			return rules.Condition{}
		}
		inner, ok := map[string]string{
			"from": rules.FieldFrom, "to": rules.FieldTo, "subject": rules.FieldSubject, "list": rules.FieldListID,
			"cc": fieldCc, "deliveredto": fieldDelivered,
		}[strings.ToLower(name)]
		switch {
		case !ok:
			p.no(WhySearch, w)
			inner = rules.FieldSubject // reads on, for the other reasons
		case field != fieldText:
			p.no(WhyUnclear, w) // an operator in a box or an operator
		}
		return p.term(inner, depth+1)
	}
	p.at += len(w)
	return p.leaf(field, w, false)
}

var address = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s.]+$`)
var domain = regexp.MustCompile(`^@[\pL\pN-]+(\.[\pL\pN-]+)+$`)

// leaf is one word or "phrase", in the field it is about.
func (p *parser) leaf(field, text string, quoted bool) rules.Condition {
	none := rules.Condition{}
	if p.leaves++; p.leaves > maxLeaves {
		p.no(WhyTooLong, "")
		return none
	}
	text = strings.TrimSpace(text)
	if field == fieldText {
		p.no(WhyText, text)
		return none
	}
	people := field == rules.FieldFrom || field == rules.FieldTo || field == fieldCc || field == fieldDelivered
	if people {
		if !quoted && strings.EqualFold(text, "me") {
			p.no(WhyMe, text)
			return none
		}
		text = strings.TrimSuffix(strings.TrimPrefix(text, "<"), ">")
		// "*@example.com" is how many write "@example.com".
		if strings.HasPrefix(text, "*@") {
			text = text[1:]
		}
	}
	if !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) ||
		strings.Contains(text, "*") || !quoted && strings.ContainsAny(text, ",;|") {
		p.no(WhyUnclear, text)
		return none
	}
	on := func(field, op, value string) rules.Condition {
		c := rules.Condition{Field: field, Op: op, Value: value}
		switch field {
		case fieldCc:
			c.Field, c.Header = rules.FieldHeader, "Cc"
		case fieldDelivered:
			c.Field, c.Header = rules.FieldHeader, "Delivered-To"
		}
		if err := rules.ValidateConditions(c); err != nil {
			p.no(WhyTooLong, text)
			return none
		}
		return c
	}
	header := func(name string) rules.Condition {
		c := on(rules.FieldSubject, rules.OpMatches, words(text))
		if c.Field != "" {
			c.Field, c.Header = rules.FieldHeader, name
		}
		return c
	}
	switch {
	case field == rules.FieldListID:
		// "list:team@lists.example.com" finds the List-Id team.lists.example.com.
		return on(field, rules.OpMatches, words(strings.ReplaceAll(text, "@", ".")))
	case !people:
		return on(field, rules.OpMatches, words(text))
	case address.MatchString(text) && field != fieldCc: // Cc is one text with all of them
		return on(field, rules.OpEquals, text)
	case domain.MatchString(text) && field == rules.FieldFrom:
		return on(rules.FieldFromDomain, rules.OpEquals, text[1:])
	case domain.MatchString(text) && field != fieldCc:
		return on(field, rules.OpMatches, `(?i)`+regexp.QuoteMeta(text)+`$`)
	case strings.ContainsAny(text, "@."):
		return on(field, rules.OpMatches, words(text))
	// A name. It is beside the address, and a rule's own fields hold only that.
	case field == rules.FieldFrom:
		return header("From")
	case field == rules.FieldTo:
		return join([]rules.Condition{header("To"), header("Cc")}, true)
	}
	return on(field, rules.OpMatches, words(text))
}

// words is a pattern that finds text as whole words, as Gmail does: "art" is not in
// "smart". A rule's "contains" would find it there, and act on mail the filter let be.
func words(text string) string {
	// \b knows only ASCII.
	before, after := `(^|[^\pL\pN])`, `($|[^\pL\pN])`
	if strings.IndexFunc(text, func(r rune) bool { return r > unicode.MaxASCII }) < 0 {
		before, after = `\b`, `\b`
	}
	parts := strings.Fields(text)
	for i, w := range parts {
		parts[i] = regexp.QuoteMeta(w)
	}
	pattern := strings.Join(parts, `\s+`)
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' }
	if r, _ := utf8.DecodeRuneInString(text); isWord(r) {
		pattern = before + pattern
	}
	if r, _ := utf8.DecodeLastRuneInString(text); isWord(r) {
		pattern += after
	}
	return `(?i)` + pattern
}
