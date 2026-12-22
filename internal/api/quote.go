// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"mailroom/internal/compose"
	"mailroom/internal/mime"
	"mailroom/internal/pgpmime"
	"mailroom/internal/store"
)

// A REPLY OR FORWARD NEVER ALTERS THE ORIGINAL (ADR-051 section 8, #456).
//
// The draft names the original (`quoteOf`), and the SERVER builds the outgoing
// body from the original's own stored bytes: the user's outbound-sanitized
// HTML, then the attribution, then the original's HTML part passed through the
// forwarded-original sanitizer policy, inside a marked wrapper. The original
// never round-trips through the browser, so nothing the editor's schema cannot
// hold (layout tables, remote pictures, styles) is lost on the way.

// originalMarkerAttr marks the wrapper that holds the attribution and the
// original. Its value is the kind ("reply" or "forward"). Only the server writes
// it: the outbound sanitizer drops every data-* attribute from the user's own
// HTML, so a client cannot forge a second marker, and the reader keeps it on a
// div (sanitizeAttrs) so a resumed draft can be split where it stands.
const originalMarkerAttr = "data-mailroom-original"

const (
	quoteKindReply   = "reply"
	quoteKindForward = "forward"
)

// maxAttributionLines / maxAttributionLine bound the attribution text a client
// may supply.
const (
	maxAttributionLines = 8
	maxAttributionLine  = 500
)

// quoteOfReq is the `quoteOf` of an Email/set draft create (urn:mailroom:compose).
type quoteOfReq struct {
	EmailID string `json:"emailId"`
	Kind    string `json:"kind"`
	// Attribution is the attribution text, one string per line, in the user's
	// language (the client owns the wording). Optional: the server falls back to
	// English. It is escaped as text; it never carries markup.
	Attribution []string `json:"attribution"`
	// AcceptPlain is the user's explicit choice to send the original as plain text
	// when it could not be sent exactly as it arrived. Without it such a draft is
	// saved (and says so, quoteFallback) but its send is refused.
	AcceptPlain bool `json:"acceptPlain"`
}

// quotePlainRefusal is what a send answers for a draft that quotes its original
// as plain text without the user's acceptance.
const quotePlainRefusal = "The original can't be sent exactly as it arrived. Send it as an attachment instead, or send it as plain text."

// quoteOfRef is what a stored draft says it quotes.
type quoteOfRef struct {
	EmailID string
	Kind    string
}

// parseQuoteOfHeader reads compose.QuoteOfHeader's "<emailId> <kind>".
func parseQuoteOfHeader(v string) *quoteOfRef {
	id, rest, ok := strings.Cut(strings.TrimSpace(v), " ")
	kind, _, _ := strings.Cut(rest, " ")
	if !ok || (kind != quoteKindReply && kind != quoteKindForward) {
		return nil
	}
	if _, err := ulid.Parse(id); err != nil {
		return nil
	}
	return &quoteOfRef{EmailID: id, Kind: kind}
}

// quoteOfObject renders the quoteOf property: null when the draft quotes nothing.
func quoteOfObject(b *emailBody) any {
	if b == nil || b.quoteOf == nil {
		return nil
	}
	return map[string]any{"emailId": b.quoteOf.EmailID, "kind": b.quoteOf.Kind}
}

// errQuoteTooLarge is the refusal when the original would not fit in the message.
var errQuoteTooLarge = errors.New("the original is too large to include in this message; " +
	"remove it, or use Forward as attachment instead")

// quotedMessage is the assembled body and the inline parts copied from the
// original.
type quotedMessage struct {
	HTML   string
	Text   string
	Inline []compose.Attachment
	// Fallback is true when the original could not be verified safe as HTML and is
	// quoted as escaped plain text instead.
	Fallback bool
}

