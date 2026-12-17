// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"crypto/rand"
	"errors"
	"net/http"

	"mailroom/internal/auth"
	"mailroom/internal/dpop"
)

// DPoP at the token endpoint and the bearer gate (ADR-062, RFC 9449).
//
// The proof's htu is compared with the server's PUBLIC origin (the issuer) plus
// the request's path, never with the Host header, which a client controls.

// errUseNonce is the code of RFC 9449 section 8's "retry with this nonce"
// answer: a 400 carrying the DPoP-Nonce header, not a failure to be charged.
const errUseNonce = "use_dpop_nonce"

func badProof(desc string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_dpop_proof", desc}
}

func useNonce() *oauthError {
	return &oauthError{http.StatusBadRequest, errUseNonce, "the server requires a DPoP nonce: retry with the DPoP-Nonce header's value"}
}

// setNonceKey installs the nonce service. With no key given (a single process)
// it draws a random one, so nonces then work within this process only.
func (s *Server) setNonceKey(key []byte) error {
	if len(key) == 0 {
		key = make([]byte, dpop.MinNonceKeyLen)
		if _, err := rand.Read(key); err != nil {
			return err
		}
	}
	n, err := dpop.NewNonces(key)
	if err != nil {
		return err
	}
	s.nonces = n
	return nil
}

// requestURL is the request's target as the public origin plus its path.
func (s *Server) requestURL(r *http.Request) string { return s.issuer + r.URL.EscapedPath() }

// tokenProof verifies the DPoP header of a token request. present is false when
// the request carried none. expectedJKT, when set, is the device's key: a proof
// from another key reports mismatch (and no oauthError). A missing or stale nonce
// is use_dpop_nonce; anything else wrong with the proof is invalid_dpop_proof.
// The jti is NOT recorded: the caller does it in its own transaction.
func (s *Server) tokenProof(r *http.Request, expectedJKT string) (pr *dpop.Proof, present bool, oerr *oauthError, mismatch bool) {
	hs := r.Header.Values("DPoP")
	if len(hs) == 0 {
		return nil, false, nil, false
	}
	if len(hs) != 1 {
		return nil, true, badProof("exactly one DPoP header is allowed"), false
	}
	pr, err := dpop.Verify(dpop.Params{Proof: hs[0], Method: r.Method, URL: s.requestURL(r), ExpectedJKT: expectedJKT,
		Nonce: func(n string) bool { return s.nonces.Valid(n, s.now()) }, Now: s.now()})
	if err == nil {
		return pr, true, nil, false
	}
	var de *dpop.Error
	if !errors.As(err, &de) {
		return nil, true, serverFault(), false
	}
	switch de.Check {
	case dpop.CheckKeyMismatch:
		return nil, true, nil, true
	case dpop.CheckNonce:
		return nil, true, useNonce(), false
	}
	s.log.InfoContext(r.Context(), "oauth: a DPoP proof was refused at the token endpoint", "check", string(de.Check))
	return nil, true, badProof(de.Detail), false
}

// CheckDeviceDPoP is auth.BearerGate.CheckDPoP: the proof of a request made with
// a bound device's access token. It needs a proof from the device's key naming
// this request's method and URL and the token's hash, issued within 60 seconds,
// not used before. There is no nonce here (ADR-062 section 4).
func (s *Server) CheckDeviceDPoP(r *http.Request, ref auth.SessionRef, token string) (bool, error) {
	hs := r.Header.Values("DPoP")
	if len(hs) != 1 {
		return false, nil
	}
	pr, err := dpop.Verify(dpop.Params{Proof: hs[0], Method: r.Method, URL: s.requestURL(r),
		AccessToken: token, ExpectedJKT: ref.DPoPJKT, Now: s.now()})
	if err != nil {
		var de *dpop.Error
		if errors.As(err, &de) {
			s.log.DebugContext(r.Context(), "oauth: a DPoP proof was refused", "check", string(de.Check))
			return false, nil
		}
		return false, err
	}
	fresh, err := s.st.RecordDPoPProof(r.Context(), ref.UserID, pr.JKT, pr.JTI, pr.ReplayUntil)
	if err != nil {
		return false, err
	}
	if !fresh {
		s.log.DebugContext(r.Context(), "oauth: a DPoP proof was refused", "check", string(dpop.CheckReplay))
	}
	return fresh, nil
}
