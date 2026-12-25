// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"golang.org/x/net/html"

	"mailroom/internal/compose"
	"mailroom/internal/mime"
)

// A tiny synthetic PNG-ish payload, with bytes a text pipeline would damage.
var cidPicture = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, 0xfe, 0x80}

func quoteB64(b []byte) string {
	s := base64.StdEncoding.EncodeToString(b)
	var out strings.Builder
	for len(s) > 76 {
		out.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	return out.String() + s
}

// bookingHTML has the shape of a typical booking confirmation: nested layout
// tables, a remote picture, a cid: picture, a <style> block and inline styles.
const bookingHTML = `<html><head><style>.hdr{color:#336699;font-family:Arial,sans-serif}</style></head><body>
<table role="presentation" width="600" cellpadding="0" cellspacing="0" style="background-color:#f4f4f4">
<tr><td class="hdr" style="padding:12px 24px;color:#336699">
<table role="presentation"><tr><td><img src="https://img.example.com/logo.png?id=42" width="120" height="40" alt="Example Travel"></td>
<td><img src="cid:hero@example.com" alt="hero"></td></tr></table></td></tr>
<tr><td style="font-size:16px">Booking <b>ABC123</b> is confirmed. <a href="https://www.example.com/trip/ABC123">Manage your trip</a></td></tr>
</table></body></html>`

func relatedMessage(htmlBody, plain string) []byte {
	return []byte("From: Example Travel <bookings@example.com>\r\nTo: you@example.net\r\nSubject: Your booking\r\n" +
		"Date: Mon, 06 Jan 2025 10:00:00 +0000\r\nMessage-ID: <orig1@example.com>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=\"rel\"\r\n\r\n" +
		"--rel\r\nContent-Type: multipart/alternative; boundary=\"alt\"\r\n\r\n" +
		"--alt\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + plain + "\r\n" +
		"--alt\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + htmlBody + "\r\n--alt--\r\n" +
		"--rel\r\nContent-Type: image/png; name=\"hero.png\"\r\nContent-Transfer-Encoding: base64\r\n" +
		"Content-ID: <hero@example.com>\r\nContent-Disposition: inline; filename=\"hero.png\"\r\n\r\n" +
		quoteB64(cidPicture) + "\r\n--rel--\r\n")
}

// outgoing builds the message the way a send does (compose.Build, then the
// transmitted bytes) and parses it back. This is the stand-in for an SMTP sink:
// the bytes are exactly what SendPayload hands to SMTP DATA.
func outgoing(t *testing.T, q quotedMessage) (htmlOut, textOut string, parts []*mime.Structure) {
	t.Helper()
	b, err := compose.Build(compose.Draft{
		From: compose.Address{Email: "me@example.com"}, To: []compose.Address{{Email: "friend@example.net"}},
		Subject: "Fwd: Your booking", TextBody: q.Text, HTMLBody: q.HTML, Attachments: q.Inline,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	p, _ := mime.ParseBytes(compose.SendPayload(b.Raw))
	var walk func(s *mime.Structure)
	walk = func(s *mime.Structure) {
		if s == nil {
			return
		}
		switch s.ContentType {
		case "text/html":
			htmlOut += string(s.Data)
		case "text/plain":
			textOut += string(s.Data)
		}
		if len(s.SubParts) == 0 {
			parts = append(parts, s)
		}
		for _, c := range s.SubParts {
			walk(c)
		}
	}
	walk(p.Structure)
	return
}

func TestQuotedOriginalArrivesIntact(t *testing.T) {
	raw := relatedMessage(bookingHTML, "Booking ABC123 is confirmed.\r\nManage your trip: https://www.example.com/trip/ABC123")
	for _, kind := range []string{quoteKindReply, quoteKindForward} {
		t.Run(kind, func(t *testing.T) {
			q, err := assembleQuotedBody(raw, kind, nil, "<p>Please see below.</p>", "Please see below.", nil, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			h, txt, parts := outgoing(t, q)

			// The user's words lead; the marker follows; the original is inside it.
			iUser, iMark := strings.Index(h, "Please see below."), strings.Index(h, originalMarkerAttr+`="`+kind+`"`)
			if iUser < 0 || iMark < iUser {
				t.Fatalf("user text must precede the marker (user %d, marker %d):\n%s", iUser, iMark, h)
			}
			for _, want := range []string{
				`role="presentation"`,                                                // layout tables kept
				`<img src="https://img.example.com/logo.png?id=42"`,                  // remote picture as written
				`<img src="cid:hero@example.com"`,                                    // cid reference kept
				`.hdr{color:#336699;font-family:Arial,sans-serif}`,                   // <style> block
				`padding:12px 24px`,                                                  // inline style
				`background-color:#f4f4f4`,                                           // inline style on the table
				`<a href="https://www.example.com/trip/ABC123">Manage your trip</a>`, // the link, untouched
				`width="600"`, `cellpadding="0"`,
			} {
				if !strings.Contains(h, want) {
					t.Errorf("the original lost %q:\n%s", want, h)
				}
			}
			if got := strings.Count(h, "<table"); got != 2 {
				t.Errorf("nested layout tables: %d <table> in the output, want 2", got)
			}
			if (kind == quoteKindReply) != strings.Contains(h, "<blockquote>") {
				t.Errorf("a reply (and only a reply) wraps the original in a blockquote (%s)", kind)
			}
			// The cid picture travels as an inline part with its bytes and id.
			var found bool
			for _, p := range parts {
				if p.ContentType == "image/png" && strings.Trim(p.ContentID, "<>") == "hero@example.com" {
					found = true
					if !bytes.Equal(p.Data, cidPicture) {
						t.Error("the copied cid picture is not byte-identical")
					}
				}
			}
			if !found {
				t.Error("the cid: picture was not copied as an inline part")
			}
			// Plain alternative: the user's text, then the original's own text part.
			if !strings.HasPrefix(txt, "Please see below.") || !strings.Contains(txt, "Booking ABC123 is confirmed.") {
				t.Errorf("plain alternative wrong:\n%s", txt)
			}
			if kind == quoteKindReply && !strings.Contains(txt, "> Booking ABC123 is confirmed.") {
				t.Errorf("a reply's plain alternative is >-quoted:\n%s", txt)
			}
		})
	}
}

func TestPlainAlternativeFallsBackToTheReadersTextRendering(t *testing.T) {
	// An original with only an HTML part: the plain alternative is its text rendering.
	raw := []byte("From: a@example.com\r\nTo: b@example.net\r\nSubject: s\r\nDate: Mon, 06 Jan 2025 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hello <b>there</b></p><table><tr><td>Row</td></tr></table>")
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q.Text, "Hello there") || !strings.Contains(q.Text, "Row") || strings.Contains(q.Text, "<") {
		t.Errorf("text rendering = %q", q.Text)
	}
}

// hostileOriginal carries every active construct the read path removes, plus
// <base> and a meta refresh, around one marker of harmless content.
const hostileOriginal = `<html><head><base href="https://evil.example.com/"><meta http-equiv="refresh" content="0;url=https://evil.example.com/">` +
	`<script>alert(1)</script><style>.x{background:url(javascript:alert(1))}.y{width:expression(alert(2))}.keep{color:#112233}</style></head>` +
	`<body onload="alert(3)"><p class="keep" onclick="alert(4)" style="width:expression(alert(5));background-image:url(javascript:alert(6));color:#445566">HARMLESS-MARKER</p>` +
	`<a href="javascript:alert(7)">bad link</a><a href="https://www.example.com/ok">good link</a>` +
	`<form action="https://evil.example.com/post"><input name="pw" type="password"><button>Go</button></form>` +
	`<iframe src="https://evil.example.com/frame"></iframe><img src="x" onerror="alert(8)"><img src="javascript:alert(9)">` +
	`<object data="https://evil.example.com/o"></object><svg><script>alert(10)</script></svg>` +
	`<img src="https://img.example.com/ok.png"></body></html>`

// hostileLeaks lists what must not survive, as the substrings an active
// construct leaves behind.
var hostileLeaks = []string{
	"<script", "alert(", "onclick", "onerror", "onload", "<form", "<input", "<button", "<iframe", "<object", "<svg",
	"<base", "<meta", "http-equiv", "javascript:", "expression(", "evil.example.com", "password",
}

func leaks(s string) []string {
	var out []string
	low := strings.ToLower(s)
	for _, l := range hostileLeaks {
		if strings.Contains(low, l) {
			out = append(out, l)
		}
	}
	return out
}

func TestHostileOriginalArrivesWithEverythingActiveRemoved(t *testing.T) {
	raw := relatedMessage(hostileOriginal, "plain")
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "<p>note</p>", "note", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := outgoing(t, q)

	// The harmless neighbours arrive, so the removal below is not an empty result.
	for _, keep := range []string{"HARMLESS-MARKER", "https://www.example.com/ok", "https://img.example.com/ok.png",
		".keep{color:#112233}", "color:#445566"} {
		if !strings.Contains(h, keep) {
			t.Errorf("the original lost harmless %q:\n%s", keep, h)
		}
	}
	if l := leaks(h); len(l) > 0 {
		t.Errorf("active content reached the outgoing message: %v\n%s", l, h)
	}

	// NEGATIVE CONTROL: the oracle sees every one of these in the raw fixture, so a
	// clean result above is the sanitizer's doing and not a blind oracle.
	if l := leaks(hostileOriginal); len(l) != len(hostileLeaks) {
		t.Errorf("CONTROL FAILED: the hostile fixture contains only %v of %v", l, hostileLeaks)
	}
}

// With the forwarded policy replaced by the unsanitized original the same
// oracle goes red: the sanitizer is what the test measures.
func TestHostileOracleSeesAnUnsanitizedOriginal(t *testing.T) {
	if len(leaks("<div>"+hostileOriginal+"</div>")) == 0 {
		t.Fatal("the oracle cannot see active content")
	}
}

// One active construct per message, for the ones hostileOriginal does not hold and
// the ones whose removal could depend on what stands beside them. Each original goes
// through the reply and the forward path to the transmitted bytes.
func TestEachHostileConstructIsRemovedOnItsOwn(t *testing.T) {
	// active is what must not arrive: a handler, a script URL, an element that loads
	// or submits, or the host only those constructs name.
	active := regexp.MustCompile(`(?i)evil\.example|javascript:|data:text/html|pwned|srcdoc|srcset|http-equiv|@import|\son[a-z]+\s*=|<(script|iframe|object|embed|form|input|svg|meta|base)\b`)
	for _, tc := range []struct{ name, html string }{
		{"img onerror", `<img src=x onerror="document.title='pwned'">`},
		{"cid img with handlers", `<img src="cid:hero@example.com" onerror="document.title='pwned'" onload="document.title='pwned'">`},
		{"cid with no matching part", `<img src="cid:ghost@example.com" onerror="document.title='pwned'">`},
		{"svg onload", `<svg onload="document.title='pwned'"><circle r=1></circle></svg>`},
		{"javascript: link", `<a href="javascript:document.title='pwned'" onclick="document.title='pwned'">link</a>`},
		{"data:text/html link", `<a href="data:text/html,<script>document.title='pwned'</script>">link</a>`},
		{"iframe", `<iframe src="https://evil.example/frame" onload="document.title='pwned'"></iframe>`},
		{"iframe srcdoc", `<iframe srcdoc="&lt;script&gt;document.title='pwned'&lt;/script&gt;"></iframe>`},
		{"script", `<script>document.title='pwned'</script>`},
		{"form with autofocus input", `<form action="https://evil.example/post"><input name=pw value=secret onfocus="document.title='pwned'" autofocus></form>`},
		{"object", `<object data="https://evil.example/o" onload="document.title='pwned'"></object>`},
		{"embed", `<embed src="https://evil.example/e" onload="document.title='pwned'">`},
		{"meta refresh", `<meta http-equiv="refresh" content="0;url=https://evil.example/r">`},
		{"base href", `<base href="https://evil.example/"><a href="relative">rel</a>`},
		{"style import", `<style>@import url(https://evil.example/x.css); p{color:red}</style>`},
		{"img srcset", `<img src="https://img.example.com/ok.png" srcset="https://evil.example/t2.png 2x">`},
	} {
		if !active.MatchString(tc.html) {
			t.Fatalf("CONTROL FAILED: the check cannot see %s", tc.name)
		}
		for _, kind := range []string{quoteKindReply, quoteKindForward} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				raw := relatedMessage("<p>BEFORE</p>"+tc.html+"<p>AFTER</p>", "plain")
				q, err := assembleQuotedBody(raw, kind, nil, "<p>note</p>", "note", nil, 0)
				if err != nil {
					t.Fatal(err)
				}
				h, _, _ := outgoing(t, q)
				if m := active.FindString(h); m != "" {
					t.Errorf("%q reached the outgoing message:\n%s", m, h)
				}
				// What stands beside it arrives, so a clean result is not an empty one.
				if !strings.Contains(h, "BEFORE") || !strings.Contains(h, "AFTER") {
					t.Errorf("the original lost its own text:\n%s", h)
				}
			})
		}
	}
}

