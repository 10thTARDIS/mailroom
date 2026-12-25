// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// EDITING A CARD (ADR-066 section 8). Only the lines of what the user changed are
// written anew, with REV if the card has one. Every other line is copied byte for
// byte, whether or not we know what it means.

var (
	// ErrReadOnly: the card is not fully understood.
	ErrReadOnly = errors.New("vcard: the card must not be written to")
	// ErrInvalid: a value that would not read back as what was asked for. Nothing
	// that fails that check is ever returned.
	ErrInvalid = errors.New("vcard: a value a card can't hold")
)

// Change replaces Old, one of the card's Items, with New. Without Old it adds,
// without New it removes. The two have the same Kind.
type Change struct{ Old, New *Item }

// Edit returns the card with a new name (nil keeps it) and the changes made. The
// receiver stays as it is.
func (c *Card) Edit(name *string, changes []Change, now time.Time) ([]byte, error) {
	if c.NotUnderstood != "" {
		return nil, ErrReadOnly
	}
	if name == nil && len(changes) == 0 {
		return c.Bytes(), nil
	}
	e := newEditor(c)
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, fmt.Errorf("%w: a card needs a name", ErrInvalid)
		}
		e.name(*name)
	}
	if err := e.apply(changes); err != nil {
		return nil, err
	}
	e.revised(now)
	out := e.bytes()

	// Read it back: what a phone gets must say what the user meant.
	got, err := Parse(out)
	if err != nil || got.NotUnderstood != "" {
		return nil, ErrInvalid
	}
	if name != nil && got.Person().Name != *name {
		return nil, ErrInvalid
	}
	items := got.Items()
	for i := range items {
		items[i].line, items[i].part = 0, 0
	}
	for _, ch := range changes {
		if ch.New == nil {
			continue
		}
		want := *ch.New
		want.line, want.part = 0, 0
		at := slices.Index(items, want)
		if at < 0 {
			return nil, ErrInvalid
		}
		items = slices.Delete(items, at, at+1)
	}
	return out, nil
}

type editor struct {
	c   *Card
	eol string
	// lines are the card's own, nil once removed, and after what is put behind
	// each.
	lines  [][]byte
	after  map[int][][]byte
	groups map[string]bool // in use, lowercase
}

func newEditor(c *Card) *editor {
	e := &editor{c: c, eol: "\r\n", after: map[int][][]byte{}, groups: map[string]bool{}}
	if first, _, _ := bytes.Cut(c.Bytes(), []byte("\n")); !bytes.HasSuffix(first, []byte("\r")) {
		e.eol = "\n"
	}
	for _, p := range c.props {
		e.lines = append(e.lines, p.raw)
		e.groups[strings.ToLower(p.Group)] = true
	}
	return e
}

func (e *editor) bytes() []byte {
	var b bytes.Buffer
	for i, l := range e.lines {
		b.Write(l)
		for _, a := range e.after[i] {
			b.Write(a)
		}
	}
	return b.Bytes()
}

func (e *editor) first(name string) int {
	return slices.IndexFunc(e.c.props, func(p Property) bool { return p.Name == name })
}

// write is one content line, folded at 75 bytes and never inside a character.
func (e *editor) write(head, value string) []byte {
	var b strings.Builder
	room := 75
	for _, r := range head + ":" + value {
		n := utf8.RuneLen(r)
		if n > room {
			b.WriteString(e.eol + " ")
			room = 74
		}
		b.WriteRune(r)
		room -= n
	}
	return []byte(b.String() + e.eol)
}

// add puts a line behind the last of its kind, or before the end.
func (e *editor) add(name string, lines ...[]byte) {
	at := e.first("END") - 1
	for i, p := range e.c.props {
		if p.Name == name {
			at = i
		}
	}
	e.after[at] = append(e.after[at], lines...)
}

func (e *editor) name(name string) {
	fn := -1
	for i, p := range e.c.props {
		if p.Name == "FN" && (fn < 0 || strings.TrimSpace(e.c.props[fn].text()) == "") {
			fn = i
		}
	}
	if fn < 0 {
		v := e.first("VERSION")
		e.after[v] = append(e.after[v], e.write("FN", escape(name)))
	} else {
		e.lines[fn] = e.write(headOf(e.c.props[fn]).without(valueParams...).String(), escape(name))
	}
	// Phones show N and not FN, so it has to follow.
	n := e.first("N")
	if n < 0 {
		return
	}
	was := e.c.props[n].parts(';')
	if displayName(was) == strings.Join(strings.Fields(name), " ") {
		return
	}
	given, family := splitName(name, strings.TrimSpace(was[0]))
	e.lines[n] = e.write(headOf(e.c.props[n]).without(append([]string{"SORT-AS"}, valueParams...)...).String(),
		escape(family)+";"+escape(given)+";;;")
}