// assembleQuotedBody builds the outgoing HTML and plain bodies from the user's
// own text and the original's stored bytes. It is pure over its inputs (blocked
// reports a part the quarantine refuses, by part path; nil means none), so the
// assembly is tested without a database.
//
// userHTML must already be outbound-sanitized. limit bounds the whole body plus
// the copied parts (0 means unbounded); over it, errQuoteTooLarge.
func assembleQuotedBody(raw []byte, kind string, attribution []string, userHTML, userText string,
	blocked func(partPath string) bool, limit int64) (quotedMessage, error) {
	parsed, _ := mime.ParseBytes(raw)
	if parsed == nil || parsed.Structure == nil {
		return quotedMessage{}, errors.New("the original message could not be read")
	}
	nodes := assignPartIDs(parsed.Structure, "", "")
	var text, htmlParts, attach []*bodyNode
	parseStructure([]*mime.Structure{parsed.Structure}, nodes, "", false, &text, &htmlParts, &attach)
	refused := func(n *bodyNode) bool { return blocked != nil && n.partID != "" && blocked(n.partID) }

	var origHTML, origText strings.Builder
	for _, n := range htmlParts {
		if n.st.ContentType == "text/html" && !refused(n) {
			origHTML.Write(n.st.Data)
		}
	}
	for _, n := range text {
		if n.st.ContentType == "text/plain" && !refused(n) {
			origText.Write(n.st.Data)
		}
	}

	// The original's HTML under the forwarded-original policy, made a FIXED POINT of
	// parse, sanitize, serialize: the recipient's mail app reparses what we send,
	// and a fragment that changes under a second parse (stray end tags, misnested
	// formatting, table foster-parenting, <template>, <select>, <noscript>,
	// <plaintext>, raw-text elements) could close the wrapper early and put
	// original content next to the user's own words. An original with no HTML part
	// is quoted from its text, escaped. A fragment that does not converge, or an
	// assembly that fails the check below, is quoted as escaped plain text instead:
	// an unverified assembly is never built.
	body, fallback := "", false
	if strings.TrimSpace(origHTML.String()) != "" {
		var stable bool
		if body, stable = stableForwardedHTML(origHTML.String()); !stable {
			fallback = true
		}
	} else if t := origText.String(); strings.TrimSpace(t) != "" {
		body = textToHTMLBlock(t)
	}

	// The plain alternative's copy of the original: its own text/plain part when
	// it has one, else the reader's text rendering of its HTML.
	plain := strings.TrimSpace(origText.String())
	if plain == "" {
		plain = strings.TrimSpace(htmlToPlain(body))
	}
	if fallback {
		plain = strings.TrimSpace(origText.String())
		if plain == "" {
			plain = strings.TrimSpace(htmlToPlain(SanitizeForwardedOriginalHTML(origHTML.String())))
		}
		body = textToHTMLBlock(plain)
	}

	lines := cleanAttribution(attribution)
	if len(lines) == 0 {
		lines = defaultAttribution(parsed, kind)
	}

	full := assembleHTML(userHTML, kind, lines, body)
	if !verifyAssembly(full, userHTML, kind, lines, body) {
		if fallback {
			return quotedMessage{}, errors.New("the message could not be assembled safely")
		}
		fallback = true
		if plain == "" {
			plain = strings.TrimSpace(htmlToPlain(body))
		}
		body = textToHTMLBlock(plain)
		full = assembleHTML(userHTML, kind, lines, body)
		if !verifyAssembly(full, userHTML, kind, lines, body) {
			return quotedMessage{}, errors.New("the message could not be assembled safely")
		}
	}

	var t strings.Builder
	t.WriteString(userText)
	if strings.TrimSpace(userText) != "" {
		t.WriteString("\n\n")
	}
	t.WriteString(strings.Join(lines, "\n") + "\n")
	if kind == quoteKindReply {
		for _, l := range strings.Split(plain, "\n") {
			t.WriteString("> " + strings.TrimRight(l, "\r") + "\n")
		}
	} else {
		t.WriteString("\n" + plain + "\n")
	}

	out := quotedMessage{HTML: full, Text: t.String(), Fallback: fallback}
	total := int64(len(out.HTML) + len(out.Text))
	for _, cid := range cidsIn(body) {
		if fallback {
			break
		}
		n := findCIDPart(parsed.Structure, nodes, cid)
		if n == nil || refused(n) || !carriableImage(n.st) {
			continue
		}
		total += int64(len(n.st.Data))
		out.Inline = append(out.Inline, compose.Attachment{
			Name: n.st.Filename, Type: n.st.ContentType, Data: n.st.Data,
			ContentID: n.st.ContentID, Inline: true,
		})
	}
	if limit > 0 && total > limit {
		return quotedMessage{}, errQuoteTooLarge
	}
	return out, nil
}