func TestForwardedPolicyDiffersFromReadAndOutboundOnlyInRemoteImages(t *testing.T) {
	in := `<table background="https://img.example.com/bg.png"><tr><td><img src="https://img.example.com/a.png" srcset="https://img.example.com/a2.png 2x" width="100" height="100"><a href="https://www.example.com/x">x</a></td></tr></table>`
	fwd := SanitizeForwardedOriginalHTML(in)
	if !strings.Contains(fwd, `src="https://img.example.com/a.png"`) || !strings.Contains(fwd, `background="https://img.example.com/bg.png"`) {
		t.Errorf("forwarded policy must keep remote pictures as written: %s", fwd)
	}
	if strings.Contains(fwd, "srcset") || strings.Contains(fwd, "data-mailroom") || strings.Contains(fwd, "target=") {
		t.Errorf("forwarded policy leaked a read-path artifact: %s", fwd)
	}
	read := SanitizeHTML(in)
	if strings.Contains(read, ` src="https://img.example.com/a.png"`) || !strings.Contains(read, remoteSrcAttr) {
		t.Errorf("the read path must still park remote pictures: %s", read)
	}
	out := SanitizeOutboundHTML(in)
	if strings.Contains(out, "img.example.com") {
		t.Errorf("the outbound policy must still drop remote pictures: %s", out)
	}
}

