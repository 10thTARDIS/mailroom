// SPDX-License-Identifier: AGPL-3.0-only

package linkcheck

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// ExtractHTML returns the http(s) anchors of an HTML body, in document order.
// Pass the SANITIZER's view of the HTML (api.SanitizeHTML): that is what the
// reader is shown, and what the render-time analysis sees. mailto, tel,
// in-message anchors and anything else that is not http, https or
// protocol-relative are not links for these signals and are not returned.
func ExtractHTML(doc string) []Link {
	root, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		return nil
	}
	var out []Link
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key != "href" {
					continue
				}
				if _, _, ok := httpScheme(normalizeHref(a.Val)); ok {
					out = append(out, Link{Href: a.Val, Text: anchorText(n), Anchor: true})
				}
				break
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

// anchorText is the visible text under an anchor, whitespace collapsed.
func anchorText(n *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

var textURL = regexp.MustCompile(`(?i)https?://[^\s<>"'` + "`" + `]+`)

// MaxTextLinks and MaxURLBytes bound plain-text extraction per part.
const (
	MaxTextLinks = 500
	MaxURLBytes  = 2048
)

// ExtractText returns the http(s) URLs written in a plain-text body, in order.
// They are reported but never linkified (ADR-063 §6). Trailing sentence
// punctuation and an unbalanced closing bracket are not part of the URL.
func ExtractText(text string) []Link {
	var out []Link
	// Bounded and linear (a mail body is attacker-controlled, and this runs on
	// every read): at most MaxTextLinks URLs per part, none longer than
	// MaxURLBytes, and the bracket balance is counted once, not per trimmed ")".
	for _, m := range textURL.FindAllString(text, MaxTextLinks) {
		if len(m) > MaxURLBytes {
			continue
		}
		m = cutTextAuthority(m)
		m = strings.TrimRight(m, ".,;:!?'\"")
		opens, closes := strings.Count(m, "("), strings.Count(m, ")")
		for closes > opens && strings.HasSuffix(m, ")") {
			m = m[:len(m)-1]
			closes--
		}
		m = strings.TrimRight(m, ".,;:!?'\"")
		if m != "" {
			out = append(out, Link{Href: m})
		}
	}
	return out
}

// textAuthorityStop ends a plain-text URL's authority (the part between "://"
// and the first "/", "?" or "#"). Written mail glues a URL to its neighbor with
// these: "https://www.example.org,info@example.org", "[https://…]info@…",
// "https://…;mailto:…". Left in, the neighbor's "@" made the URL read as one with
// a user name in front of the host, so an ordinary signature was flagged
// userinfo and its host was the email address's domain. RFC 3986 allows some of
// these in a userinfo, but a link a person meant to send does not use them there.
// Plain text only: an HTML href is an explicit address and is judged as written.
const textAuthorityStop = ",;()[]{}|\\^"

// cutTextAuthority cuts m at the first textAuthorityStop character inside its
// authority. A URL whose authority holds none is returned unchanged.
func cutTextAuthority(m string) string {
	start := strings.Index(m, "://")
	if start < 0 {
		return m
	}
	start += len("://")
	end := len(m)
	if i := strings.IndexAny(m[start:], "/?#"); i >= 0 {
		end = start + i
	}
	if i := strings.IndexAny(m[start:end], textAuthorityStop); i >= 0 {
		return m[:start+i]
	}
	return m
}
