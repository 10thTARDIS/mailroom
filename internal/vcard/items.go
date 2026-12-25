// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import "strings"

// Kind says what an Item is.
type Kind int

// The kinds of value that can be edited (ADR-066 section 9).
const (
	Email Kind = iota
	Phone
	Address
	URL
	Organization
	Title
	Nickname
	Note
	Birthday
)

// properties are the vCard names, by Kind.
var properties = [...]string{Email: "EMAIL", Phone: "TEL", Address: "ADR", URL: "URL", Organization: "ORG",
	Title: "TITLE", Nickname: "NICKNAME", Note: "NOTE", Birthday: "BDAY"}

// Item is one value of a card as it is shown.
type Item struct {
	Kind  Kind
	Label string // Email, Phone, Address and URL only
	Value string // empty for an Address
	Parts [7]string

	// Where it is: the line, and which of the line's values.
	line, part int
}

func (i Item) hasLabel() bool { return i.Kind <= URL }

// Items lists the values that can be edited, in the card's order.
func (c *Card) Items() []Item {
	labels := map[string]string{}
	for _, p := range c.props {
		if p.Name == "X-ABLABEL" && p.Group != "" {
			labels[strings.ToLower(p.Group)] = appleLabel(p.text())
		}
	}
	var out []Item
	birthdays := 0
	for n, p := range c.props {
		add := func(k Kind, part int, v string) {
			if v = strings.TrimSpace(v); v == "" {
				return
			}
			i := Item{Kind: k, Value: v, line: n, part: part}
			if i.hasLabel() {
				i.Label = label(p, labels)
			}
			out = append(out, i)
		}
		switch p.Name {
		case "EMAIL":
			add(Email, 0, cutScheme(p.text(), "mailto:"))
		case "TEL":
			add(Phone, 0, phone(p))
		case "ADR":
			a := Item{Kind: Address, Label: label(p, labels), line: n}
			for i, part := range p.parts(';') {
				if i < len(a.Parts) {
					a.Parts[i] = strings.TrimSpace(part)
				}
			}
			if a.Parts != [7]string{} {
				out = append(out, a)
			}
		case "URL":
			// A URL's own commas and semicolons are not escapes, but some
			// writers escape them.
			add(URL, 0, p.text())
		case "ORG":
			// The company, then its units.
			add(Organization, 0, strings.Join(nonEmpty(p.parts(';')), ", "))
		case "TITLE":
			add(Title, 0, p.text())
		case "NICKNAME":
			for i, v := range p.parts(',') {
				add(Nickname, i, v)
			}
		case "NOTE":
			add(Note, 0, p.text())
		case "BDAY":
			if b := birthday(p); b != "" && birthdays == 0 {
				birthdays++
				add(Birthday, 0, b)
			}
		}
	}
	return out
}

func label(p Property, apple map[string]string) string {
	if l := apple[strings.ToLower(p.Group)]; p.Group != "" && l != "" {
		return l
	}
	return typeLabel(p)
}
