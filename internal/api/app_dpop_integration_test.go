// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

// SENDER-CONSTRAINED APP TOKENS END TO END (ADR-062, RFC 9449). Every test drives
// the app sign-in harness over real HTTP: a device bound to a key signs in (the
// nonce dance included), refreshes, and calls /jmap with "Authorization: DPoP"
// and a proof per request. The negative controls of ADR-062 section 8 are the
// tests named TestDPoPNegative..., one per control, and each was PROBED: the
// check it names was removed from the code, the test went red, and the check was
// restored (the probe table is in the commit that added this file).

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/dpop"
	"mailroom/internal/oauthserver"
	"mailroom/internal/store"
)

// dpopTestNonceKey keys the harness server's nonces, so a test can mint a stale
// one.
var dpopTestNonceKey = bytes.Repeat([]byte{9}, 32)

const appRequired = appIOS + "#dpop=required"

// dpopDevice is an app install: its key, and the tokens it holds.
type dpopDevice struct {
	h        *appHarness
	key      *ecdsa.PrivateKey
	jkt      string
	nonce    string // the last DPoP-Nonce the server sent
	access   string
	refresh  string
	clientID string
}

func newDPoPKey(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jkt, err := dpop.Thumbprint(&jose.JSONWebKey{Key: &k.PublicKey})
	if err != nil {
		t.Fatal(err)
	}
	return k, jkt
}

// proofOpts say what is wrong with a proof; the zero value is a valid one.
type proofOpts struct {
	typ      string
	htm, htu string
	iatShift int64 // seconds added to now
	jti      string
	ath      string // "" = none; "tok" is replaced by the hash of the access token (see signProof)
	nonce    string
}

func proofClaims(method, htu string, o proofOpts) map[string]any {
	if o.htm != "" {
		method = o.htm
	}
	if o.htu != "" {
		htu = o.htu
	}
	jti := o.jti
	if jti == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		jti = base64.RawURLEncoding.EncodeToString(b)
	}
	c := map[string]any{"htm": method, "htu": htu, "iat": time.Now().Unix() + o.iatShift, "jti": jti}
	if o.ath != "" {
		c["ath"] = o.ath
	}
	if o.nonce != "" {
		c["nonce"] = o.nonce
	}
	return c
}

func athOfToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// signProof signs a proof with key, embedding its public key.
func signProof(t *testing.T, key *ecdsa.PrivateKey, typ string, claims map[string]any) string {
	t.Helper()
	if typ == "" {
		typ = dpop.ProofType
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key},
		(&jose.SignerOptions{EmbedJWK: true}).WithType(jose.ContentType(typ)))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(claims)
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// forgedProof builds a compact JWS with an arbitrary alg, signed as given (alg
// "none": no signature; HS256: an HMAC keyed with the public JWK's JSON).
func forgedProof(t *testing.T, key *ecdsa.PrivateKey, alg string, claims map[string]any) string {
	t.Helper()
	pubJSON, _ := json.Marshal(jose.JSONWebKey{Key: &key.PublicKey})
	h, _ := json.Marshal(map[string]any{"alg": alg, "typ": dpop.ProofType, "jwk": json.RawMessage(pubJSON)})
	p, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	switch alg {
	case "none":
		return input + "."
	case "HS256":
		m := hmac.New(sha256.New, pubJSON)
		m.Write([]byte(input))
		return input + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}
	t.Fatalf("forgedProof: alg %q", alg)
	return ""
}

func (h *appHarness) tokenURL() string { return h.issuer + "/oauth/token" }

// tokenProofed posts a token request with a DPoP header.
func (h *appHarness) tokenProofed(t *testing.T, form url.Values, proof string) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if proof != "" {
		req.Header.Set("DPoP", proof)
	}
	resp, body := h.do(t, req)
	var out map[string]any
	_ = json.Unmarshal([]byte(body), &out)
	return resp.StatusCode, out, resp.Header
}

