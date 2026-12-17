// SPDX-License-Identifier: AGPL-3.0-only

// Package dpop verifies DPoP proofs (RFC 9449) for first-party app tokens
// (ADR-062). It knows nothing of HTTP handlers or the database: a caller hands
// it a proof and the facts of the request it arrived on, and it either returns
// the proof key's thumbprint or an *Error naming the check that failed.
//
// Every check of ADR-062 section 4 lives in Verify, in this order: shape and
// size; typ; alg (ES256 only, never "none" or a MAC); the header's jwk (a public
// P-256 key and nothing else); the signature; the key's thumbprint against the
// one the device was bound to; htm; htu; iat; jti; ath; the server nonce; and
// finally the replay cache. The replay cache is last on purpose: a proof refused
// for any other reason must not use up its jti.
package dpop

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Limits. A proof is a header, a few claims and a signature; anything larger is
// not one.
const (
	// MaxProofBytes bounds the compact JWS before it is parsed.
	MaxProofBytes = 4096
	// MaxJTIBytes bounds the jti the replay cache stores.
	MaxJTIBytes = 256
	// IATWindow is how far a proof's iat may be from the server's clock, either way.
	IATWindow = 60 * time.Second
	// ReplayTTL is how long a (jkt, jti) is remembered. It must exceed the
	// window in which a proof can still pass the iat check (twice IATWindow).
	ReplayTTL = 5 * time.Minute
	// ProofType is the required typ header.
	ProofType = "dpop+jwt"
)

// Check names the check that refused a proof.
type Check string

const (
	CheckMalformed   Check = "malformed"
	CheckTyp         Check = "typ"
	CheckAlg         Check = "alg"
	CheckKey         Check = "jwk"
	CheckSignature   Check = "signature"
	CheckKeyMismatch Check = "key_mismatch"
	CheckMethod      Check = "htm"
	CheckURL         Check = "htu"
	CheckIAT         Check = "iat"
	CheckJTI         Check = "jti"
	CheckAth         Check = "ath"
	// CheckNonce covers a nonce that is missing, wrong or stale: the caller
	// answers with use_dpop_nonce and a fresh one (RFC 9449 section 8).
	CheckNonce  Check = "nonce"
	CheckReplay Check = "replay"
)

// Error is a refused proof. Detail is for logs and may be shown to the client; it
// never contains the proof.
type Error struct {
	Check  Check
	Detail string
}

func (e *Error) Error() string { return "dpop: " + string(e.Check) + ": " + e.Detail }

func fail(c Check, format string, a ...any) *Error {
	return &Error{Check: c, Detail: fmt.Sprintf(format, a...)}
}

// IsCheck reports whether err is a refused proof of kind c.
func IsCheck(err error, c Check) bool {
	var e *Error
	return errors.As(err, &e) && e.Check == c
}

// ReplayFunc records (jkt, jti) until expires, and reports whether it was new.
// An error is a fault in the cache, not a refused proof.
type ReplayFunc func(jkt, jti string, expires time.Time) (fresh bool, err error)

// Params are the facts of the request a proof arrived on.
type Params struct {
	// Proof is the DPoP header's value.
	Proof string
	// Method is the request's HTTP method.
	Method string
	// URL is the request's target as the server's public origin plus the path
	// (scheme://host[:port]/path). Query and fragment are ignored on both sides.
	// Never built from an unvalidated Host header.
	URL string
	// AccessToken, when non-empty, makes the proof's ath claim required and
	// compared with the token's SHA-256 (a resource request). Empty at the token
	// endpoint.
	AccessToken string
	// ExpectedJKT, when non-empty, is the thumbprint the key must have. A proof
	// signed by another key fails with CheckKeyMismatch, before any other claim
	// is looked at, so a caller can tell "someone else's key" from "a bad proof".
	ExpectedJKT string
	// Nonce, when non-nil, makes the nonce claim required and must report whether
	// it is a current server nonce (the token endpoint).
	Nonce func(nonce string) bool
	// Replay, when non-nil, is consulted last. A caller that records the jti in a
	// transaction of its own leaves it nil and calls Proof.Replay itself.
	Replay ReplayFunc
	// Now is the server's clock.
	Now time.Time
}

