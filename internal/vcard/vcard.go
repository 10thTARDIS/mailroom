// SPDX-License-Identifier: AGPL-3.0-only

// Package vcard reads address book cards without ever rewriting one (ADR-066
// section 8). A card is kept as the lines the server sent: each property
// remembers its own bytes, and Card.Bytes gives back exactly what was parsed.
// The libraries we tested changed most cards on a decode and encode round trip.
//
// Versions 3.0 (RFC 2426) and 4.0 (RFC 6350) are read, with the deviations real
// cards have: groups and Apple labels, bare LF line ends, quoted-printable
// values, and folds in the middle of a character. Version 2.1 is shown as far as
// it can be and is never written to.
package vcard

import (
	"bytes"
	"errors"
	"mime/quotedprintable"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// MaxBytes is the largest card that is read (ADR-066 section 6).
const MaxBytes = 2 << 20

// maxProperties bounds one card. A real one has a few dozen.
const maxProperties = 5000

// Errors of Parse. Such a card is kept and counted, and never written back.
var (
	ErrTooLarge = errors.New("vcard: the card is too large")
	ErrNotCard  = errors.New("vcard: not a single vCard")
	ErrVersion  = errors.New("vcard: not a version that can be read")
)

// Param is one parameter of a property. Name is uppercase; a 2.1 parameter with
// no name ("HOME") is a TYPE.
type Param struct {
	Name   string
	Values []string
}

// Property is one content line, unfolded.
type Property struct {
	// Group is the prefix that ties lines together ("item1"), as written.
	Group string
	// Name is uppercase.
	Name   string
	Params []Param
	// value is what follows the colon, unfolded, still escaped, as UTF-8.
	value string
	// raw is the line as received: folds and line ends included.
	raw []byte
}

// Card is one parsed vCard.
type Card struct {
	// Version is "2.1", "3.0" or "4.0".
	Version string
	// NotUnderstood says why the card must not be written to; "" when it may be.
	NotUnderstood string

	// props is every line in order: BEGIN and END too, and blank and stray
	// lines, which have no name.
	props []Property
}

// Bytes returns the card exactly as it was parsed.
func (c *Card) Bytes() []byte {
	var b bytes.Buffer
	for _, p := range c.props {
		b.Write(p.raw)
	}
	return b.Bytes()
}

// Parse reads one card.
func Parse(raw []byte) (*Card, error) {
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	c := &Card{}
	began, ended := false, false
	for rest := raw; len(rest) > 0; {
		if len(c.props) == maxProperties {
			return nil, ErrTooLarge
		}
		var line []byte
		line, rest = nextLine(rest)
		p, problem := parseLine(line)
		is := func(name string) bool {
			return p.Name == name && p.Group == "" && strings.EqualFold(strings.TrimSpace(p.value), "VCARD")
		}
		switch {
		case len(bytes.TrimSpace(bytes.TrimPrefix(line, utf8BOM))) == 0:
			// A blank line belongs to nothing and is only kept.
			p = Property{raw: line}
		case !began:
			if !is("BEGIN") {
				return nil, ErrNotCard
			}
			began = true
		case ended || is("BEGIN"):
			// Two cards, or a card in a card (2.1's AGENT).
			return nil, ErrNotCard
		case is("END"):
			ended = true
		case problem != "":
			c.doubt(problem)
		case p.Name == "VERSION" && c.Version == "":
			c.Version = strings.TrimSpace(p.value)
		}
		c.props = append(c.props, p)
	}
	if !began || !ended {
		return nil, ErrNotCard
	}
	switch c.Version {
	case "3.0", "4.0":
	case "2.1":
		c.doubt("version 2.1")
	default:
		return nil, ErrVersion
	}
	return c, nil
}

func (c *Card) doubt(why string) {
	if c.NotUnderstood == "" {
		c.NotUnderstood = why
	}
}

var utf8BOM = []byte("\ufeff")

// nextLine cuts one content line off b: up to a line end that no fold follows. A
// quoted-printable value also goes on after a line that ends in "=", with no
// space in front (2.1, and 3.0 cards made from it).
func nextLine(b []byte) (line, rest []byte) {
	qp := false
	start := 0
	for {
		nl := bytes.IndexByte(b[start:], '\n')
		if nl < 0 {
			return b, nil
		}
		end := start + nl + 1
		if start == 0 {
			qp = isQuotedPrintable(b[:end])
		}
		folded := end < len(b) && (b[end] == ' ' || b[end] == '\t')
		soft := qp && end < len(b) && bytes.HasSuffix(bytes.TrimRight(b[start:end], "\r\n"), []byte("="))
		if !folded && !soft {
			return b[:end], b[end:]
		}
		start = end
	}
}

func isQuotedPrintable(line []byte) bool {
	head, _, ok := bytes.Cut(line, []byte(":"))
	return ok && bytes.Contains(bytes.ToUpper(head), []byte("QUOTED-PRINTABLE"))
}

// unfold removes folds. It works on bytes, because some servers fold in the
// middle of a character.
func unfold(line []byte) []byte {
	line = bytes.TrimRight(line, "\r\n")
	out := make([]byte, 0, len(line))
	for i := 0; i < len(line); i++ {
		j := i
		if line[j] == '\r' {
			j++
		}
		if j+1 < len(line) && line[j] == '\n' && (line[j+1] == ' ' || line[j+1] == '\t') {
			i = j + 1
			continue
		}
		out = append(out, line[i])
	}
	return out
}

// parseLine reads one content line. A problem means the line is not fully
// understood; what could be read is still in p.
func parseLine(raw []byte) (p Property, problem string) {
	p.raw = raw
	line := unfold(bytes.TrimPrefix(raw, utf8BOM))
	head, value, ok := cutHead(line)
	if !ok {
		return p, "a line with no name"
	}
	parts := splitOutsideQuotes(string(head), ';')
	name := strings.TrimSpace(parts[0])
	if g, n, ok := strings.Cut(name, "."); ok {
		p.Group, name = g, n
	}
	if !isName(name) || (p.Group != "" && !isName(p.Group)) {
		p.Group = ""
		return p, "a line with no name"
	}
	for _, part := range parts[1:] {
		n, v, ok := strings.Cut(part, "=")
		n = strings.ToUpper(strings.TrimSpace(n))
		switch {
		case ok:
		case n == "QUOTED-PRINTABLE" || n == "BASE64" || n == "8BIT" || n == "7BIT":
			n, v = "ENCODING", n
		default:
			n, v = "TYPE", part
		}
		var vals []string
		for _, one := range splitOutsideQuotes(v, ',') {
			vals = append(vals, strings.Trim(strings.TrimSpace(one), `"`))
		}
		p.Params = append(p.Params, Param{Name: n, Values: vals})
	}
	if strings.EqualFold(p.param("ENCODING"), "QUOTED-PRINTABLE") {
		dec, err := decodeQuotedPrintable(raw)
		if err != nil {
			problem = "a value that can't be decoded"
		} else {
			value = dec
		}
	}
	switch cs := strings.ToUpper(p.param("CHARSET")); cs {
	case "", "UTF-8", "US-ASCII":
	case "ISO-8859-1", "LATIN1", "WINDOWS-1252":
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(value); err == nil {
			value = dec
		}
	default:
		problem = "an unknown character set"
	}
	if !utf8.Valid(value) || !utf8.Valid(head) {
		problem = "text that is not UTF-8"
		value = bytes.ToValidUTF8(value, []byte("\ufffd"))
	}
	p.Name, p.value = strings.ToUpper(name), string(value)
	return p, problem
}

// decodeQuotedPrintable takes the raw line, whose soft breaks unfolding would
// not see.
func decodeQuotedPrintable(raw []byte) ([]byte, error) {
	_, value, _ := cutHead(bytes.TrimPrefix(raw, utf8BOM))
	value = bytes.TrimRight(value, "\r\n")
	// Some writers fold as well: the space after such a break is not content.
	value = bytes.ReplaceAll(value, []byte("=\r\n "), []byte("=\r\n"))
	value = bytes.ReplaceAll(value, []byte("=\n "), []byte("=\n"))
	var out bytes.Buffer
	_, err := out.ReadFrom(quotedprintable.NewReader(bytes.NewReader(value)))
	return out.Bytes(), err
}

// cutHead splits a line at the first colon outside quotes.
func cutHead(line []byte) (head, value []byte, ok bool) {
	quoted := false
	for i, b := range line {
		switch {
		case b == '"':
			quoted = !quoted
		case b == ':' && !quoted:
			return line[:i], line[i+1:], true
		}
	}
	return nil, nil, false
}

func splitOutsideQuotes(s string, sep byte) []string {
	var out []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == sep && !quoted:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func isName(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 'a' || b > 'z') && (b < 'A' || b > 'Z') && (b < '0' || b > '9') && b != '-' && b != '_' {
			return false
		}
	}
	return s != ""
}

// param returns the first value of a parameter, or "".
func (p Property) param(name string) string {
	for _, q := range p.Params {
		if q.Name == name && len(q.Values) > 0 {
			return q.Values[0]
		}
	}
	return ""
}

// text is the whole value, unescaped.
func (p Property) text() string { return unescape(p.value) }

// parts splits a structured value at its unescaped separators, then unescapes.
func (p Property) parts(sep byte) []string {
	var out []string
	start := 0
	for i := 0; i < len(p.value); i++ {
		switch p.value[i] {
		case '\\':
			i++
		case sep:
			out = append(out, unescape(p.value[start:i]))
			start = i + 1
		}
	}
	return append(out, unescape(p.value[start:]))
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n', 'N':
			b.WriteByte('\n')
		case '\\', ',', ';', ':':
			b.WriteByte(s[i])
		default:
			// Not an escape: a path or a face someone typed. Kept as it is.
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
