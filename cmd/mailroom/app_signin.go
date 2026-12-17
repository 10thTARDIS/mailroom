// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/api"
	"mailroom/internal/auth"
	"mailroom/internal/config"
	"mailroom/internal/oauthserver"
	"mailroom/internal/store"
)

// First-party app sign-in (ADR-061, beta): the wiring. It is ON exactly when
// MAILROOM_APP_CLIENTS lists at least one client AND the OAuth surface is on; with
// the list empty nothing here runs, no route answers differently, and a device
// token is just an unknown credential.

// appSigninConfig builds the authorization server's app configuration, or the
// zero value (off). revoker carries the sealing keys and, once oidcGate has run,
// the Authenticator; it may be nil only when the app is off.
func appSigninConfig(cfg *config.Config, st *store.Store, revoker *providerRevoker, logger *slog.Logger) (oauthserver.AppConfig, error) {
	if len(cfg.AppClients) == 0 {
		if len(cfg.AppClientsAllowCustomScheme) > 0 {
			logger.Warn("app sign-in is off: "+config.EnvAppClientsAllowCustomScheme+" is set but "+config.EnvAppClients+" is empty",
				"env", config.EnvAppClients)
		}
		return oauthserver.AppConfig{}, nil
	}
	clients, err := oauthserver.ParseAppClients(cfg.AppClients)
	if err != nil {
		return oauthserver.AppConfig{}, fmt.Errorf("%s: %w", config.EnvAppClients, err)
	}
	var ids []string
	for _, c := range clients {
		ids = append(ids, c.ID)
	}
	for _, id := range cfg.AppClientsAllowCustomScheme {
		if !slices.Contains(ids, id) {
			return oauthserver.AppConfig{}, fmt.Errorf("%s names %q, which is not in %s",
				config.EnvAppClientsAllowCustomScheme, id, config.EnvAppClients)
		}
	}
	if revoker == nil {
		return oauthserver.AppConfig{}, errors.New("app sign-in needs the session store")
	}
	nonceKey, err := revoker.sessions.dpopNonceKey(context.Background())
	if err != nil {
		return oauthserver.AppConfig{}, err
	}
	dev := oauthserver.DeviceDeps{
		Seal: revoker.sessions.sealFor, Open: revoker.sessions.openFor,
		RevokeProvider:  revoker.revoke,
		Event:           deviceEventLog(logger),
		RecheckInterval: auth.DefaultRenewInterval,
	}
	if cfg.OIDCConfigured() {
		dev.RoundTrip = func(w http.ResponseWriter, r *http.Request, userID, requestID ulid.ULID, raw string) error {
			a := revoker.authn.Load()
			if a == nil {
				return errors.New("the Authenticator is not installed")
			}
			return a.StartDeviceRoundTrip(w, r, userID, requestID, raw)
		}
		dev.Recheck = func(ctx context.Context, ref auth.SessionRef) oauthserver.RecheckResult {
			a := revoker.authn.Load()
			if a == nil {
				return oauthserver.RecheckUnavailable
			}
			switch a.RecheckDevice(ctx, ref) {
			case auth.DeviceRecheckRefused:
				return oauthserver.RecheckRefused
			case auth.DeviceRecheckUnavailable:
				return oauthserver.RecheckUnavailable
			}
			return oauthserver.RecheckOK
		}
		logger.Info("app sign-in needs the sign-in provider to issue refresh tokens (the offline_access scope): " +
			"without one a signed-in app lasts 12 hours and then signs in again")
	} else {
		logger.Warn("app sign-in under dev-auth: there is no provider, so a device is created with no provider token and is never re-checked or renewed (ADR-061 section 9)")
	}
	logger.Info("first-party app sign-in is ON (beta)", "clients", len(clients), "custom_scheme_clients", len(cfg.AppClientsAllowCustomScheme),
		"new_sign_ins", !cfg.AppSigninOff, "env", config.EnvAppClients)
	return oauthserver.AppConfig{
		Clients: clients, CustomSchemeClients: cfg.AppClientsAllowCustomScheme, SignInOff: cfg.AppSigninOff, Device: dev,
		DPoPNonceKey: nonceKey,
		// The operator's notice for a changed document is recorded by
		// oauthserver itself and shown to admins in account health; this hook
		// adds the log line.
		ClientChanged: func(ctx context.Context, c oauthserver.AppClientChange) {
			logger.WarnContext(ctx, "first-party app metadata changed; review it before the next release of the app", "client_id", c.ClientID)
		},
	}, nil
}

// deviceEventLog logs a device event. The user's Activity entry reads the audit
// row, and the alert (email and push) is a job queued with it in the same
// transaction (store.AuditDevice, api.DeviceAlertHandler): neither depends on
// this hook, which runs after the fact and could be lost in a crash.
func deviceEventLog(logger *slog.Logger) func(context.Context, oauthserver.DeviceEvent) {
	return func(ctx context.Context, e oauthserver.DeviceEvent) {
		logger.InfoContext(ctx, "device event", "kind", e.Kind, "session", e.SessionID.String(), "cause", e.Cause)
	}
}

