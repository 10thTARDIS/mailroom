// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mailroom/internal/carddav"
	"mailroom/internal/ical"
)

var (
	// ErrNotACalendar: a feed that is something else, or that was cut off.
	ErrNotACalendar = errors.New("calendar: the link does not lead to a whole calendar")
	// ErrTooManyEvents: more than Mailroom keeps for one calendar.
	ErrTooManyEvents = fmt.Errorf("calendar: more than %d events", carddav.MaxEvents)
)

const (
	// longLine is where a line stops being something to show: a file inside of the event.
	longLine = 16 << 10
	// A feed's own copies of a zone are stored with every event that uses it.
	maxZoneBytes = 64 << 10
	maxZones     = 500
	// maxEventZones is how many zones one event may name.
	maxEventZones = 20
)

// line is one content line with its folds, and its line end.
type line struct {
	raw []byte
}

// name is the upper-case name of the line's property.
func (l line) name() string {
	i := bytes.IndexAny(l.raw, ":;")
	if i < 0 || i > 100 {
		return ""
	}
	return strings.ToUpper(string(l.raw[:i]))
}

// block is what comes after "BEGIN:" or "END:".
func (l line) block() string {
	_, v, _ := bytes.Cut(l.raw, []byte(":"))
	if len(v) > 100 {
		return ""
	}
	return strings.ToUpper(string(bytes.TrimSpace(v)))
}

// lines goes through the content lines of raw. It copies nothing.
func lines(raw []byte, each func(line) error) error {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	for len(raw) > 0 {
		end := 0
		for {
			i := bytes.IndexByte(raw[end:], '\n')
			if i < 0 {
				end = len(raw)
				break
			}
			if end += i + 1; end >= len(raw) || raw[end] != ' ' && raw[end] != '\t' {
				break
			}
		}
		if err := each(line{raw[:end:end]}); err != nil {
			return err
		}
		raw = raw[end:]
	}
	return nil
}

// trim is raw without what is too long to show. An event that is changed is read from its server
// again, so nothing is lost by it.
func trim(raw []byte) []byte {
	if len(raw) <= ical.MaxBytes {
		return raw
	}
	out := make([]byte, 0, ical.MaxBytes)
	if err := lines(raw, func(l line) error {
		if len(l.raw) > longLine {
			return nil
		}
		if len(out)+len(l.raw) > ical.MaxBytes {
			return ical.ErrTooLarge
		}
		out = append(out, l.raw...)
		return nil
	}); err != nil {
		return nil
	}
	return out
}

// feedEvent is one event of a feed with its changed occurrences, as a calendar of its own.
type feedEvent struct {
	// Key names it within the feed, and Mark changes when it does.
	Key, Mark string
	body      []byte
	zones     [][]byte
}

// raw is the calendar. It is put together when it is needed: the zones of a feed are in every
// event that names them, and all copies at once could be far larger than the feed.
func (e feedEvent) raw() []byte {
	b := []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\n")
	for _, z := range e.zones {
		b = append(b, z...)
	}
	return append(append(b, e.body...), "END:VCALENDAR\r\n"...)
}

