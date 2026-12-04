// SPDX-License-Identifier: AGPL-3.0-only

package sieve

import "strings"

// Quote renders a Sieve quoted string (RFC 5228 §2.4.2): backslash and double
// quote are escaped. Callers pass single-line values only; every value that a
// user typed reaches a generated script through this function (or QuoteList,
// or a dot-stuffed text: block), never by concatenation.
func Quote(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

// QuoteList renders a Sieve string list.
func QuoteList(vs []string) string {
	q := make([]string, len(vs))
	for i, v := range vs {
		q[i] = Quote(v)
	}
	return "[" + strings.Join(q, ", ") + "]"
}

// QuoteSuffixPattern renders the :matches pattern "*" + v (anything ending in
// v) as a quoted string, v being LITERAL text: the wildcards "*" and "?" and
// the escape character inside v are backslash-escaped first (RFC 5228 §2.7.1),
// then the whole is quoted. Without it a user's "*" would match everything.
func QuoteSuffixPattern(v string) string {
	return Quote("*" + strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`).Replace(v))
}
