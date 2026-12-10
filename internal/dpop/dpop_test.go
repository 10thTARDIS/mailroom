// SPDX-License-Identifier: AGPL-3.0-only

package dpop

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	testURL = "https://mail.example.com/jmap"
	testTok = "mrd_exampletokenexampletokenexampletokenexampletoken"
)

var testNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// spec is a proof to sign; the zero value of each field means "the valid value".
type spec struct {
	key      *ecdsa.PrivateKey
	typ      string
	htm, htu string
	iat      *int64
	jti      *string
	ath      *string
	nonce    string
	// jwkOverride replaces the header's jwk (a private key, another curve, ...).
	jwkOverride any
}

func ptr[T any](v T) *T { return &v }

func (s spec) sign(t *testing.T) string {
	t.Helper()
	key := s.key
	if key == nil {
		key = newKey(t)
	}
	typ := s.typ
	if typ == "" {
		typ = ProofType
	}
	var jwk any = jose.JSONWebKey{Key: &key.PublicKey}
	if s.jwkOverride != nil {
		jwk = s.jwkOverride
	}
	hdr := map[string]any{"alg": "ES256", "typ": typ, "jwk": jwk}
	return signRaw(t, key, hdr, s.payload())
}

func (s spec) payload() map[string]any {
	p := map[string]any{"htm": "GET", "htu": testURL, "iat": testNow.Unix(), "jti": "jti-" + randID()}
	if s.htm != "" {
		p["htm"] = s.htm
	}
	if s.htu != "" {
		p["htu"] = s.htu
	}
	if s.iat != nil {
		p["iat"] = *s.iat
	}
	if s.jti != nil {
		p["jti"] = *s.jti
	}
	if s.ath != nil {
		p["ath"] = *s.ath
	}
	if s.nonce != "" {
		p["nonce"] = s.nonce
	}
	return p
}

