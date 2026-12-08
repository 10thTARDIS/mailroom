// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/oklog/ulid/v2"
	"golang.org/x/oauth2"

	"mailroom/internal/xoauth2"
)

// First-party app sign-in, the provider's side (ADR-061 sections 1 and 4).
//
// A device is signed in through a DEVICE-SPECIFIC provider round trip: the
// approving browser is sent through the OIDC provider once more, with its own
// state, nonce and PKCE verifier in a flow state of kind "device", so the device
// gets its OWN provider refresh token and never shares a single-use token with
// the browser (ADR-048 section 4). The callback recognises the kind and takes a
// separate branch that NEVER creates, replaces, revokes or re-issues a browser
// session or its cookie: the login callback's anti-fixation rule would replace
// the approving browser's session, which is exactly what must not happen here.

const (
	flowKindLogin  = ""
	flowKindDevice = "device"
)

// DeviceRoundTrip is the verified outcome of a device's provider round trip.
type DeviceRoundTrip struct {
	// UserID is the user who owns the authorization request, confirmed to be the
	// user the provider just authenticated AND the user of the browser session
	// that presented the callback.
	UserID    ulid.ULID
	RequestID ulid.ULID
	// RawRequest is the request's unguessable id (the consent form's field).
	RawRequest string
	// RefreshToken and IDToken are the provider's tokens for THIS device; the
	// hook seals them. RefreshToken is empty when the provider issued none.
	RefreshToken xoauth2.Secret
	IDToken      xoauth2.Secret
}

// DeviceHooks connects the provider round trip to the authorization server
// (internal/oauthserver) without this package importing it.
type DeviceHooks struct {
	// Complete takes over the response once the round trip verified. It seals and
	// stores the tokens on the request and writes the consent page (the single-use
	// request id is rendered into the page, never a URL).
	Complete func(w http.ResponseWriter, r *http.Request, rt DeviceRoundTrip)
	// Refused is told that the provider refused a device at renewal (ADR-061
	// section 5), so it can be recorded and alerted. Optional.
	Refused func(ctx context.Context, ref SessionRef)
}

// WithDeviceHooks turns first-party app sign-in on for this Authenticator. Without
// it a flow state of kind "device" is refused.
func WithDeviceHooks(h DeviceHooks) Option {
	return func(a *Authenticator) { a.device = h }
}

// SetDeviceHooks installs the hooks after construction, for a wiring that builds
// the Authenticator before the authorization server (cmd/mailroom). Call it
// before the handlers serve.
func (a *Authenticator) SetDeviceHooks(h DeviceHooks) { a.device = h }

// DeviceRecheck is how a provider re-check of a device ended.
type DeviceRecheck int

const (
	// DeviceRecheckOK: the device is confirmed, or still inside the outage allowance.
	DeviceRecheckOK DeviceRecheck = iota
	// DeviceRecheckRefused: the provider refused the user; the device is revoked.
	DeviceRecheckRefused
	// DeviceRecheckUnavailable: the provider could not confirm the user and the
	// outage allowance has passed. Nothing is revoked or written.
	DeviceRecheckUnavailable
)

// RecheckDevice is the provider re-check a refresh grant runs before it issues a
// new pair (ADR-061 section 4): renewal when the last confirmation is older than
// RenewInterval (ADR-048 sections 4 and 4a), under the same single-flight and
// advisory lock as the access path. It never touches the device's last-seen time
// and never revokes for age: a provider that cannot be reached past the allowance
// is DeviceRecheckUnavailable, so the refresh token stays redeemable.
func (a *Authenticator) RecheckDevice(ctx context.Context, ref SessionRef) DeviceRecheck {
	now := a.clock()
	if now.Sub(ref.LastCheckedAt) > a.cfg.RenewInterval {
		res := a.renew(ctx, ref)
		switch res.kind {
		case renewConfirmed:
			return DeviceRecheckOK
		case renewRefused:
			if a.device.Refused != nil {
				a.device.Refused(context.WithoutCancel(ctx), ref)
			}
			return DeviceRecheckRefused
		}
	}
	if now.Sub(ref.LastCheckedAt) > a.cfg.OutageAllowance {
		return DeviceRecheckUnavailable
	}
	return DeviceRecheckOK
}

