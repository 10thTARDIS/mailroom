// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// First-party app devices at the store (migration 00110, ADR-061): the
// per-request lookup, the one-transaction refresh with idempotent retry, the
// verify-before-burn code redemption, revocation and the narrow owner policies.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// mkDevice creates an app session with one access and one refresh token, named
// by tag, as mailroom_app, and returns the session id.
func mkDevice(t *testing.T, s *Store, user ulid.ULID, tag string) ulid.ULID {
	t.Helper()
	ctx := context.Background()
	sid := NewULID()
	if err := s.UserTx(ctx, user, func(tx *UserTx) error {
		if err := tx.CreateDeviceSession(ctx, NewDevice{ID: sid, ClientID: "https://apps.example.com/" + tag + ".json",
			ClientName: "Test app", ClientHost: "apps.example.com", DeviceName: "Phone " + tag, Platform: "ios",
			RefreshCT: []byte("sealed-" + tag)}); err != nil {
			return err
		}
		return tx.InsertDeviceTokens(ctx, sid,
			NewDeviceToken{Kind: DeviceTokenAccess, Hash: oaSum("mrd_" + tag), ExpiresAt: time.Now().Add(time.Hour)},
			NewDeviceToken{Kind: DeviceTokenRefresh, Hash: oaSum("mrdr_" + tag), ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
	}); err != nil {
		t.Fatalf("create device %s: %v", tag, err)
	}
	return sid
}

func TestDeviceAccessLookup(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	sid := mkDevice(t, s, au, "lk")

	resolve := func(secret string) (DeviceRef, bool) {
		t.Helper()
		ref, ok, err := s.ResolveDeviceAccessToken(ctx, oaSum(secret))
		if err != nil {
			t.Fatal(err)
		}
		return ref, ok
	}
	if ref, ok := resolve("mrd_lk"); !ok || ref.ID != sid || ref.UserID != au {
		t.Fatalf("a live device token did not resolve: %+v %v", ref, ok)
	}
	// The refresh token is not a bearer credential, and a browser session's
	// cookie hash is not a device token.
	if _, ok := resolve("mrdr_lk"); ok {
		t.Error("a REFRESH token resolved as an access token")
	}
	if _, ok := resolve("mrd_unknown"); ok {
		t.Error("an unknown token resolved")
	}
	// A device session is not a cookie session: session_for_token refuses the
	// kind even if its hash were somehow presented.
	if _, ok, err := s.LookupSession(ctx, oaSum("mrd_lk")); err != nil || ok {
		t.Errorf("LookupSession(access token hash) = %v %v", ok, err)
	}

	// Expired access token, expired device (newest refresh expired), revoked
	// device, disabled user: each is refused.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, sha(oaSum("mrd_lk")))
	if _, ok := resolve("mrd_lk"); ok {
		t.Error("an expired access token resolved")
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() + interval '1 hour' WHERE token_hash = $1`, sha(oaSum("mrd_lk")))
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, sha(oaSum("mrdr_lk")))
	if _, ok := resolve("mrd_lk"); ok {
		t.Error("a device whose newest refresh token expired still resolved")
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() + interval '30 days' WHERE token_hash = $1`, sha(oaSum("mrdr_lk")))
	if _, ok := resolve("mrd_lk"); !ok {
		t.Fatal("restoring the refresh token did not restore the device")
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.users SET disabled_at = now() WHERE id = $1`, a.ID)
	if _, ok := resolve("mrd_lk"); ok {
		t.Error("a disabled user's device resolved")
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.users SET disabled_at = NULL WHERE id = $1`, a.ID)
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		_, err := tx.RevokeSession(ctx, sid, SessionRevokedSignedOutElsewhere)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolve("mrd_lk"); ok {
		t.Error("a revoked device's access token still resolved (the very next request must be refused)")
	}
	var live int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.device_tokens WHERE session_id = $1 AND revoked_at IS NULL`, sid.String()).Scan(&live)
	if live != 0 {
		t.Errorf("revoking the session left %d live device tokens", live)
	}
}

// refreshOnce runs one refresh grant at the store with a fixed new pair, the way
// the token endpoint does, and reports the state the lock saw.
func refreshOnce(t *testing.T, s *Store, sid ulid.ULID, from, attempt, toTag string, fail error) (DeviceRefreshState, bool, error) {
	t.Helper()
	ctx := context.Background()
	return s.RedeemDeviceRefresh(ctx, oaSum(from), attempt, func(tx *UserTx, st DeviceRefreshState) error {
		if st.Status != DeviceRefreshLive {
			return nil
		}
		next := NewULID()
		if err := tx.InsertDeviceTokens(ctx, sid,
			NewDeviceToken{Kind: DeviceTokenAccess, Hash: oaSum("mrd_" + toTag), ExpiresAt: time.Now().Add(time.Hour)},
			NewDeviceToken{ID: next, Kind: DeviceTokenRefresh, Hash: oaSum("mrdr_" + toTag), ExpiresAt: time.Now().Add(30 * 24 * time.Hour)}); err != nil {
			return err
		}
		if fail != nil {
			return fail
		}
		ok, err := tx.StampDeviceRefresh(ctx, st.TokenID, attempt, "203.0.113.9", []byte("pair-"+toTag), next)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("stamp refused")
		}
		return nil
	})
}

func TestDeviceRefreshOneTransactionAndRetry(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	sid := mkDevice(t, s, au, "rf")
	const attempt1 = "attempt-0000000001"
	used := func(secret string) bool {
		var u bool
		if err := h.super.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM app.device_tokens WHERE token_hash = $1`, sha(oaSum(secret))).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	count := func(secret string) int {
		var n int
		_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.device_tokens WHERE token_hash = $1`, sha(oaSum(secret))).Scan(&n)
		return n
	}

	// A fault AFTER the new pair was inserted: nothing survives, the token is
	// still redeemable, and the retry is a first use (not a reuse).
	boom := errors.New("v20as boom")
	if _, _, err := refreshOnce(t, s, sid, "mrdr_rf", attempt1, "rf2", boom); !errors.Is(err, boom) {
		t.Fatalf("fault = %v", err)
	}
	if used("mrdr_rf") || count("mrdr_rf2") != 0 {
		t.Fatalf("a failed refresh left state behind: used=%v new=%d", used("mrdr_rf"), count("mrdr_rf2"))
	}
	st, found, err := refreshOnce(t, s, sid, "mrdr_rf", attempt1, "rf2", nil)
	if err != nil || !found || st.Status != DeviceRefreshLive {
		t.Fatalf("the retry after a fault: %+v found=%v err=%v", st, found, err)
	}
	if !used("mrdr_rf") || count("mrdr_rf2") != 1 {
		t.Fatal("the committed refresh did not stamp the old token and store the new one")
	}

	// Same attempt_id inside 60 s while the pair is unused: the retry, with the
	// sealed pair. Another attempt_id, or none: reuse.
	var got []byte
	run := func(attempt string) DeviceRefreshState {
		t.Helper()
		st, _, err := s.RedeemDeviceRefresh(ctx, oaSum("mrdr_rf"), attempt, func(tx *UserTx, st DeviceRefreshState) error {
			got = st.RetryCT
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := run(attempt1); st.Status != DeviceRefreshRetry || string(got) != "pair-rf2" {
		t.Errorf("same attempt within 60s: status %q retry %q", st.Status, got)
	}
	if st := run("attempt-0000000002"); st.Status != DeviceRefreshReuse {
		t.Errorf("another attempt id: status %q, want reuse", st.Status)
	}
	if st := run(""); st.Status != DeviceRefreshReuse {
		t.Errorf("no attempt id: status %q, want reuse", st.Status)
	}
	// After 60 s the same attempt id is reuse too.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET used_at = now() - interval '61 seconds' WHERE token_hash = $1`, sha(oaSum("mrdr_rf")))
	if st := run(attempt1); st.Status != DeviceRefreshReuse {
		t.Errorf("same attempt after 60s: status %q, want reuse", st.Status)
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET used_at = now() WHERE token_hash = $1`, sha(oaSum("mrdr_rf")))
	// ...and so is the same attempt once the NEW refresh token has been used.
	if st, _, err := refreshOnce(t, s, sid, "mrdr_rf2", "attempt-0000000003", "rf3", nil); err != nil || st.Status != DeviceRefreshLive {
		t.Fatalf("using the new refresh token: %+v %v", st, err)
	}
	if st := run(attempt1); st.Status != DeviceRefreshReuse {
		t.Errorf("same attempt after its pair was used: status %q, want reuse", st.Status)
	}
	var retryLeft int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.device_tokens WHERE session_id = $1 AND retry_ct IS NOT NULL AND token_hash = $2`,
		sid.String(), sha(oaSum("mrdr_rf"))).Scan(&retryLeft)
	if retryLeft != 0 {
		t.Error("the sealed retry pair outlived the use of its successor")
	}

	// Expired and revoked.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, sha(oaSum("mrdr_rf3")))
	if st, found, _ := s.RedeemDeviceRefresh(ctx, oaSum("mrdr_rf3"), "attempt-0000000004", func(*UserTx, DeviceRefreshState) error { return nil }); !found || st.Status != DeviceRefreshExpired {
		t.Errorf("expired: %+v found=%v", st, found)
	}
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() + interval '1 day' WHERE token_hash = $1`, sha(oaSum("mrdr_rf3")))
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		_, err := tx.RevokeDevice(ctx, sid, SessionRevokedRefreshReuse)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.RedeemDeviceRefresh(ctx, oaSum("mrdr_rf3"), "attempt-0000000005", func(*UserTx, DeviceRefreshState) error { return nil }); found {
		t.Error("a revoked device's refresh token was still found")
	}
}

// A refresh token that is NOT revoked on a session that IS (a revocation that
// skipped a locked row, ADR-061 section 4) is "revoked", not a fault: the session
// row is the authority.
func TestDeviceRefreshOfARevokedSessionIsRevokedNotAFault(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	sid := mkDevice(t, s, au, "rv")
	if _, err := h.super.Exec(ctx, `UPDATE app.sessions SET revoked_at = now(), revoked_reason = 'refused' WHERE id = $1`, sid.String()); err != nil {
		t.Fatal(err)
	}
	st, found, err := s.RedeemDeviceRefresh(ctx, oaSum("mrdr_rv"), "attempt-revoked-0001", func(tx *UserTx, st DeviceRefreshState) error { return nil })
	if err != nil || !found || st.Status != DeviceRefreshRevoked {
		t.Fatalf("a revoked session's unrevoked refresh token: %+v found=%v err=%v, want status revoked", st, found, err)
	}
	// ...and the stamp refuses it too, whatever the caller thinks.
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		var tid string
		if err := tx.tx.QueryRow(ctx, `SELECT id FROM app.device_tokens WHERE token_hash = $1`, sha(oaSum("mrdr_rv"))).Scan(&tid); err != nil {
			return err
		}
		ok, err := tx.StampDeviceRefresh(ctx, mustULID(t, tid), "attempt-revoked-0001", "", nil, NewULID())
		if err == nil && ok {
			t.Error("a refresh token of a revoked session was stamped")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Two concurrent refreshes of one token with different attempt ids: exactly one
// is live, the other is reuse (ADR-061 section 4's documented single-flight
// requirement); with the same attempt id both get the same pair.
func TestDeviceRefreshConcurrent(t *testing.T) {
	h := newHarness(t)
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	for _, same := range []bool{false, true} {
		tag := "cc-diff"
		if same {
			tag = "cc-same"
		}
		sid := mkDevice(t, s, au, tag)
		var wg sync.WaitGroup
		statuses := make([]string, 2)
		pairs := make([]string, 2)
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				attempt := "attempt-concurrent-A"
				if !same && i == 1 {
					attempt = "attempt-concurrent-B"
				}
				st, _, err := s.RedeemDeviceRefresh(context.Background(), oaSum("mrdr_"+tag), attempt, func(tx *UserTx, st DeviceRefreshState) error {
					if st.Status == DeviceRefreshRetry {
						pairs[i] = string(st.RetryCT)
						return nil
					}
					if st.Status != DeviceRefreshLive {
						return nil
					}
					next := NewULID()
					if err := tx.InsertDeviceTokens(context.Background(), sid,
						NewDeviceToken{ID: next, Kind: DeviceTokenRefresh, Hash: oaSum("mrdr_" + tag + "-new"), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
						return err
					}
					time.Sleep(150 * time.Millisecond) // hold the lock while the other arrives
					_, err := tx.StampDeviceRefresh(context.Background(), st.TokenID, attempt, "", []byte("pair-"+tag), next)
					pairs[i] = "pair-" + tag
					return err
				})
				if err != nil {
					t.Error(err)
				}
				statuses[i] = st.Status
			}()
		}
		wg.Wait()
		live, retry, reuse := 0, 0, 0
		for _, st := range statuses {
			switch st {
			case DeviceRefreshLive:
				live++
			case DeviceRefreshRetry:
				retry++
			case DeviceRefreshReuse:
				reuse++
			}
		}
		if same {
			if live != 1 || retry != 1 || pairs[0] != pairs[1] || pairs[0] == "" {
				t.Errorf("same attempt id: statuses %v pairs %v, want one live and one retry of the SAME pair", statuses, pairs)
			}
		} else if live != 1 || reuse != 1 {
			t.Errorf("different attempt ids: statuses %v, want one live and one reuse", statuses)
		}
	}
}

func TestDeviceCodeVerifyBeforeBurn(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	reqID := NewULID()
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		if err := tx.CreateOAuthRequest(ctx, NewOAuthRequest{ID: reqID, Hash: oaSum("v20as-req"), ClientID: "https://apps.example.com/c.json",
			ClientName: "App", ClientKind: OAuthClientCIMD, RedirectURI: "https://apps.example.com/cb", RedirectHost: "apps.example.com",
			CodeChallenge: "chal", Resource: "https://mail.example.com/jmap", ClientClass: OAuthClassApp, DeviceName: "Phone", Platform: "ios"}); err != nil {
			return err
		}
		return tx.InsertOAuthCode(ctx, NewOAuthCode{ID: NewULID(), Hash: oaSum("v20as-code"), ClientID: "https://apps.example.com/c.json",
			RedirectURI: "https://apps.example.com/cb", CodeChallenge: "chal", Resource: "https://mail.example.com/jmap",
			TTL: time.Minute, ClientClass: OAuthClassApp, RequestID: reqID})
	}); err != nil {
		t.Fatal(err)
	}
	stamped := func() bool {
		var u bool
		if err := h.super.QueryRow(ctx, `SELECT used_at IS NOT NULL FROM app.oauth_codes WHERE code_hash=$1`, sha(oaSum("v20as-code"))).Scan(&u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	run := func(client, redirect, challenge string, fn func(*UserTx, DeviceCodeRedemption) error) DeviceCodeRedemption {
		t.Helper()
		if fn == nil {
			fn = func(*UserTx, DeviceCodeRedemption) error { return nil }
		}
		r, err := s.RedeemDeviceCode(ctx, oaSum("v20as-code"), client, redirect, challenge, fn)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	good := [3]string{"https://apps.example.com/c.json", "https://apps.example.com/cb", "chal"}
	for want, args := range map[string][3]string{
		OAuthCodeClient:   {"https://other.example.com/c.json", good[1], good[2]},
		OAuthCodeRedirect: {good[0], "https://apps.example.com/other", good[2]},
		OAuthCodeVerifier: {good[0], good[1], "wrong"},
	} {
		if r := run(args[0], args[1], args[2], func(*UserTx, DeviceCodeRedemption) error {
			t.Errorf("the callback ran for a %s mismatch", want)
			return nil
		}); !r.Found || r.Status != want {
			t.Errorf("status = %q (found %v), want %q", r.Status, r.Found, want)
		}
		if stamped() {
			t.Fatalf("a %s mismatch used the code up", want)
		}
	}
	// A class-'agent' redemption never sees an app code, and vice versa.
	if r, err := s.RedeemOAuthCode(ctx, oaSum("v20as-code"), good[0], good[1], good[2], func(*UserTx, OAuthCode) error { return nil }); err != nil || r.Found {
		t.Errorf("the AGENT redemption found an app code: %+v %v", r, err)
	}
	// A refusal undoes the stamp.
	if r := run(good[0], good[1], good[2], func(*UserTx, DeviceCodeRedemption) error { return ErrOAuthRedeemRefused }); r.Status != OAuthRedeemRefused || stamped() {
		t.Fatalf("refusal: %+v stamped=%v", r, stamped())
	}
	sid := NewULID()
	r := run(good[0], good[1], good[2], func(tx *UserTx, c DeviceCodeRedemption) error {
		if c.RequestID != reqID {
			t.Errorf("the code names request %s, want %s", c.RequestID, reqID)
		}
		if err := tx.CreateDeviceSession(ctx, NewDevice{ID: sid, ClientID: good[0], ClientName: "App", ClientHost: "apps.example.com",
			DeviceName: "Phone", Platform: "ios"}); err != nil {
			return err
		}
		return tx.AttachDeviceToCode(ctx, c.CodeID, sid)
	})
	if r.Status != OAuthCodeRedeemed || !stamped() {
		t.Fatalf("the real client: %+v", r)
	}
	// The second presentation is a replay, and names the device the first made.
	if r := run(good[0], good[1], good[2], nil); r.Status != OAuthCodeReplay || r.SessionID != sid {
		t.Errorf("replay: status %q session %s, want replay naming %s", r.Status, r.SessionID, sid)
	}
}

func TestDeviceIsolation(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, b := seedTwoUsers(t, h.super)
	s := h.appStore()
	au, bu := mustULID(t, a.ID), mustULID(t, b.ID)
	sid := mkDevice(t, s, au, "iso")

	// B's transaction cannot lock A's refresh token through the definer, whatever
	// the hash: the definer matches app.current_user_id() only.
	if err := s.UserTx(ctx, bu, func(tx *UserTx) error {
		var n int
		if err := tx.tx.QueryRow(ctx, `SELECT count(*) FROM app.device_refresh_lock($1, 'attempt-iso-0000001')`, sha(oaSum("mrdr_iso"))).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			t.Errorf("B locked A's refresh token (%d rows)", n)
		}
		// B cannot revoke, list or attach to A's device.
		r, err := tx.RevokeDevice(ctx, sid, SessionRevokedSignedOut)
		if err != nil || r.Found || r.Revoked {
			t.Errorf("B revoked A's device: %+v %v", r, err)
		}
		rows, err := tx.ListLiveSessions(ctx)
		if err != nil {
			return err
		}
		for _, x := range rows {
			if x.ID == sid {
				t.Error("B lists A's device")
			}
		}
		if err := tx.InsertDeviceTokens(ctx, sid, NewDeviceToken{Kind: DeviceTokenAccess, Hash: oaSum("mrd_smuggled"),
			ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
			t.Error("B inserted a token onto A's device")
		}
		return nil
	}); err != nil {
		// The failed INSERT aborts the transaction; that is the expected end.
		t.Logf("B's transaction ended: %v", err)
	}
	if _, ok, _ := s.ResolveDeviceAccessToken(ctx, oaSum("mrd_iso")); !ok {
		t.Error("A's device was ended by B")
	}
	// The application role cannot attach a token to a BROWSER session either:
	// the policy's WITH CHECK requires kind = 'app'.
	browser := createSession(t, s, au, "iso-browser", nil)
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		return tx.InsertDeviceTokens(ctx, browser, NewDeviceToken{Kind: DeviceTokenAccess, Hash: oaSum("mrd_onbrowser"),
			ExpiresAt: time.Now().Add(time.Hour)})
	}); err == nil {
		t.Error("a device token was inserted onto a browser session")
	}
}

// Each owner policy bounds one definer. Probed as mailroom_owner itself: what
// the role CAN touch is exactly what the policies list, and nothing writes
// outside them.
func TestDeviceTokenOwnerPolicies(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	sid := mkDevice(t, s, au, "own")
	owner := h.ownerPool(t)

	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := owner.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Live access token and unrevoked refresh token are visible; nothing else is.
	if n := count(`SELECT count(*) FROM app.device_tokens WHERE session_id = $1`, sid.String()); n != 2 {
		t.Errorf("the owner sees %d of the device's 2 live tokens", n)
	}
	// An expired access token, a revoked refresh token: invisible to the owner.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET expires_at = now() - interval '1 minute' WHERE token_hash = $1`, sha(oaSum("mrd_own")))
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET revoked_at = now() WHERE token_hash = $1`, sha(oaSum("mrdr_own")))
	if n := count(`SELECT count(*) FROM app.device_tokens WHERE session_id = $1`, sid.String()); n != 0 {
		t.Errorf("the owner sees %d dead tokens", n)
	}
	// ...so a definer cannot change them either: UPDATE and DELETE match nothing.
	for _, q := range []string{
		`WITH x AS (UPDATE app.device_tokens SET used_at = now() WHERE session_id = $1 RETURNING 1) SELECT count(*) FROM x`,
		`WITH x AS (DELETE FROM app.device_tokens WHERE session_id = $1 RETURNING 1) SELECT count(*) FROM x`,
	} {
		if n := count(q, sid.String()); n != 0 {
			t.Errorf("%s: changed %d rows outside the owner policies", q, n)
		}
	}
	// There is no INSERT policy for the owner: a definer cannot mint a token.
	if _, err := owner.Exec(ctx, `INSERT INTO app.device_tokens (id, user_id, session_id, kind, token_hash, expires_at)
		VALUES ($1, $2, $3, 'access', $4, now() + interval '1 hour')`,
		NewULID().String(), a.ID, sid.String(), sha(oaSum("mrd_minted"))); err == nil {
		t.Error("mailroom_owner inserted a device token")
	}
	// An unrevoked, unused refresh token may be stamped (UPDATE) but not DELETED
	// before its grace period, and an access token is never updatable.
	sid2 := mkDevice(t, s, au, "own2")
	if n := count(`WITH x AS (UPDATE app.device_tokens SET used_at = now() WHERE session_id = $1 AND kind = 'refresh' RETURNING 1) SELECT count(*) FROM x`, sid2.String()); n != 1 {
		t.Errorf("the owner could stamp %d unrevoked refresh tokens, want 1", n)
	}
	if n := count(`WITH x AS (UPDATE app.device_tokens SET used_at = NULL WHERE session_id = $1 AND kind = 'access' RETURNING 1) SELECT count(*) FROM x`, sid2.String()); n != 0 {
		t.Errorf("the owner updated %d access tokens", n)
	}
	if n := count(`WITH x AS (DELETE FROM app.device_tokens WHERE session_id = $1 RETURNING 1) SELECT count(*) FROM x`, sid2.String()); n != 0 {
		t.Errorf("the owner deleted %d live tokens", n)
	}
	// The sweep's policies: only tokens past the 7-day floor.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET revoked_at = now() - interval '8 days' WHERE session_id = $1`, sid.String())
	if n := count(`SELECT count(*) FROM app.device_tokens WHERE session_id = $1`, sid.String()); n != 2 {
		t.Errorf("the owner sees %d of the 2 tokens revoked 8 days ago (the sweep's SELECT policy)", n)
	}
	// And the application role cannot delete tokens at all.
	if _, err := h.app.Exec(ctx, `DELETE FROM app.device_tokens`); err == nil {
		t.Error("mailroom_app can DELETE from app.device_tokens directly")
	}
	// The app role can update only revoked_at and retry_ct.
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		_, err := tx.tx.Exec(ctx, `UPDATE app.device_tokens SET used_at = now() WHERE session_id = $1`, sid2.String())
		return err
	}); err == nil {
		t.Error("mailroom_app updated used_at directly (a stamp must go through device_refresh_stamp)")
	}
}