// splitUserHTML is the inverse the client performs on resume, kept here so the
// server tests state the contract: the draft's HTML up to the marker is the
// user's own.
func splitUserHTML(draftHTML string) (user string, hasOriginal bool) {
	if i := strings.Index(draftHTML, "<div "+originalMarkerAttr+`="`); i >= 0 {
		return draftHTML[:i], true
	}
	return draftHTML, false
}

// quoteForDraft resolves a quoteOf for a draft create: ownership under RLS, the
// original's stored bytes, the refusal of an encrypted original, then the
// assembly. It returns the quoted message and the header value to store.
func (a *API) quoteForDraft(ctx context.Context, tx *store.UserTx, userID ulid.ULID, q quoteOfReq,
	userHTML, userText string) (quotedMessage, string, *SetError) {
	if q.Kind != quoteKindReply && q.Kind != quoteKindForward {
		return quotedMessage{}, "", &SetError{Type: setInvalidProps,
			Description: `quoteOf.kind must be "reply" or "forward"`, Properties: []string{"quoteOf"}}
	}
	id, err := ulid.Parse(q.EmailID)
	if err != nil {
		return quotedMessage{}, "", &SetError{Type: setInvalidProps,
			Description: "quoteOf.emailId is not an email id", Properties: []string{"quoteOf"}}
	}
	if a.blobs == nil {
		return quotedMessage{}, "", &SetError{Type: setNotImplemented,
			Description: "this server is not configured to store blobs, so it cannot quote a message"}
	}
	// ⚠ OWNERSHIP IS THE DATABASE'S ANSWER: MessageRef runs under the caller's
	// RLS identity, so another user's message is "not found" here, exactly as it
	// is for Email/get.
	ref, err := tx.MessageRef(ctx, id)
	if err != nil {
		return quotedMessage{}, "", &SetError{Type: setNotFound,
			Description: "no such message to quote", Properties: []string{"quoteOf"}}
	}
	orig, err := a.blobs.ReadRaw(ctx, userID, ref.ContentHash)
	if err != nil {
		return quotedMessage{}, "", &SetError{Type: setNotFound,
			Description: "no such message to quote", Properties: []string{"quoteOf"}}
	}
	// ⚠ AN ENCRYPTED ORIGINAL IS NEVER QUOTED HERE (ADR-037, ADR-051 section 8
	// item 8): only its ciphertext is stored, and its plaintext must not be.
	if pgpmime.IsEncrypted(orig) {
		return quotedMessage{}, "", &SetError{Type: setInvalidProps,
			Description: "this message is encrypted and cannot be quoted by the server",
			Properties:  []string{"quoteOf"}}
	}
	blocked := func(partPath string) bool {
		b, _, gerr := a.attachmentBlocked(ctx, userID, id, partPath)
		// Fail closed: a gate that cannot answer refuses the part.
		return b || gerr != nil
	}
	out, err := assembleQuotedBody(orig, q.Kind, q.Attribution, userHTML, userText, blocked, maxAttachmentBytes)
	if err != nil {
		typ := setInvalidProps
		if errors.Is(err, errQuoteTooLarge) {
			typ = setTooLarge
		}
		return quotedMessage{}, "", &SetError{Type: typ, Description: err.Error(), Properties: []string{"quoteOf"}}
	}
	header := id.String() + " " + q.Kind
	if out.Fallback {
		// Recorded in the draft itself, so the SEND (not only this save) knows.
		header += " " + compose.QuotePlainValue(q.AcceptPlain)
	}
	return out, header, nil
}

