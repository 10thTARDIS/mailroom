// SPDX-License-Identifier: AGPL-3.0-only

package servertext

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func withCatalog(t *testing.T, tag string, c map[string]string) {
	t.Helper()
	catalogs[tag] = c
	t.Cleanup(func() { delete(catalogs, tag) })
}

func TestNegotiate(t *testing.T) {
	withCatalog(t, "de", map[string]string{"signin.heading": "Anmelden"})
	withCatalog(t, "pt-BR", map[string]string{"signin.heading": "Entrar"})
	cases := []struct {
		name, setting, header, want string
	}{
		{"nothing at all is English", "", "", "en"},
		{"the saved setting wins over the browser", "de", "pt-BR,en;q=0.8", "de"},
		{"no setting follows the browser", "", "de", "de"},
		{"the browser's order and weights decide", "", "fr;q=0.4, pt-BR;q=0.9, de;q=0.5", "pt-BR"},
		{"a regional tag takes its language", "", "de-AT", "de"},
		{"matching ignores case", "", "pt-br", "pt-BR"},
		{"a language with no words falls to the next", "", "fr, de;q=0.5", "de"},
		{"nothing available is English", "", "fr, ja", "en"},
		{"a setting we cannot match defers to the browser", "fr", "de", "de"},
		{"auto defers to the browser", "auto", "de", "de"},
		{"garbage is skipped", "!!", "###, de", "de"},
		{"the pseudo-locale comes from the setting", "pseudo", "de", "pseudo"},
		{"a browser never selects the pseudo-locale", "", "pseudo, de", "de"},
	}
	for _, c := range cases {
		if got := Negotiate(c.setting, c.header).Tag(); got != c.want {
			t.Errorf("%s: Negotiate(%q, %q) = %q, want %q", c.name, c.setting, c.header, got, c.want)
		}
	}
}

func TestPerKeyFallbackToEnglish(t *testing.T) {
	withCatalog(t, "de", map[string]string{"signin.heading": "Anmelden"})
	de := Negotiate("de", "")
	if got := de.T("signin.heading"); got != "Anmelden" {
		t.Errorf("a translated key = %q", got)
	}
	// This key is not in the German fixture: English, not the key and not empty.
	if got, want := de.T("signin.tagline"), EnglishLocale.T("signin.tagline"); got != want || got == "" || got == "signin.tagline" {
		t.Errorf("an untranslated key = %q, want the English %q", got, want)
	}
	if got := de.T("no.such.key"); got != "no.such.key" {
		t.Errorf("a key nobody defines is shown as itself so a test can see it, got %q", got)
	}
}

func TestParamsAndMarkup(t *testing.T) {
	if got := EnglishLocale.T("server.consent.heading", "client", "A & B"); got != "Approve A & B?" {
		t.Errorf("T leaves escaping to the template, got %q", got)
	}
	got := string(EnglishLocale.HTML("server.consent.verified", Strong("client", "<b>x</b>"), Strong("host", "h.example.com")))
	if got != "<strong>&lt;b&gt;x&lt;/b&gt;</strong> from <strong>h.example.com</strong> wants to use your mail." {
		t.Errorf("HTML did not escape a value or wrap it: %s", got)
	}
	// The catalog string itself is never trusted as markup.
	withCatalog(t, "xx", map[string]string{"signin.heading": "<script>alert(1)</script> {a}"})
	if got := string(Locale{tag: "xx"}.HTML("signin.heading", Text("a", "ok"))); strings.Contains(got, "<script") {
		t.Errorf("catalog text reached the page as markup: %s", got)
	}
	if got := string(Locale{tag: "xx"}.H("signin.heading", "a", "<i>")); strings.Contains(got, "<script") || strings.Contains(got, "<i>") {
		t.Errorf("H let markup through: %s", got)
	}
}

