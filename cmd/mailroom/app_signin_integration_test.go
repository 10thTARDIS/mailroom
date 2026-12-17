// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

// A device's provider re-check against PostgreSQL and a stand-in identity
// provider, through the REAL Authenticator (ADR-061 section 4): the refresh grant
// holds the refresh token's row locked across the re-check, and a re-check that
// REFUSES the user revokes the device (and its tokens) in another transaction. The
// two must not wait for each other.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/auth"
	"mailroom/internal/oauthserver"
	"mailroom/internal/store"
)

const itClient = "https://apps.example.com/it.json"

type deviceRig struct {
	*renewRig
	srv      *oauthserver.Server
	authn    *auth.Authenticator
	sessions *sessionStore
	session  ulid.ULID
	refresh  string
}

func newDeviceRig(t *testing.T) *deviceRig {
	t.Helper()
	rig := newRenewRig(t, false, nil)
	authn := rig.process()
	sessions := newSessionStore(rig.st, rig.keys)
	clients, err := oauthserver.ParseAppClients([]string{itClient})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := oauthserver.New(oauthserver.Config{Issuer: "https://mail.example.com", Store: rig.st,
		Policy: oauthserver.Policy{}, Approve: func(context.Context, *store.UserTx, oauthserver.GrantApproval) (store.APIKey, string, error) {
			return store.APIKey{}, "unused", nil
		},
		App: oauthserver.AppConfig{Clients: clients, Device: oauthserver.DeviceDeps{
			Seal: sessions.sealFor, Open: sessions.openFor, RecheckInterval: auth.DefaultRenewInterval,
			Recheck: func(ctx context.Context, ref auth.SessionRef) oauthserver.RecheckResult {
				switch authn.RecheckDevice(ctx, ref) {
				case auth.DeviceRecheckRefused:
					return oauthserver.RecheckRefused
				case auth.DeviceRecheckUnavailable:
					return oauthserver.RecheckUnavailable
				}
				return oauthserver.RecheckOK
			},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	d := &deviceRig{renewRig: rig, srv: srv, authn: authn, sessions: sessions}
	d.addDevice("rt-dev")
	return d
}

// addDevice creates the app session with its own sealed provider refresh token
// and a device token pair, and remembers the refresh token's secret.
func (d *deviceRig) addDevice(providerRefresh string) {
	d.t.Helper()
	ctx := context.Background()
	d.session = store.NewULID()
	ct, err := d.sessions.sealFor(ctx, d.userID, d.session, oauthserver.PurposeRefresh, providerRefresh)
	if err != nil {
		d.t.Fatal(err)
	}
	refresh, refreshHash, err := auth.NewDeviceToken(auth.DeviceRefreshPrefix)
	if err != nil {
		d.t.Fatal(err)
	}
	d.refresh = refresh
	if err := d.st.UserTx(ctx, d.userID, func(tx *store.UserTx) error {
		if err := tx.CreateDeviceSession(ctx, store.NewDevice{ID: d.session, ClientID: itClient, ClientName: "IT app",
			ClientHost: "apps.example.com", DeviceName: "Test", Platform: "ios", RefreshCT: ct}); err != nil {
			return err
		}
		return tx.InsertDeviceTokens(ctx, d.session, store.NewDeviceToken{Kind: store.DeviceTokenRefresh, Hash: refreshHash,
			ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
	}); err != nil {
		d.t.Fatal(err)
	}
	d.idp.set(func(p *fakeIDP) { p.valid[providerRefresh] = true })
}

func (d *deviceRig) ageDevice(by time.Duration) {
	d.t.Helper()
	if _, err := d.h.super.Exec(context.Background(),
		`UPDATE app.sessions SET last_checked_at = now() - make_interval(secs => $2) WHERE id = $1`, d.session.String(), by.Seconds()); err != nil {
		d.t.Fatal(err)
	}
}

func (d *deviceRig) refreshGrant(attempt string) (int, string, time.Duration) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {d.refresh}, "client_id": {itClient}, "attempt_id": {attempt}}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	start := time.Now()
	d.srv.Token().ServeHTTP(rr, req)
	return rr.Code, rr.Body.String(), time.Since(start)
}

func (d *deviceRig) sessionState() (revokedReason *string, checkedAgo time.Duration, liveTokens int) {
	d.t.Helper()
	var ago float64
	if err := d.h.super.QueryRow(context.Background(),
		`SELECT revoked_reason, extract(epoch FROM now() - last_checked_at) FROM app.sessions WHERE id = $1`, d.session.String()).
		Scan(&revokedReason, &ago); err != nil {
		d.t.Fatal(err)
	}
	_ = d.h.super.QueryRow(context.Background(), `SELECT count(*) FROM app.device_tokens WHERE session_id = $1 AND revoked_at IS NULL`,
		d.session.String()).Scan(&liveTokens)
	return revokedReason, time.Duration(ago * float64(time.Second)), liveTokens
}

func TestDeviceRefreshReChecksTheProvider(t *testing.T) {
	d := newDeviceRig(t)
	d.ageDevice(time.Hour)
	code, body, _ := d.refreshGrant("attempt-it-000000001")
	if code != http.StatusOK || !strings.Contains(body, "mrdr_") {
		t.Fatalf("a stale device's refresh: %d %s", code, body)
	}
	uses, violations := d.idp.stats()
	if uses != 1 || violations != 0 {
		t.Errorf("the provider saw %d uses and %d re-presentations, want 1 and 0", uses, violations)
	}
	reason, ago, _ := d.sessionState()
	if reason != nil || ago > time.Minute {
		t.Errorf("after the re-check: revoked %v, confirmed %s ago", reason, ago)
	}
	// The rotated provider token is the DEVICE's own, sealed under its session id.
	var ct []byte
	_ = d.h.super.QueryRow(context.Background(), `SELECT refresh_ct FROM app.sessions WHERE id = $1`, d.session.String()).Scan(&ct)
	if tok, err := d.sessions.openFor(context.Background(), d.userID, d.session, oauthserver.PurposeRefresh, ct); err != nil || !strings.HasPrefix(tok, "rt-") || tok == "rt-dev" {
		t.Errorf("the device's provider token after the re-check = %q (%v), want the rotated one", tok, err)
	}
	// A fresh device makes no provider call.
	d.addDevice("rt-dev2")
	if code, body, _ := d.refreshGrant("attempt-it-000000002"); code != http.StatusOK {
		t.Fatalf("a fresh device's refresh: %d %s", code, body)
	}
	if uses2, _ := d.idp.stats(); uses2 != 1 {
		t.Errorf("a fresh device's refresh called the provider (%d uses)", uses2)
	}
}

// The provider refuses the user: the refresh is invalid_grant, the device and its
// tokens are revoked, and NOTHING WAITS. (The refresh holds the token's row locked
// while the re-check revokes the device in another transaction; if the revocation
// waited for the row, the two would sit on each other until the re-check's
// ceiling.)
func TestDeviceRefreshProviderRefusalRevokesWithoutWaiting(t *testing.T) {
	d := newDeviceRig(t)
	d.idp.set(func(p *fakeIDP) { delete(p.valid, "rt-dev") }) // the provider no longer honours it: invalid_grant
	d.ageDevice(time.Hour)
	code, body, took := d.refreshGrant("attempt-it-000000003")
	if code != http.StatusBadRequest || !strings.Contains(body, "invalid_grant") {
		t.Fatalf("a refused user's refresh: %d %s", code, body)
	}
	if took > 8*time.Second {
		t.Fatalf("the refusal took %s: the revocation and the refresh waited for each other", took)
	}
	reason, _, live := d.sessionState()
	if reason == nil || *reason != store.SessionRevokedRefused {
		t.Errorf("revoked as %v, want refused", reason)
	}
	// The locked refresh token row is skipped by the revocation (the session row is
	// the authority and refuses it); every other token is revoked.
	if live > 1 {
		t.Errorf("%d device tokens are still live after the refusal, want at most the locked refresh token", live)
	}
	if code, body, _ := d.refreshGrant("attempt-it-000000004"); code != http.StatusBadRequest {
		t.Errorf("the revoked device refreshed again: %d %s", code, body)
	}
}

// A provider that cannot be reached past the outage allowance: 503, and the token
// is untouched.
func TestDeviceRefreshProviderDownPastTheAllowance(t *testing.T) {
	d := newDeviceRig(t)
	d.idp.srv.Close() // the provider is gone
	d.ageDevice(13 * time.Hour)
	code, body, _ := d.refreshGrant("attempt-it-000000005")
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "temporarily_unavailable") {
		t.Fatalf("provider down past the allowance: %d %s", code, body)
	}
	reason, _, live := d.sessionState()
	if reason != nil || live != 1 {
		t.Errorf("the device was changed (revoked %v, %d live tokens): the refresh token must stay redeemable", reason, live)
	}
}