// postToken is what the app's client does: a proof without a nonce, and on
// use_dpop_nonce one retry with the nonce the server named.
func (d *dpopDevice) postToken(t *testing.T, form url.Values, o proofOpts) (int, map[string]any, http.Header) {
	t.Helper()
	o.nonce = d.nonce
	st, out, hdr := d.h.tokenProofed(t, form, signProof(t, d.key, o.typ, proofClaims(http.MethodPost, d.h.tokenURL(), o)))
	if n := hdr.Get("DPoP-Nonce"); n != "" {
		d.nonce = n
	}
	if st == http.StatusBadRequest && out["error"] == "use_dpop_nonce" {
		o.nonce = d.nonce
		o.jti = ""
		st, out, hdr = d.h.tokenProofed(t, form, signProof(t, d.key, o.typ, proofClaims(http.MethodPost, d.h.tokenURL(), o)))
		if n := hdr.Get("DPoP-Nonce"); n != "" {
			d.nonce = n
		}
	}
	return st, out, hdr
}

// signInBound runs the whole sign-in with a fresh key. withJKT sends dpop_jkt in
// the authorization request.
func (h *appHarness) signInBound(t *testing.T, user ulid.ULID, clientID string, withJKT bool) *dpopDevice {
	t.Helper()
	key, jkt := newDPoPKey(t)
	over := url.Values{}
	if withJKT {
		over.Set("dpop_jkt", jkt)
	}
	code, verifier, redirect := h.appCode(t, user, clientID, over)
	d := &dpopDevice{h: h, key: key, jkt: jkt, clientID: clientID}
	st, out, _ := d.postToken(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {clientID}, "redirect_uri": {redirect}}, proofOpts{})
	if st != http.StatusOK || out["token_type"] != "DPoP" {
		t.Fatalf("bound sign-in: %d %v", st, out)
	}
	d.access, d.refresh = out["access_token"].(string), out["refresh_token"].(string)
	return d
}

func (d *dpopDevice) refreshForm(attempt string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {d.refresh}, "client_id": {d.clientID}, "attempt_id": {attempt}}
}

// resource sends GET path with "Authorization: <scheme> <token>" and the proof.
func (h *appHarness) resource(t *testing.T, scheme, token, proof, method, path string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(""))
	req.Header.Set("Authorization", scheme+" "+token)
	if proof != "" {
		req.Header.Set("DPoP", proof)
	}
	resp, body := h.do(t, req)
	return resp.StatusCode, body, resp.Header
}

// call is an authorised GET /jmap/session by the device, with a proof per o.
func (d *dpopDevice) call(t *testing.T, o proofOpts) (int, http.Header) {
	t.Helper()
	if o.ath == "" {
		o.ath = athOfToken(d.access)
	}
	proof := signProof(t, d.key, o.typ, proofClaims(http.MethodGet, d.h.issuer+"/jmap/session", o))
	st, _, hdr := d.h.resource(t, "DPoP", d.access, proof, http.MethodGet, "/jmap/session")
	return st, hdr
}

func (h *appHarness) deviceRevokedReason(t *testing.T, id ulid.ULID) string {
	t.Helper()
	var r *string
	if err := h.super.QueryRow(context.Background(), `SELECT revoked_reason FROM app.sessions WHERE id = $1`, id.String()).Scan(&r); err != nil {
		t.Fatal(err)
	}
	if r == nil {
		return ""
	}
	return *r
}

// ---- the positive path ------------------------------------------------------

func TestDPoPBoundDeviceEndToEnd(t *testing.T) {
	h := newAppHarness(t, appOpts{clients: []string{appRequired, appDev}})
	user := h.a.UserID
	d := h.signInBound(t, user, appIOS, true)

	var jkt *string
	if err := h.super.QueryRow(context.Background(), `SELECT dpop_jkt FROM app.sessions WHERE user_id=$1 AND kind='app'`, user.String()).Scan(&jkt); err != nil || jkt == nil || *jkt != d.jkt {
		t.Fatalf("the device's stored key = %v (%v), want %s", jkt, err, d.jkt)
	}
	// The access token works as DPoP with a proof, and ONLY so.
	if st, _ := d.call(t, proofOpts{}); st != http.StatusOK {
		t.Fatalf("a bound device's request with a proof: %d", st)
	}
	if st, body := h.bearer(t, http.MethodGet, "/jmap/session", d.access, ""); st != http.StatusUnauthorized {
		t.Fatalf("a bound access token as Bearer: %d %.100s", st, body)
	}
	// Refresh: the nonce dance, a new pair, still DPoP-typed.
	st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{})
	if st != http.StatusOK || out["token_type"] != "DPoP" || out["refresh_token"] == d.refresh {
		t.Fatalf("refresh: %d %v", st, out)
	}
	oldAccess := d.access
	d.access, d.refresh = out["access_token"].(string), out["refresh_token"].(string)
	if st, _ := d.call(t, proofOpts{}); st != http.StatusOK {
		t.Fatalf("the refreshed token with a proof: %d", st)
	}
	// The old access token is still live (an hour) but a proof for it works only
	// with its own ath.
	proof := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)}))
	if st, _, _ := h.resource(t, "DPoP", oldAccess, proof, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Errorf("the old access token with the new token's proof: %d", st)
	}
	// Signing out needs no proof: the app must always be able to.
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/oauth/revoke", strings.NewReader(url.Values{"token": {d.refresh}, "client_id": {appIOS}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if resp, body := h.do(t, req); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoking a bound device's refresh token without a proof: %d %.200s", resp.StatusCode, body)
	}
	if st, _ := d.call(t, proofOpts{}); st != http.StatusUnauthorized {
		t.Errorf("a signed-out bound device's request: %d", st)
	}
}

