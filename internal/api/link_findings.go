// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/oklog/ulid/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/idna"
)

// LINK ANALYSIS AT RENDER (#318, ADR-063, docs/hostile-content.md section 2.12).
//
// Every http(s) link in a message's text/html and text/plain body parts can
// carry FINDINGS (named signals about the link). Findings are computed at
// Email/get time from the message's own bytes and the user's known-domain set,
// never stored, and nothing is fetched or resolved to compute one (ADR-063
// section 8: no DNS, no HTTP, no reputation service).
//
// Each signal has a STRENGTH: annotate (data only) or warn (the link is
// rewritten, on request, to the /go/<emailId>/<partId>/<n> index route that
// shows a warning page, ADR-063 section 2). EVERY SIGNAL STARTS AS ANNOTATE;
// a signal becomes warn only through the operator setting
// (config.EnvLinkWarnSignals) after the per-signal review ADR-063 section 4
// requires. Until then Email/get with guardLinks is byte-identical to Email/get
// without it.
//
// ⚠ THE DETECTION ITSELF IS BEHIND LinkChecker. TODO(#317): internal/linkcheck
// (written in parallel for the read-only link report) is the reusable
// implementation. When it merges, replace the in-test implementation
// (link_findings_test.go, testLinkChecker) with an adapter over it and wire it
// in cmd/mailroom with WithLinkChecker; no other change is needed here. There
// must stay ONE implementation of the signals, so this package deliberately
// ships none: with no checker configured every link has an empty findings list.

// Signal names one thing that can be true of a link (ADR-063 section 3).
type Signal string

const (
	SignalUserinfo       Signal = "userinfo"
	SignalLookalikeKnown Signal = "lookalikeKnown"
	SignalTextMismatch   Signal = "textMismatch"
	SignalConfusableHost Signal = "confusableHost"
	SignalPunycode       Signal = "punycode"
	SignalIPLiteral      Signal = "ipLiteral"
	SignalInsecure       Signal = "insecure"
)

// AllLinkSignals is the ADR-063 signal set, in the order the ADR lists them.
var AllLinkSignals = []Signal{
	SignalUserinfo, SignalLookalikeKnown, SignalTextMismatch,
	SignalConfusableHost, SignalPunycode, SignalIPLiteral, SignalInsecure,
}

const (
	strengthWarn     = "warn"
	strengthAnnotate = "annotate"
)

// KnownDomains is the user's known-domain set as the lookalikeKnown signal
// needs it. *senderwarn.Index implements it, so the sender warning and the link
// signal share one definition of "known" (ADR-063 Consequences).
type KnownDomains interface {
	// Lookalike returns the known domain that domain visually collides with,
	// when it is not that domain.
	Lookalike(domain string) (known string, ok bool)
}

// LinkRef is one link as the checker sees it.
type LinkRef struct {
	// Href is the real destination: an absolute http or https URL.
	Href string
	// Text is the anchor's visible text, trimmed; empty for a plain-text URL.
	Text string
}

// LinkChecker decides which signals fire for one link. It MUST NOT fetch or
// resolve anything. Only http and https links are passed to it.
type LinkChecker interface {
	Check(l LinkRef, known KnownDomains) []Signal
}

// ParseLinkWarnSignals parses MAILROOM_LINK_WARN_SIGNALS: a comma-separated
// list of signal names whose links warn. Empty is no signal (everything
// annotates). An unknown name is an error rather than a silent drop: a
// misspelt promotion would leave the operator believing a protection was on.
func ParseLinkWarnSignals(raw string) (map[Signal]bool, error) {
	out := map[Signal]bool{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		ok := false
		for _, s := range AllLinkSignals {
			if strings.EqualFold(p, string(s)) {
				out[s], ok = true, true
			}
		}
		if !ok {
			names := make([]string, len(AllLinkSignals))
			for i, s := range AllLinkSignals {
				names[i] = string(s)
			}
			return nil, fmt.Errorf("unknown link signal %q (want some of %s)", p, strings.Join(names, ", "))
		}
	}
	return out, nil
}