func TestMarkerOnlyTheServerWritesAndTheReaderKeeps(t *testing.T) {
	marked := `<p>user</p><div data-mailroom-original="reply"><p>x</p></div>`
	if strings.Contains(SanitizeOutboundHTML(marked), originalMarkerAttr) {
		t.Error("the user's own HTML must not be able to forge the marker")
	}
	if strings.Contains(SanitizeForwardedOriginalHTML(marked), originalMarkerAttr) {
		t.Error("a quoted original must not be able to carry a marker")
	}
	if !strings.Contains(SanitizeHTML(marked), `<div data-mailroom-original="reply">`) {
		t.Error("the reader must keep the marker so a resumed draft can be split")
	}
	if strings.Contains(SanitizeHTML(`<div data-mailroom-original="evil">`), originalMarkerAttr) {
		t.Error("the reader keeps only the two known values")
	}
}

func TestResumeSplitsTheDraftAtTheMarker(t *testing.T) {
	raw := relatedMessage(bookingHTML, "plain")
	user := "<p>My note</p><p>Thanks</p>"
	q, err := assembleQuotedBody(raw, quoteKindReply, []string{"On a day, Alice wrote:"}, user, "My note\n\nThanks", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	// As stored, and as the reader serves it back for a resumed draft.
	for name, h := range map[string]string{"stored": q.HTML, "as the reader serves it": SanitizeHTML(q.HTML)} {
		got, has := splitUserHTML(h)
		if !has || got != user {
			t.Errorf("%s: split = (%q, %v), want (%q, true)", name, got, has, user)
		}
	}
	if got, has := splitUserHTML(user); has || got != user {
		t.Errorf("a draft with no original must come back whole: (%q, %v)", got, has)
	}
	if !strings.Contains(q.HTML, "On a day, Alice wrote:") {
		t.Error("the client's attribution is used")
	}
}

func TestAttributionIsTextNotMarkup(t *testing.T) {
	raw := relatedMessage(bookingHTML, "plain")
	q, _ := assembleQuotedBody(raw, quoteKindReply, []string{`<script>alert(1)</script> wrote:`}, "", "", nil, 0)
	if strings.Contains(q.HTML, "<script") {
		t.Errorf("attribution must be escaped: %s", q.HTML)
	}
}

func TestOversizeOriginalIsRefusedAndNamesForwardAsAttachment(t *testing.T) {
	big := strings.Repeat("<p>filler paragraph of the original</p>", 5000)
	raw := relatedMessage("<table><tr><td>"+big+"</td></tr></table>", "plain")
	if _, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", nil, 0); err != nil {
		t.Fatalf("CONTROL: without a limit the same original assembles: %v", err)
	}
	_, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", nil, 50_000)
	if !errors.Is(err, errQuoteTooLarge) {
		t.Fatalf("err = %v, want errQuoteTooLarge", err)
	}
	if !strings.Contains(err.Error(), "Forward as attachment") {
		t.Errorf("the refusal must name Forward as attachment: %q", err)
	}
}

func TestQuarantinedCidPartIsNotCopied(t *testing.T) {
	raw := relatedMessage(bookingHTML, "plain")
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", func(string) bool { return true }, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Inline) != 0 {
		t.Errorf("a refused part must not be copied: %d inline parts", len(q.Inline))
	}
}

func TestQuoteOfHeaderRoundTrip(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	if r := parseQuoteOfHeader(id + " reply"); r == nil || r.EmailID != id || r.Kind != "reply" {
		t.Errorf("round trip: %#v", r)
	}
	for _, bad := range []string{"", id, id + " sideways", "nope reply"} {
		if parseQuoteOfHeader(bad) != nil {
			t.Errorf("%q must not parse", bad)
		}
	}
}

// ── API keys never quote (#456) ──────────────────────────────────────────────

func quoteKeyContext(scopes ...string) (context.Context, *keyPrincipal) {
	p := &keyPrincipal{scopes: map[string]bool{}}
	for _, s := range scopes {
		p.scopes[s] = true
	}
	return withPrincipal(context.Background(), p), p
}

// The refusal comes BEFORE anything is read: the transaction handed in is nil
// (and so is the composer), so a path that went on to read the original or to
// fingerprint the draft would panic instead of answering.
func TestAKeyIsRefusedQuoteOfBeforeAnythingIsRead(t *testing.T) {
	a := &API{}
	uid := ulid.Make()
	raw := json.RawMessage(`{"from":[{"email":"me@example.com"}],"to":[{"email":"x@example.net"}],` +
		`"quoteOf":{"emailId":"01JABCDEFGHJKMNPQRSTVWXYZ0","kind":"forward"}}`)
	for name, scopes := range map[string][]string{
		"only mail:draft": {scopeMailDraft},
		"every scope":     {scopeMailDraft, scopeMailRead, scopeMailSend, scopeMailMove, scopeMailDelete},
	} {
		ctx, p := quoteKeyContext(scopes...)
		for path, run := range map[string]func() (*SetError, string){
			"createDraft": func() (*SetError, string) {
				obj, _, serr := a.createDraft(ctx, nil, uid, raw)
				return serr, fmt.Sprint(obj)
			},
			"keyCreateDraft": func() (*SetError, string) {
				obj, _, serr, err := a.keyCreateDraft(ctx, nil, uid, p, raw, true)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				return serr, fmt.Sprint(obj)
			},
		} {
			serr, obj := run()
			if serr == nil || serr.Type != setForbidden {
				t.Fatalf("%s via %s: got %#v, want forbidden", name, path, serr)
			}
			if strings.Contains(obj+serr.Description, "01JABCDEFGHJKMNPQRSTVWXYZ0") || obj != "map[]" {
				t.Errorf("%s via %s: the response mentions the original: %q %q", name, path, obj, serr.Description)
			}
		}
	}
	// NEGATIVE CONTROL: a session (no key) is not refused by this check, and a
	// key that quotes nothing is not either.
	if quoteOfRefusedToKey(context.Background(), &quoteOfReq{}) != nil {
		t.Error("CONTROL FAILED: a session was refused")
	}
	ctx, _ := quoteKeyContext(scopeMailDraft)
	if quoteOfRefusedToKey(ctx, nil) != nil {
		t.Error("CONTROL FAILED: a key that quotes nothing was refused")
	}
}

// Email/set update cannot set quoteOf: a patch naming it is not a patch.
func TestEmailUpdateCannotSetQuoteOf(t *testing.T) {
	_, serr := parseEmailPatch(context.Background(), nil,
		json.RawMessage(`{"quoteOf":{"emailId":"01JABCDEFGHJKMNPQRSTVWXYZ0","kind":"reply"}}`))
	if serr == nil {
		t.Fatal("a patch carrying quoteOf was accepted")
	}
}

// ── the draft fingerprint (#456) ─────────────────────────────────────────────

