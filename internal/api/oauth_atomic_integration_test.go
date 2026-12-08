// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"net/http"
	"net/url"
	"testing"
)

// THE TOKEN ENDPOINT VERIFIES BEFORE IT STAMPS, AND STAMPS WITH THE ISSUE
// (ADR-050 section 11). Two flaws these tests pin:
//
//  1. a wrong verifier used the code up, so the real client's redemption read as
//     a replay and revoked its family;
//  2. a refresh token was stamped used in one transaction and the new pair issued
//     in a second, so a fault between them made the retry read as reuse.
//
// Each test has a control that fails on the old ordering: the old code answered
// the real client's redemption with a replay (400 plus a revoked family).

func TestOAuthWrongProofLeavesCodeLive(t *testing.T) {
	h := newOAHarness(t)
	cid := h.cimdURL()
	post := func(code, verifier string, over url.Values) (int, map[string]any) {
		f := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier},
			"client_id": {cid}, "redirect_uri": {oaRedirect}}
		for k, v := range over {
			f[k] = v
		}
		st, out, _ := h.token(t, f)
		return st, out
	}
	code, verifier := h.grantCode(t, h.a.UserID, cid)
	wrong := verifier[:len(verifier)-1] + "X"
	if verifier[len(verifier)-1] == 'X' {
		wrong = verifier[:len(verifier)-1] + "Y"
	}
	// A thief holds the code: every wrong proof is refused and none uses it up.
	for name, c := range map[string]struct {
		verifier string
		over     url.Values
	}{
		"wrong verifier": {wrong, nil},
		"other client":   {verifier, url.Values{"client_id": {cid + "x"}}},
		"other redirect": {verifier, url.Values{"redirect_uri": {"https://app.example.com/other"}}},
	} {
		if st, out := post(code, c.verifier, c.over); st != 400 || out["error"] != "invalid_grant" {
			t.Fatalf("%s: %d %v", name, st, out)
		}
	}
	var used bool
	if err := h.super.QueryRow(context.Background(), `SELECT used_at IS NOT NULL FROM app.oauth_codes WHERE code_hash=$1`, oaHash(code)).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used {
		t.Fatal("a wrong proof used the code up")
	}
	// The real client then redeems it, and nothing was revoked or flagged.
	st, out := post(code, verifier, nil)
	if st != 200 {
		t.Fatalf("the real client's redemption after wrong proofs: %d %v", st, out)
	}
	if s, _ := h.bearer(t, http.MethodPost, "/mcp", out["access_token"].(string)); s == 401 {
		t.Error("the redeemed access token does not work")
	}
	keyID, _, _, _ := h.grantFor(t, h.a.UserID, cid)
	var n int
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.api_key_events WHERE key_id=$1 AND anomaly='code_replay'`, keyID).Scan(&n)
	if n != 0 {
		t.Errorf("code_replay events = %d, want 0", n)
	}
	// And a second presentation after that success is still a replay.
	if st, out := post(code, verifier, nil); st != 400 || out["error"] != "invalid_grant" {
		t.Errorf("replay after success: %d %v", st, out)
	}
	_ = h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.api_key_events WHERE key_id=$1 AND anomaly='code_replay'`, keyID).Scan(&n)
	if n != 1 {
		t.Errorf("code_replay events after a genuine replay = %d, want 1", n)
	}
}

func TestOAuthRefreshFaultIsRetryable(t *testing.T) {
	h := newOAHarness(t)
	ctx := context.Background()
	tok := h.connect(t, h.a.UserID)
	keyID, _, _, _ := h.grantFor(t, h.a.UserID, tok.clientID)

	// A fault on the insert of the new pair, after the old token was locked.
	for _, q := range []string{
		`CREATE FUNCTION public.v1072_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'v1072 injected fault'; END $$`,
		`CREATE TRIGGER v1072_fail BEFORE INSERT ON app.oauth_tokens FOR EACH ROW WHEN (NEW.kind = 'access') EXECUTE FUNCTION public.v1072_fail()`,
	} {
		if _, err := h.super.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	armed := true
	disarm := func() {
		if !armed {
			return
		}
		armed = false
		_, _ = h.super.Exec(ctx, `DROP TRIGGER IF EXISTS v1072_fail ON app.oauth_tokens`)
		_, _ = h.super.Exec(ctx, `DROP FUNCTION IF EXISTS public.v1072_fail()`)
	}
	t.Cleanup(disarm)

	if st, out := h.refresh(t, tok.refresh, tok.clientID); st != http.StatusServiceUnavailable {
		t.Fatalf("a refresh with a failing insert: %d %v, want 503", st, out)
	}
	var used bool
	if err := h.super.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM app.oauth_tokens WHERE token_hash=$1`, oaHash(tok.refresh)).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used {
		t.Fatal("a refresh that failed was stamped used")
	}
	disarm()

	// The client retries with the same token: a first use, not a reuse.
	st, out := h.refresh(t, tok.refresh, tok.clientID)
	if st != 200 {
		t.Fatalf("the retry: %d %v", st, out)
	}
	if s, _ := h.bearer(t, http.MethodPost, "/mcp", out["access_token"].(string)); s == 401 {
		t.Error("the access token from the retry does not work")
	}
	var n int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.api_key_events WHERE key_id=$1 AND anomaly='refresh_reuse'`, keyID).Scan(&n)
	if n != 0 {
		t.Errorf("refresh_reuse events after a retry = %d, want 0", n)
	}
	// A genuine reuse still ends the family.
	if st, out := h.refresh(t, tok.refresh, tok.clientID); st != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("genuine reuse: %d %v", st, out)
	}
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.api_key_events WHERE key_id=$1 AND anomaly='refresh_reuse'`, keyID).Scan(&n)
	if n != 1 {
		t.Errorf("refresh_reuse events after genuine reuse = %d, want 1", n)
	}
	if s, _ := h.bearer(t, http.MethodPost, "/mcp", out["access_token"].(string)); s != 401 {
		t.Errorf("the family survived a genuine reuse: %d", s)
	}
}