// WithLinkChecker installs the link-signal detector (see the TODO above).
func WithLinkChecker(c LinkChecker) Option {
	return func(a *API) { a.linkChecker = c }
}

// WithLinkWarnSignals sets which signals are WARN. The default, none, is the
// ADR-063 launch posture: every signal annotates.
func WithLinkWarnSignals(s map[Signal]bool) Option {
	return func(a *API) { a.linkWarn = s }
}

// linkRun is the per-message state link analysis needs; it is built by
// loadBodies from server configuration and never decoded from a request.
type linkRun struct {
	checker LinkChecker
	warn    map[Signal]bool
	known   KnownDomains
	emailID string
	// guard rewrites WARN anchors to the index route in bodyValues.
	guard bool
	// findings asks buildEmailBody for the linkFindings property.
	findings bool
}

// linkFinding is one signal on one link.
type linkFinding struct {
	Signal   string `json:"signal"`
	Strength string `json:"strength"`
}

// linkEntry is one http(s) link of one body part.
type linkEntry struct {
	PartID   string        `json:"partId"`
	Type     string        `json:"type"`
	Index    int           `json:"index"`
	Href     string        `json:"href"`
	Host     string        `json:"host"`
	Findings []linkFinding `json:"findings"`
}

func (e linkEntry) warns() bool {
	for _, f := range e.Findings {
		if f.Strength == strengthWarn {
			return true
		}
	}
	return false
}

// entryFor runs the checker on one link.
func (r *linkRun) entryFor(partID, typ string, idx int, ref LinkRef, u *url.URL) linkEntry {
	e := linkEntry{PartID: partID, Type: typ, Index: idx, Href: ref.Href, Host: displayHost(u), Findings: []linkFinding{}}
	if r.checker == nil {
		return e
	}
	seen := map[Signal]bool{}
	for _, s := range r.checker.Check(ref, r.known) {
		if seen[s] {
			continue
		}
		seen[s] = true
		st := strengthAnnotate
		if r.warn[s] {
			st = strengthWarn
		}
		e.Findings = append(e.Findings, linkFinding{Signal: string(s), Strength: st})
	}
	return e
}

// displayHost is the host as a reader would see it, xn-- labels decoded.
func displayHost(u *url.URL) string {
	h := u.Hostname()
	if d, err := idna.ToUnicode(h); err == nil {
		return d
	}
	return h
}

// webURL parses a link the way the sanitiser judged it (normalizeURL) and
// returns it only when it is an absolute http or https URL.
func webURL(raw string) (*url.URL, bool) {
	s := normalizeURL(raw)
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil, false
	}
	if sc := strings.ToLower(u.Scheme); sc != "http" && sc != "https" {
		return nil, false
	}
	return u, true
}

// scannedAnchor is one http(s) anchor found in sanitised HTML.
type scannedAnchor struct {
	tok  int // index of its start tag in the token list
	href string
	text string
	u    *url.URL
}

// scanHTML tokenises the SANITISED HTML of one part and returns every token's
// raw bytes (so the document can be reassembled byte for byte) and the http(s)
// anchors in document order. The anchors' position in the result IS the route's
// n, so the findings and the rewrite both come through here and nowhere else.
//
// It reads the sanitiser's output, never the sender's bytes, so what it indexes
// is exactly what the client renders. It tokenises rather than re-parsing and
// re-serialising, because a parse/render round trip is not the sanitiser's own
// serialisation (it reorders attributes and rewrites raw-text elements) and the
// ADR promises that only the flagged hrefs change.
func scanHTML(sanitized string) (raw []string, anchors []scannedAnchor) {
	z := html.NewTokenizer(strings.NewReader(sanitized))
	open := -1 // index into anchors of the anchor whose text is being read
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return raw, anchors
		}
		raw = append(raw, string(z.Raw()))
		switch tt {
		case html.StartTagToken:
			tok := z.Token()
			if tok.Data != "a" {
				continue
			}
			open = -1
			for _, at := range tok.Attr {
				if at.Key != "href" {
					continue
				}
				if u, ok := webURL(at.Val); ok {
					anchors = append(anchors, scannedAnchor{tok: len(raw) - 1, href: strings.TrimSpace(at.Val), u: u})
					open = len(anchors) - 1
				}
				break
			}
		case html.TextToken:
			if open >= 0 {
				anchors[open].text += z.Token().Data
			}
		case html.EndTagToken:
			if z.Token().Data == "a" {
				open = -1
			}
		}
	}
}

