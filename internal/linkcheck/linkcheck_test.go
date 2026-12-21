// SPDX-License-Identifier: AGPL-3.0-only

package linkcheck

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func signalsOf(r Result) []Signal {
	var out []Signal
	for _, f := range r.Findings {
		out = append(out, f.Signal)
	}
	return out
}

func check(t *testing.T, c Checker, href, text string) Result {
	t.Helper()
	return c.Check(Link{Href: href, Text: text, Anchor: text != ""})
}

var known = NewKnown([]string{"paypal.com", "mail.example.org", "bankofexample.com"})

func TestEachSignalFiresOnItsSeededCase(t *testing.T) {
	c := Checker{Known: known}
	cases := []struct {
		name, href, text string
		want             Signal
	}{
		{"userinfo", "https://bankofexample.com@evil.test/login", "", UserInfo},
		{"userinfo with password", "https://user:pw@host.test/", "", UserInfo},
		{"lookalike digit", "https://paypa1.com/signin", "", LookalikeKnown},
		{"text mismatch narrow", "https://evil.test/x", "https://bankofexample.com/account", TextMismatch},
		{"confusable mixed script", "https://pаypal.test/", "", ConfusableHost}, // Cyrillic a inside a Latin label
		{"punycode", "https://xn--mnchen-3ya.example/", "", Punycode},
		{"ip decimal", "http://2130706433/", "", IPLiteral},
		{"ip v6", "https://[2001:db8::1]/", "", IPLiteral},
		{"insecure", "http://newsletter.example/", "", Insecure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := check(t, c, tc.href, tc.text)
			if !r.Parsed {
				t.Fatalf("not parsed: %q", tc.href)
			}
			if !r.Has(tc.want) {
				t.Fatalf("%q: want %s, got %v", tc.href, tc.want, signalsOf(r))
			}
		})
	}
}

func TestLookalikeResemblesAndExactIsNotALookalike(t *testing.T) {
	c := Checker{Known: known}
	r := check(t, c, "https://www.paypa1.com/", "")
	if len(r.Findings) == 0 || r.Findings[0].Signal != LookalikeKnown || r.Findings[0].Resembles != "paypal.com" {
		t.Fatalf("want lookalike of paypal.com, got %+v", r.Findings)
	}
	for _, href := range []string{"https://paypal.com/", "https://www.paypal.com/x", "https://mail.example.org/"} {
		if r := check(t, c, href, ""); r.Has(LookalikeKnown) {
			t.Errorf("%s must not be a lookalike of itself", href)
		}
	}
	// A subdomain of a known domain is that domain, not an imitation of it.
	if check(t, c, "https://news.bankofexample.com/", "").Has(LookalikeKnown) {
		t.Error("subdomain of a known domain flagged")
	}
}

func TestOrdinaryLinksProduceNoPreciseSignals(t *testing.T) {
	c := Checker{Known: known}
	precise := []Signal{UserInfo, LookalikeKnown, TextMismatch, ConfusableHost, IPLiteral}
	cases := []struct{ href, text string }{
		// Click-tracked newsletter: text names one domain, href another. Broad
		// mismatch, but NOT the narrow form (the text's domain is not known).
		{"https://click.esp-mail.test/r/abc123", "https://shop.example.com/sale"},
		{"https://click.esp-mail.test/r/abc123", "Read more"},
		{"https://click.esp-mail.test/r/abc123", "www.shop.example.com"},
		// Text is a known domain and the href is the SAME registrable domain.
		{"https://www.bankofexample.com/statements", "bankofexample.com"},
		{"https://login.bankofexample.com/", "https://www.bankofexample.com/login"},
		// Legitimate IDNs: Latin with diacritics, all-Cyrillic, Han, Han+Latin.
		{"https://münchen.example/", ""},
		{"https://xn--mnchen-3ya.example/", ""},
		{"https://россия.example/", ""},
		{"https://中文.example/", ""},
		{"https://中文abc.example/", ""},
		{"https://テスト.example/", ""},
		{"https://www.example.com:8443/path?x=1#y", ""},
		{"https://123.example.com/", ""},
		{"mailto:someone@example.com", ""},
	}
	for _, tc := range cases {
		r := check(t, c, tc.href, tc.text)
		for _, s := range precise {
			if r.Has(s) {
				t.Errorf("%q text %q: precise signal %s fired", tc.href, tc.text, s)
			}
		}
	}
}

