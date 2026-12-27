// SPDX-License-Identifier: AGPL-3.0-only

// Package servertext is the words the server itself says to a person: the
// sign-in, error and app-approval pages and the emails Mailroom sends.
//
// ONE CATALOG, NOT TWO. The words live in the web app's locale files
// (web/src/app/locales/*.ts), the single place a translator works. The server
// reads catalog.gen.json, which scripts/gen-server-catalog.mjs derives from those
// files (only the keys the server uses, plus the pseudo-locale), and a CI check
// fails when the generated file is stale. There is no hand-kept second copy.
//
// Negotiation mirrors the web app's (web/src/app/i18n.ts negotiateLocale): the
// user's synced setting (DeskPreferences.language), then the request's
// Accept-Language, then English. A key a language does not have falls back to
// English one key at a time, so a half-translated language is usable.
package servertext

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/text/language"
)

//go:embed catalog.gen.json
var catalogJSON []byte

// Pseudo is the development locale's tag. It is not a language: a browser's
// Accept-Language never selects it, only the user's setting or the page's dev flag.
const Pseudo = "pseudo"

// English is the source language and the last fallback.
const English = "en"

var catalogs = mustLoad(catalogJSON)

func mustLoad(raw []byte) map[string]map[string]string {
	var c map[string]map[string]string
	if err := json.Unmarshal(raw, &c); err != nil {
		panic(fmt.Sprintf("servertext: catalog.gen.json is not valid: %v", err))
	}
	if len(c[English]) == 0 {
		panic("servertext: catalog.gen.json has no English catalog")
	}
	return c
}

// Register adds a catalog for tag (replacing one of that name) and returns a
// function that removes it. It exists for tests, to speak a language the build does
// not ship; the server itself never calls it. It is not safe for concurrent use
// with rendering.
func Register(tag string, c map[string]string) (restore func()) {
	prev, had := catalogs[tag]
	catalogs[tag] = c
	return func() {
		if had {
			catalogs[tag] = prev
		} else {
			delete(catalogs, tag)
		}
	}
}

