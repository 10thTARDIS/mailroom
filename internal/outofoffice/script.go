// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve"
)

// ScriptName is the one script Mailroom installs, activates and deletes: it
// holds the out-of-office reply and the server filters together (ADR-057).
// Every other script on the server is somebody else's and is never written,
// activated, deleted or even read by this package.
const ScriptName = "mailroom"

// LegacyScriptName is where the reply lived before filters (ADR-034): Mailroom
// moves it into ScriptName on the first write after upgrade and deletes it only
// if it still holds exactly what Mailroom stored there (ADR-057 §1).
const LegacyScriptName = "mailroom-vacation"

// MaxContacts bounds the contacts-only sender list. The UI states it, and the
// script states how many were included (a bounded result reports its bound).
const MaxContacts = 2000

// MinReplyDays and MaxReplyDays bound :days. RFC 5230 makes 1 the minimum;
// 30 is Mailroom's ceiling, well inside every server's own.
const (
	MinReplyDays = 1
	MaxReplyDays = 30
)

// ScriptSettings is everything that goes into the script.
type ScriptSettings struct {
	// From and To bound the window as UTC instants; nil is open-ended.
	From, To *time.Time
	Subject  string
	Body     string
	Days     int
	// FromAddress is the reply's From (:from).
	FromAddress string
	// Addresses are the account's own addresses (:addresses): mail that names
	// none of them in To or Cc gets no reply.
	Addresses []string
	// ContactsOnly limits replies to senders in Contacts, most recent first.
	ContactsOnly bool
	Contacts     []string
}

// Built is a generated script and what went into it.
type Built struct {
	Script string
	SHA256 [32]byte
	// ContactsIncluded / ContactsTotal: how many of the candidate contacts the
	// script names (only meaningful with ContactsOnly). Included < Total when
	// MaxContacts or the server's size limit cut the list.
	ContactsIncluded int
	ContactsTotal    int
	// Extensions are the Sieve extensions the script requires, in the order
	// it names them. The server must offer every one (CheckExtensions).
	Extensions []string
	// FiltersRendered is how many filters the script holds.
	FiltersRendered int
}

// ScriptInput is everything the one script is rendered from: the reply (nil:
// none) and the filters, in order. Rendering is a pure function of this value.
type ScriptInput struct {
	Reply   *ScriptSettings
	Filters []serverfilter.Rule
}

// ErrTooLarge is returned when even the smallest form of the script exceeds
// the server's limit.
var ErrTooLarge = errors.New("the reply is too large for the mail server's script limit")

// ErrFiltersTooLarge is returned when the filters alone exceed the server's
// limit. Filters are never dropped to make a script fit (ADR-057 §6): the save
// is refused and the sizes are stated.
var ErrFiltersTooLarge = errors.New("the filters are too large for the mail server's script limit")

// ErrNoContacts is returned for contacts-only with no contact to reply to.
var ErrNoContacts = errors.New("replying only to contacts is on, but there is nobody you have written to yet")

// ErrInvalid wraps a setting that cannot be put in a script.
var ErrInvalid = errors.New("invalid out-of-office setting")

// Build generates a script holding only the reply (see BuildScript).
func Build(s ScriptSettings, maxSize int) (Built, error) {
	return BuildScript(ScriptInput{Reply: &s}, maxSize)
}

