// SPDX-License-Identifier: AGPL-3.0-only

// Package pseudotest checks that a server-rendered surface says everything it
// says through the catalog. Render the surface in the pseudo-locale (every letter
// accented, lengthened, {params} kept) and every phrase that is still plain
// English was written into the code instead of the catalog.
//
// Values that come from outside the catalog (a client's name, a scope name, a
// host, a device name) are plain by nature; the caller names them as allowed.
// Nothing here is a substitute for reading the surface: it finds hard-coded words,
// not wrong translations.
package pseudotest

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

var letters = regexp.MustCompile(`[A-Za-z]`)

// Product names that are the same in every language.
var brand = map[string]bool{"Mailroom": true, "M": true}

// allowedText is whether s has no plain words in it. The pseudo transform turns
// EVERY ASCII letter into an accented one, so once the named outside values are
// taken out, a phrase that went through the catalog holds no ASCII letter at all.
// Checking the letters rather than "some accented letter is present" matters: a
// hard-coded sentence sitting next to a translated one in the same element would
// pass the weaker check.
func allowedText(s string, allowed []string) bool {
	if brand[s] {
		return true
	}
	rest := s
	for _, a := range allowed {
		if a != "" {
			rest = strings.ReplaceAll(rest, a, "")
		}
	}
	return !letters.MatchString(rest)
}

// HTMLProblems lists the phrases of a rendered page that are plain English: its
// text, its <title>, and the labels in its attributes (aria-label, title,
// placeholder, alt). Each of allowed is a value that is supposed to be plain.
func HTMLProblems(page string, allowed ...string) []string {
	var out []string
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return []string{"the page does not parse: " + err.Error()}
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.TextNode:
			parent := ""
			if n.Parent != nil {
				parent = n.Parent.Data
			}
			if parent == "style" || parent == "script" {
				return
			}
			if t := strings.Join(strings.Fields(n.Data), " "); t != "" && !allowedText(t, allowed) {
				out = append(out, fmt.Sprintf("plain text in <%s>: %q", parent, t))
			}
		case html.ElementNode:
			for _, a := range n.Attr {
				switch a.Key {
				case "aria-label", "title", "placeholder", "alt":
					if v := strings.Join(strings.Fields(a.Val), " "); v != "" && !allowedText(v, allowed) {
						out = append(out, fmt.Sprintf("plain %s on <%s>: %q", a.Key, n.Data, v))
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// TextProblems is HTMLProblems for plain text (an email's subject and body):
// each non-empty line must be pseudo-transformed apart from the allowed values.
func TextProblems(text string, allowed ...string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if l := strings.TrimSpace(line); l != "" && !allowedText(l, allowed) {
			out = append(out, fmt.Sprintf("plain line: %q", l))
		}
	}
	return out
}

// AssertHTML fails the test for each phrase of page that skipped the catalog.
func AssertHTML(t *testing.T, surface, page string, allowed ...string) {
	t.Helper()
	if len(page) < 200 {
		t.Fatalf("%s: the page is only %d bytes, so nothing was checked: %q", surface, len(page), page)
	}
	for _, p := range HTMLProblems(page, allowed...) {
		t.Errorf("%s: %s", surface, p)
	}
}

// AssertText fails the test for each line of text that skipped the catalog.
func AssertText(t *testing.T, surface, text string, allowed ...string) {
	t.Helper()
	if strings.TrimSpace(text) == "" {
		t.Fatalf("%s: there is no text, so nothing was checked", surface)
	}
	for _, p := range TextProblems(text, allowed...) {
		t.Errorf("%s: %s", surface, p)
	}
}