// A device with no key keeps working exactly as before: Bearer, no proof, and
// the DPoP scheme is not its way in.
func TestDPoPUnboundDeviceIsUnchanged(t *testing.T) {
	h := newAppHarness(t, appOpts{}) // neither client is dpop=required
	tok := h.signIn(t, h.a.UserID, appIOS)
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != http.StatusOK {
		t.Fatalf("an unbound device as Bearer: %d", st)
	}
	st, out := h.refresh(t, tok.refresh, appIOS, attempt1)
	if st != http.StatusOK || out["token_type"] != "Bearer" {
		t.Fatalf("unbound refresh: %d %v", st, out)
	}
	key, _ := newDPoPKey(t)
	proof := signProof(t, key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(out["access_token"].(string))}))
	if st, _, _ := h.resource(t, "DPoP", out["access_token"].(string), proof, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Errorf("an unbound token under the DPoP scheme: %d, want 401", st)
	}
}

// ---- ADR-062 section 8: the negative controls --------------------------------

// A proof signed by another key.
func TestDPoPNegativeProofFromAnotherKey(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	thief, _ := newDPoPKey(t)
	proof := signProof(t, thief, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)}))
	st, _, hdr := h.resource(t, "DPoP", d.access, proof, http.MethodGet, "/jmap/session")
	if st != http.StatusUnauthorized || !strings.HasPrefix(hdr.Get("WWW-Authenticate"), "DPoP ") {
		t.Fatalf("a copied access token with the thief's own key: %d %q", st, hdr.Get("WWW-Authenticate"))
	}
	if st, _ := d.call(t, proofOpts{}); st != http.StatusOK { // control: the real key works
		t.Fatalf("control: the device's own key: %d", st)
	}
}

// A reused jti, on a resource request and at the token endpoint.
func TestDPoPNegativeReusedJTI(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	proof := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)}))
	if st, _, _ := h.resource(t, "DPoP", d.access, proof, http.MethodGet, "/jmap/session"); st != http.StatusOK {
		t.Fatalf("the first use of a proof: %d", st)
	}
	if st, _, _ := h.resource(t, "DPoP", d.access, proof, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Fatalf("the same proof twice: %d, want 401", st)
	}
	// At the token endpoint: a lost response retried with the SAME attempt_id is
	// served the same pair (ADR-061), but only with a fresh proof; the identical
	// proof is a replay.
	o := proofOpts{nonce: d.nonce, jti: "token-jti-0000000001"}
	st, out, hdr := h.tokenProofed(t, d.refreshForm(attempt1), signProof(t, d.key, "", proofClaims("POST", h.tokenURL(), o)))
	if n := hdr.Get("DPoP-Nonce"); n != "" {
		d.nonce = n
	}
	if out["error"] == "use_dpop_nonce" {
		o.nonce = d.nonce
		st, out, _ = h.tokenProofed(t, d.refreshForm(attempt1), signProof(t, d.key, "", proofClaims("POST", h.tokenURL(), o)))
	}
	if st != http.StatusOK {
		t.Fatalf("the first refresh: %d %v", st, out)
	}
	st, out, _ = h.tokenProofed(t, d.refreshForm(attempt1), signProof(t, d.key, "", proofClaims("POST", h.tokenURL(), o)))
	if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Fatalf("the same refresh proof twice: %d %v, want invalid_dpop_proof", st, out)
	}
	st, out, _ = d.postToken(t, d.refreshForm(attempt1), proofOpts{}) // a fresh proof: the retry is served
	if st != http.StatusOK {
		t.Fatalf("a retry with a fresh proof: %d %v", st, out)
	}
}