func randID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// signRaw builds an ES256 compact JWS with an arbitrary header map.
func signRaw(t *testing.T, key *ecdsa.PrivateKey, hdr, payload map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(hdr)
	p, _ := json.Marshal(payload)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sum := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func athOf(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func params(proof string) Params {
	return Params{Proof: proof, Method: "GET", URL: testURL, Now: testNow}
}

func wantCheck(t *testing.T, err error, c Check) {
	t.Helper()
	if err == nil {
		t.Fatalf("the proof was accepted; want it refused by the %q check", c)
	}
	if !IsCheck(err, c) {
		t.Fatalf("err = %v; want the %q check", err, c)
	}
}

func TestValidProof(t *testing.T) {
	key := newKey(t)
	jkt, _ := Thumbprint(&jose.JSONWebKey{Key: &key.PublicKey})
	pr, err := Verify(Params{Proof: spec{key: key, ath: ptr(athOf(testTok))}.sign(t), Method: "GET", URL: testURL + "?x=1#f",
		AccessToken: testTok, ExpectedJKT: jkt, Now: testNow})
	if err != nil {
		t.Fatalf("a valid proof was refused: %v", err)
	}
	if pr.JKT != jkt || !ValidThumbprint(pr.JKT) {
		t.Errorf("JKT = %q, want %q", pr.JKT, jkt)
	}
}

func TestTypRequired(t *testing.T) {
	for _, typ := range []string{"JWT", "dpop+JWT", "at+jwt"} {
		_, err := Verify(params(spec{typ: typ}.sign(t)))
		wantCheck(t, err, CheckTyp)
	}
	key := newKey(t)
	proof := signRaw(t, key, map[string]any{"alg": "ES256", "jwk": jose.JSONWebKey{Key: &key.PublicKey}}, spec{}.payload())
	_, err := Verify(params(proof))
	wantCheck(t, err, CheckTyp)
}

func TestAlgNoneRefused(t *testing.T) {
	key := newKey(t)
	h, _ := json.Marshal(map[string]any{"alg": "none", "typ": ProofType, "jwk": jose.JSONWebKey{Key: &key.PublicKey}})
	p, _ := json.Marshal(spec{}.payload())
	proof := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p) + "."
	_, err := Verify(params(proof))
	wantCheck(t, err, CheckAlg)
}

// HS256 with the public key as the secret (the classic key-confusion forgery).
func TestAlgHS256WithPublicKeyAsSecretRefused(t *testing.T) {
	key := newKey(t)
	pubJSON, _ := json.Marshal(jose.JSONWebKey{Key: &key.PublicKey})
	h, _ := json.Marshal(map[string]any{"alg": "HS256", "typ": ProofType, "jwk": json.RawMessage(pubJSON)})
	p, _ := json.Marshal(spec{}.payload())
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	mac := hmac.New(sha256.New, pubJSON)
	mac.Write([]byte(input))
	proof := input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	_, err := Verify(params(proof))
	wantCheck(t, err, CheckAlg)
}

func TestOtherAlgsRefused(t *testing.T) {
	key := newKey(t)
	for _, alg := range []string{"ES384", "ES512", "RS256", "PS256", "EdDSA", "es256"} {
		proof := signRaw(t, key, map[string]any{"alg": alg, "typ": ProofType, "jwk": jose.JSONWebKey{Key: &key.PublicKey}}, spec{}.payload())
		_, err := Verify(params(proof))
		wantCheck(t, err, CheckAlg)
	}
}

func TestJWKMustBeAPublicP256Key(t *testing.T) {
	key := newKey(t)
	// Private parameters in the header.
	_, err := Verify(params(spec{key: key, jwkOverride: jose.JSONWebKey{Key: key}}.sign(t)))
	wantCheck(t, err, CheckKey)
	// Another curve.
	k384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	_, err = Verify(params(spec{key: key, jwkOverride: jose.JSONWebKey{Key: &k384.PublicKey}}.sign(t)))
	wantCheck(t, err, CheckKey)
	// No jwk at all.
	proof := signRaw(t, key, map[string]any{"alg": "ES256", "typ": ProofType}, spec{}.payload())
	_, err = Verify(params(proof))
	wantCheck(t, err, CheckKey)
}

func TestSignatureMustVerify(t *testing.T) {
	signer, other := newKey(t), newKey(t)
	// Signed by one key, presenting another's public key.
	_, err := Verify(params(spec{key: signer, jwkOverride: jose.JSONWebKey{Key: &other.PublicKey}}.sign(t)))
	wantCheck(t, err, CheckSignature)
	// A tampered payload.
	parts := strings.Split(spec{key: signer}.sign(t), ".")
	forged, _ := json.Marshal(map[string]any{"htm": "GET", "htu": testURL, "iat": testNow.Unix(), "jti": "forged"})
	_, err = Verify(params(parts[0] + "." + base64.RawURLEncoding.EncodeToString(forged) + "." + parts[2]))
	wantCheck(t, err, CheckSignature)
}

func TestAnotherKeyIsAMismatch(t *testing.T) {
	bound, thief := newKey(t), newKey(t)
	jkt, _ := Thumbprint(&jose.JSONWebKey{Key: &bound.PublicKey})
	p := params(spec{key: thief}.sign(t))
	p.ExpectedJKT = jkt
	_, err := Verify(p)
	wantCheck(t, err, CheckKeyMismatch)
	// The mismatch is reported before the claims are read: a stale, wrong-method
	// proof from the wrong key is still "another key".
	p = params(spec{key: thief, htm: "POST", iat: ptr(testNow.Unix() - 3600)}.sign(t))
	p.ExpectedJKT = jkt
	_, err = Verify(p)
	wantCheck(t, err, CheckKeyMismatch)
}

func TestMethodMustMatch(t *testing.T) {
	_, err := Verify(params(spec{htm: "POST"}.sign(t)))
	wantCheck(t, err, CheckMethod)
	_, err = Verify(params(spec{htm: "get"}.sign(t)))
	wantCheck(t, err, CheckMethod)
}

func TestURLMustMatch(t *testing.T) {
	for _, htu := range []string{
		"https://mail.example.com/jmap/upload/",
		"https://evil.example.net/jmap",
		"http://mail.example.com/jmap",
		"https://mail.example.com:8443/jmap",
		"https://mail.example.com/JMAP",
		"/jmap",
	} {
		_, err := Verify(params(spec{htu: htu}.sign(t)))
		wantCheck(t, err, CheckURL)
	}
}

func TestURLIgnoresQueryFragmentAndHostCase(t *testing.T) {
	if _, err := Verify(params(spec{htu: "HTTPS://Mail.Example.com/jmap?a=b#c"}.sign(t))); err != nil {
		t.Fatalf("a proof differing only in query, fragment and host case was refused: %v", err)
	}
}

func TestIATWindow(t *testing.T) {
	for _, off := range []int64{-61, 61, -3600, 3600} {
		_, err := Verify(params(spec{iat: ptr(testNow.Unix() + off)}.sign(t)))
		wantCheck(t, err, CheckIAT)
	}
	for _, off := range []int64{-59, 0, 59} {
		if _, err := Verify(params(spec{iat: ptr(testNow.Unix() + off)}.sign(t))); err != nil {
			t.Fatalf("iat offset %d refused: %v", off, err)
		}
	}
	key := newKey(t)
	p := spec{}.payload()
	delete(p, "iat")
	proof := signRaw(t, key, map[string]any{"alg": "ES256", "typ": ProofType, "jwk": jose.JSONWebKey{Key: &key.PublicKey}}, p)
	_, err := Verify(params(proof))
	wantCheck(t, err, CheckIAT)
}

func TestJTIRequired(t *testing.T) {
	_, err := Verify(params(spec{jti: ptr("")}.sign(t)))
	wantCheck(t, err, CheckJTI)
	_, err = Verify(params(spec{jti: ptr(strings.Repeat("a", MaxJTIBytes+1))}.sign(t)))
	wantCheck(t, err, CheckJTI)
	// Stored as text: a NUL or other control byte, or a space, is a refusal, not a
	// database error.
	for _, bad := range []string{"a\x00b", "a\nb", "a b", "a\x7fb", "caf\u00e9"} {
		_, err = Verify(params(spec{jti: ptr(bad)}.sign(t)))
		wantCheck(t, err, CheckJTI)
	}
}

func TestAthRequiredForResourceRequests(t *testing.T) {
	p := params(spec{}.sign(t))
	p.AccessToken = testTok
	_, err := Verify(p) // no ath
	wantCheck(t, err, CheckAth)
	p = params(spec{ath: ptr(athOf("mrd_someothertoken"))}.sign(t))
	p.AccessToken = testTok
	_, err = Verify(p) // ath of another token
	wantCheck(t, err, CheckAth)
	p = params(spec{ath: ptr(athOf(testTok))}.sign(t))
	p.AccessToken = testTok
	if _, err = Verify(p); err != nil {
		t.Fatalf("a proof with the right ath was refused: %v", err)
	}
}

func TestNonceRequiredWhenAsked(t *testing.T) {
	n, err := NewNonces([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	check := func(proof string) error {
		p := params(proof)
		p.Nonce = func(s string) bool { return n.Valid(s, testNow) }
		_, err := Verify(p)
		return err
	}
	wantCheck(t, check(spec{}.sign(t)), CheckNonce)                                                // missing
	wantCheck(t, check(spec{nonce: "not-a-nonce"}.sign(t)), CheckNonce)                            // wrong
	wantCheck(t, check(spec{nonce: n.Current(testNow.Add(-5 * time.Minute))}.sign(t)), CheckNonce) // stale
	if err := check(spec{nonce: n.Current(testNow)}.sign(t)); err != nil {
		t.Fatalf("a current nonce was refused: %v", err)
	}
	if err := check(spec{nonce: n.Current(testNow.Add(-NonceStep))}.sign(t)); err != nil {
		t.Fatalf("the previous step's nonce was refused: %v", err)
	}
}

// TestStaleNonceRefusedBeforeTheSignature: a proof whose nonce has gone stale is
// refused without the ECDSA verify, so resending one costs the server only a MAC.
// A broken signature carrying a stale nonce shows the order: it is "nonce".
func TestStaleNonceRefusedBeforeTheSignature(t *testing.T) {
	n, err := NewNonces([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	signer, other := newKey(t), newKey(t)
	stale := n.Current(testNow.Add(-5 * time.Minute))
	p := params(spec{key: signer, nonce: stale, jwkOverride: jose.JSONWebKey{Key: &other.PublicKey}}.sign(t))
	p.Nonce = func(s string) bool { return n.Valid(s, testNow) }
	_, err = Verify(p)
	wantCheck(t, err, CheckNonce)
	// With a current nonce the same broken signature is still a signature failure:
	// the early check trusts the unverified claims for nothing but the refusal.
	p = params(spec{key: signer, nonce: n.Current(testNow), jwkOverride: jose.JSONWebKey{Key: &other.PublicKey}}.sign(t))
	p.Nonce = func(s string) bool { return n.Valid(s, testNow) }
	_, err = Verify(p)
	wantCheck(t, err, CheckSignature)
}

func TestNonceKeyedAndStateless(t *testing.T) {
	a, _ := NewNonces([]byte(strings.Repeat("a", 32)))
	a2, _ := NewNonces([]byte(strings.Repeat("a", 32)))
	b, _ := NewNonces([]byte(strings.Repeat("b", 32)))
	if !a2.Valid(a.Current(testNow), testNow) {
		t.Error("two processes with one key must agree on the nonce")
	}
	if b.Valid(a.Current(testNow), testNow) {
		t.Error("a nonce from another key was accepted")
	}
	if a.Valid(a.Current(testNow), testNow.Add(2*NonceStep)) {
		t.Error("a nonce two steps old was accepted")
	}
	if _, err := NewNonces([]byte("short")); err == nil {
		t.Error("a short nonce key was accepted")
	}
}

func TestReplayedJTIRefused(t *testing.T) {
	seen := map[string]bool{}
	cache := func(jkt, jti string, _ time.Time) (bool, error) {
		k := jkt + "|" + jti
		if seen[k] {
			return false, nil
		}
		seen[k] = true
		return true, nil
	}
	key := newKey(t)
	proof := spec{key: key, jti: ptr("same-jti-0123456789")}.sign(t)
	p := params(proof)
	p.Replay = cache
	if _, err := Verify(p); err != nil {
		t.Fatalf("the first use was refused: %v", err)
	}
	_, err := Verify(p)
	wantCheck(t, err, CheckReplay)
	// The same jti under ANOTHER key is a different proof.
	p2 := params(spec{jti: ptr("same-jti-0123456789")}.sign(t))
	p2.Replay = cache
	if _, err := Verify(p2); err != nil {
		t.Fatalf("the same jti under another key was refused: %v", err)
	}
}

// A proof refused for another reason must not use up its jti.
func TestRefusedProofDoesNotBurnItsJTI(t *testing.T) {
	calls := 0
	p := params(spec{htm: "POST"}.sign(t))
	p.Replay = func(string, string, time.Time) (bool, error) { calls++; return true, nil }
	_, err := Verify(p)
	wantCheck(t, err, CheckMethod)
	if calls != 0 {
		t.Errorf("the replay cache was written %d times for a refused proof", calls)
	}
}

func TestReplayCacheFaultIsNotARefusal(t *testing.T) {
	p := params(spec{}.sign(t))
	p.Replay = func(string, string, time.Time) (bool, error) { return false, errors.New("db down") }
	_, err := Verify(p)
	if err == nil || IsCheck(err, CheckReplay) {
		t.Fatalf("err = %v; a cache fault must surface as itself", err)
	}
}

func TestMalformedProofs(t *testing.T) {
	for _, s := range []string{"", "a.b", "a.b.c", "....", strings.Repeat("a", MaxProofBytes+1)} {
		_, err := Verify(params(s))
		if err == nil || !IsCheck(err, CheckMalformed) {
			t.Errorf("%.20q: err = %v, want malformed", s, err)
		}
	}
}

func TestValidThumbprint(t *testing.T) {
	good, _ := Thumbprint(&jose.JSONWebKey{Key: &newKey(t).PublicKey})
	if !ValidThumbprint(good) {
		t.Error("a real thumbprint was refused")
	}
	for _, s := range []string{"", "short", good + "A", strings.Repeat("!", 43), strings.Repeat("A", 42) + "B"} {
		if ValidThumbprint(s) {
			t.Errorf("%q accepted", s)
		}
	}
}
