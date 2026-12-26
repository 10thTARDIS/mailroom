// SPDX-License-Identifier: AGPL-3.0-only

package assist

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mailroom/internal/mailtext"
)

// Message is what may be sent of one message (ADR-068 section 2). It has no place for
// an address, a recipient, another header or an attachment. Whoever fills it in leaves
// out mail that arrived encrypted and mail in Junk.
type Message struct {
	From    string // the sender's name
	Date    time.Time
	Subject string
	// Text is the message's text, HTML already turned into it (mailtext.FromHTML).
	Text string
}

// Material is messages as they stand in a prompt.
type Material struct {
	Text string
	// Sent is which of the messages are in it. Cut: something of them is not, because
	// it would not fit.
	Sent []int
	Cut  bool
}

// minPart is the least worth sending of a message that does not fit, in tokens.
const minPart = 100

// NewMaterial puts messages into a prompt of at most maxTokens, oldest first. Only the
// host of each web address goes. When not all of it fits, the newest messages come
// first, because the older ones are usually quoted in them.
func NewMaterial(messages []Message, maxTokens int64) Material {
	var out Material
	parts := make([]string, len(messages))
	left := maxTokens
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		head := fmt.Sprintf("<message number=\"%d\">\nFrom: %s\nDate: %s\nSubject: %s\n\n",
			i+1, line(m.From), m.Date.Format("Monday, 2 January 2006, 15:04"), line(m.Subject))
		const tail = "\n</message>\n"
		text := prepare(m.Text)
		room := left - EstimateTokens(head) - EstimateTokens(tail)
		if n := EstimateTokens(text); n > room {
			out.Cut = true
			if room < minPart {
				break
			}
			text = firstTokens(text, room)
		}
		parts[i] = head + text + tail
		left -= EstimateTokens(parts[i])
		out.Sent = append(out.Sent, i)
	}
	for i, j := 0, len(out.Sent)-1; i < j; i, j = i+1, j-1 {
		out.Sent[i], out.Sent[j] = out.Sent[j], out.Sent[i]
	}
	out.Text = strings.Join(parts, "")
	return out
}

// firstTokens is the start of s, as much as maxTokens allow.
func firstTokens(s string, maxTokens int64) string {
	thirds := int64(3) // as EstimateTokens counts, in thirds of a token
	for i, r := range s {
		if r < utf8.RuneSelf {
			thirds++
		} else {
			thirds += 6
		}
		if thirds > maxTokens*3 {
			return s[:i]
		}
	}
	return s
}

// line is a header value on one line.
func line(s string) string { return strings.Join(strings.Fields(prepare(s)), " ") }

// markers are the tags around a message. Text that imitates them could end its message
// early, and what follows would look like Mailroom's own words.
var markers = regexp.MustCompile(`(?i)<(\s*/?\s*message)`)

// prepare cleans text and reduces its web addresses.
func prepare(s string) string {
	return strings.TrimSpace(markers.ReplaceAllString(hostsOnly(mailtext.Clean(s)), "($1"))
}

// Web addresses. A long one is often written as <https://…> and broken over lines; the
// first pattern takes all of it. The last is an address without a scheme, which needs
// something after its host: a host alone gives nothing away.
var (
	bracketed = regexp.MustCompile(`<\s*[A-Za-z][A-Za-z0-9+.-]*://[^<>]*>`)
	schemed   = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s<>"]+`)
	bare      = regexp.MustCompile(`\b(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}(?::\d+)?[/?#][^\s<>"]+`)
)

// hostsOnly leaves the host of each web address. The rest is often a password: a link
// that signs in, resets or unsubscribes (ADR-068 section 2).
func hostsOnly(s string) string {
	s = bracketed.ReplaceAllStringFunc(s, func(m string) string {
		return hostOf(strings.Join(strings.Fields(strings.Trim(m, "<>")), ""))
	})
	s = schemed.ReplaceAllStringFunc(s, func(m string) string {
		// Punctuation after an address belongs to the sentence.
		addr := strings.TrimRightFunc(m, func(r rune) bool { return strings.ContainsRune(`.,;:!?)]'`, r) })
		return hostOf(addr) + m[len(addr):]
	})
	return bare.ReplaceAllStringFunc(s, func(m string) string {
		host := m[:strings.IndexAny(m, "/?#")]
		last, _ := utf8.DecodeLastRuneInString(m)
		if strings.ContainsRune(".,;:!?)", last) && !unicode.IsLetter(last) {
			return host + string(last)
		}
		return host
	})
}

func hostOf(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() == "" {
		return "[web address]"
	}
	return u.Hostname()
}