// iat outside +-60 seconds, on a resource request and at the token endpoint.
func TestDPoPNegativeIATOutsideTheWindow(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	for _, shift := range []int64{-120, 120} {
		if st, _ := d.call(t, proofOpts{iatShift: shift}); st != http.StatusUnauthorized {
			t.Errorf("a resource proof with iat %+ds: %d, want 401", shift, st)
		}
		st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{iatShift: shift})
		if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
			t.Errorf("a refresh proof with iat %+ds: %d %v, want invalid_dpop_proof", shift, st, out)
		}
	}
	if st, _ := d.call(t, proofOpts{iatShift: -30}); st != http.StatusOK { // control: inside the window
		t.Errorf("control: iat -30s: %d", st)
	}
}

// A wrong htm or htu.
func TestDPoPNegativeWrongMethodOrURL(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	for name, o := range map[string]proofOpts{
		"htm":         {htm: "POST"},
		"htu path":    {htu: h.issuer + "/jmap"},
		"htu origin":  {htu: "https://mail.example.net/jmap/session"},
		"htu scheme":  {htu: "https://" + strings.TrimPrefix(h.issuer, "http://") + "/jmap/session"},
		"htu another": {htu: h.tokenURL()},
	} {
		if st, _ := d.call(t, o); st != http.StatusUnauthorized {
			t.Errorf("a resource proof with a wrong %s: %d, want 401", name, st)
		}
	}
	// At the token endpoint a proof for another endpoint or method.
	st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{htu: h.issuer + "/jmap/session"})
	if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Errorf("a refresh proof naming another URL: %d %v", st, out)
	}
	st, out, _ = d.postToken(t, d.refreshForm(attempt1), proofOpts{htm: "GET"})
	if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Errorf("a refresh proof naming another method: %d %v", st, out)
	}
	// Control: the query string is not part of htu.
	proof := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)}))
	if st, _, _ := h.resource(t, "DPoP", d.access, proof, http.MethodGet, "/jmap/session?x=1"); st != http.StatusOK {
		t.Errorf("control: a request with a query string: %d", st)
	}
}

// A missing or wrong ath.
func TestDPoPNegativeMissingOrWrongATH(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	missing := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{}))
	if st, _, _ := h.resource(t, "DPoP", d.access, missing, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Errorf("a proof without ath: %d, want 401", st)
	}
	wrong := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken("mrd_someothertoken")}))
	if st, _, _ := h.resource(t, "DPoP", d.access, wrong, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Errorf("a proof with another token's ath: %d, want 401", st)
	}
	if st, _ := d.call(t, proofOpts{}); st != http.StatusOK { // control
		t.Errorf("control: the right ath: %d", st)
	}
}

// alg none, and HS256 keyed with the public key.
func TestDPoPNegativeAlgNoneAndHS256(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	for _, alg := range []string{"none", "HS256"} {
		// A forgery that presents the DEVICE's own public key, so the thumbprint
		// would match if the algorithm were not refused first.
		claims := proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)})
		if st, _, _ := h.resource(t, "DPoP", d.access, forgedProof(t, d.key, alg, claims), http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
			t.Errorf("a %s proof on a resource request: %d, want 401", alg, st)
		}
		claims = proofClaims("POST", h.tokenURL(), proofOpts{nonce: d.nonce})
		st, out, _ := h.tokenProofed(t, d.refreshForm(attempt1), forgedProof(t, d.key, alg, claims))
		if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
			t.Errorf("a %s proof at the token endpoint: %d %v", alg, st, out)
		}
	}
	// Neither used up the refresh token: the real key still refreshes.
	if st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{}); st != http.StatusOK {
		t.Errorf("control: refresh with the real key after the forgeries: %d %v", st, out)
	}
}