func TestSchemeSignals(t *testing.T) {
	c := Checker{}
	if !check(t, c, "http://example.com/", "").Has(Insecure) {
		t.Error("http must be insecure")
	}
	if check(t, c, "https://example.com/", "").Has(Insecure) {
		t.Error("https must not be insecure")
	}
	// Protocol-relative is pinned to https, as the sanitizer does.
	r := check(t, c, "//example.com/x", "")
	if !r.Parsed || r.Has(Insecure) || r.ASCIIHost != "example.com" {
		t.Errorf("protocol-relative: %+v", r)
	}
	if check(t, c, "HTTP://EXAMPLE.com/", "").Has(Insecure) == false {
		t.Error("scheme is case-insensitive")
	}
}

func TestPunycodeIsInformationalAndDecodes(t *testing.T) {
	r := check(t, Checker{}, "https://xn--mnchen-3ya.example/", "")
	if !r.Has(Punycode) || r.Has(ConfusableHost) {
		t.Fatalf("got %v", signalsOf(r))
	}
	if r.Host != "münchen.example" {
		t.Errorf("display host %q", r.Host)
	}
	// The same host written in Unicode is also punycode on the wire.
	if !check(t, Checker{}, "https://münchen.example/", "").Has(Punycode) {
		t.Error("Unicode form of an IDN must report punycode")
	}
	if check(t, Checker{}, "https://munchen.example/", "").Has(Punycode) {
		t.Error("plain ASCII host reported as punycode")
	}
}

func TestConfusableHostWholeLabelAndMixed(t *testing.T) {
	c := Checker{}
	// A whole label of Cyrillic letters that all have Latin twins reads as "cap".
	if !check(t, c, "https://сар.example/", "").Has(ConfusableHost) {
		t.Error("an all-lookalike Cyrillic label must be flagged")
	}
	if !check(t, c, "https://pаypal.example/", "").Has(ConfusableHost) {
		t.Error("Latin+Cyrillic in one label must be flagged")
	}
	// Different labels in different scripts are each single-script.
	if check(t, c, "https://россия.中文.example/", "").Has(ConfusableHost) {
		t.Error("single-script labels must not be flagged")
	}
}

func TestIPForms(t *testing.T) {
	yes := []string{
		"http://127.0.0.1/", "http://2130706433/", "http://0x7f000001/", "http://0177.0.0.1/",
		"http://0x7f.1/", "http://[::1]/", "https://[2001:db8::1]:8443/", "http://192.168.1.1./",
	}
	no := []string{
		"http://123.example/", "http://example.123/x", "http://1.2.3.4.5/", "http://256.1.1.1/",
		"http://999999999999/",
	}
	for _, h := range yes {
		if r := check(t, Checker{}, h, ""); !r.Has(IPLiteral) {
			t.Errorf("%s should be an ipLiteral (got %+v)", h, r)
		}
	}
	for _, h := range no {
		if r := check(t, Checker{}, h, ""); r.Has(IPLiteral) {
			t.Errorf("%s must not be an ipLiteral", h)
		}
	}
}

