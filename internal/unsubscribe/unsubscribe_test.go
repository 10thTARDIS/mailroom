// SPDX-License-Identifier: AGPL-3.0-only

package unsubscribe

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"

	"mailroom/internal/dkimverify"
	"mailroom/internal/mime"
)

// Real signatures: what is under test is whether the signature vouches for the
// address, so a made-up one would prove nothing.

const (
	hTargets = "List-Unsubscribe: <mailto:off@news.example.net>, <https://news.example.net/u/tok?x=1>\r\n"
	hPost    = "List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n"
)

type signer struct {
	prv ed25519.PrivateKey
	rec string
}

func newSigner(t *testing.T) signer {
	t.Helper()
	pub, prv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{prv, "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)}
}

func (s signer) sign(t *testing.T, headers string, keys ...string) string {
	t.Helper()
	msg := headers + "From: News <news@example.net>\r\nTo: you@example.org\r\nSubject: hi\r\n\r\nbody\r\n"
	var out bytes.Buffer
	if err := dkim.Sign(&out, strings.NewReader(msg), &dkim.SignOptions{Domain: "example.net", Selector: "s1",
		Signer: s.prv, HeaderKeys: append([]string{"From"}, keys...)}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func (s signer) prover() Prover {
	return dkimverify.New(dkimverify.Options{LookupTXT: func(_ context.Context, name string) ([]string, error) {
		if name == "s1._domainkey.example.net" && s.rec != "" {
			return []string{s.rec}, nil
		}
		return nil, nil
	}})
}

var both = []string{"List-Unsubscribe", "List-Unsubscribe-Post"}

func TestProve(t *testing.T) {
	s := newSigner(t)
	good := s.sign(t, hTargets+hPost, both...)
	cases := []struct {
		name string
		raw  string
		p    Prover
		want Reason
	}{
		{"covered and valid", good, s.prover(), ""},
		{"signature leaves out Post", s.sign(t, hTargets+hPost, "List-Unsubscribe"), s.prover(), ReasonNotSigned},
		{"signature leaves out the address", s.sign(t, hTargets+hPost, "List-Unsubscribe-Post"), s.prover(), ReasonNotSigned},
		{"no signature", hTargets + hPost + "From: a@example.net\r\n\r\nbody\r\n", s.prover(), ReasonNotSigned},
		{"a second address header above the signed one", "List-Unsubscribe: <https://evil.example/x>\r\n" + good, s.prover(), ReasonAmbiguous},
		{"the same, its name spaced from the colon", "List-Unsubscribe : <https://evil.example/x>\r\n" + good, s.prover(), ReasonAmbiguous},
		{"a second Post header", hPost + good, s.prover(), ReasonAmbiguous},
		{"the address changed after signing", strings.Replace(good, "https://news.example.net/u", "https://evil.example/u", 1), s.prover(), ReasonNotVerified},
		{"the body changed after signing", strings.Replace(good, "\r\n\r\nbody", "\r\n\r\nnews", 1), s.prover(), ReasonNotVerified},
		{"the key is gone from DNS", good, signer{}.prover(), ReasonNotVerified},
		{"signed as absent, then added", "List-Unsubscribe: <https://evil.example/x>\r\n" + hPost + s.sign(t, "", both...), s.prover(), ReasonNotVerified},
	}
	for _, c := range cases {
		o, why := Prove(context.Background(), c.p, []byte(c.raw), "news@example.net")
		if why != c.want || (o != nil) != (c.want == "") {
			t.Errorf("%s: offer %v, reason %q, want %q", c.name, o != nil, why, c.want)
		}
	}
	o, _ := Prove(context.Background(), s.prover(), []byte(good), "news@example.net")
	if o == nil || o.Host != "news.example.net" || o.Address.String() != "https://news.example.net/u/tok?x=1" {
		t.Errorf("offer = %+v", o)
	}
}

// Many services write the address in encoded words. The signature is over those
// bytes, so it vouches for the address in them, and for no other.
func TestProveReadsEncodedWords(t *testing.T) {
	const encoded = "List-Unsubscribe: =?us-ascii?Q?=3Chttps=3A=2F=2Fnews=2Eexample=2Enet=2Fu?=\r\n =?us-ascii?Q?=2Ftok=3Fx=3D1=3E?=\r\n"
	s := newSigner(t)
	good := s.sign(t, encoded+hPost, both...)
	o, why := Prove(context.Background(), s.prover(), []byte(good), "news@example.net")
	if o == nil || o.Address.String() != "https://news.example.net/u/tok?x=1" {
		t.Fatalf("offer = %+v, reason %q", o, why)
	}
	changed := strings.Replace(good, "=3Chttps=3A=2F=2Fnews", "=3Chttps=3A=2F=2Fevil", 1)
	if changed == good {
		t.Fatal("the fixture was not changed")
	}
	if o, why := Prove(context.Background(), s.prover(), []byte(changed), "news@example.net"); o != nil || why != ReasonNotVerified {
		t.Errorf("changed after signing: offer %v, reason %q, want notVerified", o != nil, why)
	}
}

// A valid signature that covers neither header must not vouch for another
// signature that covers both and fails.
func TestProveNeedsTheCoveringSignatureToPass(t *testing.T) {
	good, bad := newSigner(t), newSigner(t)
	raw := bad.sign(t, hTargets+hPost, both...) // signed with a key DNS does not have
	var out bytes.Buffer
	if err := dkim.Sign(&out, strings.NewReader(raw), &dkim.SignOptions{Domain: "example.net", Selector: "s1",
		Signer: good.prv, HeaderKeys: []string{"From"}}); err != nil {
		t.Fatal(err)
	}
	passed := 0
	for _, r := range good.prover().Verify(context.Background(), out.Bytes()) {
		if r.Status == dkimverify.StatusPass {
			passed++
		}
	}
	if passed != 1 {
		t.Fatalf("the fixture has %d passing signatures, want 1", passed)
	}
	if o, why := Prove(context.Background(), good.prover(), out.Bytes(), "news@example.net"); o != nil || why != ReasonNotVerified {
		t.Errorf("offer %v, reason %q, want notVerified", o != nil, why)
	}
}

func TestReadForms(t *testing.T) {
	msg := func(h string) []byte { return []byte(h + "From: a@example.net\r\n\r\nbody\r\n") }
	lu := func(v string) []byte { return msg("List-Unsubscribe: " + v + "\r\n" + hPost) }
	cases := []struct {
		name string
		raw  []byte
		want Reason
	}{
		{"ordinary", msg(hTargets + hPost), ""},
		{"port 443 named", lu("<https://news.example.net:443/u>"), ""},
		{"scheme in capitals", lu("<HTTPS://news.example.net/u>"), ""},
		{"no Post header", msg(hTargets), ReasonNotOffered},
		{"another Post value", msg(hTargets + "List-Unsubscribe-Post: something\r\n"), ReasonNotOffered},
		{"mailto only", lu("<mailto:off@news.example.net>"), ReasonNotOffered},
		{"http only", lu("<http://news.example.net/u>"), ReasonNotOffered},
		{"two https addresses", lu("<https://a.example/u>, <https://b.example/u>"), ReasonAmbiguous},
		{"another port", lu("<https://news.example.net:8443/u>"), ReasonUnusableAddress},
		{"a user name", lu("<https://bank.example@news.example.net/u>"), ReasonUnusableAddress},
		{"no host", lu("<https:///u>"), ReasonUnusableAddress},
		{"a host that is not plain letters", lu("<https://n\u0435ws.example.net/u>"), ReasonUnusableAddress},
		{"an IPv6 literal", lu("<https://[::1]/u>"), ReasonUnusableAddress},
		{"encoded words, folded", lu("=?us-ascii?Q?=3Chttps=3A=2F=2Fnews=2Eexample=2Enet?=\r\n =?us-ascii?Q?=2Fu=3Fa=5Fb=3E?="), ""},
		{"an encoded Post value", msg(hTargets + "List-Unsubscribe-Post: =?utf-8?Q?List-Unsubscribe=3DOne-Click?=\r\n"), ""},
		{"a second https address in an encoded word", lu("<https://a.example/u>, =?us-ascii?Q?=3Chttps=3A=2F=2Fb=2Eexample=2Fu=3E?="), ReasonAmbiguous},
		{"an encoded host that is not plain letters", lu("=?utf-8?Q?=3Chttps://n=D0=B5ws.example.net/u=3E?="), ReasonUnusableAddress},
		{"an underscore that was not encoded", lu("=?us-ascii?Q?=3Chttps=3A=2F=2Fnews.example.net=2Fu_x=3E?="), ReasonUnusableAddress},
		{"a line break in an encoded word", lu("=?us-ascii?Q?=3Chttps://news.example.net/u=0D=0AX=3E?="), ReasonUnusableAddress},
		{"an encoded word in an unknown charset", lu("=?x-none?Q?=3Chttps://news.example.net/u=3E?="), ReasonNotOffered},
		{"far too long", lu("<https://news.example.net/" + strings.Repeat("a", maxTargets) + ">"), ReasonNotOffered},
		{"a header block too large to read whole", msg(hTargets + hPost + "X: " + strings.Repeat("a", 300<<10) + "\r\n"), ReasonAmbiguous},
		{"the headers only in the body", []byte("From: a@example.net\n\r\n" + hTargets + hPost), ReasonNotOffered},
	}
	for _, c := range cases {
		if o, why := Read(c.raw); why != c.want || (o != nil) != (c.want == "") {
			t.Errorf("%s: offer %v, reason %q, want %q", c.name, o != nil, why, c.want)
		}
	}
}

func TestLookUsesTheStoredVerdictOnlyToWithhold(t *testing.T) {
	s := newSigner(t)
	good := s.sign(t, hTargets+hPost, both...)
	trusted := []string{"mx.example.org"}
	cases := []struct {
		name, ar string
		want     Reason
	}{
		{"no verdict", "", ""},
		{"a pass for the signing domain", "mx.example.org; dkim=pass header.d=example.net", ""},
		{"a pass that names nobody", "mx.example.org; dkim=pass", ""},
		{"a failure", "mx.example.org; dkim=fail header.d=example.net", ReasonNotVerified},
		{"a pass for another domain", "mx.example.org; dkim=pass header.d=other.example", ReasonNotVerified},
		{"a failure from a server nobody trusts", "evil.example; dkim=fail header.d=example.net", ""},
	}
	for _, c := range cases {
		raw := good
		if c.ar != "" {
			raw = "Authentication-Results: " + c.ar + "\r\n" + good
		}
		m, err := mime.ParseBytes([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if o, why := Look([]byte(raw), "news@example.net", m.Header.Values("Authentication-Results"), time.Now(), trusted); why != c.want || (o != nil) != (c.want == "") {
			t.Errorf("%s: offer %v, reason %q, want %q", c.name, o != nil, why, c.want)
		}
	}
	if _, why := Look([]byte(s.sign(t, hTargets+hPost)), "news@example.net", nil, time.Now(), trusted); why != ReasonNotSigned {
		t.Errorf("no covering signature: %q", why)
	}
}

// signAs signs a whole message as another domain, whose key proverFor knows.
func (s signer) signAs(t *testing.T, domain, msg string, keys ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := dkim.Sign(&out, strings.NewReader(msg), &dkim.SignOptions{Domain: domain, Selector: "s1", Signer: s.prv,
		HeaderKeys: append([]string{"From"}, keys...)}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func proverFor(keys map[string]signer) Prover {
	return dkimverify.New(dkimverify.Options{LookupTXT: func(_ context.Context, name string) ([]string, error) {
		if s, ok := keys[strings.TrimPrefix(name, "s1._domainkey.")]; ok {
			return []string{s.rec}, nil
		}
		return nil, nil
	}})
}

// Someone else's signature is named, and never stands in for the sender's own.
func TestSigner(t *testing.T) {
	own, other := newSigner(t), newSigner(t)
	p := proverFor(map[string]signer{"example.net": own, "mailer.example": other})
	msg := hTargets + hPost + "From: News <news@list.example.net>\r\nTo: you@example.org\r\nSubject: hi\r\n\r\nbody\r\n"
	signed := own.signAs(t, "example.net", msg, both...)
	tampered := strings.Replace(signed, "https://news.example.net/u", "https://evil.example/u", 1)
	cases := []struct {
		name, raw, signer string
		look, prove       Reason
	}{
		{"the sender's organization", signed, "", "", ""},
		{"a mailing service alone", other.signAs(t, "mailer.example", msg, both...), "mailer.example", "", ""},
		{"both", other.signAs(t, "mailer.example", signed, both...), "", "", ""},
		{"changed on the way and signed again", other.signAs(t, "mailer.example", tampered, both...), "", "", ReasonNotVerified},
		{"the sender's covers neither, the service's does", other.signAs(t, "mailer.example", own.signAs(t, "example.net", msg), both...), "mailer.example", "", ""},
	}
	for _, c := range cases {
		for what, got := range map[string]func() (*Offer, Reason){
			"Look":  func() (*Offer, Reason) { return Look([]byte(c.raw), "news@list.example.net", nil, time.Now(), nil) },
			"Prove": func() (*Offer, Reason) { return Prove(context.Background(), p, []byte(c.raw), "news@list.example.net") },
		} {
			want := map[string]Reason{"Look": c.look, "Prove": c.prove}[what]
			o, why := got()
			if why != want || (o != nil) != (want == "") || o != nil && o.Signer != c.signer {
				t.Errorf("%s, %s: %+v, %q; want signer %q, %q", what, c.name, o, why, c.signer, want)
			}
		}
	}
}

// A signature that covers neither header passes. Next to it are a made-up one that
// claims both, a line with no colon, which the library counts, and enough others
// that it stops counting: nothing of the made-up one may be credited to the first.
func TestProveCreditsEachSignatureWithItsOwn(t *testing.T) {
	s := newSigner(t)
	signed := s.sign(t, "") // no List-Unsubscribe at all
	at := strings.Index(signed, "From: ")
	fake := "DKIM-Signature: v=1; a=ed25519-sha256; d=example.net; s=s1; h=from:list-unsubscribe:list-unsubscribe-post; bh=AAAA; b=AAAA\r\n"
	filler := "DKIM-Signature: v=1; a=ed25519-sha256; d=f.example; s=x; h=from; bh=AAAA; b=AAAA\r\n"
	for n := range 12 {
		raw := []byte("DKIM-Signature\r\n" + signed[:at] + fake + strings.Repeat(filler, n) + hTargets + hPost + signed[at:])
		passed := false
		for _, r := range s.prover().Verify(context.Background(), raw) {
			passed = passed || r.Status == dkimverify.StatusPass
		}
		if !passed {
			t.Fatalf("%d: the fixture's own signature does not pass", n)
		}
		if o, why := Prove(context.Background(), s.prover(), raw, "news@example.net"); o != nil || why != ReasonNotVerified {
			t.Errorf("%d more signatures: offer %v, %q", n, o != nil, why)
		}
	}
}

// h= bytes that only look like the header's name once white space is taken out.
func TestProveSplitLetterCoversNothing(t *testing.T) {
	s := newSigner(t)
	raw := hTargets + hPost + s.sign(t, "", "list-un\xc5 \xbfubscribe", "list-un\xc5 \xbfubscribe-post")
	if o, why := Prove(context.Background(), s.prover(), []byte(raw), "news@example.net"); o != nil {
		t.Errorf("offer, %q", why)
	}
}

// A field folded over a hundred thousand lines is read in time that grows with its
// size. The old way took ten seconds for this.
func TestReadManyFolds(t *testing.T) {
	raw := []byte("X: y\r\n" + strings.Repeat(" a\n", 80<<10) + "From: a@example.net\r\n\r\nbody\r\n")
	start := time.Now()
	Read(raw)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %s", d)
	}
}