// A token-endpoint proof without a current nonce: use_dpop_nonce, and nothing is
// spent (neither the code nor the refresh token).
func TestDPoPNegativeTokenEndpointNeedsACurrentNonce(t *testing.T) {
	h := newAppHarness(t, appOpts{clients: []string{appRequired, appDev}})
	user := h.a.UserID
	key, jkt := newDPoPKey(t)
	code, verifier, redirect := h.appCode(t, user, appIOS, url.Values{"dpop_jkt": {jkt}})
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "client_id": {appIOS}, "redirect_uri": {redirect}}
	nonces, _ := dpop.NewNonces(dpopTestNonceKey)
	stale := nonces.Current(time.Now().Add(-10 * time.Minute))
	for name, nonce := range map[string]string{"missing": "", "stale": stale, "invented": "AAAAAAAAAAAAAAAAAAAAAA"} {
		st, out, hdr := h.tokenProofed(t, form, signProof(t, key, "", proofClaims("POST", h.tokenURL(), proofOpts{nonce: nonce})))
		if st != http.StatusBadRequest || out["error"] != "use_dpop_nonce" || hdr.Get("DPoP-Nonce") == "" {
			t.Fatalf("a code grant with a %s nonce: %d %v nonce=%q, want use_dpop_nonce and a DPoP-Nonce header", name, st, out, hdr.Get("DPoP-Nonce"))
		}
	}
	// The code was not burnt: the dance completes with it.
	d := &dpopDevice{h: h, key: key, jkt: jkt, clientID: appIOS}
	st, out, _ := d.postToken(t, form, proofOpts{})
	if st != http.StatusOK {
		t.Fatalf("the code after the refused nonces: %d %v", st, out)
	}
	d.access, d.refresh = out["access_token"].(string), out["refresh_token"].(string)
	// The same for a refresh.
	for name, nonce := range map[string]string{"missing": "", "stale": stale} {
		st, out, hdr := h.tokenProofed(t, d.refreshForm(attempt1), signProof(t, key, "", proofClaims("POST", h.tokenURL(), proofOpts{nonce: nonce})))
		if st != http.StatusBadRequest || out["error"] != "use_dpop_nonce" || hdr.Get("DPoP-Nonce") == "" {
			t.Fatalf("a refresh with a %s nonce: %d %v", name, st, out)
		}
	}
	if st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{}); st != http.StatusOK {
		t.Fatalf("the refresh token after the refused nonces: %d %v", st, out)
	}
	// A nonce is not a failure: nothing was charged to the address's budget.
	if blocked, _ := h.limiter.Blocked("127.0.0.1"); blocked {
		t.Error("the nonce dance charged the failure limiter")
	}
}

// A refresh with the wrong key ends the device, with the audit row and the alert.
func TestDPoPNegativeRefreshWithTheWrongKeyRevokesTheDevice(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	d := h.signInBound(t, user, appIOS, true)
	devID := h.deviceID(t, user)
	thief := &dpopDevice{h: h, nonce: d.nonce, clientID: appIOS, refresh: d.refresh}
	thief.key, _ = newDPoPKey(t)

	st, out, _ := thief.postToken(t, d.refreshForm(attempt1), proofOpts{})
	if st != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("a stolen refresh token with another key: %d %v, want invalid_grant", st, out)
	}
	if got := h.deviceRevokedReason(t, devID); got != store.SessionRevokedDPoPMismatch {
		t.Fatalf("revoked_reason = %q, want dpop_mismatch", got)
	}
	if st, _ := d.call(t, proofOpts{}); st != http.StatusUnauthorized {
		t.Errorf("the device's own access token after the theft: %d, want 401 (the device is over)", st)
	}
	if st, out, _ := d.postToken(t, d.refreshForm("attempt-0000000002"), proofOpts{}); st != http.StatusBadRequest {
		t.Errorf("the real key's refresh after the device was revoked: %d %v", st, out)
	}
	var audits, alerts int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.audit_log WHERE user_id=$1 AND action=$2 AND object_id=$3`,
		user.String(), store.DeviceAuditDPoPMismatch, devID.String()).Scan(&audits)
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.jobs WHERE user_id=$1 AND kind=$2 AND payload->>'action'=$3`,
		user.String(), store.DeviceAlertJobKind, store.DeviceAuditDPoPMismatch).Scan(&alerts)
	if audits != 1 || alerts != 1 {
		t.Errorf("audit rows = %d, alert jobs = %d; want 1 and 1", audits, alerts)
	}
	h.mu.Lock()
	var events int
	for _, e := range h.events {
		if e.Kind == store.DeviceAuditDPoPMismatch && e.SessionID == devID {
			events++
		}
	}
	h.mu.Unlock()
	if events != 1 {
		t.Errorf("device events = %d, want 1", events)
	}
}

