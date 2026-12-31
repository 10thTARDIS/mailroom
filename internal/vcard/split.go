// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"bytes"
	"strings"
)

// Split cuts a file of many cards into one piece for each, for Parse. What is
// outside a card is counted in stray, blank lines aside. each may keep its piece;
// an error of it ends the split.
//
// A card without an END is a piece too, up to the next BEGIN or the end of the file,
// and Parse refuses it. So one broken card costs no other.
func Split(raw []byte, each func(card []byte) error) (stray int, err error) {
	start, depth := -1, 0
	at := 0
	for rest := raw; len(rest) > 0; {
		var line []byte
		line, rest = nextLine(rest)
		here := at
		at += len(line)
		head, value, _ := bytes.Cut(bytes.TrimPrefix(line, utf8BOM), []byte(":"))
		name := ""
		if len(head) <= 8 && strings.EqualFold(string(bytes.TrimSpace(value)), "VCARD") {
			name = strings.ToUpper(string(bytes.TrimSpace(head)))
		}
		switch {
		case name == "BEGIN" && start < 0:
			start, depth = here, 1
		case name == "BEGIN" && agentBefore(raw[start:here]):
			// 2.1 can have a card in a card, right after AGENT.
			depth++
		case name == "BEGIN":
			if err := each(raw[start:here:here]); err != nil {
				return stray, err
			}
			start, depth = here, 1
		case name == "END" && start >= 0:
			if depth--; depth > 0 {
				continue
			}
			if err := each(raw[start:at:at]); err != nil {
				return stray, err
			}
			start = -1
		case start < 0 && len(bytes.TrimSpace(line)) > 0:
			stray++
		}
	}
	if start >= 0 {
		return stray, each(raw[start:])
	}
	return stray, nil
}

// agentBefore is whether the last line that is not blank is AGENT with no value.
func agentBefore(b []byte) bool {
	b = bytes.TrimSpace(b)
	if len(b) > 200 {
		b = b[len(b)-200:]
	}
	line := strings.ToUpper(string(b[bytes.LastIndexByte(b, '\n')+1:]))
	return strings.HasPrefix(line, "AGENT") && strings.HasSuffix(line, ":")
}
