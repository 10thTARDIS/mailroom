// SPDX-License-Identifier: AGPL-3.0-only

package linkcheck

import (
	"strings"
	"unicode"

	"mailroom/internal/senderwarn"
)

// confusableLabels reports whether any label of a Unicode host is a visual
// hazard, by two structural tests that need no known domain:
//
//  1. the label mixes scripts (per Unicode script, ignoring Common and
//     Inherited); and
//  2. the label is a single NON-Latin script made only of letters that
//     senderwarn.Skeleton maps to Latin ones, so the whole label reads as a
//     Latin word ("аррӏе" in Cyrillic).
//
// ⚠ A single-script IDN is NOT flagged by either test unless every letter in
// it is a Latin lookalike: "россия" has letters (и, я) that are not, and a
// legitimate internationalised domain is never accused. Han, Hiragana,
// Katakana, Bopomofo and Hangul are one script group, and Latin beside them is
// ordinary (Japanese and Chinese domains carry Latin), so neither mixes.
func confusableLabels(unicodeHost string) bool {
	for _, label := range strings.Split(unicodeHost, ".") {
		if confusableLabel(label) {
			return true
		}
	}
	return false
}

func confusableLabel(label string) bool {
	scripts := map[string]bool{}
	letters, lookalikes := 0, 0
	for _, r := range label {
		if !unicode.IsLetter(r) {
			continue
		}
		s := scriptOf(r)
		if s == "" {
			continue
		}
		scripts[s] = true
		letters++
		if s != "Latin" && isLatinLookalike(r) {
			lookalikes++
		}
	}
	if scripts["CJK"] {
		delete(scripts, "Latin")
	}
	if len(scripts) > 1 {
		return true
	}
	return letters > 0 && lookalikes == letters
}

// isLatinLookalike is true for a rune Skeleton maps to a plain ASCII letter.
func isLatinLookalike(r rune) bool {
	s := senderwarn.Skeleton(string(r))
	return len(s) == 1 && s[0] < 0x80 && string(r) != s
}

// scriptOf names the Unicode script of a letter, "CJK" for the East Asian
// group, or "" for Common/Inherited and unknown.
func scriptOf(r rune) string {
	if r < 0x80 {
		return "Latin"
	}
	for name, tab := range unicode.Scripts {
		if name == "Common" || name == "Inherited" {
			continue
		}
		if unicode.Is(tab, r) {
			switch name {
			case "Han", "Hiragana", "Katakana", "Bopomofo", "Hangul":
				return "CJK"
			}
			return name
		}
	}
	return ""
}
