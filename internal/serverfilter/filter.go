// SPDX-License-Identifier: AGPL-3.0-only

package serverfilter

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
)

// Bounds. The UI states them; the server enforces them.
const (
	MaxFilters    = 100 // per account
	MaxConditions = 10  // per filter
	MaxValueLen   = 500 // characters of one condition value
	MaxHeaderLen  = 100 // characters of a named header
	MaxNameLen    = 100 // characters of a filter's name
	MaxFolderLen  = 255 // characters of a folder's server name
)

// Field is what a condition looks at.
type Field string

const (
	FieldFrom    Field = "from"
	FieldToCc    Field = "to_cc"
	FieldSubject Field = "subject"
	FieldListID  Field = "list_id"
	FieldHeader  Field = "header" // a header named in Condition.Header
)

// Op is how a condition compares.
type Op string

const (
	OpContains Op = "contains"
	OpIs       Op = "is"
	OpEndsWith Op = "ends_with"
)

// Match says whether all or any of the conditions must hold.
type Match string

const (
	MatchAll Match = "all"
	MatchAny Match = "any"
)

// ActionKind is what a matching filter does. The set is closed: there is no
// discard, reject or redirect (ADR-057 §3).
type ActionKind string

const (
	ActionMove     ActionKind = "move"      // fileinto an existing folder
	ActionMarkRead ActionKind = "mark_read" // addflag \Seen
	ActionFlag     ActionKind = "flag"      // addflag \Flagged
	ActionStop     ActionKind = "stop"      // no later filter runs
)

// Condition is one test.
type Condition struct {
	Field Field
	// Header is the header's name when Field is FieldHeader; empty otherwise.
	Header string
	Op     Op
	Value  string
}

// Action is one thing a matching filter does.
type Action struct {
	Kind ActionKind
	// MailboxID is the Mailroom mailbox for ActionMove (the zero ULID for the
	// other kinds). Folders are named by id and resolved to the server's name
	// when the script is rendered.
	MailboxID ulid.ULID
	// FolderName is the server's name for that folder as of the last save.
	// Storage only: the renderer is handed the CURRENT name in Rule.Folder.
	FolderName string
}

// Filter is one rule of the list. The list's order is its evaluation order.
type Filter struct {
	ID         ulid.ULID
	Name       string
	Enabled    bool
	Match      Match
	Conditions []Condition
	Actions    []Action
}

// ErrInvalid wraps a filter that cannot be saved.
var ErrInvalid = errors.New("invalid server filter")

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// refused are the actions Mailroom does not offer, named so that the sentence
// the user reads says why rather than "unknown".
var refused = map[string]bool{"discard": true, "reject": true, "ereject": true, "redirect": true}

// Validate checks one filter. It does not look at the mailbox: that the folder
// exists is the caller's to check.
func Validate(f Filter) error {
	if utf8.RuneCountInString(f.Name) > MaxNameLen || hasControl(f.Name) || !utf8.ValidString(f.Name) {
		return bad("a filter's name is at most %d characters on one line", MaxNameLen)
	}
	switch f.Match {
	case MatchAll, MatchAny:
	default:
		return bad("match must be %q or %q", MatchAll, MatchAny)
	}
	if n := len(f.Conditions); n < 1 || n > MaxConditions {
		return bad("a filter needs 1 to %d conditions, not %d", MaxConditions, n)
	}
	for i, c := range f.Conditions {
		if err := validateCondition(c); err != nil {
			return bad("condition %d: %s", i+1, strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": "))
		}
	}
	if len(f.Actions) < 1 {
		return bad("a filter needs at least one action")
	}
	seen := map[ActionKind]bool{}
	for _, a := range f.Actions {
		switch a.Kind {
		case ActionMove:
			if a.MailboxID == (ulid.ULID{}) {
				return bad("move to a folder needs a folder")
			}
		case ActionMarkRead, ActionFlag, ActionStop:
			if a.MailboxID != (ulid.ULID{}) {
				return bad("only a move names a folder")
			}
		default:
			if refused[strings.ToLower(string(a.Kind))] {
				return bad("%q is not offered: filters never discard, reject or redirect mail (move it to a folder instead)", a.Kind)
			}
			return bad("unknown action %q", a.Kind)
		}
		if seen[a.Kind] {
			return bad("the action %q appears twice", a.Kind)
		}
		seen[a.Kind] = true
	}
	return nil
}

// ValidateList checks the whole list's size and each filter.
func ValidateList(fs []Filter) error {
	if len(fs) > MaxFilters {
		return bad("at most %d filters per account, not %d", MaxFilters, len(fs))
	}
	for i, f := range fs {
		if err := Validate(f); err != nil {
			return fmt.Errorf("filter %d: %w", i+1, err)
		}
	}
	return nil
}

func validateCondition(c Condition) error {
	switch c.Field {
	case FieldFrom, FieldToCc, FieldSubject, FieldListID:
		if c.Header != "" {
			return bad("only a named header takes a header name")
		}
	case FieldHeader:
		if err := CheckHeaderName(c.Header); err != nil {
			return err
		}
	default:
		return bad("unknown field %q", c.Field)
	}
	switch c.Op {
	case OpContains, OpIs, OpEndsWith:
	default:
		return bad("unknown comparison %q", c.Op)
	}
	if c.Value == "" {
		return bad("the value is empty")
	}
	if !utf8.ValidString(c.Value) || hasControl(c.Value) {
		return bad("the value must be text on one line")
	}
	if utf8.RuneCountInString(c.Value) > MaxValueLen {
		return bad("the value is longer than %d characters", MaxValueLen)
	}
	return nil
}

// CheckHeaderName accepts an RFC 5322 field-name: printable US-ASCII except
// the colon, 1 to MaxHeaderLen characters.
func CheckHeaderName(n string) error {
	if n == "" || len(n) > MaxHeaderLen {
		return bad("a header name is 1 to %d characters", MaxHeaderLen)
	}
	for i := 0; i < len(n); i++ {
		if n[i] < 33 || n[i] > 126 || n[i] == ':' {
			return bad("a header name uses letters, digits and punctuation other than a colon, no spaces")
		}
	}
	return nil
}

// CheckFolder accepts a server folder name that can sit in a quoted string.
func CheckFolder(n string) error {
	if n == "" || utf8.RuneCountInString(n) > MaxFolderLen || !utf8.ValidString(n) || hasControl(n) {
		return bad("the folder's name cannot be used in a server filter")
	}
	return nil
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