// splitName guesses which part of a name is the family's: what was, if the name
// still ends in it, and otherwise the last word.
func splitName(name, was string) (given, family string) {
	words := strings.Fields(name)
	whole := strings.Join(words, " ")
	if g, ok := strings.CutSuffix(whole, " "+was); ok && was != "" {
		return g, was
	}
	if len(words) < 2 {
		return whole, ""
	}
	return strings.Join(words[:len(words)-1], " "), words[len(words)-1]
}

func (e *editor) apply(changes []Change) error {
	items := e.c.Items()
	seen := map[[2]int]bool{}
	nicknames := map[int]map[int]*Item{}
	for _, ch := range changes {
		if ch.Old == nil {
			continue
		}
		at := [2]int{ch.Old.line, ch.Old.part}
		if !slices.Contains(items, *ch.Old) || seen[at] || ch.New != nil && ch.New.Kind != ch.Old.Kind {
			return fmt.Errorf("%w: a change to something that is not there", ErrInvalid)
		}
		seen[at] = true
		switch {
		case ch.Old.Kind == Nickname:
			// Several can share a line.
			if nicknames[at[0]] == nil {
				nicknames[at[0]] = map[int]*Item{}
			}
			nicknames[at[0]][at[1]] = ch.New
		case ch.New == nil:
			e.remove(at[0])
		default:
			e.replace(*ch.Old, *ch.New)
		}
	}
	for line, by := range nicknames {
		e.nicknames(line, by)
	}
	for _, ch := range changes {
		switch {
		case ch.New == nil && ch.Old == nil:
			return ErrInvalid
		case ch.Old == nil:
			name := properties[ch.New.Kind]
			h, value := e.value(head{name}, *ch.New)
			h, extra := e.labeled(h, "", *ch.New)
			e.add(name, append([][]byte{e.write(h.String(), value)}, extra...)...)
		}
	}
	return nil
}

func (e *editor) nicknames(line int, by map[int]*Item) {
	p := e.c.props[line]
	var keep []string
	for i, v := range p.parts(',') {
		switch now, changed := by[i]; {
		case !changed:
			keep = append(keep, escape(v))
		case now != nil:
			keep = append(keep, escape(now.Value))
		}
	}
	if len(nonEmpty(keep)) == 0 {
		e.remove(line)
		return
	}
	e.lines[line] = e.write(headOf(p).without(valueParams...).String(), strings.Join(keep, ","))
}

// companions say something about the other line of their group.
func companion(p Property) bool { return p.Name == "X-ABLABEL" || p.Name == "X-ABADR" }

// alone reports whether line is the only one its group's companions speak of.
func (e *editor) alone(line int) bool {
	for i, p := range e.c.props {
		if i != line && strings.EqualFold(p.Group, e.c.props[line].Group) && !companion(p) {
			return false
		}
	}
	return true
}

func (e *editor) remove(line int) {
	e.lines[line] = nil
	if g := e.c.props[line].Group; g != "" && e.alone(line) {
		for i, p := range e.c.props {
			if companion(p) && strings.EqualFold(p.Group, g) {
				e.lines[i] = nil
			}
		}
	}
}

func (e *editor) replace(old, now Item) {
	p := e.c.props[old.line]
	h := headOf(p)
	value := ""
	sameValue := old.Value == now.Value && old.Parts == now.Parts
	if !sameValue {
		h, value = e.value(h, now)
	}
	var extra [][]byte
	if old.Label != now.Label {
		h = h.withoutLabel()
		group := p.Group
		if group != "" && e.alone(old.line) {
			for i, q := range e.c.props {
				if q.Name == "X-ABLABEL" && strings.EqualFold(q.Group, group) {
					e.lines[i] = nil
				}
			}
		} else {
			// The group's label is another line's too.
			h[0], group = p.Name, ""
		}
		h, extra = e.labeled(h, group, now)
	}
	switch {
	case !sameValue:
		e.lines[old.line] = e.write(h.String(), value)
	case old.Label != now.Label:
		// The value's own bytes, however they are encoded and folded.
		_, raw, _ := cutHead(p.raw)
		e.lines[old.line] = append([]byte(h.String()+":"), raw...)
	}
	e.after[old.line] = append(extra, e.after[old.line]...)
}