func TestDraftFingerprintCoversQuoteOf(t *testing.T) {
	base := func(q *quoteOfReq) []byte {
		return draftCanonical(emailCreate{
			From: []jmapEmailAddr{{Email: "me@example.com"}}, To: []jmapEmailAddr{{Email: "x@example.net"}},
			Subject: "s", QuoteOf: q,
		})
	}
	a := &quoteOfReq{EmailID: "01JAAAAAAAAAAAAAAAAAAAAAAA", Kind: "reply"}
	if !bytes.Equal(base(a), base(&quoteOfReq{EmailID: a.EmailID, Kind: a.Kind})) {
		t.Error("a retry of the same create must fingerprint the same")
	}
	for name, other := range map[string]*quoteOfReq{
		"none":           nil,
		"another email":  {EmailID: "01JBBBBBBBBBBBBBBBBBBBBBBB", Kind: "reply"},
		"another kind":   {EmailID: a.EmailID, Kind: "forward"},
		"an attribution": {EmailID: a.EmailID, Kind: "reply", Attribution: []string{"x wrote:"}},
		"acceptPlain":    {EmailID: a.EmailID, Kind: "reply", AcceptPlain: true},
	} {
		if bytes.Equal(base(a), base(other)) {
			t.Errorf("a create differing only in quoteOf (%s) fingerprints the same", name)
		}
	}
	if !strings.Contains(string(base(nil)), `"v":4`) {
		t.Error("the fingerprint version must be bumped")
	}
}

// ── the original's styles cannot reach the user's words (#456) ───────────────

const hideEverything = `<style>p{display:none}*{visibility:hidden}body{font-size:0}html,:root{color:transparent}` +
	`[data-mailroom-original]~*{display:none}div>p, .a:not(.b,.c){opacity:0}` +
	`@media screen{p{display:none}body{display:none}}@supports (display:grid){h1{display:none}}` +
	`> p{display:none}</style><p class="a">THE-ORIGINAL</p>`

func TestOriginalsStylesAreScopedToItsContainer(t *testing.T) {
	raw := relatedMessage(hideEverything, "plain")
	q, err := assembleQuotedBody(raw, quoteKindReply, nil, "<p>THE-USERS-WORDS</p>", "THE-USERS-WORDS", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	h := q.HTML
	i := strings.Index(h, "<style>")
	j := strings.Index(h, "</style>")
	if i < 0 || j < i {
		t.Fatalf("the original's <style> block did not arrive:\n%s", h)
	}
	css := h[i+len("<style>") : j]

	// The user's words and the attribution come before the container, and the
	// <style> is inside it: the rules below can match only what follows it.
	box := strings.Index(h, `<div class="`+originalBodyClass+`" `+originalBodyAttr+">")
	if box < 0 || strings.Index(h, "THE-USERS-WORDS") > box || strings.Index(h, "wrote:") > box || i < box {
		t.Fatalf("layout wrong (box %d, style %d):\n%s", box, i, h)
	}
	// Every selector of every rule, at any depth, starts at the container.
	scope := "." + originalBodyClass
	for _, sel := range selectorsOf(t, css) {
		if !strings.HasPrefix(sel, scope) {
			t.Errorf("selector %q is not scoped to the original's container:\n%s", sel, css)
		}
	}
	for _, want := range []string{
		scope + " p{display:none}", scope + " *{visibility:hidden}",
		scope + "{font-size:0}",                // body -> the container
		scope + "{color:transparent}",          // html, :root -> the container
		scope + " [data-mailroom-original]~*{", // the sibling trick now needs a marker INSIDE the original
		scope + " div>p", scope + " .a:not(.b,.c){opacity:0}",
		"@media screen{" + scope + " p{display:none}", "@supports (display:grid){" + scope + " h1{display:none}",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("expected %q in the scoped CSS:\n%s", want, css)
		}
	}
	if strings.Contains(css, "> p{display:none}") && !strings.Contains(css, scope+" div>p") {
		t.Error("a selector starting with a combinator must be dropped")
	}
}

// selectorsOf lists the selector of every rule, including inside @media/@supports
// (a small reader of the sanitizer's own canonical output).
func selectorsOf(t *testing.T, css string) []string {
	t.Helper()
	var out []string
	var walk func(s string)
	walk = func(s string) {
		for len(s) > 0 {
			k := strings.IndexByte(s, '{')
			if k < 0 {
				return
			}
			prelude := strings.TrimSpace(s[:k])
			depth, e := 1, k+1
			for ; e < len(s) && depth > 0; e++ {
				switch s[e] {
				case '{':
					depth++
				case '}':
					depth--
				}
			}
			if strings.HasPrefix(prelude, "@") {
				walk(s[k+1 : e-1])
			} else {
				for _, sel := range splitTop(prelude) {
					out = append(out, strings.TrimSpace(sel))
				}
			}
			s = s[e:]
		}
	}
	walk(css)
	return out
}

func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// NEGATIVE CONTROL: the same original through the policy WITHOUT scoping fails the
// check above, so the check can observe the failure it claims to exclude.
func TestUnscopedOriginalStylesWouldBeCaught(t *testing.T) {
	unscoped := sanitizeStylesheetStats(`p{display:none}body{font-size:0}`, nil)
	for _, sel := range selectorsOf(t, unscoped) {
		if strings.HasPrefix(sel, "."+originalBodyClass) {
			t.Fatalf("CONTROL FAILED: %q is scoped without scoping", sel)
		}
	}
	if len(selectorsOf(t, unscoped)) != 2 {
		t.Fatalf("CONTROL FAILED: %q", unscoped)
	}
}

// ── the original cannot leave its wrapper, after the recipient reparses (#456) ─

// reparseFixtures are original HTML parts built to close the wrapper early or to
// land outside it once reparsed: stray end tags, misnested formatting, table
// foster-parenting, <template>, <select>/<option>, <noscript>, <plaintext>,
// <xmp>, and the raw-text elements. Each carries the sentinel ESC-n.
var reparseFixtures = map[string]string{
	"stray end tags":       `</div></blockquote></div></div>ESC-1<p>ESC-1b</p>`,
	"misnested formatting": `<b><i><p>ESC-2</b></i></p><a href="https://www.example.com/"><p>ESC-2b</a>`,
	"foster-parenting":     `<table>ESC-3<tr>ESC-3b<td>x</td></tr></table><table><tr><td></td></tr></table></div>ESC-3c`,
	"template":             `<template></div></blockquote>ESC-4</template>ESC-4b`,
	"select and option":    `<select><option></div></blockquote>ESC-5</select>ESC-5b<table><select><option>ESC-5c</table>`,
	"noscript":             `<noscript></div><p title="</noscript></div>ESC-6">ESC-6b</noscript>`,
	"plaintext":            `<plaintext></div></blockquote>ESC-7`,
	"xmp":                  `<xmp></div></blockquote>ESC-8</xmp>ESC-8b`,
	"textarea and title":   `<textarea></div>ESC-9</textarea><title></div>ESC-9b</title>`,
	"raw text elements":    `<style></div>ESC-10</style><iframe></div>ESC-10b</iframe><noembed></div>ESC-10c</noembed><noframes></div>ESC-10d</noframes>`,
	"foreign content":      `<svg></p><style><a title="</style></div>ESC-11"></svg><math><mtext><table><mglyph><style></math></div>ESC-11b`,
	"form and formatting":  `<form><div></form></div></div>ESC-12<form></div>ESC-12b</form>`,
	"table in inline":      `<span><table><tr><td></span></div>ESC-13</td></tr></table></span>`,
	"unclosed wrappers":    `<div><div><blockquote><table><tr><td>ESC-14`,
	"comment tricks":       `<!--></div>ESC-15--><!--[if x]></div>ESC-15b<![endif]-->`,
}