// split takes a feed apart: each event is stored, read and compared alone. A feed can have
// thousands of them, and be far over what internal/ical reads at once.
func split(raw []byte) ([]feedEvent, error) {
	type group struct {
		body  []byte
		mark  []byte // body without what changes each time the feed is made
		zones []string
		// master is the mark of the event itself, "" while only changed days were seen.
		master  string
		changed bool // of one: it is a changed day
	}
	var (
		groups  = map[string]*group{}
		order   []string
		zones   = map[string][]byte{}
		stack   []string
		one     group // the block at the top level of the calendar
		id      string
		whole   bool // the last calendar was ended
		started bool
	)
	err := lines(raw, func(l line) error {
		switch name := l.name(); name {
		case "BEGIN":
			block := l.block()
			if len(stack) == 0 {
				if block != "VCALENDAR" {
					return ErrNotACalendar
				}
				started, whole = true, false
			}
			if len(stack) >= ical.MaxDepth {
				return ErrNotACalendar
			}
			if stack = append(stack, block); len(stack) == 2 {
				one, id = group{}, ""
			}
			if len(stack) == 1 {
				return nil
			}
		case "END":
			if len(stack) == 0 || stack[len(stack)-1] != l.block() {
				return ErrNotACalendar
			}
			if stack = stack[:len(stack)-1]; len(stack) == 0 {
				whole = true
				return nil
			}
			if len(stack) > 1 {
				break
			}
			one.body = append(one.body, l.raw...)
			switch l.block() {
			case "VTIMEZONE":
				// Mailroom's own rules come first, so those of a zone it knows need no space.
				if _, twice := zones[id]; !twice && !ical.KnownZone(id) && len(zones) < maxZones && len(one.body) <= maxZoneBytes {
					zones[id] = one.body
				}
			case "VEVENT":
				key := "uid:" + id
				if id == "" {
					key = "text:" + string(one.mark)
				}
				if !one.changed {
					// Badly made feeds give two events one UID. Both are there.
					m := hash(one.mark)
					if g := groups[hash([]byte(key))]; g != nil && g.master != "" {
						if g.master == m {
							return nil
						}
						if key += "\x00" + m; groups[hash([]byte(key))] != nil {
							return nil
						}
					}
					one.master = m
				}
				key = hash([]byte(key))
				g := groups[key]
				if g == nil {
					if len(groups) >= carddav.MaxEvents {
						return ErrTooManyEvents
					}
					g = &group{}
					groups[key], order = g, append(order, key)
				}
				if one.master != "" {
					g.master = one.master
				}
				g.body, g.mark = append(g.body, one.body...), append(g.mark, one.mark...)
				for _, z := range one.zones {
					if len(g.zones) < maxEventZones && !slices.Contains(g.zones, z) {
						g.zones = append(g.zones, z)
					}
				}
			}
			return nil
		default:
			if len(stack) == 0 {
				if len(bytes.TrimSpace(l.raw)) == 0 {
					return nil
				}
				return ErrNotACalendar // a web page, for one
			}
			if len(l.raw) > longLine {
				return nil
			}
			if len(stack) == 2 && (name == "UID" || name == "TZID") {
				_, v, _ := bytes.Cut(l.raw, []byte(":"))
				id = string(bytes.TrimSpace(unfolded(v)))
			}
			one.changed = one.changed || len(stack) == 2 && name == "RECURRENCE-ID"
			if z := zoneOf(l.raw); z != "" && len(stack) == 2 && len(one.zones) < maxEventZones && !slices.Contains(one.zones, z) {
				one.zones = append(one.zones, z)
			}
			if name != "DTSTAMP" && len(stack) > 1 {
				one.mark = append(one.mark, l.raw...)
			}
		}
		if len(stack) > 1 {
			one.body = append(one.body, l.raw...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !started || !whole {
		return nil, ErrNotACalendar
	}
	zoneMarks := map[string]string{}
	for z, raw := range zones {
		zoneMarks[z] = hash(raw)
	}
	out := make([]feedEvent, 0, len(order))
	for _, key := range order {
		g := groups[key]
		e := feedEvent{Key: key, body: g.body}
		for _, z := range g.zones {
			if raw := zones[z]; raw != nil {
				e.zones, g.mark = append(e.zones, raw), append(g.mark, zoneMarks[z]...)
			}
		}
		e.Mark = hash(g.mark)
		out = append(out, e)
	}
	return out, nil
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func unfolded(b []byte) []byte {
	if !bytes.ContainsRune(b, '\n') {
		return b
	}
	for _, fold := range []string{"\r\n ", "\r\n\t", "\n ", "\n\t"} {
		b = bytes.ReplaceAll(b, []byte(fold), nil)
	}
	return b
}

// zoneOf is the TZID parameter of a line.
func zoneOf(raw []byte) string {
	head, _, ok := bytes.Cut(raw, []byte(":"))
	if q := bytes.IndexByte(raw, '"'); q >= 0 && q < len(head) {
		if head, ok = raw, true; len(head) > 1000 {
			head = head[:1000]
		}
	}
	if !ok {
		return ""
	}
	head = unfolded(head)
	// Compared in place: an upper-case copy can have another length.
	const param = ";TZID="
	i := 0
	for ; i+len(param) <= len(head); i++ {
		if head[i] == ';' && bytes.EqualFold(head[i:i+len(param)], []byte(param)) {
			break
		}
	}
	if i+len(param) > len(head) {
		return ""
	}
	v := head[i+len(param):]
	if len(v) > 0 && v[0] == '"' {
		v, _, _ = bytes.Cut(v[1:], []byte(`"`))
	} else if end := bytes.IndexAny(v, ";:"); end >= 0 {
		v = v[:end]
	}
	return string(bytes.TrimSpace(v))
}

// feedName is what a feed calls itself (RFC 7986 section 5.1, and what came before it).
func feedName(raw []byte) (name string) {
	done := errors.New("done")
	_ = lines(raw, func(l line) error {
		switch n := l.name(); {
		case n == "BEGIN" && l.block() != "VCALENDAR":
			return done // the calendar's own lines come first
		case (n == "NAME" || n == "X-WR-CALNAME") && len(l.raw) <= longLine:
			_, v, _ := bytes.Cut(l.raw, []byte(":"))
			name = ical.Text(&ical.Property{Value: string(bytes.TrimSpace(unfolded(v)))}, 200)
			return done
		}
		return nil
	})
	return name
}