func TestDeviceSweep(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	sid := mkDevice(t, s, au, "sw")
	// An old revoked token, a young one, a used refresh with a sealed pair.
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET revoked_at = now() - interval '9 days' WHERE token_hash = $1`, sha(oaSum("mrd_sw")))
	_, _ = h.super.Exec(ctx, `UPDATE app.device_tokens SET used_at = now() - interval '5 minutes', retry_ct = '\x01', successor_id = $2, attempt_id = 'attempt-sweep-000001'
		WHERE token_hash = $1`, sha(oaSum("mrdr_sw")), NewULID().String())
	counts, err := s.SweepOAuth(ctx, time.Now(), OAuthSweepGrace)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"device_tokens", "device_retry"} {
		if _, ok := counts[k]; !ok {
			t.Errorf("the sweep did not report %q", k)
		}
	}
	if counts["device_tokens"] < 1 || counts["device_retry"] < 1 {
		t.Errorf("sweep counts = %v, want a deleted token and an erased retry pair", counts)
	}
	var left, retry int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.device_tokens WHERE token_hash = $1`, sha(oaSum("mrd_sw"))).Scan(&left)
	if left != 0 {
		t.Error("the sweep kept a token revoked 9 days ago")
	}
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.device_tokens WHERE session_id = $1 AND retry_ct IS NOT NULL`, sid.String()).Scan(&retry)
	if retry != 0 {
		t.Error("the sweep left a sealed retry pair past 60 seconds")
	}
	// Session sweep reports the two new reasons, zero included.
	sc, err := s.SweepSessions(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"refresh_reuse", "code_replay"} {
		if _, ok := sc[r]; !ok {
			t.Errorf("the session sweep did not report %q", r)
		}
	}
}

func TestDeviceRequestOrphans(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	s := h.appStore()
	au := mustULID(t, a.ID)
	mk := func(tag string) ulid.ULID {
		id := NewULID()
		if err := s.UserTx(ctx, au, func(tx *UserTx) error {
			if err := tx.CreateOAuthRequest(ctx, NewOAuthRequest{ID: id, Hash: oaSum("v20as-orph-" + tag), ClientID: "https://apps.example.com/c.json",
				ClientName: "App", ClientKind: OAuthClientCIMD, RedirectURI: "https://apps.example.com/cb", RedirectHost: "apps.example.com",
				CodeChallenge: "chal", Resource: "r", ClientClass: OAuthClassApp, DeviceName: "Phone", Platform: "ios"}); err != nil {
				return err
			}
			ok, err := tx.SetDeviceRequestProvider(ctx, id, []byte("sealed-refresh-"+tag), []byte("sealed-id-"+tag))
			if err == nil && !ok {
				err = errors.New("not recorded")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	fresh, stale := mk("fresh"), mk("stale")
	_, _ = h.super.Exec(ctx, `UPDATE app.oauth_requests SET expires_at = now() - interval '10 minutes' WHERE id = $1`, stale.String())
	orphans, err := s.ListDeviceRequestOrphans(ctx, time.Now(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var sawStale, sawFresh bool
	for _, o := range orphans {
		sawStale = sawStale || o.RequestID == stale
		sawFresh = sawFresh || o.RequestID == fresh
	}
	if !sawStale || sawFresh {
		t.Errorf("orphans stale=%v fresh=%v, want only the long-expired request", sawStale, sawFresh)
	}
	// A request inside the code's lifetime after expiry is not an orphan yet.
	_, _ = h.super.Exec(ctx, `UPDATE app.oauth_requests SET expires_at = now() - interval '2 minutes' WHERE id = $1`, fresh.String())
	orphans, _ = s.ListDeviceRequestOrphans(ctx, time.Now(), 100)
	for _, o := range orphans {
		if o.RequestID == fresh {
			t.Error("a request that expired two minutes ago (its code may still be redeemable) was listed")
		}
	}
	if err := s.ClearDeviceRequestOrphan(ctx, stale); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = h.super.QueryRow(ctx, `SELECT count(*) FROM app.oauth_requests WHERE id = $1 AND provider_refresh_ct IS NOT NULL`, stale.String()).Scan(&left)
	if left != 0 {
		t.Error("the orphan's sealed provider token was not erased")
	}
	// A second recording on a request that already has one is refused.
	if err := s.UserTx(ctx, au, func(tx *UserTx) error {
		ok, err := tx.SetDeviceRequestProvider(ctx, fresh, []byte("x"), nil)
		if err == nil && ok {
			t.Error("a completed device round trip was recorded twice")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// A device session is not a cookie session. The table's CHECK keeps an app row
// from carrying a cookie hash at all; app.session_for_token's own `kind = 'browser'`
// is the second control, and it is probed here with the CHECK out of the way (in a
// transaction that is rolled back, so nothing persists).
func TestSessionForTokenIgnoresAppRows(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	a, _ := seedTwoUsers(t, h.super)
	hash := oaSum("v20as-cookie-on-an-app-row")

	// 1. The CHECK: an app row with a cookie hash is refused.
	if _, err := h.super.Exec(ctx, `INSERT INTO app.sessions (id, user_id, token_hash, kind, client_id, client_name, client_host, device_name, platform)
		VALUES ($1, $2, $3, 'app', 'c', 'C', 'h', 'd', 'ios')`, NewULID().String(), a.ID, sha(hash)); err == nil {
		t.Fatal("an app session row was inserted with a cookie hash")
	}
	// 2. The function's own kind filter, with the constraints dropped.
	tx, err := h.super.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `ALTER TABLE app.sessions DROP CONSTRAINT sessions_cookie_by_kind, DROP CONSTRAINT sessions_app_columns`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO app.sessions (id, user_id, token_hash, kind) VALUES ($1, $2, $3, 'app')`,
		NewULID().String(), a.ID, sha(hash)); err != nil {
		t.Fatal(err)
	}
	// Positive control: a browser row with a hash IS found by the same function.
	bh := oaSum("v20as-browser-cookie")
	if _, err := tx.Exec(ctx, `INSERT INTO app.sessions (id, user_id, token_hash) VALUES ($1, $2, $3)`, NewULID().String(), a.ID, sha(bh)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM app.session_for_token($1)`, sha(bh)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the browser row is not found by session_for_token (%d, %v): the probe proves nothing", n, err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM app.session_for_token($1)`, sha(hash)).Scan(&n); err != nil || n != 0 {
		t.Errorf("session_for_token returned %d rows for an APP row's hash (%v): a device session can be presented as a cookie", n, err)
	}
}