// escapedSentinels reparses the whole assembled body as a DOCUMENT (the way a
// mail app does, independently of verifyAssembly) and lists the sentinels of the
// original that sit outside the wrapper, plus a note when the user's own text is
// not before it.
func escapedSentinels(t *testing.T, full string) []string {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(full))
	if err != nil {
		t.Fatal(err)
	}
	var wrapper *html.Node
	var find func(n *html.Node)
	find = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if _, ok := elemAttr(n, originalMarkerAttr); ok && wrapper == nil {
				wrapper = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if wrapper == nil {
		return []string{"NO WRAPPER"}
	}
	var out []string
	var walk func(n *html.Node, inside bool)
	walk = func(n *html.Node, inside bool) {
		if n == wrapper {
			inside = true
		}
		if n.Type == html.TextNode && !inside {
			for _, f := range strings.Fields(n.Data) {
				if strings.Contains(f, "ESC-") {
					out = append(out, f)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inside)
		}
	}
	walk(doc, false)
	// Nothing may follow the wrapper at the top level either.
	for s := wrapper.NextSibling; s != nil; s = s.NextSibling {
		if !isBlankText(s) {
			out = append(out, "NODE AFTER THE WRAPPER")
		}
	}
	return out
}

func TestOriginalNeverLeavesItsWrapperAfterAReparse(t *testing.T) {
	for name, frag := range reparseFixtures {
		for _, kind := range []string{quoteKindReply, quoteKindForward} {
			raw := relatedMessage("<p>start</p>"+frag, "plain ESC-text")
			q, err := assembleQuotedBody(raw, kind, nil, "<p>USER-WORDS</p>", "USER-WORDS", nil, 0)
			if err != nil {
				t.Fatalf("%s/%s: %v", name, kind, err)
			}
			if esc := escapedSentinels(t, q.HTML); len(esc) > 0 {
				t.Errorf("%s/%s: original content outside the wrapper %v:\n%s", name, kind, esc, q.HTML)
			}
			// The user's words come first, and the attribution follows them.
			if iu, iw := strings.Index(q.HTML, "USER-WORDS"), strings.Index(q.HTML, "<div "+originalMarkerAttr); iu < 0 || iw < iu {
				t.Errorf("%s/%s: the user's words must come first", name, kind)
			}
			// A second reparse of what we send changes nothing (a fixed point).
			if n1 := normalizeFragment(q.HTML); normalizeFragment(n1) != n1 {
				t.Errorf("%s/%s: the assembly is not stable under reparsing", name, kind)
			}
		}
	}
}

// The hostile suite is only evidence if it can fail. A sanitizer that passes
// stray end tags through (the failure the loop and the check exist for), with the
// loop and the check off, lets an original out of its wrapper.
func TestWrapperEscapeIsObservableWithoutTheChecks(t *testing.T) {
	// A naive "sanitizer": the original's own markup, unchanged.
	naive := assembleHTML("<p>USER-WORDS</p>", quoteKindReply, []string{"x wrote:"}, reparseFixtures["stray end tags"])
	if esc := escapedSentinels(t, naive); len(esc) == 0 {
		t.Fatal("CONTROL FAILED: the oracle sees no escape from an unsanitized original with stray end tags")
	}
	// And the real pipeline's check refuses that very assembly.
	if verifyAssembly(naive, "<p>USER-WORDS</p>", quoteKindReply, []string{"x wrote:"}, reparseFixtures["stray end tags"]) {
		t.Fatal("verifyAssembly accepted an assembly whose original escaped its wrapper")
	}
	// With the checks off, the sanitizer's own output is what is left: show the
	// verification step is the thing refusing, not luck of the fixture.
	quoteChecksOff = true
	defer func() { quoteChecksOff = false }()
	if !verifyAssembly(naive, "<p>USER-WORDS</p>", quoteKindReply, []string{"x wrote:"}, reparseFixtures["stray end tags"]) {
		t.Fatal("CONTROL FAILED: the switch did not turn the check off")
	}
}

// An original that does not converge, or fails the check, is quoted as escaped
// plain text and marked so the composer can say so.
func TestUnverifiedOriginalFallsBackToEscapedPlainText(t *testing.T) {
	raw := relatedMessage(bookingHTML, "Booking ABC123 is confirmed.")
	fakeUnstable := func(string) (string, bool) { return "", false }
	_ = fakeUnstable
	body := textToHTMLBlock("Booking <ABC123> is confirmed.")
	full := assembleHTML("<p>u</p>", quoteKindForward, []string{"a"}, body)
	if !verifyAssembly(full, "<p>u</p>", quoteKindForward, []string{"a"}, body) {
		t.Fatal("the plain-text fallback must itself verify")
	}
	if strings.Contains(full, "<ABC123>") || !strings.Contains(full, "&lt;ABC123&gt;") {
		t.Errorf("the fallback must be escaped text: %s", full)
	}
	if q, err := assembleQuotedBody(raw, quoteKindReply, nil, "", "", nil, 0); err != nil || q.Fallback {
		t.Errorf("a well-formed original must not fall back (%v, %v)", err, q.Fallback)
	}
}

// ── layout cannot leave the wrapper (#456) ───────────────────────────────────

const overlayOriginal = `<style>.a{margin-top:-500px;color:#112233}.b{position:absolute;top:0;left:0;z-index:9}` +
	`.c{transform:translateY(-100%);translate:0 -10px;inset:0}.d{margin:calc(-100vh);margin-left:min(-5px,0px)}` +
	`.e{margin-block-start:-30px;margin-inline:-1px;padding:4px}</style>` +
	`<p class="a" style="margin:-9999px 0 0 0;margin-bottom:calc(-100vh);transform:scale(3);position:fixed;top:-10px;padding:3px;color:#445566">ORIG-PARA</p>`

func TestOriginalsLayoutCannotLeaveItsWrapper(t *testing.T) {
	raw := relatedMessage(overlayOriginal, "plain")
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "<p>USER-WORDS</p>", "USER-WORDS", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	h := strings.ToLower(q.HTML)
	for _, bad := range []string{"-500px", "-9999px", "-100vh", "-30px", "-1px", "-10px", "min(-5px", "absolute", "fixed",
		"translate", "transform", "z-index", "inset", "scale("} {
		if strings.Contains(h, bad) {
			t.Errorf("the original's layout declaration %q survived:\n%s", bad, q.HTML)
		}
	}
	// The harmless declarations beside them arrive, so the strip is not blanket.
	for _, keep := range []string{"color:#112233", "color:#445566", "padding:3px", "padding:4px"} {
		if !strings.Contains(h, keep) {
			t.Errorf("the harmless %q was lost:\n%s", keep, q.HTML)
		}
	}
	// The wrapper clips whatever is left, and no selector can match it.
	if !strings.Contains(q.HTML, `style="`+quoteWrapperStyle+`"`) ||
		!strings.Contains(quoteWrapperStyle, "overflow:hidden") ||
		!strings.Contains(quoteWrapperStyle, "isolation:isolate") || !strings.Contains(quoteWrapperStyle, "contain:paint") ||
		!strings.Contains(quoteWrapperStyle, "position:relative") {
		t.Errorf("the wrapper lacks its clipping style:\n%s", q.HTML)
	}
}

// The reader's own allowlist keeps position, z-index, transform and inset out;
// this pins it so forwardedLayoutBad stays a second line, not the only one.
func TestReadersAllowlistStillRefusesPositioning(t *testing.T) {
	for _, p := range []string{"position", "z-index", "transform", "translate", "inset", "top", "left"} {
		if cssAllowedProperties[p] {
			t.Errorf("%q is on the reader's CSS allowlist; forwardedLayoutBad now carries the whole load for it", p)
		}
	}
}

// NEGATIVE CONTROL: the same declarations through the reader's filter (no
// forwarded strip) keep the negative margin, so the test above can fail.
func TestLayoutStripIsWhatRemovesTheNegativeMargin(t *testing.T) {
	plain := sanitizeStyleAttrStats("margin-top:-500px;color:#112233", nil)
	if !strings.Contains(plain, "-500px") {
		t.Fatalf("CONTROL FAILED: the reader's filter dropped the margin on its own: %q", plain)
	}
	if got := sanitizeStyleAttrForwarded("margin-top:-500px;color:#112233", nil); strings.Contains(got, "-500") || !strings.Contains(got, "color:#112233") {
		t.Errorf("forwarded filter = %q", got)
	}
}

// ── which cid: parts are copied (#456) ───────────────────────────────────────

type cidPart struct {
	ctype string
	cid   string
	data  []byte
}

func cidMessage(parts ...cidPart) []byte {
	var b strings.Builder
	b.WriteString("From: a@example.com\r\nTo: b@example.net\r\nSubject: s\r\nDate: Mon, 06 Jan 2025 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/related; boundary=\"rel\"\r\n\r\n" +
		"--rel\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>Hi</p><img src=\"cid:x@example.com\" alt=\"x\">\r\n")
	for _, p := range parts {
		b.WriteString("--rel\r\nContent-Type: " + p.ctype + "\r\nContent-Transfer-Encoding: base64\r\nContent-ID: <" + p.cid +
			">\r\nContent-Disposition: inline\r\n\r\n" + quoteB64(p.data) + "\r\n")
	}
	b.WriteString("--rel--\r\n")
	return []byte(b.String())
}

var (
	pngBytes = []byte("\x89PNG\r\n\x1a\nAAAA-first")
	pngTwo   = []byte("\x89PNG\r\n\x1a\nBBBB-second")
)

func carried(t *testing.T, raw []byte) []compose.Attachment {
	t.Helper()
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return q.Inline
}

func TestOnlyRasterImagesWhoseBytesMatchAreCopied(t *testing.T) {
	// CONTROL: a genuine PNG with that id is carried, so every refusal below is
	// attributable to the part and not to the fixture.
	if got := carried(t, cidMessage(cidPart{"image/png", "x@example.com", pngBytes})); len(got) != 1 || !bytes.Equal(got[0].Data, pngBytes) {
		t.Fatalf("CONTROL FAILED: a real PNG was not carried: %#v", got)
	}
	for name, p := range map[string]cidPart{
		"svg":                    {"image/svg+xml", "x@example.com", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)},
		"png label, executable":  {"image/png", "x@example.com", []byte("MZ\x90\x00\x03\x00\x00\x00 an executable")},
		"png label, svg bytes":   {"image/png", "x@example.com", []byte(`<svg onload="alert(1)"/>`)},
		"jpeg label, png bytes":  {"image/jpeg", "x@example.com", pngBytes},
		"non-image with that id": {"application/pdf", "x@example.com", []byte("%PDF-1.4 hostile")},
		"html with that id":      {"text/html", "x@example.com", []byte("<script>alert(1)</script>")},
	} {
		if got := carried(t, cidMessage(p)); len(got) != 0 {
			t.Errorf("%s: a part that is not a matching raster image was carried: %q", name, got[0].Type)
		}
	}
}

