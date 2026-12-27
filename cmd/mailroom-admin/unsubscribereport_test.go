// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"mailroom/internal/mime"
	"mailroom/internal/store"
)

// unsubscribe-report (#390, "measure first").
//
// The fixture is one message per form, built as raw text and sent through the
// SHIPPED MIME parser (classifyUnsub takes a *mime.Message). The DKIM-Signature
// headers carry no real signature: the report never verifies one (no network),
// it reads the receiving server's stored Authentication-Results plus each
// signature's h= tag, so what the fixture must get right is those two texts.

const unsubTrusted = "mx.provider.example"

var unsubTrustedIDs = []string{unsubTrusted}

const (
	unsubAllHeaders = "from:to:subject:date:list-unsubscribe:list-unsubscribe-post"
	unsubNoPost     = "from:to:subject:date:list-unsubscribe"
)

func unsubSig(domain, h string) string {
	return "DKIM-Signature: v=1; a=rsa-sha256; c=relaxed/relaxed; d=" + domain + "; s=sel1;\r\n" +
		" h=" + h + ";\r\n bh=AAAA; b=BBBB\r\n"
}

func unsubAR(dkim string) string {
	return "Authentication-Results: " + unsubTrusted + "; " + dkim + "\r\n"
}

func unsubMail(extra ...string) []byte {
	return []byte(strings.Join(extra, "") + "From: news@sender.example\r\nTo: you@example.com\r\nSubject: s\r\n" +
		"Date: Mon, 21 Dec 2026 10:00:00 +0000\r\n\r\nbody\r\n")
}

const (
	hdrHTTPS   = "List-Unsubscribe: <https://sender.example/u/1>\r\n"
	hdrMailto  = "List-Unsubscribe: <mailto:unsub@sender.example>\r\n"
	hdrOneClk  = "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
	hdrBoth    = "List-Unsubscribe: <mailto:unsub@sender.example>, <https://sender.example/u/1>\r\n"
	arPassSnd  = "dkim=pass header.d=sender.example header.s=sel1"
	arPassNone = "dkim=pass"
)

func classifyRaw(t *testing.T, raw []byte) unsubVerdict {
	t.Helper()
	msg, err := mime.ParseBytes(raw)
	if err != nil {
		t.Fatalf("fixture does not parse: %v", err)
	}
	return classifyUnsub(msg, raw, time.Now(), unsubTrustedIDs)
}

func TestUnsubscribeReportFiveForms(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want unsubForm
	}{
		{"one-click covered", unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk), formOneClickCovered},
		{"one-click, signature h= omits Post", unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubNoPost), hdrHTTPS, hdrOneClk), formOneClickUncovered},
		{"one-click, no signature at all", unsubMail(unsubAR(arPassSnd), hdrHTTPS, hdrOneClk), formOneClickUncovered},
		{"one-click, covering signature but no trusted pass", unsubMail(unsubAR("dkim=fail header.d=sender.example"), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk), formOneClickUncovered},
		{"one-click covered, in encoded words", unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), "List-Unsubscribe: =?us-ascii?Q?=3Chttps=3A=2F=2Fsender=2Eexample=2Fu=2F1=3E?=\r\n", hdrOneClk), formOneClickCovered},
		{"https only", unsubMail(hdrHTTPS), formHTTPSOnly},
		{"mailto only", unsubMail(hdrMailto), formMailtoOnly},
		{"none", unsubMail(), formNone},
		{"https and mailto, no one-click: best is https", unsubMail(hdrBoth), formHTTPSOnly},
		{"https and mailto with one-click: best is one-click", unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), hdrBoth, hdrOneClk), formOneClickCovered},
	}
	for _, c := range cases {
		if got := classifyRaw(t, c.raw).form; got != c.want {
			t.Errorf("%s: form = %s, want %s", c.name, unsubFormNames[got], unsubFormNames[c.want])
		}
	}
}

// The negative control (RFC 8058 section 4): a signature whose h= omits
// List-Unsubscribe-Post must NOT make a message covered, even with a trusted
// dkim=pass for that very domain. Probe: delete the Covers calls in
// judgeCoverage and this test goes red.
func TestUnsubscribeReportSignatureWithoutPostIsNotCovered(t *testing.T) {
	v := classifyRaw(t, unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubNoPost), hdrHTTPS, hdrOneClk))
	if v.form == formOneClickCovered {
		t.Fatalf("a signature that does not cover List-Unsubscribe-Post was counted as covered")
	}
	if v.form != formOneClickUncovered || v.why != whyNoCoveringSig {
		t.Errorf("form/why = %s / %d, want one-click uncovered / no covering signature", unsubFormNames[v.form], v.why)
	}
	// And the same message with Post added to h= IS covered: the control can
	// observe the difference it claims to.
	v = classifyRaw(t, unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickCovered {
		t.Errorf("same message with Post in h= should be covered, got %s", unsubFormNames[v.form])
	}
}