// deviceResolver adapts the store's device-token lookup to the bearer gate. With
// no store every token is unknown: fail closed.
func deviceResolver(st *store.Store) auth.ResolveDevice {
	return func(ctx context.Context, hash [32]byte) (auth.SessionRef, bool, error) {
		if st == nil {
			return auth.SessionRef{}, false, nil
		}
		ref, ok, err := st.ResolveDeviceAccessToken(ctx, hash)
		if err != nil || !ok {
			return auth.SessionRef{}, false, err
		}
		return auth.SessionRef{ID: ref.ID, UserID: ref.UserID, LastCheckedAt: ref.LastCheckedAt, Kind: auth.SessionKindApp,
			DPoPJKT: ref.DPoPJKT}, true, nil
	}
}

// deviceRefusedRecorder writes the audit row of a provider refusal of a device
// (ADR-061 section 5; its Activity entry and alert are increment 2).
func deviceRefusedRecorder(st *store.Store, logger *slog.Logger) func(context.Context, auth.SessionRef) {
	return func(ctx context.Context, ref auth.SessionRef) {
		if err := st.UserTx(ctx, ref.UserID, func(tx *store.UserTx) error {
			return tx.AuditDevice(ctx, store.DeviceAuditRefused, ref.ID, map[string]any{"by": "provider"})
		}); err != nil {
			logger.ErrorContext(ctx, "could not audit a provider refusal of a device", "err", err)
		}
	}
}

// deviceMaintenanceInterval is how often the device housekeeping runs: orphaned
// provider tokens are revoked, and (hourly) every listed app document is
// re-fetched.
const (
	deviceSweepInterval    = 15 * time.Minute
	appClientsRefreshEvery = time.Hour
)

// runDeviceMaintenance revokes at the provider the tokens of requests nobody
// redeemed (ADR-061 section 1 step 8) and re-fetches the listed documents. A
// ticker, like the other sweeps: a missed run costs nothing.
func runDeviceMaintenance(ctx context.Context, st *store.Store, srv *oauthserver.Server, revoker *providerRevoker, log *slog.Logger) {
	sweep := time.NewTicker(deviceSweepInterval)
	refresh := time.NewTicker(appClientsRefreshEvery)
	defer sweep.Stop()
	defer refresh.Stop()
	sweepDeviceOrphans(ctx, st, revoker, time.Now(), log)
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-sweep.C:
			sweepDeviceOrphans(ctx, st, revoker, now, log)
		case <-refresh.C:
			fetched, refused := srv.RefreshAppClients(ctx)
			log.Info("first-party app documents re-fetched", "fetched", fetched, "refused", refused)
		}
	}
}

// sweepDeviceOrphans revokes each orphaned request's provider refresh token and
// only then erases it. A revocation that fails leaves the token for the next run
// (and the request's own deletion, seven days after it expired, erases it for
// good). Counted per outcome, zero included.
func sweepDeviceOrphans(ctx context.Context, st *store.Store, revoker *providerRevoker, now time.Time, log *slog.Logger) {
	orphans, err := st.ListDeviceRequestOrphans(ctx, now, 200)
	if err != nil {
		if ctx.Err() == nil {
			log.Error("device request sweep failed", "err", err)
		}
		return
	}
	revoked, kept := 0, 0
	for _, o := range orphans {
		if revoker.revokeSync(ctx, o.UserID, o.RequestID, o.RefreshCT) {
			if err := st.ClearDeviceRequestOrphan(ctx, o.RequestID); err != nil {
				log.Error("could not erase an orphaned device request's token", "err", err)
				kept++
				continue
			}
			revoked++
			continue
		}
		kept++
	}
	if len(orphans) > 0 {
		log.Info("device request sweep", "orphans", len(orphans), "revoked_and_erased", revoked, "kept_for_next_run", kept)
	} else {
		log.Debug("device request sweep", "orphans", 0, "revoked_and_erased", 0, "kept_for_next_run", 0)
	}
}

// wireDeviceGate turns the bearer gate's device kind on (ADR-061 section 6): its
// resolver, its route predicate and the per-request check. Under OIDC the check
// renews against the provider like a browser's does and the Authenticator is given
// the round trip's hooks; under dev-auth it only records use.
func wireDeviceGate(g *auth.BearerGate, st *store.Store, cfg *config.Config, logger *slog.Logger, revoker *providerRevoker, srv *oauthserver.Server) error {
	if revoker == nil {
		return errors.New("main: app sign-in needs the session store")
	}
	g.ResolveDevice = deviceResolver(st)
	g.DevicePathAllowed = api.DevicePathAllowed
	g.CheckDPoP = srv.CheckDeviceDPoP
	if cfg.OIDCConfigured() {
		a := revoker.authn.Load()
		if a == nil {
			return errors.New("main: app sign-in needs the Authenticator, which is not installed")
		}
		a.SetDeviceHooks(auth.DeviceHooks{Complete: srv.CompleteDeviceRoundTrip, Refused: deviceRefusedRecorder(st, logger)})
		g.CheckDevice = a.CheckDevice
		return nil
	}
	g.CheckDevice = auth.DeviceTouchOnly(revoker.sessions, logger)
	return nil
}

// streamLiveAllowance is how long an open event stream's session may go
// unconfirmed. Under dev-auth there is no provider to confirm anything, so a
// device (the only session dev-auth has) is never aged out by it.
func streamLiveAllowance(cfg *config.Config) time.Duration {
	if cfg.OIDCConfigured() {
		return auth.DefaultOutageAllowance
	}
	return 100 * 365 * 24 * time.Hour
}