// BuildScript generates the one script: the reply block FIRST, then the
// filters in order. maxSize is the server's limit in bytes (0: none stated).
// With a contacts-only reply the contacts list is cut, most recent kept, until
// the script fits; the cut is reported in Built, never hidden. If the filters
// alone exceed the limit it is ErrFiltersTooLarge: filters are never cut.
func BuildScript(in ScriptInput, maxSize int) (Built, error) {
	s := ScriptSettings{}
	if in.Reply != nil {
		s = *in.Reply
		if err := checkReply(s); err != nil {
			return Built{}, err
		}
	}
	if in.Reply == nil && serverfilter.Count(in.Filters) == 0 {
		return Built{}, fmt.Errorf("%w: there is nothing to put in a script", ErrInvalid)
	}
	var contacts []string
	if in.Reply != nil && s.ContactsOnly {
		for _, c := range s.Contacts {
			if checkAddress(c) == nil {
				contacts = append(contacts, c)
			}
		}
		if len(contacts) == 0 {
			return Built{}, ErrNoContacts
		}
	}
	total := len(contacts)
	if len(contacts) > MaxContacts {
		contacts = contacts[:MaxContacts]
	}
	limit := maxSize
	var renderErr error
	fits := func(n int) (string, bool) {
		sc, _, _, err := render(in, contacts[:n])
		if err != nil {
			renderErr = err
			return "", false
		}
		return sc, limit <= 0 || len(sc) <= limit
	}
	// filtersTooBig is the refusal when the filters ALONE exceed the limit:
	// shrinking the reply's contacts cannot help, and the filters are never cut.
	filtersTooBig := func() error {
		if limit <= 0 || serverfilter.Count(in.Filters) == 0 {
			return nil
		}
		alone, _, _, err := render(ScriptInput{Filters: in.Filters}, nil)
		if err == nil && len(alone) > limit {
			return fmt.Errorf("%w: the filters alone come to %d bytes and the server allows %d; remove or shorten some filters",
				ErrFiltersTooLarge, len(alone), limit)
		}
		return nil
	}
	n := len(contacts)
	script, ok := fits(n)
	if renderErr != nil {
		return Built{}, renderErr
	}
	if !ok {
		if err := filtersTooBig(); err != nil {
			return Built{}, err
		}
		if in.Reply == nil || !s.ContactsOnly {
			return Built{}, fmt.Errorf("%w: the script would be %d bytes and the server allows %d; shorten the message or the filters",
				ErrTooLarge, len(script), limit)
		}
		// The largest prefix (most recent contacts) that fits.
		lo, hi := 0, n
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if _, ok := fits(mid); ok {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if lo == 0 {
			sc, _ := fits(1)
			return Built{}, fmt.Errorf("%w: even one contact makes the script %d bytes and the server allows %d; shorten the message or the filters",
				ErrTooLarge, len(sc), limit)
		}
		n = lo
		script, _ = fits(n)
	}
	_, exts, nf, _ := render(in, contacts[:n])
	return Built{
		Script:           script,
		SHA256:           sha256.Sum256([]byte(script)),
		ContactsIncluded: n,
		ContactsTotal:    total,
		Extensions:       exts,
		FiltersRendered:  nf,
	}, nil
}

// checkReply is the reply's own validation.
func checkReply(s ScriptSettings) error {
	if s.Days < MinReplyDays || s.Days > MaxReplyDays {
		return fmt.Errorf("%w: reply interval must be %d to %d days", ErrInvalid, MinReplyDays, MaxReplyDays)
	}
	if s.From != nil && s.To != nil && !s.From.Before(*s.To) {
		return fmt.Errorf("%w: the end must be after the start", ErrInvalid)
	}
	if strings.TrimSpace(s.Body) == "" {
		return fmt.Errorf("%w: the message is empty", ErrInvalid)
	}
	if err := checkAddress(s.FromAddress); err != nil {
		return err
	}
	if len(s.Addresses) == 0 {
		return fmt.Errorf("%w: the account has no address to reply from", ErrInvalid)
	}
	for _, a := range s.Addresses {
		if err := checkAddress(a); err != nil {
			return err
		}
	}
	return nil
}

// CheckExtensions refuses a script whose extensions the server does not offer,
// with a sentence the user can act on.
func CheckExtensions(exts []string, caps sieve.Capabilities) error {
	var missing []string
	for _, e := range exts {
		if !caps.HasSieve(e) {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("%w: the mail server does not support the Sieve extension %s that this needs, so nothing was saved",
		ErrUnsupportedExtension, strings.Join(missing, ", "))
}

// ErrUnsupportedExtension is returned when the server lacks a Sieve extension
// the script needs.
var ErrUnsupportedExtension = errors.New("the mail server lacks a Sieve extension")

// render writes the script: header, require, the reply block FIRST (it never
// ends in stop, so no filter after it can silence it), then the filters. Every
// user-supplied value is either quoted with sieve.Quote (single-line values)
// or carried in a dot-stuffed text: block. It returns the script, the
// extensions it requires and how many filters it holds.
func render(in ScriptInput, contacts []string) (string, []string, int, error) {
	var b strings.Builder
	nl := "\r\n"
	var s ScriptSettings
	if in.Reply != nil {
		s = *in.Reply
	}
	filters, need, err := serverfilter.Render(in.Filters, nl)
	if err != nil {
		return "", nil, 0, err
	}
	what := "out-of-office reply and filters"
	switch {
	case in.Reply == nil:
		what = "filters"
	case filters == "":
		what = "out-of-office reply"
	}
	b.WriteString("# Managed by Mailroom: " + what + "." + nl)
	b.WriteString("# Mailroom replaces or deletes this script. Change it in Mailroom," + nl)
	b.WriteString("# under Settings; edits made here are overwritten." + nl)
	var ext []string
	if in.Reply != nil {
		ext = append(ext, "vacation")
		if s.From != nil || s.To != nil {
			ext = append(ext, "date", "relational")
		}
	}
	if need.Fileinto {
		ext = append(ext, "fileinto")
	}
	if need.Imap4flags {
		ext = append(ext, "imap4flags")
	}
	req := make([]string, len(ext))
	for i, e := range ext {
		req[i] = `"` + e + `"`
	}
	b.WriteString("require [" + strings.Join(req, ", ") + "];" + nl + nl)
	if in.Reply != nil {
		renderReply(&b, s, contacts, nl)
	}
	if filters != "" {
		if in.Reply != nil {
			b.WriteString(nl)
		}
		b.WriteString(filters)
	}
	return b.String(), ext, serverfilter.Count(in.Filters), nil
}

func renderReply(b *strings.Builder, s ScriptSettings, contacts []string, nl string) {
	b.WriteString("# Out-of-office reply." + nl)
	var tests []string
	if s.From != nil {
		tests = append(tests, `currentdate :zone "+0000" :value "ge" "iso8601" `+sieveQuote(isoUTC(*s.From)))
	}
	if s.To != nil {
		tests = append(tests, `currentdate :zone "+0000" :value "lt" "iso8601" `+sieveQuote(isoUTC(*s.To)))
	}
	// Mail the provider's spam filter has marked. Which header a provider uses
	// varies; these are the common ones (rspamd's X-Spam, SpamAssassin's
	// X-Spam-Flag and X-Spam-Status). Mail a provider files to Junk WITHOUT a
	// header cannot be told apart here — see docs/adr/ADR-034.
	tests = append(tests,
		`not header :is ["X-Spam", "X-Spam-Flag"] "yes"`,
		`not header :matches "X-Spam-Status" "yes*"`)
	if len(contacts) > 0 {
		tests = append(tests, `address :is "from" `+sieveList(contacts))
	}
	b.WriteString("if allof (" + nl)
	for i, t := range tests {
		b.WriteString("    " + t)
		if i < len(tests)-1 {
			b.WriteString(",")
		}
		b.WriteString(nl)
	}
	b.WriteString(") {" + nl)
	_, _ = fmt.Fprintf(b, "    vacation :days %d", s.Days)
	if subj := oneLine(s.Subject); subj != "" {
		b.WriteString(" :subject " + sieveQuote(subj))
	}
	b.WriteString(" :from " + sieveQuote(s.FromAddress))
	b.WriteString(" :addresses " + sieveList(s.Addresses))
	b.WriteString(" text:" + nl)
	for _, ln := range bodyLines(s.Body) {
		if strings.HasPrefix(ln, ".") {
			ln = "." + ln // dot-stuffing (RFC 5228 §2.4.2)
		}
		b.WriteString(ln + nl)
	}
	b.WriteString("." + nl + ";" + nl + "}" + nl)
}

func isoUTC(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// sieveQuote renders a quoted string: backslash and double quote escaped.
// Callers pass single-line values only.
func sieveQuote(v string) string { return sieve.Quote(v) }

func sieveList(vs []string) string { return sieve.QuoteList(vs) }

// oneLine drops line breaks and other control characters from a header value.
func oneLine(v string) string {
	v = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v)
	return strings.TrimSpace(v)
}

// bodyLines splits the message into lines, dropping control characters other
// than tab and trailing whitespace at the end of the message.
func bodyLines(v string) []string {
	v = strings.ReplaceAll(v, "\r\n", "\n")
	v = strings.ReplaceAll(v, "\r", "\n")
	v = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v)
	return strings.Split(strings.TrimRight(v, " \t\n"), "\n")
}

// checkAddress accepts a plain address that can sit in a quoted string.
func checkAddress(a string) error {
	at := strings.LastIndexByte(a, '@')
	if a == "" || at <= 0 || at == len(a)-1 || strings.ContainsAny(a, "\"\\<>,; \t\r\n") {
		return fmt.Errorf("%w: %q is not a plain email address", ErrInvalid, a)
	}
	for _, r := range a {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: an address holds a control character", ErrInvalid)
		}
	}
	return nil
}