// htmlLinkEntries analyses the SANITISED HTML of one part.
func (r *linkRun) htmlLinkEntries(sanitized, partID string) []linkEntry {
	_, anchors := scanHTML(sanitized)
	return r.entriesOf(anchors, partID)
}

func (r *linkRun) entriesOf(anchors []scannedAnchor, partID string) []linkEntry {
	out := make([]linkEntry, 0, len(anchors))
	for i, a := range anchors {
		text := strings.Join(strings.Fields(a.text), " ")
		out = append(out, r.entryFor(partID, "text/html", i, LinkRef{Href: a.href, Text: text}, a.u))
	}
	return out
}

// guardHTML rewrites the anchors that carry a WARN finding to
// /go/<emailId>/<partId>/<n>. Anything else is left exactly as it is, and when
// no anchor warns the input string is returned UNTOUCHED (byte-identical): the
// ADR-063 launch posture, where every signal annotates, changes nothing. When
// one does, only that anchor's href value differs, byte for byte.
func (r *linkRun) guardHTML(sanitized, partID string) string {
	raw, anchors := scanHTML(sanitized)
	entries := r.entriesOf(anchors, partID)
	route := "/go/" + url.PathEscape(r.emailID) + "/" + url.PathEscape(partID) + "/"
	changed := false
	for i, e := range entries {
		if !e.warns() {
			continue
		}
		changed = true
		z := html.NewTokenizer(strings.NewReader(raw[anchors[i].tok]))
		z.Next()
		tok := z.Token()
		var b strings.Builder
		b.WriteString("<a")
		for _, at := range tok.Attr {
			val := at.Val
			if at.Key == "href" {
				val = route + strconv.Itoa(i)
			}
			b.WriteByte(' ')
			b.WriteString(at.Key)
			b.WriteString(`="`)
			b.WriteString(html.EscapeString(val))
			b.WriteByte('"')
		}
		b.WriteByte('>')
		raw[anchors[i].tok] = b.String()
	}
	if !changed {
		return sanitized
	}
	return strings.Join(raw, "")
}

// plainURL finds URLs in plain text. Plain-text URLs stay non-clickable in the
// web client (ADR-063 section 6); they are listed with findings all the same.
var plainURL = regexp.MustCompile(`(?i)https?://[^\s<>"'\x60]+`)

func (r *linkRun) plainLinkEntries(text, partID string) []linkEntry {
	var out []linkEntry
	for _, m := range plainURL.FindAllString(text, -1) {
		m = strings.TrimRight(m, ".,;:!?)]}>")
		u, ok := webURL(m)
		if !ok {
			continue
		}
		out = append(out, r.entryFor(partID, "text/plain", len(out), LinkRef{Href: m}, u))
	}
	return out
}

// linkFindingsFor lists the links of every text body part (textBody and
// htmlBody, each part once) with their findings. A part the quarantine refuses
// (#413) is skipped: its content is not served by Email/get either.
func linkFindingsFor(args bodyArgs, text, htmlParts []*bodyNode) []linkEntry {
	out := []linkEntry{}
	done := map[string]bool{}
	for _, list := range [][]*bodyNode{text, htmlParts} {
		for _, n := range list {
			if n == nil || n.st == nil || n.partID == "" || done[n.partID] || args.blockedParts[n.partID] {
				continue
			}
			done[n.partID] = true
			switch n.st.ContentType {
			case "text/html":
				out = append(out, args.links.htmlLinkEntries(sanitizeHTMLWithProxy(string(n.st.Data), nil), n.partID)...)
			case "text/plain":
				out = append(out, args.links.plainLinkEntries(string(n.st.Data), n.partID)...)
			}
		}
	}
	return out
}

