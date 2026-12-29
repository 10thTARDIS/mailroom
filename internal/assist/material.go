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
	From string // the sender's name
	// Own: the person who asks wrote it. Their name is not sent.
	Own     bool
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
	// texts are the messages' own texts as far as they are in it.
	texts map[int]string
}

// minPart is the least worth sending of a message that does not fit, in tokens.
const minPart = 100

// NewMaterial puts messages into a prompt of at most maxTokens, oldest first. Only the
// host of each web address goes. When not all of it fits, the newest messages come
// first, because the older ones are usually quoted in them.
func NewMaterial(messages []Message, maxTokens int64) Material {
	out := Material{texts: map[int]string{}}
	parts := make([]string, len(messages))
	left := maxTokens
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		head := fmt.Sprintf("<message number=\"%d\"%s\nDate: %s\nSubject: %s\n\n",
			i+1, sender(m), m.Date.Format("Monday, 2 January 2006, 15:04"), line(m.Subject))
		const tail = "\n</message>\n"
		room := left - EstimateTokens(head) - EstimateTokens(tail)
		if room < 0 || room < minPart && m.Text != "" {
			out.Cut = true
			break
		}
		// Far more than fits, also when most of it is addresses, so that the size of a
		// message does not decide how long this takes.
		text, tooLong := mailtext.Cap(m.Text, int(room)*30)
		out.Cut = out.Cut || tooLong
		text = prepare(text)
		if n := EstimateTokens(text); n > room {
			out.Cut = true
			text = firstTokens(text, room)
		}
		parts[i], out.texts[i] = head+text+tail, text
		left -= EstimateTokens(parts[i])
		out.Sent = append(out.Sent, i)
	}
	for i, j := 0, len(out.Sent)-1; i < j; i, j = i+1, j-1 {
		out.Sent[i], out.Sent[j] = out.Sent[j], out.Sent[i]
	}
	out.Text = strings.Join(parts, "")
	return out
}

// sender ends the tag of a message and says who wrote it. That a message is the
// reader's own stands in the tag, where no sender can write (markers).
func sender(m Message) string {
	if m.Own {
		return " written-by=\"the reader\">\nFrom: the reader"
	}
	return ">\nFrom: " + theReader.ReplaceAllString(line(m.From), `"$0" (a name)`)
}

// theReader is what the instructions call the person who asks. Somebody can have that as
// their name, or take it.
var theReader = regexp.MustCompile(`(?i)\bthe[\s\p{Z}]+reader\b`)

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
func line(s string) string { return prepare(strings.Join(strings.Fields(mailtext.Clean(s)), " ")) }

// markers are the tags around a message. Text that imitates them could end its message
// early, and what follows would look like Mailroom's own words.
var markers = regexp.MustCompile(`(?i)<([\s\p{Z}/\\]*message)`)

// prepare cleans text and reduces its web addresses. The tags come last, when nothing
// is taken out of the text any more.
func prepare(s string) string {
	return strings.TrimSpace(markers.ReplaceAllString(hostsOnly(mailtext.Clean(s)), "($1"))
}

// Web addresses. <https://…> goes with its brackets. The last pattern is an address
// without a scheme, which needs something after its host: a host alone gives nothing
// away. Its host is a name in any alphabet, a number, or one word with a port.
var (
	bracketed = regexp.MustCompile(`<\s*[A-Za-z][A-Za-z0-9+.-]*:/{1,3}[^<>]*>`)
	schemed   = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://|https?:/)[^\s<>"]+`)
	bare      = regexp.MustCompile(`(?i)(?:[^\s<>"/@:]+:[^\s<>"/@]*@)?` +
		`((?:[\p{L}\p{N}_-]+\.)+(?:xn--[a-z0-9-]+|\p{L}{2,})(?::\d+)?` +
		`|\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?|\[[0-9a-f:.]+\](?::\d+)?|\p{L}[\p{L}\p{N}-]*:\d{2,5})` +
		`[/?#\\][^\s<>"]+`)
	anyAddress = regexp.MustCompile(schemed.String() + `|` + bare.String())
)