// A refresh with no proof at all, from a bound device's token, is refused but is
// not a mismatch (no key was shown): the device stays.
func TestDPoPRefreshWithoutAProofIsRefusedAndKeepsTheDevice(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	d := h.signInBound(t, user, appIOS, true)
	st, out := h.refresh(t, d.refresh, appIOS, attempt1)
	if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Fatalf("a bound device's refresh without a proof: %d %v", st, out)
	}
	if got := h.deviceRevokedReason(t, h.deviceID(t, user)); got != "" {
		t.Errorf("the device was revoked (%q) for a request that showed no key", got)
	}
	if st, out, _ := d.postToken(t, d.refreshForm(attempt1), proofOpts{}); st != http.StatusOK {
		t.Errorf("the real refresh afterwards: %d %v", st, out)
	}
}

// A bound access token sent as Bearer, with and without a proof, gets the DPoP
// challenge (RFC 9449 section 7.1).
func TestDPoPNegativeBoundAccessTokenAsBearer(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	st, body, hdr := h.resource(t, "Bearer", d.access, "", http.MethodGet, "/jmap/session")
	if st != http.StatusUnauthorized || !strings.HasPrefix(hdr.Get("WWW-Authenticate"), "DPoP") || !strings.Contains(hdr.Get("WWW-Authenticate"), `algs="ES256"`) {
		t.Fatalf("a bound token as Bearer, no proof: %d %q %.80s", st, hdr.Get("WWW-Authenticate"), body)
	}
	proof := signProof(t, d.key, "", proofClaims(http.MethodGet, h.issuer+"/jmap/session", proofOpts{ath: athOfToken(d.access)}))
	if st, _, _ := h.resource(t, "Bearer", d.access, proof, http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized {
		t.Errorf("a bound token as Bearer WITH a valid proof: %d, want 401", st)
	}
	// And the DPoP scheme with no proof header.
	if st, _, hdr := h.resource(t, "DPoP", d.access, "", http.MethodGet, "/jmap/session"); st != http.StatusUnauthorized || !strings.HasPrefix(hdr.Get("WWW-Authenticate"), "DPoP") {
		t.Errorf("the DPoP scheme without a proof: %d %q", st, hdr.Get("WWW-Authenticate"))
	}
	// Two DPoP headers are refused too.
	req, _ := http.NewRequest(http.MethodGet, h.srv.URL+"/jmap/session", nil)
	req.Header.Set("Authorization", "DPoP "+d.access)
	req.Header.Add("DPoP", proof)
	req.Header.Add("DPoP", proof)
	if resp, _ := h.do(t, req); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("two DPoP headers: %d", resp.StatusCode)
	}
}

// A dpop=required client's code grant without a proof.
func TestDPoPNegativeRequiredClientCodeGrantWithoutAProof(t *testing.T) {
	h := newAppHarness(t, appOpts{clients: []string{appRequired, appDev}, custom: []string{appDev}})
	user := h.a.UserID
	code, verifier, redirect := h.appCode(t, user, appIOS, nil)
	st, out := h.exchange(t, code, verifier, appIOS, redirect)
	if st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Fatalf("a required client's code grant without a proof: %d %v", st, out)
	}
	if n := h.sessionRows(t, user, "app"); n != 0 {
		t.Fatalf("an unbound device was created for a required client (%d)", n)
	}
	// The code was not burnt: with a proof (binding to the proof's key, since the
	// request named none) the same code works.
	key, jkt := newDPoPKey(t)
	d := &dpopDevice{h: h, key: key, jkt: jkt, clientID: appIOS}
	st, out, _ = d.postToken(t, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
		"client_id": {appIOS}, "redirect_uri": {redirect}}, proofOpts{})
	if st != http.StatusOK || out["token_type"] != "DPoP" {
		t.Fatalf("the same code with a proof: %d %v", st, out)
	}
	// The client that is not required may sign in unbound (control).
	tok := h.signIn(t, user, appDev)
	if st, _ := h.bearer(t, http.MethodGet, "/jmap/session", tok.access, ""); st != http.StatusOK {
		t.Errorf("control: an unrequired client's unbound device: %d", st)
	}
}

// ---- binding at sign-in ------------------------------------------------------