// ── text helpers ─────────────────────────────────────────────────────────────

func escapeAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = html.EscapeString(s)
	}
	return out
}

// textToHTMLBlock renders plain text as escaped HTML with line breaks.
func textToHTMLBlock(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return "<div>" + strings.ReplaceAll(html.EscapeString(strings.TrimRight(s, "\n")), "\n", "<br>") + "</div>"
}

// cleanAttribution bounds and cleans client-supplied attribution lines.
func cleanAttribution(in []string) []string {
	var out []string
	for _, l := range in {
		l = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, l)
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > maxAttributionLine {
			l = string([]rune(l)[:maxAttributionLine])
		}
		out = append(out, l)
		if len(out) == maxAttributionLines {
			break
		}
	}
	return out
}

// defaultAttribution is the English fallback, built from the original's headers.
func defaultAttribution(m *mime.Message, kind string) []string {
	date := ""
	if d, ok := m.Header.Date(); ok {
		date = d.UTC().Format(time.RFC1123)
	}
	from := addrText(m.Header.From())
	if kind == quoteKindReply {
		return []string{"On " + date + ", " + from + " wrote:"}
	}
	lines := []string{"---------- Forwarded message ----------", "From: " + from, "Date: " + date,
		"Subject: " + m.Header.Subject()}
	if to := addrText(m.Header.To()); to != "" {
		lines = append(lines, "To: "+to)
	}
	return lines
}

func addrText(in []mime.Address) string {
	parts := make([]string, 0, len(in))
	for _, a := range in {
		if a.Name != "" {
			parts = append(parts, a.Name+" <"+a.Address+">")
		} else {
			parts = append(parts, a.Address)
		}
	}
	return strings.Join(parts, ", ")
}

// cidsIn lists the distinct cid: references of <img src> in (sanitized) HTML.
func cidsIn(h string) []string {
	var out []string
	seen := map[string]bool{}
	z := html.NewTokenizer(strings.NewReader(h))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return out
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		if string(name) != "img" || !hasAttr {
			continue
		}
		for {
			k, v, more := z.TagAttr()
			if string(k) == "src" {
				s := strings.TrimSpace(string(v))
				if len(s) > 4 && strings.EqualFold(s[:4], "cid:") {
					c := normalizeCID(s[4:])
					if c != "" && !seen[c] {
						seen[c] = true
						out = append(out, c)
					}
				}
			}
			if !more {
				break
			}
		}
	}
}

func normalizeCID(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), "<>"))
}

// findCIDPart returns the FIRST leaf part, in document order, whose Content-ID is
// cid: the part the reader's preview resolves is the part that is sent. (A map
// walk would pick any of two parts sharing an id.)
func findCIDPart(root *mime.Structure, nodes map[*mime.Structure]*bodyNode, cid string) *bodyNode {
	var found *bodyNode
	var walk func(st *mime.Structure)
	walk = func(st *mime.Structure) {
		if st == nil || found != nil {
			return
		}
		if len(st.SubParts) == 0 && st.Data != nil && st.ContentID != "" && normalizeCID(st.ContentID) == cid {
			found = nodes[st]
			return
		}
		for _, c := range st.SubParts {
			walk(c)
		}
	}
	walk(root)
	return found
}

// carriableImages are the raster types a cid: part may be copied as. Never
// image/svg+xml (a scripting context in a costume) and no non-image type,
// whatever the original's <img> says.
var carriableImages = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
	"image/avif": true, "image/bmp": true,
}