func TestCanonicalTagAndSetting(t *testing.T) {
	ok := map[string]string{"de": "de", "pt-br": "pt-BR", "zh-hant-tw": "zh-Hant-TW", "en-GB": "en-GB"}
	for in, want := range ok {
		if got, valid := CanonicalTag(in); !valid || got != want {
			t.Errorf("CanonicalTag(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{"", "english", "en_US", "en-", "-en", "de de", strings.Repeat("a", 40), "1", "x"} {
		if got, valid := CanonicalTag(bad); valid {
			t.Errorf("CanonicalTag(%q) = %q accepted", bad, got)
		}
	}
	// A stored setting is exactly canonical, or the pseudo-locale.
	for in, want := range map[string]bool{"de": true, "pt-BR": true, "pseudo": true, "pt-br": false, "": false, "xx yy": false} {
		if got := ValidSetting(in); got != want {
			t.Errorf("ValidSetting(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestDevFlagAndHTMLLang(t *testing.T) {
	if got := DevFlag(httptest.NewRequest("GET", "/x?pseudo", nil)); got != Pseudo {
		t.Errorf("?pseudo = %q", got)
	}
	if got := DevFlag(httptest.NewRequest("GET", "/x?locale=de", nil)); got != "de" {
		t.Errorf("?locale=de = %q", got)
	}
	if got := (Locale{tag: Pseudo}).HTMLLang(); got != "en" {
		t.Errorf("the pseudo-locale is English text, <html lang> = %q", got)
	}
	if got := (Locale{}).Tag(); got != "en" {
		t.Errorf("the zero Locale = %q", got)
	}
}

// Every catalog the server embeds has English's keys' parameters, and the
// pseudo-locale covers every English key: a key added to English reaches the pseudo
// copy, so the pseudo-locale test can see every surface.
func TestEmbeddedCatalogShape(t *testing.T) {
	paramsOf := func(s string) string {
		ps := paramRe.FindAllString(s, -1)
		sortStrings(ps)
		return strings.Join(ps, ",")
	}
	for tag, c := range catalogs {
		for k, v := range c {
			en, ok := catalogs[English][k]
			if !ok {
				t.Errorf("%s has key %q English does not", tag, k)
				continue
			}
			if paramsOf(en) != paramsOf(v) {
				t.Errorf("%s %q: params {%s} differ from English {%s}", tag, k, paramsOf(v), paramsOf(en))
			}
		}
	}
	if len(catalogs[Pseudo]) != len(catalogs[English]) {
		t.Errorf("the pseudo catalog has %d keys, English %d", len(catalogs[Pseudo]), len(catalogs[English]))
	}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Every catalog key the Go code names exists, and every server key in the catalog
// is named by some Go code. This replaces the old test that compared a hand-kept
// Go map with the web catalog: the words are generated now, so what is left to
// check is that code and catalog still mean the same keys. A literal ending in "."
// is a prefix the code appends a name to ("apiKeys.scope." + scope).
func TestEveryKeyIsUsedAndDefined(t *testing.T) {
	lit := regexp.MustCompile(`"((?:signin|server|apiKeys)\.[A-Za-z0-9_.:]*)"`)
	used := map[string]string{}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "testdata", ".git", "servertext":
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, m := range lit.FindAllStringSubmatch(string(src), -1) {
			used[m[1]] = path
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) < 40 {
		t.Fatalf("found only %d key references in the Go source: the walk or the pattern is wrong", len(used))
	}
	covered := map[string]bool{}
	for ref, file := range used {
		if strings.HasSuffix(ref, ".") {
			n := 0
			for k := range catalogs[English] {
				if strings.HasPrefix(k, ref) {
					covered[k] = true
					n++
				}
			}
			if n == 0 {
				t.Errorf("%s names the prefix %q and the catalog has no key under it", file, ref)
			}
			continue
		}
		if _, ok := catalogs[English][ref]; !ok {
			// Only keys the server catalog is meant to hold; "apiKeys.*" literals elsewhere are not ours.
			if strings.HasPrefix(ref, "apiKeys.") {
				continue
			}
			t.Errorf("%s names the key %q and the catalog does not define it", file, ref)
			continue
		}
		covered[ref] = true
	}
	for k := range catalogs[English] {
		if !covered[k] {
			t.Errorf("the catalog has the server key %q and no Go code uses it", k)
		}
	}
}