func TestUnsubscribeReportCoverageRule(t *testing.T) {
	// A pass for a different domain than the covering signature's.
	v := classifyRaw(t, unsubMail(unsubAR("dkim=pass header.d=other.example"), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickUncovered || v.why != whyWrongSig {
		t.Errorf("pass for another domain: %s / %d, want uncovered / wrong signature", unsubFormNames[v.form], v.why)
	}
	// A pass that names no domain: the documented approximation.
	v = classifyRaw(t, unsubMail(unsubAR(arPassNone), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickCovered || !v.approx {
		t.Errorf("unnamed pass: %s approx=%v, want covered on the approximation", unsubFormNames[v.form], v.approx)
	}
	// header.i names a subdomain of d=.
	v = classifyRaw(t, unsubMail(unsubAR("dkim=pass header.i=@mail.sender.example"), unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickCovered || v.approx {
		t.Errorf("header.i under d=: %s approx=%v, want covered, not approximate", unsubFormNames[v.form], v.approx)
	}
	// An Authentication-Results header from an id nobody trusts is not believed.
	forged := "Authentication-Results: evil.example; " + arPassSnd + "\r\n"
	v = classifyRaw(t, unsubMail(forged, unsubSig("sender.example", unsubAllHeaders), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickUncovered || v.why != whyNoTrustedPass {
		t.Errorf("untrusted authserv-id: %s / %d, want uncovered / no trusted pass", unsubFormNames[v.form], v.why)
	}
	// h= is case-insensitive.
	v = classifyRaw(t, unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", "From:List-Unsubscribe:LIST-UNSUBSCRIBE-POST"), hdrHTTPS, hdrOneClk))
	if v.form != formOneClickCovered {
		t.Errorf("mixed-case h=: %s, want covered", unsubFormNames[v.form])
	}
}

func TestUnsubscribeReportMalformedAndHTTP(t *testing.T) {
	cases := []struct {
		name  string
		hdr   string
		want  unsubForm
		check func(unsubVerdict) bool
	}{
		{"no angle brackets", "List-Unsubscribe: https://sender.example/u/1\r\n", formNone, func(v unsubVerdict) bool { return v.noneMalformed }},
		{"unterminated bracket", "List-Unsubscribe: <https://sender.example/u/1\r\n", formNone, func(v unsubVerdict) bool { return v.noneMalformed }},
		{"empty brackets", "List-Unsubscribe: <>\r\n", formNone, func(v unsubVerdict) bool { return v.noneMalformed }},
		{"https with no host", "List-Unsubscribe: <https:///u/1>\r\n", formNone, func(v unsubVerdict) bool { return v.noneMalformed }},
		{"http is not https", "List-Unsubscribe: <http://sender.example/u/1>\r\n", formNone, func(v unsubVerdict) bool { return v.noneHTTPOnly && !v.noneMalformed }},
		{"http beside mailto: mailto", "List-Unsubscribe: <http://sender.example/u/1>, <mailto:u@sender.example>\r\n", formMailtoOnly, nil},
		{"other scheme", "List-Unsubscribe: <ftp://sender.example/u>\r\n", formNone, func(v unsubVerdict) bool { return v.noneOtherScheme }},
	}
	for _, c := range cases {
		v := classifyRaw(t, unsubMail(c.hdr, hdrOneClk))
		if v.form != c.want {
			t.Errorf("%s: form = %s, want %s", c.name, unsubFormNames[v.form], unsubFormNames[c.want])
		}
		if c.check != nil && !c.check(v) {
			t.Errorf("%s: wrong none-reason: %+v", c.name, v)
		}
	}
	// A one-click header with an http: URI must never reach the one-click forms.
	v := classifyRaw(t, unsubMail("List-Unsubscribe: <http://sender.example/u/1>\r\n", hdrOneClk, unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders)))
	if v.form == formOneClickCovered || v.form == formOneClickUncovered || !v.postWithoutHTTPS {
		t.Errorf("one-click header with an http: URI: %+v", v)
	}
	// A different Post value, and two https URIs, are not one-click.
	v = classifyRaw(t, unsubMail(hdrHTTPS, "List-Unsubscribe-Post: something-else\r\n"))
	if v.form != formHTTPSOnly || !v.postNotOneClick {
		t.Errorf("odd Post value: %+v", v)
	}
	v = classifyRaw(t, unsubMail("List-Unsubscribe: <https://a.example/1>, <https://b.example/2>\r\n", hdrOneClk))
	if v.form != formHTTPSOnly || !v.manyHTTPS {
		t.Errorf("two https URIs: %+v", v)
	}
}

func unsubRef(addr, list string) store.UnsubRef {
	return store.UnsubRef{FromAddress: addr, ListKey: list, ReceivedAt: time.Now()}
}

func TestUnsubscribeReportAggregatesPerSender(t *testing.T) {
	agg := newUnsubAgg()
	feed := func(ref store.UnsubRef, raw []byte) {
		t.Helper()
		msg, err := mime.ParseBytes(raw)
		if err != nil {
			t.Fatal(err)
		}
		agg.addMessage(ref, msg, raw, unsubTrustedIDs)
	}
	covered := unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), hdrBoth, hdrOneClk)
	feed(unsubRef("a@news.example", ""), covered)
	feed(unsubRef("a@news.example", ""), unsubMail(hdrHTTPS)) // same sender, a worse form
	feed(unsubRef("b@news.example", "list.news.example"), unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubNoPost), hdrHTTPS, hdrOneClk))
	feed(unsubRef("c@news.example", "list.news.example"), unsubMail(hdrMailto)) // keyed by the list, not the address
	feed(unsubRef("d@news.example", ""), unsubMail())
	// Skipped, not examined: a draft, mail Mailroom wrote, and no key at all.
	draft := unsubRef("e@news.example", "")
	draft.Draft = true
	feed(draft, covered)
	own := unsubRef("f@news.example", "")
	own.LocallyAuthored = true
	feed(own, covered)
	feed(unsubRef("", ""), covered)

	if agg.examined != 5 || agg.skipped != 2 || agg.unkeyed != 1 {
		t.Fatalf("examined/skipped/unkeyed = %d/%d/%d, want 5/2/1", agg.examined, agg.skipped, agg.unkeyed)
	}
	want := [numUnsubForms]int{1, 1, 1, 1, 1}
	if agg.msgs != want {
		t.Errorf("messages by form = %v, want %v", agg.msgs, want)
	}
	if agg.bothURI != 1 {
		t.Errorf("both URIs = %d, want 1", agg.bothURI)
	}
	// a@ (two forms), the list (b and c share it), d@: three senders.
	if len(agg.senders) != 3 {
		t.Fatalf("senders = %d, want 3 (%v)", len(agg.senders), agg.senders)
	}
	if s := agg.senders["address:a@news.example"]; s == nil || s.best() != formOneClickCovered || s.forms[formHTTPSOnly] != 1 {
		t.Errorf("sender a: %+v", s)
	}
	if s := agg.senders["list:list.news.example"]; s == nil || s.best() != formOneClickUncovered || s.forms[formMailtoOnly] != 1 {
		t.Errorf("list sender: %+v", s)
	}

	var out bytes.Buffer
	agg.print(&out, "test", 1, 10)
	for _, w := range []string{"APPROXIMATION", "both an https and a mailto", "showing 1 of 1 sender(s)", "senders with", "best form of"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("report output missing %q:\n%s", w, out.String())
		}
	}
	agg0 := newUnsubAgg()
	out.Reset()
	agg0.print(&out, "empty", 0, 10)
	for _, w := range []string{"vacuous", "structurally 0"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("empty report missing %q:\n%s", w, out.String())
		}
	}
}

// Mail from the user's own address is not a sender: it is skipped and counted,
// as the clean-up ranking excludes "me". A copy of a newsletter the user
// forwarded to themselves must not appear as an unsubscribe candidate.
func TestUnsubscribeReportSkipsTheUsersOwnAddresses(t *testing.T) {
	agg := newUnsubAgg()
	raw := unsubMail(unsubAR(arPassSnd), unsubSig("sender.example", unsubAllHeaders), hdrBoth, hdrOneClk)
	msg, err := mime.ParseBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	mine := unsubRef("me@example.com", "")
	mine.FromUser = true
	agg.addMessage(mine, msg, raw, unsubTrustedIDs)
	if agg.fromUser != 1 || len(agg.senders) != 0 {
		t.Fatalf("own-address message: fromUser=%d senders=%d, want 1 and 0", agg.fromUser, len(agg.senders))
	}
	agg.addMessage(unsubRef("news@sender.example", ""), msg, raw, unsubTrustedIDs)
	if len(agg.senders) != 1 {
		t.Fatalf("an ordinary sender must still count: senders=%d", len(agg.senders))
	}
}
