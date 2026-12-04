// SPDX-License-Identifier: AGPL-3.0-only

package serverfilter

import (
	"fmt"
	"strings"

	"mailroom/internal/sieve"
)

// Rule is a filter ready to render: Folder is the server's CURRENT name for the
// filter's move target ("" when it has none).
type Rule struct {
	Filter Filter
	Folder string
}

// Needs is the set of Sieve extensions a rendered block uses.
type Needs struct {
	Fileinto   bool
	Imap4flags bool
}

// RuleNeeds reports the extensions one enabled rule uses.
func (r Rule) needs() Needs {
	var n Needs
	for _, a := range r.Filter.Actions {
		switch a.Kind {
		case ActionMove:
			n.Fileinto = true
		case ActionMarkRead, ActionFlag:
			n.Imap4flags = true
		}
	}
	return n
}

// Render writes the filters' block, in order, and the extensions it needs.
// Disabled filters are skipped. A rule is rendered only if it validates and its
// folder (when it moves) is a usable name; anything else is an error, never a
// silently altered script.
func Render(rules []Rule, nl string) (string, Needs, error) {
	var (
		b    strings.Builder
		need Needs
		n    int
	)
	for _, r := range rules {
		f := r.Filter
		if !f.Enabled {
			continue
		}
		if err := Validate(f); err != nil {
			return "", Needs{}, err
		}
		var folder string
		for _, a := range f.Actions {
			if a.Kind == ActionMove {
				if err := CheckFolder(r.Folder); err != nil {
					return "", Needs{}, err
				}
				folder = r.Folder
			}
		}
		rn := r.needs()
		need.Fileinto = need.Fileinto || rn.Fileinto
		need.Imap4flags = need.Imap4flags || rn.Imap4flags
		n++

		_, _ = fmt.Fprintf(&b, "# Filter %d%s", n, nl)
		join := "allof"
		if f.Match == MatchAny {
			join = "anyof"
		}
		b.WriteString("if " + join + " (" + nl)
		for i, c := range f.Conditions {
			b.WriteString("    " + renderCondition(c))
			if i < len(f.Conditions)-1 {
				b.WriteString(",")
			}
			b.WriteString(nl)
		}
		b.WriteString(") {" + nl)
		// Flags first: an addflag changes what a LATER fileinto or the
		// implicit keep stores (RFC 5232), so the order the user listed the
		// actions in cannot be the order they run in.
		for _, k := range []ActionKind{ActionMarkRead, ActionFlag} {
			for _, a := range f.Actions {
				if a.Kind != k {
					continue
				}
				flag := `\Seen`
				if k == ActionFlag {
					flag = `\Flagged`
				}
				b.WriteString("    addflag " + sieve.Quote(flag) + ";" + nl)
			}
		}
		if folder != "" {
			b.WriteString("    fileinto " + sieve.Quote(folder) + ";" + nl)
		}
		for _, a := range f.Actions {
			if a.Kind == ActionStop {
				b.WriteString("    stop;" + nl)
			}
		}
		b.WriteString("}" + nl)
	}
	return b.String(), need, nil
}

// Count is how many of the rules Render would write.
func Count(rules []Rule) int {
	n := 0
	for _, r := range rules {
		if r.Filter.Enabled {
			n++
		}
	}
	return n
}

func renderCondition(c Condition) string {
	switch c.Field {
	case FieldFrom:
		return addressTest(`"from"`, c)
	case FieldToCc:
		return addressTest(`["to", "cc"]`, c)
	case FieldSubject:
		return headerTest(`"subject"`, c)
	case FieldListID:
		return headerTest(`"list-id"`, c)
	default:
		return headerTest(sieve.Quote(c.Header), c)
	}
}

// addressTest compares the address itself, not the display name.
func addressTest(hdr string, c Condition) string { return "address " + comparison(hdr, c) }

func headerTest(hdr string, c Condition) string { return "header " + comparison(hdr, c) }

func comparison(hdr string, c Condition) string {
	switch c.Op {
	case OpIs:
		return ":is " + hdr + " " + sieve.Quote(c.Value)
	case OpEndsWith:
		return ":matches " + hdr + " " + sieve.QuoteSuffixPattern(c.Value)
	default:
		return ":contains " + hdr + " " + sieve.Quote(c.Value)
	}
}
