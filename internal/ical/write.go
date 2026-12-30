// SPDX-License-Identifier: AGPL-3.0-only

package ical

import (
	"slices"
	"strings"
)

// TextProperty is a property with a text in it, which can hold anything.
func TextProperty(name, text string) Property { return Property{Name: name, Value: escapeText(text)} }

// AppendProperty appends p as content lines. Nothing in it can begin a line of its own: a value
// loses its control characters, and a parameter is quoted.
func AppendProperty(b []byte, p Property) []byte {
	var l strings.Builder
	l.WriteString(p.Name)
	names := make([]string, 0, len(p.Params))
	for n := range p.Params {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		l.WriteString(";" + n + "=")
		for i, v := range p.Params[n] {
			if i > 0 {
				l.WriteByte(',')
			}
			// Many programs don't expect quotes where none are needed.
			if v != "" && strings.IndexFunc(v, func(r rune) bool {
				return r != '-' && r != '/' && r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
			}) < 0 {
				l.WriteString(v)
			} else {
				l.WriteString(quoteParam(v))
			}
		}
	}
	l.WriteByte(':')
	l.WriteString(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' || r >= 0x7f && r < 0xa0 {
			return -1
		}
		return r
	}, p.Value))
	return append(b, fold(l.String())...)
}

// AppendComponent appends c with all that is in it.
func AppendComponent(b []byte, c *Component) []byte {
	b = AppendProperty(b, Property{Name: "BEGIN", Value: c.Name})
	for _, p := range c.Properties {
		b = AppendProperty(b, p)
	}
	for _, ch := range c.Children {
		b = AppendComponent(b, ch)
	}
	return AppendProperty(b, Property{Name: "END", Value: c.Name})
}

// MailAddress is the address of an ORGANIZER or ATTENDEE, or "" when it is not a plain one.
func MailAddress(p Property) string { return calAddress(p.Value) }

// LongText is Text with its lines kept, for what has several.
func LongText(p *Property, limit int) string {
	if p == nil {
		return ""
	}
	var out []string
	for l := range strings.SplitSeq(strings.ReplaceAll(unescapeText(p.Value), "\r\n", "\n"), "\n") {
		out = append(out, strings.TrimRight(strings.Map(func(r rune) rune {
			if r < 0x20 && r != '\t' || r >= 0x7f && r < 0xa0 {
				return -1
			}
			return r
		}, l), " \t"))
	}
	s := []rune(strings.TrimSpace(strings.Join(out, "\n")))
	return string(s[:min(len(s), limit)])
}