// StartDeviceRoundTrip sends the browser through the provider for one device
// request (ADR-061 section 1 step 4). userID is the signed-in user the request
// belongs to. It writes the redirect; nothing about the browser's session is
// touched.
func (a *Authenticator) StartDeviceRoundTrip(w http.ResponseWriter, r *http.Request, userID, requestID ulid.ULID, rawRequest string) error {
	state, err := randomURLSafeString(randomTokenBytes)
	if err != nil {
		return err
	}
	nonce, err := randomURLSafeString(randomTokenBytes)
	if err != nil {
		return err
	}
	verifier := oauth2.GenerateVerifier()
	fs := flowState{
		Kind:       flowKindDevice,
		State:      state,
		Nonce:      nonce,
		Verifier:   verifier,
		UserID:     userID.String(),
		RequestID:  requestID.String(),
		RawRequest: rawRequest,
		Expiry:     time.Now().Add(a.cfg.StateTTL),
	}
	cookieVal, err := encodeSigned(a.cfg.SigningKey, statePurpose, fs)
	if err != nil {
		return err
	}
	http.SetCookie(w, a.stateCookie(cookieVal, fs.Expiry))
	authURL := a.oauth2Config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, authURL, http.StatusSeeOther)
	return nil
}

// completeDeviceFlow is the callback's device branch. The state, the ID token's
// signature, issuer, audience, expiry and nonce were verified by the caller. It
// requires the ID token's subject to resolve to the user who owns the request
// and to the user of the browser session presenting the callback, then hands the
// device's tokens to the hook. It never creates, replaces or revokes a session.
func (a *Authenticator) completeDeviceFlow(w http.ResponseWriter, r *http.Request, fs flowState, claims Claims, token *oauth2.Token, rawIDToken string) {
	if a.device.Complete == nil {
		a.failLogin(w, r, ErrorFailed, http.StatusBadRequest, "auth: app sign-in is not enabled")
		return
	}
	owner, err1 := ulid.Parse(fs.UserID)
	reqID, err2 := ulid.Parse(fs.RequestID)
	if err1 != nil || err2 != nil || fs.RawRequest == "" {
		a.failLogin(w, r, ErrorFailed, http.StatusBadRequest, "auth: malformed device flow state")
		return
	}
	userID, err := a.resolveUser(r.Context(), claims)
	if err != nil || userID != owner {
		// The provider authenticated someone other than the user who started this
		// request (or refused them). Nothing is stored.
		a.failLogin(w, r, ErrorDenied, http.StatusForbidden, "auth: the device sign-in is for a different user")
		return
	}
	// The browser that presents the callback must be signed in as the same user.
	ref, outcome := a.lookupSession(r)
	if outcome != sessionOK || ref.UserID != owner {
		a.failLogin(w, r, ErrorExpired, http.StatusForbidden, "auth: no matching browser session")
		return
	}
	a.device.Complete(w, r, DeviceRoundTrip{
		UserID: owner, RequestID: reqID, RawRequest: fs.RawRequest,
		RefreshToken: xoauth2.Secret(token.RefreshToken), IDToken: xoauth2.Secret(rawIDToken),
	})
}

// CheckDevice is the per-request check of a device whose access token resolved
// (BearerGate.CheckDevice): renewal against the provider when its last
// confirmation is older than RenewInterval, the outage allowance, and a
// rate-limited touch, exactly as the cookie path does for a browser (ADR-061
// section 4). A provider refusal revokes the device (SessionStore.Renew).
func (a *Authenticator) CheckDevice(r *http.Request, ref SessionRef) (SessionRef, DeviceOutcome) {
	now := a.clock()
	if now.Sub(ref.LastCheckedAt) > a.cfg.RenewInterval {
		res := a.renew(r.Context(), ref)
		switch res.kind {
		case renewConfirmed:
			ref.LastCheckedAt = res.lastChecked
		case renewRefused:
			if a.device.Refused != nil {
				a.device.Refused(context.WithoutCancel(r.Context()), ref)
			}
			return ref, DeviceRefused
		}
	}
	if now.Sub(ref.LastCheckedAt) > a.cfg.OutageAllowance {
		// Unconfirmed for longer than the allowance: refused, and ended so it
		// cannot be revived. Best effort; the refusal does not depend on it.
		if err := a.cfg.SessionStore.Revoke(r.Context(), ref, revokeExpired); err != nil {
			a.logger().ErrorContext(r.Context(), "revoking an expired device failed", "err", err)
		}
		return ref, DeviceRefused
	}
	if r.Context().Err() == nil {
		if err := a.cfg.SessionStore.Touch(r.Context(), ref, a.displayAddr(r), now); err != nil {
			a.logger().ErrorContext(r.Context(), "recording device use failed", "err", err)
		}
	}
	return ref, DeviceOK
}

// DeviceTouchOnly is the device check for dev-auth, which has no provider: it
// never renews and has no allowance, and only records use (at most once a
// minute, as the store does).
func DeviceTouchOnly(ss SessionStore, log *slog.Logger) CheckDevice {
	if log == nil {
		log = slog.Default()
	}
	return func(r *http.Request, ref SessionRef) (SessionRef, DeviceOutcome) {
		if r.Context().Err() == nil {
			if err := ss.Touch(r.Context(), ref, clientAddr(r), time.Now()); err != nil {
				log.ErrorContext(r.Context(), "recording device use failed", "err", err)
			}
		}
		return ref, DeviceOK
	}
}
