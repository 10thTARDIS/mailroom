// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// The token endpoint's redemption (migration 00107, ADR-050 section 11), at the
// store: a code is stamped only after its proof matched, a refresh token is
// stamped in the transaction that issues the next pair, and the two redeem
// definers answer only for the caller's own rows.

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestOAuthRedeemStampsOnlyAfterVerification(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	k := oaGrant(t, s, au, "https://app.example.com/c.json")
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		return tx.InsertOAuthCode(ctx, NewOAuthCode{ID: NewULID(), Hash: oaSum("v1072-code"), APIKeyID: k.ID,
			ClientID: "c", RedirectURI: "https://app.example.com/cb", CodeChallenge: "chal", Resource: "r", TTL: time.Minute})
	}); err != nil {
		t.Fatal(err)
	}
	ran := 0
	run := func(client, redirect, challenge string) OAuthCodeRedemption {
		t.Helper()
		r, err := s.RedeemOAuthCode(ctx, oaSum("v1072-code"), client, redirect, challenge,
			func(*UserTx, OAuthCode) error { ran++; return nil })
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	stamped := func() bool {
		var u bool
		if err := h.super.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM app.oauth_codes WHERE code_hash=$1`, sha(oaSum("v1072-code"))).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	for want, args := range map[string][3]string{
		OAuthCodeClient:   {"other", "https://app.example.com/cb", "chal"},
		OAuthCodeRedirect: {"c", "https://app.example.com/other", "chal"},
		OAuthCodeVerifier: {"c", "https://app.example.com/cb", "wrong"},
	} {
		if r := run(args[0], args[1], args[2]); !r.Found || r.Status != want {
			t.Errorf("status = %q (found %v), want %q", r.Status, r.Found, want)
		}
		if stamped() {
			t.Fatalf("a %s mismatch used the code up", want)
		}
	}
	if ran != 0 {
		t.Errorf("the callback ran %d times on refused proofs", ran)
	}
	// A fault in the callback undoes the stamp; a refusal does too.
	boom := errors.New("v1072 boom")
	if _, err := s.RedeemOAuthCode(ctx, oaSum("v1072-code"), "c", "https://app.example.com/cb", "chal",
		func(*UserTx, OAuthCode) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("fault = %v", err)
	}
	if stamped() {
		t.Fatal("a fault after the stamp left the code used")
	}
	if r, err := s.RedeemOAuthCode(ctx, oaSum("v1072-code"), "c", "https://app.example.com/cb", "chal",
		func(*UserTx, OAuthCode) error { return ErrOAuthRedeemRefused }); err != nil || r.Status != OAuthRedeemRefused || stamped() {
		t.Fatalf("refusal: %+v %v stamped=%v", r, err, stamped())
	}
	if r := run("c", "https://app.example.com/cb", "chal"); r.Status != OAuthCodeRedeemed || !stamped() {
		t.Fatalf("the real client: %+v", r)
	}
	if r := run("c", "https://app.example.com/cb", "chal"); r.Status != OAuthCodeReplay {
		t.Errorf("second redemption after success = %q, want replay", r.Status)
	}
	if r, err := s.RedeemOAuthCode(ctx, oaSum("v1072-none"), "c", "r", "x", nil); err != nil || r.Found {
		t.Errorf("unknown code: %+v %v", r, err)
	}
}

func TestOAuthRefreshRotatesAtomically(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	k := oaGrant(t, s, au, "https://app.example.com/c.json")
	fam := NewULID()
	oaToken(t, s, au, k, OAuthTokenRefresh, "v1072-refresh", fam, time.Hour)
	used := func() bool {
		var u bool
		if err := h.super.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM app.oauth_tokens WHERE token_hash=$1`, sha(oaSum("v1072-refresh"))).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	boom := errors.New("v1072 boom")
	// The new pair is inserted and THEN a fault: nothing of it survives.
	_, err := s.RotateOAuthRefresh(ctx, oaSum("v1072-refresh"), func(tx *UserTx, r OAuthRefresh) error {
		if err := tx.InsertOAuthTokens(ctx, NewOAuthToken{Kind: OAuthTokenAccess, Hash: oaSum("v1072-new"), APIKeyID: k.ID,
			FamilyID: r.FamilyID, Resource: r.Resource, Scopes: r.Scopes, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("fault = %v", err)
	}
	if used() {
		t.Fatal("a failed rotation stamped the token")
	}
	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.oauth_tokens WHERE token_hash=$1`, sha(oaSum("v1072-new"))).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the new token outlived the rollback: %d %v", n, err)
	}
	r, err := s.RotateOAuthRefresh(ctx, oaSum("v1072-refresh"), func(*UserTx, OAuthRefresh) error { return nil })
	if err != nil || !r.Stamped || r.Token.Reuse || !used() {
		t.Fatalf("retry: %+v %v", r, err)
	}
	ran := false
	r, err = s.RotateOAuthRefresh(ctx, oaSum("v1072-refresh"), func(*UserTx, OAuthRefresh) error { ran = true; return nil })
	if err != nil || r.Stamped || !r.Token.Reuse || ran {
		t.Fatalf("second use: %+v %v ran=%v", r, err, ran)
	}
}

// Another user's identity cannot redeem a secret it does not own: the definers
// match the caller's own rows only, and the lookup names the owner, nothing else.
func TestOAuthRedeemDefinersAreOwnerBound(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := seedTwoUsers(t, h.super)
	s := h.appStore()
	au, bu := mustULID(t, a.ID), mustULID(t, b.ID)
	k := oaGrant(t, s, au, "https://app.example.com/c.json")
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		return tx.InsertOAuthCode(ctx, NewOAuthCode{ID: NewULID(), Hash: oaSum("v1072-xcode"), APIKeyID: k.ID,
			ClientID: "c", RedirectURI: "r", CodeChallenge: "chal", Resource: "r", TTL: time.Minute})
	}); err != nil {
		t.Fatal(err)
	}
	oaToken(t, s, au, k, OAuthTokenRefresh, "v1072-xrefresh", NewULID(), time.Hour)

	if u, found, err := s.presentedUser(ctx, "code", oaSum("v1072-xcode")); err != nil || !found || u != au {
		t.Fatalf("presentedUser: %v %v %v", u, found, err)
	}
	if _, found, _ := s.presentedUser(ctx, "refresh", oaSum("v1072-xcode")); found {
		t.Error("a code resolved as a refresh token")
	}
	err := s.UserTx(ctx, bu, func(tx *UserTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.oauth_code_redeem($1,'c','r','chal')`, sha(oaSum("v1072-xcode"))).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("user B redeemed user A's code (%d rows)", n)
		}
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.oauth_refresh_redeem($1)`, sha(oaSum("v1072-xrefresh"))).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("user B redeemed user A's refresh token (%d rows)", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// With no identity at all the definers answer nothing either.
	if err := s.SystemTx(ctx, func(tx *SystemTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.oauth_code_redeem($1,'c','r','chal')`, sha(oaSum("v1072-xcode"))).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("an identity-less caller redeemed a code (%d rows)", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Neither was used by the foreign attempts.
	var u int
	_ = h.super.QueryRow(ctx, `SELECT (SELECT count(*) FROM app.oauth_codes WHERE used_at IS NOT NULL AND code_hash=$1)
		+ (SELECT count(*) FROM app.oauth_tokens WHERE used_at IS NOT NULL AND token_hash=$2)`,
		sha(oaSum("v1072-xcode")), sha(oaSum("v1072-xrefresh"))).Scan(&u)
	if u != 0 {
		t.Errorf("%d secrets were stamped by foreign callers", u)
	}
}

func sha(h [32]byte) []byte { return h[:] }