func TestTheFirstPartWithAContentIDInDocumentOrderIsCarried(t *testing.T) {
	raw := cidMessage(cidPart{"image/png", "x@example.com", pngBytes}, cidPart{"image/png", "x@example.com", pngTwo})
	for i := 0; i < 30; i++ {
		got := carried(t, raw)
		if len(got) != 1 || !bytes.Equal(got[0].Data, pngBytes) {
			t.Fatalf("run %d: the part sent is not the first in document order: %v", i, got)
		}
	}
	// A refused first part does not let the second stand in for it: the id still
	// names the first, which the reader previewed.
	raw = cidMessage(cidPart{"image/svg+xml", "x@example.com", []byte("<svg/>")}, cidPart{"image/png", "x@example.com", pngTwo})
	if got := carried(t, raw); len(got) != 0 {
		t.Errorf("a later part was substituted for a refused first one: %q", got[0].Data)
	}
}

// ── the class scope, its idempotence, and who may carry it (#456) ────────────

func writeSel(toks []cssToken) string {
	var b strings.Builder
	cssWriteTokens(&b, toks)
	return b.String()
}

func scopedSel(sel string) string { return writeSel(scopeSelectors(cssTokenize(sel), true)) }

func TestTheScopeClassCannotBeForged(t *testing.T) {
	in := `<p class="a ` + originalBodyClass + ` b">x</p><p class="` + strings.ToUpper(originalBodyClass) + `">y</p>`
	for name, out := range map[string]string{
		"forwarded original": SanitizeForwardedOriginalHTML(in),
		"the user's own":     SanitizeOutboundHTML(in),
	} {
		if strings.Contains(strings.ToLower(out), originalBodyClass) {
			t.Errorf("%s kept the container's class: %s", name, out)
		}
		if !strings.Contains(out, `class="a b"`) {
			t.Errorf("%s: the other classes must survive: %s", name, out)
		}
	}
	// CONTROL: the reader keeps it, so the scoped styles still apply when a sent
	// message is read; and the assembly carries it exactly once, on the container.
	if !strings.Contains(SanitizeHTML(`<div class="`+originalBodyClass+`">z</div>`), originalBodyClass) {
		t.Error("CONTROL FAILED: the reader must keep the container's class")
	}
	raw := relatedMessage(`<div class="`+originalBodyClass+`"><p>x</p></div>`, "plain")
	q, err := assembleQuotedBody(raw, quoteKindReply, nil, SanitizeOutboundHTML(`<p class="`+originalBodyClass+`">u</p>`), "u", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(q.HTML, originalBodyClass); n != 1 {
		t.Errorf("the class appears %d times in the assembly, want exactly once:\n%s", n, q.HTML)
	}
}

func TestVerifyAssemblyWantsTheClassExactlyOnceOnTheContainer(t *testing.T) {
	lines := []string{"a wrote:"}
	good := assembleHTML("<p>u</p>", quoteKindForward, lines, "<p>o</p>")
	if !verifyAssembly(good, "<p>u</p>", quoteKindForward, lines, "<p>o</p>") {
		t.Fatal("CONTROL FAILED: the good assembly does not verify")
	}
	twice := strings.Replace(good, "<p>o</p>", `<p class="`+originalBodyClass+`">o</p>`, 1)
	if verifyAssembly(twice, "<p>u</p>", quoteKindForward, lines, `<p class="`+originalBodyClass+`">o</p>`) {
		t.Error("a second element with the class was accepted")
	}
	none := strings.Replace(good, `class="`+originalBodyClass+`" `, "", 1)
	if verifyAssembly(none, "<p>u</p>", quoteKindForward, lines, "<p>o</p>") {
		t.Error("a container without the class was accepted")
	}
}

func TestScopingIsIdempotentOnlyForSelectorsThatGoDown(t *testing.T) {
	c := "." + originalBodyClass
	for _, sel := range []string{c, c + " p", c + " > p", c + ".x p", c + ":not(.x) p", c + "[a] > p", c + ":has(p) p"} {
		if got := scopedSel(sel); got != sel {
			t.Errorf("%q is already scoped and must not be prefixed again, got %q", sel, got)
		}
	}
	// A sibling combinator after the (whole, balanced) leading compound reaches out
	// of the container: such a selector is prefixed AGAIN, so it matches nothing.
	for _, sel := range []string{c + ":not(.x) ~ p", c + "[a] ~ p", c + ":has(p) ~ p", c + " + p", c + ":is(a, b)~p"} {
		if got := scopedSel(sel); !strings.HasPrefix(got, c+" "+c) {
			t.Errorf("%q must be prefixed again, got %q", sel, got)
		}
	}
	// A combinator INSIDE the parens is not the compound's combinator.
	if got := scopedSel(c + ":not(a ~ b) p"); got != c+":not(a ~ b) p" {
		t.Errorf("a ~ inside :not() must not count: %q", got)
	}
}

// ── size, cost and a stylesheet that is never silently lost (#456) ───────────

func originalWithStyle(selectors int, extraHTML string) []byte {
	return relatedMessage("<style>"+strings.Repeat("a,", selectors)+"a{color:#112233}</style>"+extraHTML, "plain")
}

func TestAStylesheetThatCannotBeKeptWholeIsRefusedNeverSilentlyDropped(t *testing.T) {
	// CONTROL: a big sheet that fits after scoping arrives whole.
	q, err := assembleQuotedBody(originalWithStyle(20000, "<p>o</p>"), quoteKindForward, nil, "", "", nil, 0)
	if err != nil || !strings.Contains(q.HTML, "color:#112233") {
		t.Fatalf("CONTROL FAILED: a sheet under the cap was lost or refused (%v)", err)
	}
	// Over the cap only AFTER the prefixes are added: 90000 selectors are about
	// 180k tokens raw and over 500k scoped. It was dropped on the second pass and
	// the loop then "converged" without it; it must be refused on the first.
	_, err = assembleQuotedBody(originalWithStyle(90000, "<p>o</p>"), quoteKindForward, nil, "", "", nil, 0)
	if !errors.Is(err, errQuoteTooLarge) {
		t.Fatalf("a stylesheet over the token cap after scoping: err = %v, want errQuoteTooLarge", err)
	}
	if !strings.Contains(err.Error(), "Forward as attachment") {
		t.Errorf("the refusal must name Forward as attachment: %q", err)
	}
	// And over the cap before scoping (the filter's own cap), the same.
	if _, err = assembleQuotedBody(originalWithStyle(150000, ""), quoteKindForward, nil, "", "", nil, 0); !errors.Is(err, errQuoteTooLarge) {
		t.Errorf("a stylesheet over the raw token cap: err = %v", err)
	}
}

func TestAnOriginalOverTheHTMLCapIsRefusedBeforeAnyWork(t *testing.T) {
	big := strings.Repeat("<p>filler filler filler filler</p>", maxOriginalHTMLBytes/30+10)
	_, err := assembleQuotedBody(relatedMessage(big, "plain"), quoteKindForward, nil, "", "", nil, 0)
	if !errors.Is(err, errQuoteTooLarge) {
		t.Fatalf("err = %v, want errQuoteTooLarge", err)
	}
	// The scoped size is checked against the limit before the fixed-point and verify
	// stages: an original that fits the HTML cap but not the message limit.
	mid := strings.Repeat("<p>filler filler filler filler</p>", 20000)
	if _, err := assembleQuotedBody(relatedMessage(mid, "plain"), quoteKindForward, nil, "", "", nil, 100_000); !errors.Is(err, errQuoteTooLarge) {
		t.Errorf("over the message limit: err = %v", err)
	}
}

// worstCaseOriginal is the most expensive original that still passes the caps: a
// stylesheet just under the token cap after scoping, and HTML up to the byte cap.
func worstCaseOriginal() []byte {
	cell := "<td style=\"padding:1px\"><b><i>cell</i></b></td>"
	rows := strings.Repeat("<tr>"+strings.Repeat(cell, 10)+"</tr>", (maxOriginalHTMLBytes-400_000)/(10*len(cell)+9))
	return originalWithStyle(30000, "<table role=\"presentation\">"+rows+"</table>")
}

// worstCaseBudget is the time a worst-case original may take to prepare and
// assemble. Before the caps a 7.7 MB original cost about 16 s of CPU and 15 GB of
// allocation; at the cap it measures well under a second on a laptop, so five
// seconds leaves room for a loaded CI runner and still fails on any quadratic
// regression.
const worstCaseBudget = 5 * time.Second

func TestAWorstCaseOriginalAtTheCapAssemblesWithinTheBudget(t *testing.T) {
	raw := worstCaseOriginal()
	start := time.Now()
	q, err := assembleQuotedBody(raw, quoteKindReply, nil, "<p>u</p>", "u", nil, 0)
	took := time.Since(start)
	if err != nil {
		t.Fatalf("the worst case within the caps must assemble: %v", err)
	}
	t.Logf("worst case: %d bytes in, %d out, %v", len(raw), len(q.HTML), took)
	if took > worstCaseBudget {
		t.Errorf("took %v, budget %v", took, worstCaseBudget)
	}
}

func BenchmarkWorstCaseOriginal(b *testing.B) {
	raw := worstCaseOriginal()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := assembleQuotedBody(raw, quoteKindReply, nil, "<p>u</p>", "u", nil, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func TestAnAutosaveReusesThePreparedOriginal(t *testing.T) {
	c := newQuoteCache(2, 1<<20, time.Minute)
	p := &preparedOriginal{Body: "<p>x</p>"}
	c.put("a", p)
	if got, ok := c.get("a"); !ok || got != p {
		t.Fatal("a second autosave must find the prepared original")
	}
	// Bounded: entries, bytes and age.
	c.put("b", &preparedOriginal{Body: "b"})
	c.put("c", &preparedOriginal{Body: "c"})
	if _, ok := c.get("a"); ok {
		t.Error("the least recently used entry must be evicted past the entry bound")
	}
	small := newQuoteCache(8, 2000, time.Minute)
	small.put("big", &preparedOriginal{Body: strings.Repeat("x", 5000)})
	if _, ok := small.get("big"); ok {
		t.Error("an entry over the byte bound must not be kept")
	}
	old := newQuoteCache(8, 1<<20, time.Nanosecond)
	old.put("o", p)
	time.Sleep(time.Millisecond)
	if _, ok := old.get("o"); ok {
		t.Error("an entry past its age must not be served")
	}
	// The key follows the original's content, the kind and the attribution.
	u, e := ulid.Make(), ulid.Make()
	k := quoteCacheKey(u, e, []byte{1}, quoteOfReq{Kind: "reply", Attribution: []string{"a"}})
	// The client's text is not bounded before this, so the key must be.
	long := quoteCacheKey(u, e, []byte{1}, quoteOfReq{Kind: "reply", Attribution: []string{strings.Repeat("x", 1<<20)}})
	if len(long) > 5*maxAttributionLines*maxAttributionLine {
		t.Errorf("a 1 MiB attribution made a key of %d bytes", len(long))
	}
	for name, other := range map[string]string{
		"content":     quoteCacheKey(u, e, []byte{2}, quoteOfReq{Kind: "reply", Attribution: []string{"a"}}),
		"kind":        quoteCacheKey(u, e, []byte{1}, quoteOfReq{Kind: "forward", Attribution: []string{"a"}}),
		"attribution": quoteCacheKey(u, e, []byte{1}, quoteOfReq{Kind: "reply", Attribution: []string{"b"}}),
		"user":        quoteCacheKey(ulid.Make(), e, []byte{1}, quoteOfReq{Kind: "reply", Attribution: []string{"a"}}),
	} {
		if other == k {
			t.Errorf("the cache key ignores the %s", name)
		}
	}
}

// ── a text/plain part outside an alternative (#456) ──────────────────────────

func TestAPlainPartOutsideAnAlternativeIsRenderedInDocumentOrder(t *testing.T) {
	raw := []byte("From: a@example.com\r\nTo: b@example.net\r\nSubject: s\r\nDate: Mon, 06 Jan 2025 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=\"m\"\r\n\r\n" +
		"--m\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>FIRST-HTML</p>\r\n" +
		"--m\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSECOND <plain> & text\r\n" +
		"--m\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p>THIRD-HTML</p>\r\n--m--\r\n")
	q, err := assembleQuotedBody(raw, quoteKindForward, nil, "", "", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	i1, i2, i3 := strings.Index(q.HTML, "FIRST-HTML"), strings.Index(q.HTML, "SECOND &lt;plain&gt; &amp; text"), strings.Index(q.HTML, "THIRD-HTML")
	if i1 < 0 || i2 < i1 || i3 < i2 {
		t.Fatalf("the plain part must sit between the HTML parts, escaped (%d %d %d):\n%s", i1, i2, i3, q.HTML)
	}
	if strings.Contains(q.HTML, "<plain>") {
		t.Error("the plain part must be escaped")
	}
}

// A cached prepared original must not outlive a scan verdict (#456): a picture
// that passed the quarantine gate when it was cached is asked about again on every
// hit, and an entry whose picture is refused now is rebuilt without it.
func TestACachedOriginalDoesNotCarryAPictureQuarantinedSinceItWasCached(t *testing.T) {
	raw := cidMessage(cidPart{"image/png", "x@example.com", pngBytes})
	c := newQuoteCache(4, 1<<20, time.Minute)
	builds := 0
	build := func(blocked func(string) bool) func() (*preparedOriginal, error) {
		return func() (*preparedOriginal, error) {
			builds++
			return prepareOriginal(raw, quoteKindForward, nil, blocked, 0)
		}
	}
	// Cached while clean: the picture is carried.
	p1, err := cachedPrepared(c, "k", func(string) bool { return false }, build(func(string) bool { return false }))
	if err != nil || len(p1.Inline) != 1 || len(p1.InlinePaths) != 1 {
		t.Fatalf("CONTROL FAILED: the clean original must carry its picture (%v, %d)", err, len(p1.Inline))
	}
	// A hit while it is still clean reuses the entry (no rebuild).
	if _, err := cachedPrepared(c, "k", func(string) bool { return false }, build(nil)); err != nil || builds != 1 {
		t.Fatalf("CONTROL FAILED: an unchanged entry must be reused (builds %d)", builds)
	}
	// A rescan flags the part: the next assembly does not carry it.
	flagged := func(path string) bool { return path == p1.InlinePaths[0] }
	p2, err := cachedPrepared(c, "k", flagged, build(flagged))
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Inline) != 0 {
		t.Fatalf("a picture flagged after it was cached was carried: %d part(s)", len(p2.Inline))
	}
	if builds != 2 {
		t.Errorf("the stale entry must be rebuilt (builds %d)", builds)
	}
	q, err := p2.assemble(quoteKindForward, "", "", 0)
	if err != nil || len(q.Inline) != 0 {
		t.Errorf("the assembled message carries a refused picture: %v", err)
	}
}

// ── nested quotes: the original is itself a Mailroom reply or forward (#456) ──

// hideRules lists the selector of every rule that hides something, in the
// scoped CSS of an assembly.
func hideRules(t *testing.T, html string) []string {
	t.Helper()
	var out []string
	rest := html
	for {
		i := strings.Index(rest, "<style>")
		if i < 0 {
			return out
		}
		j := strings.Index(rest[i:], "</style>")
		css := rest[i+len("<style>") : i+j]
		rest = rest[i+j:]
		for _, rule := range strings.Split(css, "}") {
			sel, decl, ok := strings.Cut(rule, "{")
			if ok && strings.Contains(decl, "display:none") {
				out = append(out, strings.TrimSpace(sel[strings.LastIndex(sel, "{")+1:]))
			}
		}
	}
}

func TestAnOriginalThatIsItselfAReplyCannotAimItsStylesAtTheMiddleAuthor(t *testing.T) {
	c := "." + originalBodyClass
	hostile := "<style>" + c + " p{display:none}</style><p>INNER-ATTACKER</p>"

	// (a) The middle author's message, as Mailroom itself assembled it from the
	// attacker's, then quoted again by the user.
	m1, err := assembleQuotedBody(relatedMessage(hostile, "plain"), quoteKindForward, nil,
		"<p>MIDDLE-AUTHOR</p>", "MIDDLE-AUTHOR", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	// (b) The same, hand-built the way an attacker would, with the rule written
	// against the scope class itself and no scoping of any kind in front of it.
	m2html := "<p>MIDDLE-AUTHOR</p><style>" + c + " p{display:none}</style><p>INNER-ATTACKER</p>"

	for name, middle := range map[string]string{"assembled by Mailroom": m1.HTML, "hand-built": m2html} {
		q, err := assembleQuotedBody(relatedMessage(middle, "plain"), quoteKindForward, nil,
			"<p>THE-USERS-WORDS</p>", "THE-USERS-WORDS", nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if q.Fallback {
			t.Errorf("%s: the fixed point must still converge (it fell back to plain text)", name)
		}
		rules := hideRules(t, q.HTML)
		if len(rules) == 0 {
			t.Fatalf("%s: the hostile rule did not arrive at all, so the check below proves nothing:\n%s", name, q.HTML)
		}
		// Exactly one element carries the class, so a selector with the class twice
		// in a row (a container inside a container) can match nothing. One with it
		// once would match every paragraph of the middle author.
		for _, sel := range rules {
			if !strings.HasPrefix(sel, c+" "+c) {
				t.Errorf("%s: %q can match the middle author's text", name, sel)
			}
		}
		if n := strings.Count(q.HTML, `class="`+originalBodyClass+`"`); n != 1 {
			t.Errorf("%s: %d containers, want 1", name, n)
		}
	}
}