// Available is every locale the server can speak: English, the pseudo-locale and
// one per translated language file, sorted.
func Available() []string {
	out := make([]string, 0, len(catalogs))
	for k := range catalogs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Keys is every key of the English server catalog, sorted.
func Keys() []string {
	out := make([]string, 0, len(catalogs[English]))
	for k := range catalogs[English] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Locale speaks one language. The zero value speaks English.
type Locale struct{ tag string }

// EnglishLocale is English.
var EnglishLocale = Locale{tag: English}

// Tag is the catalog in use: "en", a translation's tag, or "pseudo".
func (l Locale) Tag() string {
	if l.tag == "" {
		return English
	}
	return l.tag
}

// HTMLLang is the value for <html lang>: the pseudo-locale is English text.
func (l Locale) HTMLLang() string {
	if l.Tag() == Pseudo {
		return English
	}
	return l.Tag()
}

// T is the text for key with {name} parameters filled from kv (name, value, ...).
// A key this language lacks is English; a key English lacks is the key itself,
// which a test reports.
func (l Locale) T(key string, kv ...string) string {
	return fill(l.raw(key), kv)
}

// Has reports whether the English catalog defines key.
func Has(key string) bool {
	_, ok := catalogs[English][key]
	return ok
}

// H is the text for key as markup for an element's text, parameters escaped. It is
// what a template calls for a fixed sentence: the catalog string is escaped like
// any text, and an apostrophe is left as it is (it needs no escaping in element
// text, and a template's own static text would not escape it either).
func (l Locale) H(key string, kv ...string) template.HTML {
	esc := make([]string, len(kv))
	for i, v := range kv {
		if i%2 == 1 {
			v = template.HTMLEscapeString(v)
		}
		esc[i] = v
	}
	return template.HTML(fill(escText(l.raw(key)), esc))
}

// escText escapes text for an element's content: &, < and > only.
var escText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

func (l Locale) raw(key string) string {
	if s, ok := catalogs[l.Tag()][key]; ok {
		return s
	}
	if s, ok := catalogs[English][key]; ok {
		return s
	}
	return key
}

func fill(raw string, kv []string) string {
	if len(kv) == 0 {
		return raw
	}
	params := make(map[string]string, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		params[kv[i]] = kv[i+1]
	}
	return paramRe.ReplaceAllStringFunc(raw, func(m string) string {
		if v, ok := params[m[1:len(m)-1]]; ok {
			return v
		}
		return m
	})
}

var paramRe = regexp.MustCompile(`\{\w+\}`)

// Arg is one parameter of a sentence that carries markup around it.
type Arg struct {
	name string
	html template.HTML
}

// Text is a plain value, escaped.
func Text(name, v string) Arg { return Arg{name, template.HTML(template.HTMLEscapeString(v))} }

// Strong is a value shown in bold.
func Strong(name, v string) Arg {
	return Arg{name, template.HTML("<strong>" + template.HTMLEscapeString(v) + "</strong>")}
}

// Code is a value shown as code.
func Code(name, v string) Arg {
	return Arg{name, template.HTML("<code>" + template.HTMLEscapeString(v) + "</code>")}
}

// Span is a value in a span of the given class (a fixed class name, not input).
func Span(name, class, v string) Arg {
	return Arg{name, template.HTML(`<span class="` + template.HTMLEscapeString(class) + `">` + template.HTMLEscapeString(v) + "</span>")}
}

// Raw is markup the caller already built from escaped parts.
func Raw(name string, h template.HTML) Arg { return Arg{name, h} }

// HTML is the text for key as safe markup: the catalog string is escaped, and each
// {name} is replaced by its Arg's markup. A catalog string is never trusted as HTML.
func (l Locale) HTML(key string, args ...Arg) template.HTML {
	raw := escText(l.raw(key))
	by := make(map[string]template.HTML, len(args))
	for _, a := range args {
		by[a.name] = a.html
	}
	var b bytes.Buffer
	b.Grow(len(raw))
	rest := raw
	for {
		loc := paramRe.FindStringIndex(rest)
		if loc == nil {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:loc[0]])
		name := rest[loc[0]+1 : loc[1]-1]
		if h, ok := by[name]; ok {
			b.WriteString(string(h))
		} else {
			b.WriteString(rest[loc[0]:loc[1]])
		}
		rest = rest[loc[1]:]
	}
	return template.HTML(b.String())
}

// CanonicalTag is tag in canonical BCP 47 form ("pt-br" is "pt-BR"), or false when
// it is not a well-formed tag. The pseudo-locale is not a BCP 47 tag and is
// handled by the callers that accept it.
func CanonicalTag(tag string) (string, bool) {
	if tag == "" || len(tag) > 35 || !tagShape.MatchString(tag) {
		return "", false
	}
	t, err := language.Parse(tag)
	if err != nil {
		return "", false
	}
	return t.String(), true
}

var tagShape = regexp.MustCompile(`^[A-Za-z0-9]+(-[A-Za-z0-9]+)*$`)

// ValidSetting is whether s may be stored as a user's language: a canonical
// BCP 47 tag exactly as CanonicalTag writes it, or the pseudo-locale.
func ValidSetting(s string) bool {
	if s == Pseudo {
		return true
	}
	c, ok := CanonicalTag(s)
	return ok && c == s
}

// Negotiate picks the locale: the user's setting, then each Accept-Language
// range in the order the browser prefers them, then English. A tag matches an
// available locale exactly (case blind) or by its language ("fr-CA" takes "fr").
// Accept-Language never selects the pseudo-locale.
func Negotiate(setting, acceptLanguage string) Locale {
	return negotiate(setting, acceptLanguage, Available())
}

func negotiate(setting, acceptLanguage string, available []string) Locale {
	find := func(tag string) string {
		lower := strings.ToLower(tag)
		for _, a := range available {
			if strings.ToLower(a) == lower {
				return a
			}
		}
		base := strings.SplitN(lower, "-", 2)[0]
		for _, a := range available {
			if strings.ToLower(a) == base {
				return a
			}
		}
		return ""
	}
	if setting != "" && setting != "auto" {
		tag := setting
		if setting != Pseudo {
			tag, _ = CanonicalTag(setting)
		}
		if tag != "" {
			if hit := find(tag); hit != "" {
				return Locale{tag: hit}
			}
		}
	}
	for _, raw := range acceptedTags(acceptLanguage) {
		tag, ok := CanonicalTag(raw)
		if !ok {
			continue
		}
		if hit := find(tag); hit != "" && hit != Pseudo {
			return Locale{tag: hit}
		}
	}
	return EnglishLocale
}

// acceptedTags is the language ranges of an Accept-Language header, best first:
// by weight, then in the order written. A range with weight 0 is refused by the
// browser and is dropped; one that is malformed is skipped, not an error.
func acceptedTags(header string) []string {
	type ranged struct {
		tag string
		q   float64
	}
	var rs []ranged
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(part, ";")
		tag := strings.TrimSpace(fields[0])
		if tag == "" || tag == "*" {
			continue
		}
		q := 1.0
		for _, f := range fields[1:] {
			f = strings.TrimSpace(f)
			if strings.HasPrefix(f, "q=") {
				if v, err := strconv.ParseFloat(f[2:], 64); err == nil {
					q = v
				} else {
					q = 0
				}
			}
		}
		if q > 0 {
			rs = append(rs, ranged{tag, q})
		}
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].q > rs[j].q })
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.tag
	}
	return out
}

// FromRequest negotiates for a request. setting is the signed-in user's saved
// language ("" when there is none or no user yet).
func FromRequest(r *http.Request, setting string) Locale {
	return Negotiate(setting, r.Header.Get("Accept-Language"))
}

// DevFlag is the development flag on a page address, the same one the web app
// reads: ?pseudo, or ?locale=<tag>. It is a setting for a page with no signed-in
// user, so the pseudo-locale can be seen on the sign-in page. It selects among
// the embedded catalogs only and is never echoed.
func DevFlag(r *http.Request) string {
	q := r.URL.Query()
	if q.Has("pseudo") {
		return Pseudo
	}
	return q.Get("locale")
}
