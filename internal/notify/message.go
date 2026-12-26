// SPDX-License-Identifier: AGPL-3.0-only

package notify

import "strings"

// WHAT A NOTIFICATION MAY SAY ABOUT ONE MESSAGE (#365, ADR-073 section 2). The sender
// and the subject are text from a stranger, shown outside the app on a locked screen,
// where nothing else is there to check them against. The rules are the message list's own
// (packages/client-core/src/hostileText.ts, senderIdentity), because a name that the list
// does not trust must not look trustworthy here.

const (
	maxSender  = 80
	maxSubject = 200
)

// isBidiControl reports the characters that change the direction of the text after them:
// U+202A to U+202E and U+2066 to U+2069. The single-character hints U+200E and U+200F
// stay: they are part of correct Arabic and Hebrew names.
func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// clean removes direction controls and turns every run of white space and control
// characters, line breaks included, into one space.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case isBidiControl(r):
			return -1
		case r < 0x20 || r == 0x7F || (r >= 0x80 && r < 0xA0):
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	return strings.Join(strings.Fields(s), " ")
}

// cut shortens s to at most limit characters, the ellipsis included.
func cut(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimRight(string(r[:limit-1]), " ") + "…"
}

// SenderLine is the sender as a notification's title: the name, or the address when there
// is no name. The address is shown with the name when the name could be taken for someone
// else: it contains "@", or it carried direction controls. "" when the message names
// nobody.
//
// When both do not fit, the NAME is cut. Cutting the end of the line would let a long
// name push the address off the screen, which is the one thing the rule is there to show.
// An address too long by itself keeps its end, where the domain is.
func SenderLine(name, address string) string {
	crafted := strings.IndexFunc(name, isBidiControl) >= 0
	name, address = clean(name), clean(address)
	switch {
	case address == "":
		return cut(name, maxSender)
	case name == "":
		return cutStart(address, maxSender)
	case !crafted && !strings.Contains(name, "@"):
		return cut(name, maxSender)
	}
	const minName = 12
	address = cutStart(address, maxSender-minName-3)
	return cut(name, maxSender-len([]rune(address))-3) + " <" + address + ">"
}

// cutStart is cut from the other end.
func cutStart(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return "…" + string(r[len(r)-limit+1:])
}

// SubjectLine is the subject as a notification's text. "" when there is none.
func SubjectLine(subject string) string { return cut(clean(subject), maxSubject) }