// labeled puts an item's label on its line: as a TYPE where the standard has one,
// and otherwise the way Apple writes it, as a second line in the same group.
func (e *editor) labeled(h head, group string, i Item) (head, [][]byte) {
	if !i.hasLabel() || i.Label == "" {
		return h, nil
	}
	if types := standardTypes(i); types != nil {
		for _, t := range types {
			h = append(h, "TYPE="+t)
		}
		return h, nil
	}
	if group == "" {
		for n := 1; group == "" || e.groups[group]; n++ {
			group = fmt.Sprintf("item%d", n)
		}
		e.groups[group] = true
		h[0] = group + "." + h[0]
	}
	text := i.Label
	if text == "other" || text == "school" || text == "main" {
		text = "_$!<" + strings.ToUpper(text[:1]) + text[1:] + ">!$_"
	}
	return h, [][]byte{e.write(group+".X-ABLabel", escape(text))}
}

func standardTypes(i Item) (out []string) {
	for n, w := range strings.Split(i.Label, " ") {
		switch {
		case n == 0 && (w == "home" || w == "work"):
			out = append(out, strings.ToUpper(w))
		case i.Kind == Phone && w == "mobile":
			out = append(out, "CELL")
		case i.Kind == Phone && (w == "fax" || w == "pager"):
			out = append(out, strings.ToUpper(w))
		default:
			return nil
		}
	}
	return out
}

// valueParams say how a value is written, and so are wrong for a new one.
var valueParams = []string{"ENCODING", "CHARSET", "VALUE"}

func (e *editor) value(h head, i Item) (head, string) {
	h = h.without(valueParams...)
	switch i.Kind {
	case Address:
		parts := make([]string, len(i.Parts))
		for n, p := range i.Parts {
			parts[n] = escape(p)
		}
		// 4.0's LABEL is the whole address once more, as it was.
		return h.without("LABEL"), strings.Join(parts, ";")
	case URL:
		return h, i.Value
	case Birthday:
		h = h.without("X-APPLE-OMIT-YEAR")
		switch noYear := strings.HasPrefix(i.Value, "--"); {
		case e.c.Version == "4.0" && noYear:
			return h, "--" + strings.ReplaceAll(i.Value[2:], "-", "")
		case e.c.Version == "4.0":
			return h, strings.ReplaceAll(i.Value, "-", "")
		case noYear:
			// 3.0 has no date without a year. This is how Apple writes one.
			return append(h, "X-APPLE-OMIT-YEAR=1604"), "1604-" + i.Value[2:]
		}
		return h, i.Value
	}
	return h, escape(i.Value)
}

func (e *editor) revised(now time.Time) {
	if n := e.first("REV"); n >= 0 {
		form := "2006-01-02T15:04:05Z"
		if e.c.Version == "4.0" {
			form = "20060102T150405Z"
		}
		e.lines[n] = e.write(headOf(e.c.props[n]).without(valueParams...).String(), now.UTC().Format(form))
	}
}

var escaper = strings.NewReplacer(`\`, `\\`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`, ",", `\,`, ";", `\;`)

func escape(s string) string { return escaper.Replace(s) }

// head is a line's part before the colon: the name with its group, then the
// parameters as written.
type head []string

func headOf(p Property) head {
	h, _, _ := cutHead(unfold(bytes.TrimPrefix(p.raw, utf8BOM)))
	return splitOutsideQuotes(string(h), ';')
}

func (h head) String() string { return strings.Join(h, ";") }

// without drops parameters. One without a name is an encoding or a TYPE, as
// parseLine reads it.
func (h head) without(names ...string) head {
	out := head{h[0]}
	for _, part := range h[1:] {
		n, _, named := strings.Cut(part, "=")
		n = strings.ToUpper(strings.TrimSpace(n))
		if !named && (n == "QUOTED-PRINTABLE" || n == "BASE64" || n == "8BIT" || n == "7BIT") {
			n = "ENCODING"
		}
		if !slices.Contains(names, n) || !named && n != "ENCODING" {
			out = append(out, part)
		}
	}
	return out
}

// withoutLabel drops the types a label is made of. Others stay: PREF, INTERNET.
func (h head) withoutLabel() head {
	out := head{h[0]}
	for _, part := range h[1:] {
		n, v, named := strings.Cut(part, "=")
		if !named {
			n, v = "TYPE", part
		}
		if !strings.EqualFold(strings.TrimSpace(n), "TYPE") {
			out = append(out, part)
			continue
		}
		all := strings.Split(strings.ReplaceAll(v, `"`, ""), ",")
		keep := slices.DeleteFunc(slices.Clone(all), func(t string) bool {
			return typeLabel(Property{Params: []Param{{Name: "TYPE", Values: []string{t}}}}) != ""
		})
		switch {
		case len(keep) == len(all):
			out = append(out, part)
		case len(keep) > 0:
			out = append(out, "TYPE="+strings.Join(keep, ","))
		}
	}
	return out
}
