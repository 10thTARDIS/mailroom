// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

// Entry is one labeled value: a phone, an email address, a link.
type Entry struct {
	Label string
	Value string
}

// PostalAddress is ADR's seven parts: PO box, extended, street, locality,
// region, postal code, country.
type PostalAddress struct {
	Label string
	Parts [7]string
}

// Person is what Mailroom shows of a card (ADR-066 section 9). Values are as the
// card has them; the caller applies its own limits.
type Person struct {
	UID string
	// IsGroup: the card is a list of other cards and not a person.
	IsGroup       bool
	Name          string
	Emails        []Entry
	Phones        []Entry
	Addresses     []PostalAddress
	URLs          []Entry
	Organizations []string
	Titles        []string
	Nicknames     []string
	Notes         []string
	// Birthday is YYYY-MM-DD, --MM-DD when the year is not known, or "" when the
	// card has none or has it as free text.
	Birthday string
}

// Person reads the card.
func (c *Card) Person() Person {
	var out Person
	labels := map[string]string{}
	for _, p := range c.props {
		if p.Name == "X-ABLABEL" && p.Group != "" {
			labels[strings.ToLower(p.Group)] = appleLabel(p.text())
		}
	}
	label := func(p Property) string {
		if l := labels[strings.ToLower(p.Group)]; p.Group != "" && l != "" {
			return l
		}
		return typeLabel(p)
	}
	add := func(to *[]Entry, p Property, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*to = append(*to, Entry{Label: label(p), Value: v})
		}
	}
	text := func(to *[]string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*to = append(*to, v)
		}
	}
	structured := ""
	for _, p := range c.props {
		switch p.Name {
		case "UID":
			if out.UID == "" {
				out.UID = strings.TrimSpace(p.text())
			}
		case "KIND", "X-ADDRESSBOOKSERVER-KIND":
			out.IsGroup = out.IsGroup || strings.EqualFold(strings.TrimSpace(p.value), "group")
		case "FN":
			// 4.0 allows several; the first is the one to show.
			if out.Name == "" {
				out.Name = strings.TrimSpace(p.text())
			}
		case "N":
			if structured == "" {
				structured = displayName(p.parts(';'))
			}
		case "EMAIL":
			add(&out.Emails, p, cutScheme(p.text(), "mailto:"))
		case "TEL":
			add(&out.Phones, p, phone(p))
		case "ADR":
			a := PostalAddress{Label: label(p)}
			for i, part := range p.parts(';') {
				if i < len(a.Parts) {
					a.Parts[i] = strings.TrimSpace(part)
				}
			}
			if a.Parts != [7]string{} {
				out.Addresses = append(out.Addresses, a)
			}
		case "URL":
			// A URL's own commas and semicolons are not escapes, but some
			// writers escape them.
			add(&out.URLs, p, p.text())
		case "ORG":
			// The company, then its units.
			text(&out.Organizations, strings.Join(nonEmpty(p.parts(';')), ", "))
		case "TITLE":
			text(&out.Titles, p.text())
		case "NICKNAME":
			for _, n := range p.parts(',') {
				text(&out.Nicknames, n)
			}
		case "NOTE":
			text(&out.Notes, p.text())
		case "BDAY":
			if out.Birthday == "" {
				out.Birthday = birthday(p)
			}
		}
	}
	if out.Name == "" {
		out.Name = structured
	}
	return out
}

func nonEmpty(in []string) []string {
	return slices.DeleteFunc(slices.Clone(in), func(s string) bool { return strings.TrimSpace(s) == "" })
}

// displayName orders N's parts (family, given, additional, prefixes, suffixes)
// as a name is said. Only used when a card has no FN.
func displayName(n []string) string {
	var out []string
	for _, i := range []int{3, 1, 2, 0, 4} {
		if i < len(n) {
			out = append(out, strings.Fields(n[i])...)
		}
	}
	return strings.Join(out, " ")
}

func cutScheme(s, scheme string) string {
	s = strings.TrimSpace(s)
	if len(s) >= len(scheme) && strings.EqualFold(s[:len(scheme)], scheme) {
		return s[len(scheme):]
	}
	return s
}

// phone reads a number, or 4.0's tel: URI with its extension.
func phone(p Property) string {
	v := p.text()
	num := cutScheme(v, "tel:")
	if num == strings.TrimSpace(v) {
		return num
	}
	num, params, _ := strings.Cut(num, ";")
	for _, q := range strings.Split(params, ";") {
		if ext := cutScheme(q, "ext="); ext != q && ext != "" {
			// Only the first: a URI has one (RFC 3966), and adding up every one a
			// hostile card repeats would take time in the square of its size.
			return num + " ext. " + ext
		}
	}
	return num
}

// appleLabel reads X-ABLabel: a label of Apple's own is wrapped ("_$!<Home>!$_"),
// one the person typed is not.
func appleLabel(s string) string {
	s = strings.TrimSpace(s)
	if in, ok := strings.CutPrefix(s, "_$!<"); ok {
		return strings.ToLower(strings.TrimSuffix(in, ">!$_"))
	}
	return s
}

// typeLabel makes a label of the TYPE parameters: where first, then what kind.
func typeLabel(p Property) string {
	var where, what string
	for _, q := range p.Params {
		if q.Name != "TYPE" {
			continue
		}
		// 4.0 writes a list inside one pair of quotes: TYPE="voice,cell".
		for _, v := range strings.Split(strings.Join(q.Values, ","), ",") {
			switch v = strings.ToLower(strings.TrimSpace(v)); v {
			case "home", "work":
				if where == "" {
					where = v
				}
			case "cell", "iphone":
				what = "mobile"
			case "fax", "pager", "main", "school", "other":
				if what == "" {
					what = v
				}
			}
		}
	}
	return strings.TrimSpace(where + " " + what)
}

var bdayPattern = regexp.MustCompile(`^(\d{4}|--)-?(\d{2})-?(\d{2})(?:[T ].*)?$`)

// birthday reads the date forms of 3.0 and 4.0, and Apple's way of leaving the
// year out (a year that stands for none, named in a parameter).
func birthday(p Property) string {
	m := bdayPattern.FindStringSubmatch(strings.TrimSpace(p.value))
	if m == nil || strings.EqualFold(p.param("VALUE"), "text") {
		return ""
	}
	year := m[1]
	if year == p.param("X-APPLE-OMIT-YEAR") {
		year = "--"
	}
	check := year
	if year == "--" {
		check = "2000" // a leap year: February 29 is a birthday
	}
	if _, err := time.Parse("2006-01-02", check+"-"+m[2]+"-"+m[3]); err != nil {
		return ""
	}
	if year == "--" {
		return "--" + m[2] + "-" + m[3]
	}
	return year + "-" + m[2] + "-" + m[3]
}