func TestBrowserReadsAuthorityLikeThis(t *testing.T) {
	c := Checker{}
	cases := []struct {
		href, host string
		userinfo   bool
	}{
		{"https://bankofexample.com@evil.test/", "evil.test", true},
		{"https://evil.test\\@bankofexample.com/", "evil.test", false}, // backslash ends the authority
		{"https:\\\\evil.test/x", "evil.test", false},
		{"https:/evil.test/x", "evil.test", false},
		{"https://\tevil.te\nst/x", "evil.test", false}, // tab/LF stripped
		{"  https://EVIL.test./x  ", "evil.test", false},
		{"https://evil.test:8443/x", "evil.test", false},
		{"https://a@b@evil.test/x", "evil.test", true},
	}
	for _, tc := range cases {
		r := check(t, c, tc.href, "")
		if !r.Parsed || r.Host != tc.host || r.Has(UserInfo) != tc.userinfo {
			t.Errorf("%q: parsed=%v host=%q userinfo=%v", tc.href, r.Parsed, r.Host, r.Has(UserInfo))
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "https://", "https://[::1", "https://ex ample.com/", "ftp://example.com/", "#frag", "/relative"} {
		if check(t, c, bad, "").Parsed {
			t.Errorf("%q must not parse as an http link", bad)
		}
	}
}

func TestTextMismatch(t *testing.T) {
	c := Checker{Known: known}
	cases := []struct {
		name, href, text string
		narrow, broad    bool
	}{
		{"known text, foreign href", "https://evil.test/", "bankofexample.com", true, true},
		{"known text with scheme and path", "https://evil.test/", "https://www.bankofexample.com/login", true, true},
		{"unknown text, foreign href (click tracker)", "https://click.esp.test/r", "shop.example.com", false, true},
		{"same registrable domain", "https://login.bankofexample.com/", "www.bankofexample.com", false, false},
		{"ordinary words", "https://evil.test/", "Read more", false, false},
		{"sentence containing a domain", "https://evil.test/", "Visit bankofexample.com now", false, false},
		{"email address text", "https://evil.test/", "help@bankofexample.com", false, false},
		{"no dot", "https://evil.test/", "bank", false, false},
		{"both known", "https://paypal.com/", "bankofexample.com", false, true},
		{"text on a non-ICANN suffix", "https://evil.test/", "something.invalidtld", false, false},
	}
	for _, tc := range cases {
		r := check(t, c, tc.href, tc.text)
		if r.Has(TextMismatch) != tc.narrow || r.Has(TextMismatchBroad) != tc.broad {
			t.Errorf("%s: narrow=%v broad=%v, want %v/%v", tc.name, r.Has(TextMismatch), r.Has(TextMismatchBroad), tc.narrow, tc.broad)
		}
	}
	// A plain-text URL has no anchor text and so never mismatches.
	if r := c.Check(Link{Href: "https://evil.test/"}); r.Has(TextMismatch) || r.Has(TextMismatchBroad) {
		t.Error("a bare URL has no text to mismatch")
	}
}

func TestNoKnownDomainsKeepsKnownSignalsSilent(t *testing.T) {
	c := Checker{}
	r := check(t, c, "https://paypa1.com/", "paypal.com")
	if r.Has(LookalikeKnown) || r.Has(TextMismatch) {
		t.Fatalf("known-dependent signals fired with no known domains: %v", signalsOf(r))
	}
}

func TestKnownIsDeterministicAndNormalises(t *testing.T) {
	a := NewKnown([]string{"PayPal.com.", "pay-pal.com", "paypa1.com", "", "news.paypal.com"})
	b := NewKnown([]string{"news.paypal.com", "paypa1.com", "pay-pal.com", "paypal.com"})
	if a.Len() != 3 || b.Len() != 3 {
		t.Fatalf("len %d %d", a.Len(), b.Len())
	}
	if !reflect.DeepEqual(a.bySkel, b.bySkel) {
		t.Fatalf("order dependent: %v vs %v", a.bySkel, b.bySkel)
	}
	var nilKnown *Known
	if nilKnown.Len() != 0 || nilKnown.has("x.com") {
		t.Error("nil Known must behave as empty")
	}
}

func TestSkipDisablesADetector(t *testing.T) {
	c := Checker{Skip: map[Signal]bool{Insecure: true}}
	if check(t, c, "http://example.com/", "").Has(Insecure) {
		t.Fatal("skipped detector still fired")
	}
}

func TestExtractHTML(t *testing.T) {
	doc := `<p>Hi <a href="https://example.com/a">Click <b>here</b></a>
	<a href="mailto:x@example.com">mail</a><a href="#top">top</a><a href="//cdn.example.com/x">proto</a>
	<a name="x">no href</a><a href=" HTTP://Example.com/b ">  bankofexample.com </a></p>`
	got := ExtractHTML(doc)
	want := []Link{
		{Href: "https://example.com/a", Text: "Click here", Anchor: true}, // wording-ok: test input, the link text under test
		{Href: "//cdn.example.com/x", Text: "proto", Anchor: true},
		{Href: " HTTP://Example.com/b ", Text: "bankofexample.com", Anchor: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestExtractText(t *testing.T) {
	got := ExtractText("See https://example.com/a. Also (https://example.org/x_(y)) and http://evil.test:80/p?q=1, ok; www.example.net is not linked.")
	var hrefs []string
	for _, l := range got {
		if l.Anchor || l.Text != "" {
			t.Errorf("plain-text link must have no text/anchor: %+v", l)
		}
		hrefs = append(hrefs, l.Href)
	}
	want := []string{"https://example.com/a", "https://example.org/x_(y)", "http://evil.test:80/p?q=1"}
	if !reflect.DeepEqual(hrefs, want) {
		t.Fatalf("got %v", hrefs)
	}
}

// ExtractText runs on every read of attacker-controlled mail: a URL ending in a
// long run of ")" must cost linear time, the balance rule must be unchanged,
// and the number of URLs per part is bounded.
func TestExtractTextIsBoundedAndLinear(t *testing.T) {
	got := ExtractText("see (https://a.example/x_(y)) and https://b.example/z).")
	if len(got) != 2 || got[0].Href != "https://a.example/x_(y)" || got[1].Href != "https://b.example/z" {
		t.Fatalf("balance rule changed: %+v", got)
	}
	evil := "https://a.example/" + strings.Repeat(")", 100_000)
	start := time.Now()
	for i := 0; i < 50; i++ {
		ExtractText(evil)
	}
	if d := time.Since(start); d > 2*time.Second { // the quadratic trim took ~40 s here
		t.Fatalf("50 extractions of a ')'-run took %v; the trim is not linear", d)
	}
	many := strings.Repeat("https://c.example/ ", MaxTextLinks+100)
	if n := len(ExtractText(many)); n != MaxTextLinks {
		t.Fatalf("extracted %d links, want the cap %d", n, MaxTextLinks)
	}
	if n := len(ExtractText("https://d.example/" + strings.Repeat("a", MaxURLBytes))); n != 0 {
		t.Fatalf("an over-long URL was analysed (%d links)", n)
	}
}

// A plain-text URL glued to the address beside it is not a URL with a user name
// in front of the host. The link report found ordinary newsletter signatures
// flagged userinfo this way, with the email address's domain as the host.
// Genuine userinfo (no glue character in front of the "@") is still flagged.
func TestExtractTextGluedNeighborIsNotUserinfo(t *testing.T) {
	c := Checker{}
	for text, want := range map[string]string{
		"Visit https://www.example.org,info@example.org today": "https://www.example.org",
		"See [https://www.example.org]info@example.org":        "https://www.example.org",
		"(https://www.example.org)(info@example.org)":          "https://www.example.org",
		"https://www.example.org;mailto:info@example.org":      "https://www.example.org",
	} {
		got := ExtractText(text)
		if len(got) != 1 || got[0].Href != want {
			t.Errorf("%q: got %+v, want one link %q", text, got, want)
			continue
		}
		if r := c.Check(got[0]); r.Has(UserInfo) || r.Host != "www.example.org" {
			t.Errorf("%q: host %q findings %v, want www.example.org and no userinfo", text, r.Host, r.Findings)
		}
	}
	for _, text := range []string{
		"Log in at https://bank.example@evil.example/ now",
		"https://user:secret@evil.example/path",
	} {
		got := ExtractText(text)
		if len(got) != 1 || !c.Check(got[0]).Has(UserInfo) {
			t.Errorf("%q: genuine userinfo no longer flagged: %+v", text, got)
		}
	}
}