// linkFindingsProperty is the Email.linkFindings value: always an array (empty
// for a message with no links) once asked for, so a client gets an answer for
// every message. Absent body (unreadable blob) is null, and bodyUnavailable
// says why.
func linkFindingsProperty(b *emailBody) any {
	if b == nil || b.unreadable {
		return nil
	}
	if b.links == nil {
		return []linkEntry{}
	}
	return b.links
}

// linkWarningsCapability is the advertised object. warnSignals tells a client
// which signals the server rewrites under guardLinks, so a client can tell an
// annotate-only server from one that warns.
func linkWarningsCapability() map[string]any {
	names := make([]string, len(AllLinkSignals))
	for i, s := range AllLinkSignals {
		names[i] = string(s)
	}
	return map[string]any{"signals": names}
}

// wantsLinkAnalysis reports whether this Email/get analyses links: the
// linkFindings property, or guardLinks from a caller allowed to use it.
func wantsLinkAnalysis(ctx context.Context, props map[string]bool, args bodyArgs) bool {
	return props["linkFindings"] || guardAllowed(ctx, args)
}

// guardAllowed: guardLinks applies to a person's own session or device and
// never to an API key. An agent always reads the real hrefs, never a /go/ URL
// (ADR-063 section 9): it is the reader most likely to follow a link
// mechanically, and the route is a page for a person.
func guardAllowed(ctx context.Context, args bodyArgs) bool {
	return args.GuardLinks && principalFrom(ctx) == nil
}

// linkKnownDomains reads the user's known-domain set, once per request, and
// only when a checker exists to use it.
func (a *API) linkKnownDomains(ctx context.Context, userID ulid.ULID, props map[string]bool, args bodyArgs) (KnownDomains, *MethodError) {
	if a.linkChecker == nil || !wantsLinkAnalysis(ctx, props, args) {
		return nil, nil
	}
	ix, mErr := a.resolveSenderIndex(ctx, userID, map[string]bool{"senderWarnings": true})
	if mErr != nil {
		return nil, mErr
	}
	return ix, nil
}

// linkRunFor builds one message's link analysis, or nil when none is wanted.
func (a *API) linkRunFor(ctx context.Context, known KnownDomains, emailID string, props map[string]bool, args bodyArgs) *linkRun {
	if !wantsLinkAnalysis(ctx, props, args) {
		return nil
	}
	return &linkRun{
		checker: a.linkChecker, warn: a.linkWarn, known: known, emailID: emailID,
		guard: guardAllowed(ctx, args), findings: props["linkFindings"],
	}
}

// emailLinkFindings is Email/linkFindings: the findings for the given messages
// and nothing else. It is Email/get for ["id", "linkFindings"], so it reads,
// decrypts and honours the account restriction exactly as Email/get does.
func (a *API) emailLinkFindings(ctx context.Context, userID ulid.ULID, rawArgs json.RawMessage) (json.RawMessage, *MethodError) {
	var in struct {
		AccountID string    `json:"accountId"`
		IDs       *[]string `json:"ids"`
	}
	if err := json.Unmarshal(rawArgs, &in); err != nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: err.Error()}
	}
	if in.IDs == nil {
		return nil, &MethodError{Type: errInvalidArguments, Description: "ids is required (a list of Email ids)"}
	}
	if len(*in.IDs) > maxObjectsInGet {
		return nil, &MethodError{Type: errRequestTooLarge, Description: "at most " + strconv.Itoa(maxObjectsInGet) + " ids per call"}
	}
	raw, mErr := a.emailGetWith(ctx, userID, emailGetArgs{
		AccountID: in.AccountID, IDs: in.IDs, Properties: []string{"id", "linkFindings"}})
	if mErr != nil {
		return nil, mErr
	}
	return raw, nil
}