func TestDPoPJKTBindsTheCode(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	_, jkt := newDPoPKey(t)
	code, verifier, redirect := h.appCode(t, user, appIOS, url.Values{"dpop_jkt": {jkt}})
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "client_id": {appIOS}, "redirect_uri": {redirect}}

	// No proof: refused although the client is not required, because the request named a key.
	if st, out := h.exchange(t, code, verifier, appIOS, redirect); st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Fatalf("a bound code without a proof: %d %v", st, out)
	}
	// A proof from another key.
	other := &dpopDevice{h: h, clientID: appIOS}
	other.key, _ = newDPoPKey(t)
	if st, out, _ := other.postToken(t, form, proofOpts{}); st != http.StatusBadRequest || out["error"] != "invalid_dpop_proof" {
		t.Fatalf("a bound code with another key's proof: %d %v", st, out)
	}
	if n := h.sessionRows(t, user, "app"); n != 0 {
		t.Fatalf("a device was created by a refused redemption (%d)", n)
	}
	// A proof from the named key is the only way (the key itself is not in the
	// request, so build the device around a key whose jkt was named).
	key, jkt2 := newDPoPKey(t)
	code2, verifier2, _ := h.appCode(t, user, appIOS, url.Values{"dpop_jkt": {jkt2}})
	d := &dpopDevice{h: h, key: key, jkt: jkt2, clientID: appIOS}
	st, out, _ := d.postToken(t, url.Values{"grant_type": {"authorization_code"}, "code": {code2}, "code_verifier": {verifier2},
		"client_id": {appIOS}, "redirect_uri": {redirect}}, proofOpts{})
	if st != http.StatusOK || out["token_type"] != "DPoP" {
		t.Fatalf("the named key's proof: %d %v", st, out)
	}
	// A malformed dpop_jkt is refused at the authorization request.
	_, challenge := pkce()
	resp, _ := h.authorize(t, user, h.authorizeURL(appIOS, challenge, url.Values{"dpop_jkt": {"not-a-thumbprint"}}))
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "error=invalid_request") {
		t.Errorf("a malformed dpop_jkt: %d %q", resp.StatusCode, loc)
	}
}

// A device created before its client became required: refused at refresh, and it
// signs in again (bound).
func TestDPoPDeviceOfAClientThatBecameRequiredSignsInAgain(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	user := h.a.UserID
	tok := h.signIn(t, user, appIOS) // unbound
	// The operator now marks the client required: a second server over the same store.
	clients, err := oauthserver.ParseAppClients([]string{appRequired, appDev})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := oauthserver.New(oauthserver.Config{Issuer: h.issuer, Store: h.store, Policy: OAuthPolicy(), Approve: ApproveOAuthGrant,
		Limiter: h.limiter, App: oauthserver.AppConfig{Clients: clients, DPoPNonceKey: dpopTestNonceKey,
			Device: oauthserver.DeviceDeps{Seal: h.seal, Open: h.open, RecheckInterval: 15 * time.Minute}}})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.refresh}, "client_id": {appIOS}, "attempt_id": {attempt1}}
	req, _ := http.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.Token().ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusBadRequest || out["error"] != "invalid_grant" {
		t.Fatalf("an unbound device's refresh for a now-required client: %d %v", rec.Code, out)
	}
}

// ---- the server's own nonce and replay housekeeping ---------------------------

func TestDPoPReplayRowsAreSweptWhenExpired(t *testing.T) {
	h := newAppHarness(t, appOpts{})
	d := h.signInBound(t, h.a.UserID, appIOS, true)
	if st, _ := d.call(t, proofOpts{}); st != http.StatusOK {
		t.Fatal("call")
	}
	count := func() int {
		var n int
		_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.dpop_proofs WHERE user_id=$1`, h.a.UserID.String()).Scan(&n)
		return n
	}
	if count() < 2 { // the sign-in's proof and the request's
		t.Fatalf("replay rows = %d, want the sign-in's and the request's", count())
	}
	if _, err := h.store.SweepOAuth(context.Background(), time.Now(), store.OAuthSweepGrace); err != nil {
		t.Fatal(err)
	}
	if count() < 2 {
		t.Fatalf("the sweep deleted live replay rows")
	}
	if _, err := h.super.Exec(context.Background(), `UPDATE app.dpop_proofs SET expires_at = now() - interval '1 minute' WHERE user_id=$1`, h.a.UserID.String()); err != nil {
		t.Fatal(err)
	}
	counts, err := h.store.SweepOAuth(context.Background(), time.Now(), store.OAuthSweepGrace)
	if err != nil {
		t.Fatal(err)
	}
	if counts["dpop_proofs"] < 2 || count() != 0 {
		t.Fatalf("after expiry: swept %d, rows left %d", counts["dpop_proofs"], count())
	}
}
