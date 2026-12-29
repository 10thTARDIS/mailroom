// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mailroom/internal/mime"
)

// What search by meaning compares is not quite what full-text search looks in
// (ADR-067 §4). A vector is an average of all the words, so what says nothing about
// the subject pulls it away from the subject: the long addresses behind the links of a
// newsletter, the invisible characters that pad its preview, and the whole message a
// second time, because most mail has it both as text and as HTML.

var aboutLinkRE = regexp.MustCompile(`(?i)\b(?:https?|ftp|mailto):\S+|\bwww\.\S+`)

// aboutText is the text of a message for search by meaning.
func aboutText(m *mime.Message) string {
	var b strings.Builder
	var walk func(msg *mime.Message, depth int)
	walk = func(msg *mime.Message, depth int) {
		if msg == nil || depth > 4 || b.Len() > MaxBodyBytes {
			return
		}
		text, page := cleanAbout(msg.Text), cleanAbout(stripHTML(msg.HTML))
		// The text, unless it only says to look at the other one.
		if len(text) < len(page)/2 {
			text = page
		}
		if text != "" {
			b.WriteString(text)
			b.WriteByte('\n')
		}
		for _, n := range msg.Nested {
			walk(n, depth+1)
		}
	}
	walk(m, 0)
	return strings.TrimSpace(b.String())
}

// cleanAbout takes out of a text what is not words.
func cleanAbout(s string) string {
	s = aboutLinkRE.ReplaceAllString(clipUTF8(s, MaxBodyBytes), " ")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		// U+034F and U+00AD are what newsletters pad with, besides the format characters.
		if r == 0x034F || r == utf8.RuneError || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, html.UnescapeString(s)))
}

// Text is what a report may read of a message: the pieces that search by meaning
// compares, with the subject in front of each. Without raw it is the subject and the
// preview. The text of attachments is not in it.
func Text(m Message, raw []byte) []string {
	return pieces(buildDocument(m, raw))
}