// Proof is a verified proof.
type Proof struct {
	// JKT is the key's RFC 7638 thumbprint, base64url without padding.
	JKT string
	// JTI is the proof's identifier.
	JTI string
	// ReplayUntil is when the replay cache may forget JTI.
	ReplayUntil time.Time
}

// Replay records the proof's jti. A jti seen before for this key is CheckReplay.
func (p *Proof) Replay(f ReplayFunc) error {
	if f == nil {
		return errors.New("dpop: no replay cache")
	}
	fresh, err := f(p.JKT, p.JTI, p.ReplayUntil)
	if err != nil {
		return err
	}
	if !fresh {
		return fail(CheckReplay, "this proof was already used")
	}
	return nil
}

type claims struct {
	JTI   string   `json:"jti"`
	HTM   string   `json:"htm"`
	HTU   string   `json:"htu"`
	IAT   *float64 `json:"iat"`
	ATH   string   `json:"ath"`
	Nonce string   `json:"nonce"`
}

// Verify checks a proof. A refused proof is an *Error; any other error is a
// fault of the replay cache.
func Verify(p Params) (*Proof, error) {
	if p.Proof == "" || len(p.Proof) > MaxProofBytes {
		return nil, fail(CheckMalformed, "the proof is missing or too large")
	}
	if strings.Count(p.Proof, ".") != 2 {
		return nil, fail(CheckMalformed, "the proof is not a compact JWS")
	}
	// Read the header ourselves first so alg and typ are named precisely; the
	// library below then enforces the same allow-list again.
	var hdr struct {
		Alg string         `json:"alg"`
		Typ string         `json:"typ"`
		JWK map[string]any `json:"jwk"`
	}
	seg, _, _ := strings.Cut(p.Proof, ".")
	raw, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil || json.Unmarshal(raw, &hdr) != nil {
		return nil, fail(CheckMalformed, "the proof header is not valid")
	}
	if hdr.Typ != ProofType {
		return nil, fail(CheckTyp, "typ must be %s", ProofType)
	}
	if hdr.Alg != string(jose.ES256) {
		return nil, fail(CheckAlg, "alg must be ES256")
	}
	// A private parameter in the header's jwk is refused by name, before the
	// library parses the key (it would refuse it too, but only as "malformed").
	for _, m := range privateJWKMembers {
		if _, has := hdr.JWK[m]; has {
			return nil, fail(CheckKey, "the jwk carries private parameters")
		}
	}
	jws, err := jose.ParseSignedCompact(p.Proof, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil || len(jws.Signatures) != 1 {
		return nil, fail(CheckMalformed, "the proof is not a valid ES256 JWS")
	}
	jwk := jws.Signatures[0].Header.JSONWebKey
	pub, jkt, kerr := checkKey(jwk)
	if kerr != nil {
		return nil, kerr
	}
	// A required nonce is checked before the signature: a proof replayed after its
	// nonce has gone stale is refused for the price of a MAC, not an ECDSA verify
	// (the caller does not charge a stale nonce, which an honest client meets on
	// every rotation). What the unverified claims say is trusted for nothing else.
	if p.Nonce != nil {
		var pre struct {
			Nonce string `json:"nonce"`
		}
		if json.Unmarshal(jws.UnsafePayloadWithoutVerification(), &pre) != nil || pre.Nonce == "" || !p.Nonce(pre.Nonce) {
			return nil, fail(CheckNonce, "the server nonce is missing or no longer current")
		}
	}
	payload, err := jws.Verify(pub)
	if err != nil {
		return nil, fail(CheckSignature, "the signature does not verify")
	}
	if p.ExpectedJKT != "" && subtle.ConstantTimeCompare([]byte(jkt), []byte(p.ExpectedJKT)) != 1 {
		return nil, fail(CheckKeyMismatch, "the proof is signed by another key")
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, fail(CheckMalformed, "the proof's claims are not valid")
	}
	if c.HTM == "" || c.HTM != p.Method {
		return nil, fail(CheckMethod, "htm does not match the request's method")
	}
	if !sameTarget(c.HTU, p.URL) {
		return nil, fail(CheckURL, "htu does not match the request's URL")
	}
	if c.IAT == nil {
		return nil, fail(CheckIAT, "iat is required")
	}
	iat := time.Unix(0, int64(*c.IAT*float64(time.Second)))
	if d := p.Now.Sub(iat); d > IATWindow || d < -IATWindow {
		return nil, fail(CheckIAT, "iat is outside the allowed window of the server's clock")
	}
	if c.JTI == "" || len(c.JTI) > MaxJTIBytes || !printable(c.JTI) {
		return nil, fail(CheckJTI, "jti is required, bounded and printable ASCII")
	}
	if p.AccessToken != "" {
		sum := sha256.Sum256([]byte(p.AccessToken))
		want := base64.RawURLEncoding.EncodeToString(sum[:])
		if c.ATH == "" || subtle.ConstantTimeCompare([]byte(c.ATH), []byte(want)) != 1 {
			return nil, fail(CheckAth, "ath is missing or is not the hash of the access token")
		}
	}
	if p.Nonce != nil && (c.Nonce == "" || !p.Nonce(c.Nonce)) {
		return nil, fail(CheckNonce, "the server nonce is missing or no longer current")
	}
	out := &Proof{JKT: jkt, JTI: c.JTI, ReplayUntil: p.Now.Add(ReplayTTL)}
	if p.Replay != nil {
		if err := out.Replay(p.Replay); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// privateJWKMembers are the RFC 7518 members that only a private key has (EC and
// RSA private parameters, and a symmetric key's k).
var privateJWKMembers = []string{"d", "p", "q", "dp", "dq", "qi", "oth", "k"}

// checkKey accepts only a public P-256 key, and returns it with its thumbprint.
// A key carrying private parameters is refused: a proof must never be a vehicle
// for a private key, and a key that was ever sent over the wire is compromised.
func checkKey(jwk *jose.JSONWebKey) (*ecdsa.PublicKey, string, *Error) {
	if jwk == nil {
		return nil, "", fail(CheckKey, "the header carries no jwk")
	}
	if !jwk.IsPublic() || !jwk.Valid() {
		return nil, "", fail(CheckKey, "the jwk must be a valid public key")
	}
	pub, ok := jwk.Key.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, "", fail(CheckKey, "the jwk must be a P-256 EC key")
	}
	sum, err := jwk.Thumbprint(crypto.SHA256)
	if err != nil {
		return nil, "", fail(CheckKey, "the jwk has no thumbprint")
	}
	return pub, base64.RawURLEncoding.EncodeToString(sum), nil
}

// Thumbprint is the RFC 7638 thumbprint of a public key as the server stores it.
func Thumbprint(jwk *jose.JSONWebKey) (string, error) {
	sum, err := jwk.Thumbprint(crypto.SHA256)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sum), nil
}

// ValidThumbprint reports whether s has the shape of a SHA-256 thumbprint:
// 43 base64url characters.
func ValidThumbprint(s string) bool {
	if len(s) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(b) == sha256.Size && base64.RawURLEncoding.EncodeToString(b) == s
}

// sameTarget compares an htu with the expected URL, ignoring query and fragment
// on both and the case of scheme and host. The path is compared as written.
func sameTarget(htu, want string) bool {
	a, ok := normalize(htu)
	if !ok {
		return false
	}
	b, ok := normalize(want)
	return ok && a == b
}

func normalize(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", false
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath(), true
}

// printable reports whether s is all printable ASCII: a jti is stored as text, and
// a NUL or control byte would be refused by the database as a server error.
func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}
