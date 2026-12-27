// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// GROUPS (#342, ADR-071). A card says which groups it is in with CATEGORIES, or
// another card lists its UID as a member. Edits are about one membership each, so
// that what else is there stays, also what Mailroom can't make sense of.

// GroupKey is a group's name for comparing: without case and extra spaces.
func GroupKey(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }

const uuidURN = "urn:uuid:"

// MemberKey is a UID for comparing. One card writes it bare where another writes
// it as a URN.
func MemberKey(uid string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(uid)), uuidURN)
}

func isMember(p Property) bool { return p.Name == "MEMBER" || p.Name == "X-ADDRESSBOOKSERVER-MEMBER" }

// Categories are the groups the card says it is in, each once, as first written.
func (c *Card) Categories() (out []string) {
	seen := map[string]bool{}
	for _, p := range c.props {
		if p.Name != "CATEGORIES" {
			continue
		}
		for _, v := range p.parts(',') {
			if key := GroupKey(v); key != "" && !seen[key] {
				seen[key] = true
				out = append(out, strings.TrimSpace(v))
			}
		}
	}
	return out
}

// Members are the UIDs a group card lists, as MemberKey has them and each once.
// Something else than a UID, such as a mailto: address, is among them as it is.
func (c *Card) Members() (out []string) {
	seen := map[string]bool{}
	for _, p := range c.props {
		if key := MemberKey(p.text()); isMember(p) && key != "" && !seen[key] {
			seen[key] = true
			out = append(out, key)
		}
	}
	return out
}

// EditCategories returns the card in the groups of add and out of those of remove.
// One it is in already is not added. The receiver stays as it is.
func (c *Card) EditCategories(add, remove []string, now time.Time) ([]byte, error) {
	return c.editGroups(add, remove, now, GroupKey, (*Card).Categories, func(e *editor, add []string, gone map[string]bool) {
		last := -1
		for i, p := range c.props {
			if p.Name != "CATEGORIES" {
				continue
			}
			last = i
			if !slices.ContainsFunc(p.parts(','), func(v string) bool { return gone[GroupKey(v)] }) {
				continue
			}
			e.categories(i, slices.DeleteFunc(p.parts(','), func(v string) bool { return gone[GroupKey(v)] }))
		}
		switch {
		case len(add) == 0:
		case last >= 0 && e.lines[last] != nil:
			// On the line that is there: some apps read only the first.
			p, _ := parseLine(e.lines[last])
			e.categories(last, append(p.parts(','), add...))
		default:
			e.add("CATEGORIES", e.write("CATEGORIES", joinEscaped(add)))
		}
	})
}

// EditMembers returns a group card with the UIDs of add and without those of
// remove.
func (c *Card) EditMembers(add, remove []string, now time.Time) ([]byte, error) {
	if !c.Person().IsGroup {
		return nil, fmt.Errorf("%w: members of a card that is no group", ErrInvalid)
	}
	return c.editGroups(add, remove, now, MemberKey, (*Card).Members, func(e *editor, add []string, gone map[string]bool) {
		name := "X-ADDRESSBOOKSERVER-MEMBER"
		if c.Version == "4.0" {
			name = "MEMBER"
		}
		for i, p := range c.props {
			if !isMember(p) {
				continue
			}
			name = p.Name
			if gone[MemberKey(p.text())] {
				e.remove(i)
			}
		}
		for _, uid := range add {
			if !strings.Contains(uid, ":") {
				uid = uuidURN + uid
			}
			e.add(name, e.write(name, uid))
		}
	})
}

func (c *Card) editGroups(add, remove []string, now time.Time, key func(string) string, read func(*Card) []string,
	edit func(e *editor, add []string, gone map[string]bool)) ([]byte, error) {
	if c.NotUnderstood != "" {
		return nil, ErrReadOnly
	}
	want := map[string]bool{}
	for _, v := range read(c) {
		want[key(v)] = true
	}
	gone := map[string]bool{}
	for _, v := range remove {
		if k := key(v); want[k] {
			gone[k] = true
			delete(want, k)
		}
	}
	var fresh []string
	for _, v := range add {
		k := key(v)
		if k == "" || strings.ContainsAny(v, "\r\n\x00") {
			return nil, fmt.Errorf("%w: a group or member without a name", ErrInvalid)
		}
		if gone[k] {
			return nil, fmt.Errorf("%w: added and removed at once", ErrInvalid)
		}
		if !want[k] {
			want[k] = true
			fresh = append(fresh, strings.TrimSpace(v))
		}
	}
	if len(fresh)+len(gone) == 0 {
		return c.Bytes(), nil
	}
	e := newEditor(c)
	edit(e, fresh, gone)
	e.revised(now)
	out := e.bytes()

	// Read it back, as Edit does.
	got, err := Parse(out)
	if err != nil || got.NotUnderstood != "" {
		return nil, ErrInvalid
	}
	there := read(got)
	if len(there) != len(want) || slices.ContainsFunc(there, func(v string) bool { return !want[key(v)] }) {
		return nil, ErrInvalid
	}
	return out, nil
}

// categories writes the line again with these values, and drops it without any.
func (e *editor) categories(line int, values []string) {
	if values = nonEmpty(values); len(values) == 0 {
		e.remove(line)
		return
	}
	e.lines[line] = e.write(headOf(e.c.props[line]).without(valueParams...).String(), joinEscaped(values))
}

func joinEscaped(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = escape(v)
	}
	return strings.Join(out, ",")
}

// NewGroup writes a group card, the way Apple's address book does: in version 3.0,
// which every server takes.
func NewGroup(uid, name string, members []string, now time.Time) ([]byte, error) {
	raw, _, err := New(uid, name, nil, now)
	if err != nil {
		return nil, err
	}
	raw = []byte(strings.Replace(string(raw), "END:VCARD", "X-ADDRESSBOOKSERVER-KIND:group\r\nEND:VCARD", 1))
	c, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	return c.EditMembers(members, nil, now)
}