// hostsOnly leaves the host of each web address. The rest is often a password: a link
// that signs in, resets or unsubscribes (ADR-068 section 2).
func hostsOnly(s string) string {
	s = rejoin(s)
	s = bracketed.ReplaceAllStringFunc(s, func(m string) string {
		return hostOf(strings.Join(strings.Fields(strings.Trim(m, "<>")), ""))
	})
	s = schemed.ReplaceAllStringFunc(s, func(m string) string {
		addr, rest := sentenceEnd(m)
		return hostOf(addr) + rest
	})
	return bare.ReplaceAllStringFunc(s, func(m string) string {
		_, rest := sentenceEnd(m)
		return bare.FindStringSubmatch(m)[1] + rest
	})
}

// sentenceEnd splits off the punctuation that belongs to the sentence an address is in.
func sentenceEnd(m string) (addr, rest string) {
	addr = strings.TrimRight(m, ".,;:!?)]'")
	return addr, m[len(addr):]
}

const (
	// wrapped is the least length of a line that may have been broken to fit.
	wrapped = 60
	// maxJoined is how many lines one address may run over.
	maxJoined = 40
)

// rejoin puts an address that was broken over lines back together, with the marks of a
// quoted reply in between taken out. Otherwise the end of it would stay, and the end is
// where the secret is.
func rejoin(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0:0]
	joined := 0
	tail := "" // stands for the last line of out once enough is joined to it
	for i, l := range lines {
		if len(out) > 0 {
			prev := strings.TrimRight(out[len(out)-1], " \t")
			if tail != "" {
				prev = tail
			}
			next := strings.TrimLeft(l, "> \t")
			if n := continues(prev, next, i > 0 && utf8.RuneCountInString(lines[i-1]) >= wrapped); n > 0 {
				if joined++; joined < maxJoined {
					out[len(out)-1] = prev + next[:n]
				} else {
					// Only the host is wanted, so the rest is left out here. What decides
					// whether the next line belongs to it is the bracket and the last letter.
					last, _ := utf8.DecodeLastRuneInString(next[:n])
					tail = "https://a.invalid/" + string(last)
					if strings.LastIndexByte(prev, '<') > strings.LastIndexByte(prev, '>') {
						tail = "<" + tail
					}
				}
				if rest := strings.TrimSpace(next[n:]); rest != "" {
					out = append(out, rest)
					joined, tail = 0, ""
				}
				continue
			}
		}
		out = append(out, l)
		joined, tail = 0, ""
	}
	return strings.Join(out, "\n")
}

// plainWord is a word on its own line, such as "Thanks".
var plainWord = regexp.MustCompile(`^\p{L}?\p{Ll}{0,14}[.,!:]?$`)

// continues is how much of next belongs to the address prev ends with. full: the line
// before next was long enough to have been broken.
func continues(prev, next string, full bool) int {
	last := prev[strings.LastIndexAny(prev, " \t")+1:]
	where := anyAddress.FindStringIndex(last)
	if where == nil || where[1] != len(last) {
		return 0
	}
	n := strings.IndexAny(next, " \t<>\"")
	if n < 0 {
		n = len(next)
	}
	word := next[:n]
	if n == 0 || strings.Contains(word, "://") {
		return 0
	}
	if open := strings.LastIndexByte(prev, '<'); open > strings.LastIndexByte(prev, '>') {
		return n // <https://… goes on until its bracket
	}
	letters := strings.ContainsFunc(word, unicode.IsLetter)
	digits := strings.ContainsFunc(word, unicode.IsDigit)
	switch {
	case strings.ContainsAny(prev[len(prev)-1:], "=&?%_-"):
		return n
	case !full, plainWord.MatchString(word):
		return 0
	case n == len(next), strings.ContainsAny(word, "=&%/_?#"), letters && digits:
		return n
	}
	return 0
}

var plainHost = regexp.MustCompile(`^[\pL\pN._:-]+$`)

func hostOf(addr string) string {
	// Hostname undoes %-escapes, which could bring back what was cleaned away.
	if u, err := url.Parse(addr); err == nil && plainHost.MatchString(u.Hostname()) {
		return u.Hostname()
	}
	return "[web address]"
}
