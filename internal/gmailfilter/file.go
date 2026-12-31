// SPDX-License-Identifier: AGPL-3.0-only

// Package gmailfilter turns the file that Gmail exports its filters to into Mailroom
// rules (#641, ADR-087). It is pure: the caller gives it the file, the rules and the
// labels there are, and stores what Plan says.
//
// A filter becomes a rule only when Mailroom can test everything the filter tests. A
// condition left out would make the rule act on more mail than the filter did. An
// action left out only makes it do less, so that is said and the rest is taken over.
package gmailfilter

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

const (
	// MaxBytes and MaxFilters are far above what Gmail lets an account have.
	MaxBytes   = 5 << 20
	MaxFilters = 2000
	// maxDepth is how deep the elements of the file can be. Gmail's go to 3.
	maxDepth = 32
	// maxProperties is for one filter. Gmail knows about 20.
	maxProperties = 100
)

var (
	ErrNotFilters = errors.New("gmailfilter: not a file of Gmail filters")
	ErrTooMany    = errors.New("gmailfilter: too many filters")
)

// filter is one entry of the file: its properties by name.
type filter map[string]string

// read returns the filters of a file. A file that is cut short is refused whole: which
// filters are missing can't be said.
func read(raw []byte) ([]filter, error) {
	var (
		out   []filter
		cur   filter
		depth int
	)
	// The decoder opens nothing the file names, and knows no entities but XML's own.
	d := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, ErrNotFilters
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case depth > maxDepth, depth == 1 && (el.Name.Local != "feed" || out != nil):
				return nil, ErrNotFilters
			case depth == 1:
				out = []filter{}
			case depth == 2 && el.Name.Local == "entry":
				if len(out) == MaxFilters {
					return nil, ErrTooMany
				}
				cur = filter{}
			case depth == 3 && cur != nil && el.Name.Local == "property":
				name, value := "", ""
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "name":
						name = a.Value
					case "value":
						value = strings.TrimSpace(a.Value)
					}
				}
				if value == "" || value == "false" {
					continue // as if it weren't there
				}
				// Two of one name are not known to happen. Both must count.
				if had, twice := cur[name]; twice && had != value {
					name += " (again)"
				}
				if cur[name] = value; len(cur) > maxProperties {
					return nil, ErrNotFilters
				}
			}
		case xml.EndElement:
			if depth == 2 && cur != nil {
				out, cur = append(out, cur), nil
			}
			depth--
		}
	}
	if out == nil {
		return nil, ErrNotFilters
	}
	return out, nil
}