// carriableImage reports whether a part may be copied into the outgoing message
// as an inline picture: an allowlisted raster type whose bytes ARE that type
// (the proxy's magic-number sniff, sniffProxyImageType), so an executable or an
// SVG labeled image/png is dropped.
func carriableImage(st *mime.Structure) bool {
	declared := strings.ToLower(strings.TrimSpace(st.ContentType))
	if !carriableImages[declared] {
		return false
	}
	head := st.Data
	if len(head) > 64 {
		head = head[:64]
	}
	return sniffProxyImageType(head) == declared
}

// htmlToPlain is the plain-text rendering of HTML: visible text, block
// boundaries as line breaks, and a <blockquote> kept.
func htmlToPlain(h string) string {
	doc, err := html.Parse(strings.NewReader(h))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "head", "title":
				return
			case "p", "div", "br", "hr", "li", "tr", "table", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "blockquote":
				b.WriteByte('\n')
			case "td", "th":
				b.WriteByte(' ')
			}
		}
		if n.Type == html.TextNode {
			b.WriteString(strings.Join(strings.Fields(n.Data), " "))
			if len(n.Data) > 0 && (n.Data[len(n.Data)-1] == ' ' || n.Data[len(n.Data)-1] == '\n') {
				b.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	var out []string
	blank := false
	for _, l := range strings.Split(b.String(), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// textToParagraphs renders the user's plain text as HTML paragraphs.
func textToParagraphs(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	var b strings.Builder
	for _, para := range strings.Split(strings.TrimSpace(s), "\n\n") {
		b.WriteString("<p>" + strings.ReplaceAll(html.EscapeString(para), "\n", "<br>") + "</p>")
	}
	return b.String()
}

// quoteOfRefusedToKey refuses quoteOf to every API key, whatever its scopes or
// account restriction (#456). The quoted original's content would be written into
// a draft the key could then send, which would let a key that holds only
// mail:draft put a message it cannot read (no mail:read) into mail it sends. It
// answers before anything is read, and its text names nothing about the original.
func quoteOfRefusedToKey(ctx context.Context, q *quoteOfReq) *SetError {
	if q == nil || principalFrom(ctx) == nil {
		return nil
	}
	return &SetError{Type: setForbidden,
		Description: "API keys cannot quote a message; write the text you want in the body instead",
		Properties:  []string{"quoteOf"}}
}

// ── a fixed point, and a verified assembly (ADR-051 section 8) ───────────────

const maxStabilityRounds = 3

// quoteChecksOff switches the fixed-point loop and the post-assembly check off.
// It exists only so a test can show the hostile-fragment suite fails without
// them (a negative control); nothing else sets it.
var quoteChecksOff = false

// quoteForceUnstable makes stableForwardedHTML report "did not converge", so a
// test can reach the plain-text fallback with a real pipeline. Tests only.
var quoteForceUnstable = false

var divContext = &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
var bodyContext = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}

// stableForwardedHTML sanitizes an original under the forwarded policy and
// repeats until the output stops changing (at most maxStabilityRounds). It
// reports false when it does not converge.
func stableForwardedHTML(in string) (string, bool) {
	out := SanitizeForwardedOriginalHTML(in)
	if quoteForceUnstable {
		return "", false
	}
	if quoteChecksOff {
		return out, true
	}
	for i := 0; i < maxStabilityRounds; i++ {
		next := SanitizeForwardedOriginalHTML(out)
		if next == out {
			return out, true
		}
		out = next
	}
	return "", false
}

// assembleHTML is the outgoing HTML: the user's part, then the wrapper holding
// the attribution and the original in its own container (whose styles are scoped
// to it, sanitize_css_scope.go). The wrapper's inline style clips the original to
// its box.
func assembleHTML(userHTML, kind string, lines []string, body string) string {
	var b strings.Builder
	b.WriteString(userHTML)
	b.WriteString("<div " + originalMarkerAttr + `="` + kind + `" style="` + quoteWrapperStyle + `">`)
	b.WriteString("<p>" + strings.Join(escapeAll(lines), "<br>") + "</p>")
	boxed := "<div " + originalBodyAttr + ">" + body + "</div>"
	if kind == quoteKindReply {
		b.WriteString("<blockquote>" + boxed + "</blockquote>")
	} else {
		b.WriteString(boxed)
	}
	b.WriteString("</div>")
	return b.String()
}

// normalizeFragment parses s as a fragment in a <div> and renders it back,
// repeating to a fixed point, so two spellings of one tree compare equal.
func normalizeFragment(s string) string {
	for i := 0; i < maxStabilityRounds+1; i++ {
		nodes, err := html.ParseFragment(strings.NewReader(s), divContext)
		if err != nil {
			return s
		}
		var b strings.Builder
		for _, n := range nodes {
			_ = html.Render(&b, n)
		}
		if b.String() == s {
			return s
		}
		s = b.String()
	}
	return s
}

func renderNodes(ns []*html.Node) string {
	var b strings.Builder
	for _, n := range ns {
		_ = html.Render(&b, n)
	}
	return b.String()
}

func elemAttr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func countAttr(ns []*html.Node, key string) int {
	c := 0
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if _, ok := elemAttr(n, key); ok {
				c++
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	for _, n := range ns {
		walk(n)
	}
	return c
}

func isBlankText(n *html.Node) bool {
	return n.Type == html.TextNode && strings.TrimSpace(n.Data) == ""
}

func nonBlankChildren(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isBlankText(c) {
			out = append(out, c)
		}
	}
	return out
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// verifyAssembly reparses the WHOLE assembled body, as the recipient's mail app
// will, and checks the structure the server meant to write: the user's part comes
// first and is unchanged, the wrapper is the last top-level node and the only
// marker, its first child is the attribution, and everything of the original is
// inside the container, in the form that was sanitized. Anything else means the
// original escaped its wrapper (or the wrapper closed early) and the assembly is
// refused.
func verifyAssembly(full, userHTML, kind string, lines []string, bodyHTML string) bool {
	if quoteChecksOff {
		return true
	}
	top, err := html.ParseFragment(strings.NewReader(full), bodyContext)
	if err != nil {
		return false
	}
	if countAttr(top, originalMarkerAttr) != 1 || countAttr(top, originalBodyAttr) != 1 {
		return false
	}
	// The wrapper is the last non-blank top-level node.
	last := -1
	for i, n := range top {
		if !isBlankText(n) {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	wrap := top[last]
	if wrap.Type != html.ElementNode || wrap.Data != "div" {
		return false
	}
	if v, ok := elemAttr(wrap, originalMarkerAttr); !ok || v != kind {
		return false
	}
	// Before it: exactly the user's part.
	if normalizeFragment(renderNodes(top[:last])) != normalizeFragment(userHTML) {
		return false
	}
	// Inside it: the attribution, then the container (in a blockquote for a reply).
	wk := nonBlankChildren(wrap)
	if len(wk) != 2 || wk[0].Type != html.ElementNode || wk[0].Data != "p" ||
		textOf(wk[0]) != strings.Join(lines, "") {
		return false
	}
	box := wk[1]
	if kind == quoteKindReply {
		if box.Type != html.ElementNode || box.Data != "blockquote" {
			return false
		}
		inner := nonBlankChildren(box)
		if len(inner) != 1 {
			return false
		}
		box = inner[0]
	}
	if box.Type != html.ElementNode || box.Data != "div" {
		return false
	}
	if _, ok := elemAttr(box, originalBodyAttr); !ok {
		return false
	}
	var kids []*html.Node
	for c := box.FirstChild; c != nil; c = c.NextSibling {
		kids = append(kids, c)
	}
	return normalizeFragment(renderNodes(kids)) == normalizeFragment(bodyHTML)
}
