// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// First-party app devices (migration 00111, ADR-061).
//
// A device is a row in app.sessions with kind 'app', created when an
// authorization code is REDEEMED (never at consent), whose credential is a pair
// of tokens in app.device_tokens: an access token (mrd_, 1 hour) and a refresh
// token (mrdr_, 30 days, rotated on every use). Only SHA-256 is stored.
//
// Like api_keys and browser sessions these are operational data, not
// JMAP-visible objects: no change_log row is appended.
//
// The cross-user reads and the stamps are narrow SECURITY DEFINER functions
// (device_access_for_token, device_presented_user, device_refresh_lock,
// device_refresh_stamp, device_code_redeem, device_code_attach); each is
// documented where it is defined, and each runs inside the user's own
// transaction wherever the user is already known.

// Device token kinds (app.device_tokens.kind).
const (
	DeviceTokenAccess  = "access"
	DeviceTokenRefresh = "refresh"
)

// Lifetimes (ADR-061 section 4).
const (
	DeviceAccessTTL  = time.Hour
	DeviceRefreshTTL = 30 * 24 * time.Hour
	// DeviceRetryWindow is how long a used refresh token may be presented again
	// with the same attempt_id and get the same pair back.
	DeviceRetryWindow = 60 * time.Second
)

// Device platforms (app.sessions.platform's closed set).
var DevicePlatforms = []string{"ios", "android", "macos", "windows", "linux", "other"}

// DeviceRef is what the per-request lookup of a device yields.
type DeviceRef struct {
	ID            ulid.ULID
	UserID        ulid.ULID
	LastCheckedAt time.Time
	// DPoPJKT is the thumbprint of the key the device is bound to (ADR-062), ""
	// for an unbound device.
	DPoPJKT string
}

// ResolveDeviceAccessToken maps the SHA-256 of a presented mrd_ token to its
// device, through app.device_access_for_token run in a SystemTx because no
// identity exists yet. ok is false for anything that must be refused (unknown,
// expired, revoked, a refresh token, a revoked or expired device, a user who
// cannot sign in); the caller must not distinguish them.
func (s *Store) ResolveDeviceAccessToken(ctx context.Context, hash [32]byte) (DeviceRef, bool, error) {
	var ref DeviceRef
	var ok bool
	err := s.SystemTx(ctx, func(tx *SystemTx) error {
		var sid, uid string
		qerr := tx.tx.QueryRow(ctx,
			`SELECT session_id, user_id, last_checked_at, dpop_jkt FROM app.device_access_for_token($1)`, hash[:],
		).Scan(&sid, &uid, &ref.LastCheckedAt, &ref.DPoPJKT)
		if qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: resolve device token: %w", qerr)
		}
		var perr error
		if ref.ID, perr = ulid.Parse(sid); perr != nil {
			return fmt.Errorf("store: parse device id: %w", perr)
		}
		if ref.UserID, perr = ulid.Parse(uid); perr != nil {
			return fmt.Errorf("store: parse device user id: %w", perr)
		}
		ok = true
		return nil
	})
	if err != nil {
		return DeviceRef{}, false, err
	}
	return ref, ok, nil
}

// NewDevice is the input to CreateDeviceSession.
type NewDevice struct {
	ID         ulid.ULID
	ClientID   string
	ClientName string
	ClientHost string
	DeviceName string
	Platform   string
	// RefreshCT and IDTokenCT are the device's own sealed provider tokens, sealed
	// by the caller under THIS session id; either may be empty (dev-auth, or a
	// provider that issued none).
	RefreshCT []byte
	IDTokenCT []byte
	// CheckedAt is when the provider last confirmed the user (the request's
	// provider_checked_at); zero means now (dev-auth).
	CheckedAt time.Time
	UserAgent string
	Addr      string
	// DPoPJKT binds the device to a key (ADR-062); "" leaves it unbound.
	DPoPJKT string
}

// CreateDeviceSession inserts the app session row for the transaction's user.
func (tx *UserTx) CreateDeviceSession(ctx context.Context, in NewDevice) error {
	if in.ID == (ulid.ULID{}) {
		return errors.New("store: create device: id is required")
	}
	ua := in.UserAgent
	if len(ua) > maxSessionUserAgent {
		ua = ua[:maxSessionUserAgent]
	}
	var refresh, idt []byte
	if len(in.RefreshCT) > 0 {
		refresh = in.RefreshCT
	}
	if len(in.IDTokenCT) > 0 {
		idt = in.IDTokenCT
	}
	var jkt *string
	if in.DPoPJKT != "" {
		jkt = &in.DPoPJKT
	}
	checked := in.CheckedAt
	if checked.IsZero() {
		checked = time.Now()
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.sessions (id, user_id, token_hash, refresh_ct, id_token_ct, user_agent, last_addr,
		                          kind, client_id, client_name, client_host, device_name, platform, last_checked_at, dpop_jkt)
		VALUES ($1, $2, NULL, $3, $4, $5, $6, 'app', $7, $8, $9, $10, $11, $12, $13)`,
		in.ID.String(), tx.userID.String(), refresh, idt, ua, in.Addr,
		in.ClientID, in.ClientName, in.ClientHost, in.DeviceName, in.Platform, checked.UTC(), jkt); err != nil {
		return fmt.Errorf("store: create device: %w", err)
	}
	return nil
}

// NewDeviceToken is a token to store (its hash only).
type NewDeviceToken struct {
	ID        ulid.ULID
	Kind      string
	Hash      [32]byte
	ExpiresAt time.Time
}

// InsertDeviceTokens stores tokens for one of the caller's app sessions. The
// database refuses a session that is not the caller's or not of kind 'app'.
func (tx *UserTx) InsertDeviceTokens(ctx context.Context, sessionID ulid.ULID, tokens ...NewDeviceToken) error {
	for _, n := range tokens {
		id := n.ID
		if id == (ulid.ULID{}) {
			id = NewULID()
		}
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.device_tokens (id, user_id, session_id, kind, token_hash, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			id.String(), tx.userID.String(), sessionID.String(), n.Kind, n.Hash[:], n.ExpiresAt.UTC()); err != nil {
			return fmt.Errorf("store: insert device token: %w", err)
		}
	}
	return nil
}

// revokeDeviceTokens revokes every unrevoked token of the given sessions and
// erases any sealed retry pair, in the caller's transaction. It runs for EVERY
// session revocation (a browser session has none, so it matches nothing).
func (tx *UserTx) revokeDeviceTokens(ctx context.Context, sessionIDs []ulid.ULID) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	// SKIP LOCKED: a refresh grant holds its token's row FOR UPDATE across its
	// provider re-check (ADR-061 section 4), and that re-check may REFUSE the user
	// and revoke the device through here, in another transaction. Waiting for the
	// row would deadlock the two (the grant waits for the re-check, the re-check for
	// the row). The device session row is the authority: a revoked session refuses
	// its tokens (app.device_access_for_token, app.device_refresh_lock and
	// app.device_refresh_stamp all require it live), so a token row skipped here is
	// dead already.
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.device_tokens SET revoked_at = now(), retry_ct = NULL
		 WHERE id IN (SELECT id FROM app.device_tokens
		               WHERE user_id = $1 AND session_id = ANY($2) AND (revoked_at IS NULL OR retry_ct IS NOT NULL)
		                 FOR UPDATE SKIP LOCKED)`,
		tx.userID.String(), ulidStrings(sessionIDs)); err != nil {
		return fmt.Errorf("store: revoke device tokens: %w", err)
	}
	return nil
}

// ---- refresh ---------------------------------------------------------------

// Statuses of a presented refresh token (app.device_refresh_lock).
const (
	DeviceRefreshLive    = "live"
	DeviceRefreshRetry   = "retry"
	DeviceRefreshReuse   = "reuse"
	DeviceRefreshExpired = "expired"
	DeviceRefreshRevoked = "revoked"
	DeviceRefreshUser    = "user"
)

// DeviceRefreshState is a presented refresh token as the lock saw it.
type DeviceRefreshState struct {
	TokenID       ulid.ULID
	UserID        ulid.ULID
	SessionID     ulid.ULID
	ExpiresAt     time.Time
	UsedAt        *time.Time
	UsedAddr      string
	LastCheckedAt time.Time
	// RetryCT is the sealed pair, set only for Status == DeviceRefreshRetry.
	RetryCT []byte
	Status  string
}

// presentedDevice names the owner of a presented device token of either kind.
func (s *Store) presentedDevice(ctx context.Context, hash [32]byte) (user, session ulid.ULID, kind string, found bool, err error) {
	err = s.SystemTx(ctx, func(tx *SystemTx) error {
		var u, sid string
		if qerr := tx.tx.QueryRow(ctx, `SELECT user_id, session_id, kind FROM app.device_presented_user($1)`, hash[:]).
			Scan(&u, &sid, &kind); qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: look up device token: %w", qerr)
		}
		var perr error
		if user, perr = ulid.Parse(u); perr != nil {
			return perr
		}
		if session, perr = ulid.Parse(sid); perr != nil {
			return perr
		}
		found = true
		return nil
	})
	return user, session, kind, found, err
}

// RedeemDeviceRefresh runs one refresh grant's transaction (ADR-061 section 4).
// The refresh token's row is locked FOR UPDATE and classified WITHOUT being
// stamped, and fn then runs in the same transaction: it checks the provider,
// issues the new pair (InsertDeviceTokens), and stamps the token
// (StampDeviceRefresh), so a fault anywhere commits nothing and the token stays
// redeemable. fn is called for every status (it decides what each means: a
// retry returns the sealed pair, a reuse revokes the device and commits that).
// Any error fn returns rolls everything back and is returned as it is.
// found is false for an unknown or revoked token (no row is visible).
func (s *Store) RedeemDeviceRefresh(ctx context.Context, hash [32]byte, attempt string,
	fn func(tx *UserTx, st DeviceRefreshState) error) (st DeviceRefreshState, found bool, err error) {
	user, _, kind, ok, err := s.presentedDevice(ctx, hash)
	if err != nil || !ok || kind != DeviceTokenRefresh {
		return DeviceRefreshState{}, false, err
	}
	var attemptArg *string
	if attempt != "" {
		attemptArg = &attempt
	}
	err = s.UserTx(ctx, user, func(tx *UserTx) error {
		st, found = DeviceRefreshState{}, false
		var tid, uid, sid string
		qerr := tx.tx.QueryRow(ctx, `
			SELECT token_id, user_id, session_id, expires_at, used_at, COALESCE(used_addr, ''), retry_ct,
			       last_checked_at, status
			  FROM app.device_refresh_lock($1, $2)`, hash[:], attemptArg).
			Scan(&tid, &uid, &sid, &st.ExpiresAt, &st.UsedAt, &st.UsedAddr, &st.RetryCT, &st.LastCheckedAt, &st.Status)
		if qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: lock device refresh token: %w", qerr)
		}
		var perr error
		if st.TokenID, perr = ulid.Parse(tid); perr != nil {
			return perr
		}
		if st.UserID, perr = ulid.Parse(uid); perr != nil {
			return perr
		}
		if st.SessionID, perr = ulid.Parse(sid); perr != nil {
			return perr
		}
		found = true
		return fn(tx, st)
	})
	if err != nil {
		return st, found, err
	}
	return st, found, nil
}

// StampDeviceRefresh marks the locked refresh token used by this attempt, with
// the sealed pair for an idempotent retry and the id of the refresh token that
// replaced it (app.device_refresh_stamp). It reports false, writing nothing,
// when the token is no longer stampable.
func (tx *UserTx) StampDeviceRefresh(ctx context.Context, tokenID ulid.ULID, attempt, addr string, retryCT []byte, successor ulid.ULID) (bool, error) {
	var ok bool
	if err := tx.tx.QueryRow(ctx, `SELECT app.device_refresh_stamp($1, $2, $3, $4, $5)`,
		tokenID.String(), attempt, addr, retryCT, successor.String()).Scan(&ok); err != nil {
		return false, fmt.Errorf("store: stamp device refresh token: %w", err)
	}
	return ok, nil
}

// ---- code redemption -------------------------------------------------------

// DeviceCodeRedemption is the result of RedeemDeviceCode.
type DeviceCodeRedemption struct {
	// Found is false for an unknown code (or one of class 'agent').
	Found     bool
	Status    string
	CodeID    ulid.ULID
	UserID    ulid.ULID
	RequestID ulid.ULID
	// SessionID is the device the first redemption created (a replay revokes it).
	SessionID ulid.ULID
	Resource  string
}

// RedeemDeviceCode redeems an authorization code of class 'app', verify before
// burn (ADR-061 section 4): the code is locked, the client, redirect URI and
// challenge compared, and the code is stamped used only when all of them match,
// then fn runs in the same transaction (it creates the device and its first
// pair). A mismatch leaves the code live. fn may return ErrOAuthRedeemRefused
// to undo the stamp, or any other error for a fault (also undone).
func (s *Store) RedeemDeviceCode(ctx context.Context, hash [32]byte, clientID, redirectURI, challenge string,
	fn func(tx *UserTx, c DeviceCodeRedemption) error) (DeviceCodeRedemption, error) {
	user, found, err := s.presentedUser(ctx, "code", hash)
	if err != nil || !found {
		return DeviceCodeRedemption{}, err
	}
	var out DeviceCodeRedemption
	err = s.UserTx(ctx, user, func(tx *UserTx) error {
		out = DeviceCodeRedemption{}
		var id, uid string
		var req, sess *string
		qerr := tx.tx.QueryRow(ctx, `
			SELECT id, user_id, request_id, session_id, resource, status
			  FROM app.device_code_redeem($1, $2, $3, $4)`, hash[:], clientID, redirectURI, challenge).
			Scan(&id, &uid, &req, &sess, &out.Resource, &out.Status)
		if qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: redeem device code: %w", qerr)
		}
		var perr error
		if out.CodeID, perr = ulid.Parse(id); perr != nil {
			return perr
		}
		if out.UserID, perr = ulid.Parse(uid); perr != nil {
			return perr
		}
		if req != nil {
			if out.RequestID, perr = ulid.Parse(*req); perr != nil {
				return perr
			}
		}
		if sess != nil {
			if out.SessionID, perr = ulid.Parse(*sess); perr != nil {
				return perr
			}
		}
		out.Found = true
		if out.Status != OAuthCodeRedeemed {
			return nil
		}
		return fn(tx, out)
	})
	if errors.Is(err, ErrOAuthRedeemRefused) {
		out.Status = OAuthRedeemRefused
		return out, nil
	}
	if err != nil {
		return DeviceCodeRedemption{}, err
	}
	return out, nil
}

// AttachDeviceToCode records the device a redeemed code created, so a replay of
// the code can end it (app.device_code_attach).
func (tx *UserTx) AttachDeviceToCode(ctx context.Context, codeID, sessionID ulid.ULID) error {
	var ok bool
	if err := tx.tx.QueryRow(ctx, `SELECT app.device_code_attach($1, $2)`, codeID.String(), sessionID.String()).Scan(&ok); err != nil {
		return fmt.Errorf("store: attach device to code: %w", err)
	}
	if !ok {
		return errors.New("store: attach device to code: the code is not a used code of this user")
	}
	return nil
}

// ---- requests --------------------------------------------------------------

// GetOAuthRequestByID reads the caller's own request by id (not by the browser's
// secret), expired or not: the redemption reads it for the device's name and the
// provider tokens it holds.
func (tx *UserTx) GetOAuthRequestByID(ctx context.Context, id ulid.ULID) (OAuthRequest, bool, error) {
	r, err := scanOAuthRequest(tx.tx.QueryRow(ctx, `SELECT `+oauthRequestColumns+`
		  FROM app.oauth_requests WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String()))
	if err != nil {
		if isNoRows(err) {
			return OAuthRequest{}, false, nil
		}
		return OAuthRequest{}, false, fmt.Errorf("store: get OAuth request by id: %w", err)
	}
	return r, true, nil
}

// DeviceRequestProviderTokens reads the sealed provider tokens a request holds and
// when its provider round trip completed (nil: it has not). Ciphertext only.
func (tx *UserTx) DeviceRequestProviderTokens(ctx context.Context, id ulid.ULID) (refreshCT, idTokenCT []byte, checkedAt *time.Time, err error) {
	err = tx.tx.QueryRow(ctx, `
		SELECT provider_refresh_ct, provider_id_token_ct, provider_checked_at
		  FROM app.oauth_requests WHERE user_id = $1 AND id = $2 AND client_class = 'app'`,
		tx.userID.String(), id.String()).Scan(&refreshCT, &idTokenCT, &checkedAt)
	if err != nil {
		if isNoRows(err) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, fmt.Errorf("store: read device request tokens: %w", err)
	}
	return refreshCT, idTokenCT, checkedAt, nil
}

// DeviceClientID is the client_id of one of the caller's app sessions ("" when it
// is not one of theirs): a refresh must come from the client that was signed in.
func (tx *UserTx) DeviceClientID(ctx context.Context, sessionID ulid.ULID) (string, error) {
	var id *string
	err := tx.tx.QueryRow(ctx, `SELECT client_id FROM app.sessions WHERE id = $1 AND user_id = $2 AND kind = 'app'`,
		sessionID.String(), tx.userID.String()).Scan(&id)
	if err != nil {
		if isNoRows(err) {
			return "", nil
		}
		return "", fmt.Errorf("store: read device client: %w", err)
	}
	if id == nil {
		return "", nil
	}
	return *id, nil
}

// ErrDeviceNotFound is DeviceDPoPJKT's answer for a session that is not one of
// the caller's app sessions.
var ErrDeviceNotFound = errors.New("store: device not found")

// DeviceDPoPJKT is the thumbprint of the key one of the caller's app sessions is
// bound to (ADR-062), "" when it is unbound. A session that is not one of theirs
// is ErrDeviceNotFound, never "": an absent row must not read as "unbound", which
// would waive the proof.
func (tx *UserTx) DeviceDPoPJKT(ctx context.Context, sessionID ulid.ULID) (string, error) {
	var jkt *string
	err := tx.tx.QueryRow(ctx, `SELECT dpop_jkt FROM app.sessions WHERE id = $1 AND user_id = $2 AND kind = 'app'`,
		sessionID.String(), tx.userID.String()).Scan(&jkt)
	if err != nil {
		if isNoRows(err) {
			return "", ErrDeviceNotFound
		}
		return "", fmt.Errorf("store: read device key: %w", err)
	}
	if jkt == nil {
		return "", nil
	}
	return *jkt, nil
}

// RecordDPoPProof remembers a proof's jti for its key until expires, in the
// caller's transaction, and reports whether it was new (ADR-062 section 4). The
// primary key makes the check atomic: two requests carrying one proof cannot both
// be new, the second waits for the first to commit and then conflicts.
func (tx *UserTx) RecordDPoPProof(ctx context.Context, jkt, jti string, expires time.Time) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `
		INSERT INTO app.dpop_proofs (user_id, jkt, jti, expires_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, jkt, jti) DO NOTHING`, tx.userID.String(), jkt, jti, expires.UTC())
	if err != nil {
		return false, fmt.Errorf("store: record DPoP proof: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// RecordDPoPProof is the same in a transaction of its own, for the bearer gate:
// the user is known from the device, and the jti is committed whatever happens to
// the request after it.
func (s *Store) RecordDPoPProof(ctx context.Context, userID ulid.ULID, jkt, jti string, expires time.Time) (bool, error) {
	var fresh bool
	err := s.UserTx(ctx, userID, func(tx *UserTx) error {
		var err error
		fresh, err = tx.RecordDPoPProof(ctx, jkt, jti, expires)
		return err
	})
	return fresh, err
}

// SetDeviceRequestProvider records the completed device round trip on the
// caller's own undecided request: the device's sealed provider tokens (sealed by
// the caller under the request id) and provider_checked_at. It reports false
// when the request is not the caller's, is already decided or expired, is not of
// class 'app', or already holds a completed round trip.
func (tx *UserTx) SetDeviceRequestProvider(ctx context.Context, id ulid.ULID, refreshCT, idTokenCT []byte) (bool, error) {
	var r, i []byte
	if len(refreshCT) > 0 {
		r = refreshCT
	}
	if len(idTokenCT) > 0 {
		i = idTokenCT
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.oauth_requests
		   SET provider_checked_at = now(), provider_refresh_ct = $3, provider_id_token_ct = $4
		 WHERE user_id = $1 AND id = $2 AND client_class = 'app' AND decided_at IS NULL
		   AND expires_at > now() AND provider_checked_at IS NULL`,
		tx.userID.String(), id.String(), r, i)
	if err != nil {
		return false, fmt.Errorf("store: record device round trip: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// ClearDeviceRequestProvider erases the provider tokens a request holds (they
// have moved to the device, or the user denied the request).
func (tx *UserTx) ClearDeviceRequestProvider(ctx context.Context, id ulid.ULID) (sealedRefresh []byte, err error) {
	err = tx.tx.QueryRow(ctx, `SELECT provider_refresh_ct FROM app.oauth_requests
		 WHERE user_id = $1 AND id = $2 FOR UPDATE`, tx.userID.String(), id.String()).Scan(&sealedRefresh)
	if err != nil {
		if isNoRows(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("store: read device request tokens: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE app.oauth_requests SET provider_refresh_ct = NULL, provider_id_token_ct = NULL
		 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String()); err != nil {
		return nil, fmt.Errorf("store: clear device request tokens: %w", err)
	}
	return sealedRefresh, nil
}

// DeviceRequestOrphan is an app request nobody redeemed that still holds a
// sealed provider refresh token.
type DeviceRequestOrphan struct {
	RequestID ulid.ULID
	UserID    ulid.ULID
	RefreshCT []byte
}

// ListDeviceRequestOrphans returns up to limit expired, unredeemed app requests
// that still hold a provider refresh token (app.device_request_orphans).
func (s *Store) ListDeviceRequestOrphans(ctx context.Context, now time.Time, limit int) ([]DeviceRequestOrphan, error) {
	var out []DeviceRequestOrphan
	err := s.SystemTx(ctx, func(tx *SystemTx) error {
		rows, err := tx.tx.Query(ctx, `SELECT request_id, user_id, refresh_ct FROM app.device_request_orphans($1, $2)`,
			now.UTC(), limit)
		if err != nil {
			return fmt.Errorf("store: list device request orphans: %w", err)
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var o DeviceRequestOrphan
			var rid, uid string
			if err := rows.Scan(&rid, &uid, &o.RefreshCT); err != nil {
				return fmt.Errorf("store: scan device request orphan: %w", err)
			}
			if o.RequestID, err = ulid.Parse(rid); err != nil {
				return err
			}
			if o.UserID, err = ulid.Parse(uid); err != nil {
				return err
			}
			out = append(out, o)
		}
		return rows.Err()
	})
	return out, err
}

// ClearDeviceRequestOrphan erases an orphan's sealed provider tokens, after the
// caller revoked the refresh token at the provider (app.device_request_clear).
func (s *Store) ClearDeviceRequestOrphan(ctx context.Context, id ulid.ULID) error {
	return s.SystemTx(ctx, func(tx *SystemTx) error {
		if _, err := tx.tx.Exec(ctx, `SELECT app.device_request_clear($1)`, id.String()); err != nil {
			return fmt.Errorf("store: clear device request orphan: %w", err)
		}
		return nil
	})
}

// ---- revoke and audit ------------------------------------------------------

// RevokedDevice is what ending a device did.
type RevokedDevice struct {
	// Found is false when the token names no live device.
	Found     bool
	UserID    ulid.ULID
	SessionID ulid.ULID
	// Kind is the presented token's kind.
	Kind string
	// Revoked reports that a live device was ended now (false: already over).
	Revoked bool
	// RefreshCT is the device's sealed provider refresh token, for revocation at
	// the provider after commit.
	RefreshCT []byte
	// PushDeleted is how many push registrations went with it.
	PushDeleted int64
}

// RevokeDeviceByToken handles /oauth/revoke for a presented mrd_ or mrdr_ token
// (RFC 7009): a refresh token signs its device out (the row, every token, the push
// registrations); an access token revokes only itself. Found is false for an
// unknown token.
func (s *Store) RevokeDeviceByToken(ctx context.Context, hash [32]byte, reason string) (RevokedDevice, error) {
	user, sid, kind, found, err := s.presentedDevice(ctx, hash)
	if err != nil || !found {
		return RevokedDevice{}, err
	}
	out := RevokedDevice{Found: true, UserID: user, SessionID: sid, Kind: kind}
	err = s.UserTx(ctx, user, func(tx *UserTx) error {
		if kind == DeviceTokenAccess {
			// RFC 7009: revoking an access token revokes that token. The device is
			// signed out by revoking its REFRESH token (the app's own "Sign out").
			_, err := tx.tx.Exec(ctx, `UPDATE app.device_tokens SET revoked_at = now()
				WHERE user_id = $1 AND token_hash = $2 AND kind = 'access' AND revoked_at IS NULL`,
				tx.userID.String(), hash[:])
			if err != nil {
				return fmt.Errorf("store: revoke device access token: %w", err)
			}
			return nil
		}
		r, err := tx.RevokeDevice(ctx, sid, reason)
		if err != nil {
			return err
		}
		out.Revoked, out.RefreshCT, out.PushDeleted = r.Revoked, r.RefreshCT, r.PushDeleted
		return nil
	})
	return out, err
}

// RevokeDevice ends one of the caller's app sessions: the row, its tokens and
// its push registrations, in one transaction. It returns the sealed provider
// refresh token so the caller can revoke it at the provider after commit.
func (tx *UserTx) RevokeDevice(ctx context.Context, sessionID ulid.ULID, reason string) (RevokedDevice, error) {
	out := RevokedDevice{UserID: tx.userID, SessionID: sessionID}
	var ct []byte
	err := tx.tx.QueryRow(ctx, `SELECT refresh_ct FROM app.sessions WHERE id = $1 AND user_id = $2 AND kind = 'app'`,
		sessionID.String(), tx.userID.String()).Scan(&ct)
	if err != nil {
		if isNoRows(err) {
			return out, nil
		}
		return out, fmt.Errorf("store: read device: %w", err)
	}
	out.Found = true
	revoked, err := tx.revokeSessionRow(ctx, sessionID, reason)
	if err != nil {
		return out, err
	}
	out.Revoked = revoked
	if revoked {
		out.RefreshCT = ct
	}
	return out, nil
}

// Device audit actions (app.audit_log, object_type "Device").
const (
	DeviceAuditObjectType = "Device"
	DeviceAuditSignIn     = "device.sign_in"
	DeviceAuditReuse      = "device.refresh_reuse"
	DeviceAuditReplay     = "device.code_replay"
	DeviceAuditRefused    = "device.provider_refused"
	DeviceAuditSignOut    = "device.sign_out"
	// DeviceAuditDPoPMismatch: a refresh token was presented with a proof from a
	// key other than the device's (ADR-062 section 5).
	DeviceAuditDPoPMismatch = "device.dpop_mismatch"
)

// DeviceAlertJobKind is the job that tells the user about a device event
// (ADR-061 section 5): a push to their devices and an email to their own
// address. api.DeviceAlertHandler runs it.
const DeviceAlertJobKind = "device_alert"

// deviceAlertActions are the device events the user is told about: a new
// device, and the three that sign a device out because something is wrong.
// A sign-out the user made, and an approval (the sign-in follows it), are not.
var deviceAlertActions = map[string]bool{
	DeviceAuditSignIn: true, DeviceAuditReuse: true, DeviceAuditReplay: true, DeviceAuditRefused: true,
	DeviceAuditDPoPMismatch: true,
}

// DeviceAlertAction reports whether a device audit action owes the user an alert.
func DeviceAlertAction(action string) bool { return deviceAlertActions[action] }

// AuditDevice records a device event in app.audit_log (actor 'system'). The
// Activity list reads these rows (ActivityKindAppDevice). For the events the
// user is told about (DeviceAlertAction), the alert is queued as a job IN THE
// SAME TRANSACTION (a transactional outbox, as oauthmail's reconnect notice):
// the alert commits exactly when the event does, and a crash loses neither or
// both.
func (tx *UserTx) AuditDevice(ctx context.Context, action string, sessionID ulid.ULID, detail map[string]any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("store: audit device: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.audit_log (user_id, actor, action, object_type, object_id, detail)
		VALUES ($1, 'system', $2, $3, $4, $5)`,
		tx.userID.String(), action, DeviceAuditObjectType, sessionID.String(), b); err != nil {
		return fmt.Errorf("store: audit device: %w", err)
	}
	if !DeviceAlertAction(action) {
		return nil
	}
	alertID := NewULID()
	payload, err := json.Marshal(map[string]string{
		"session_id": sessionID.String(), "action": action, "alert_id": alertID.String()})
	if err != nil {
		return fmt.Errorf("store: device alert payload: %w", err)
	}
	key := DeviceAlertJobKind + ":" + alertID.String()
	if _, err := tx.EnqueueJob(ctx, DeviceAlertJobKind, time.Now(), payload, key); err != nil {
		return fmt.Errorf("store: queue device alert: %w", err)
	}
	return nil
}

// DeviceNames is what a device alert names (ADR-061 section 5): the app and the
// device, as cleaned when stored. found is false when the session row is gone.
type DeviceNames struct {
	ClientName string
	DeviceName string
	Platform   string
}

// LegacyUnnamedDevice is what a device whose app gave no name was stored as
// before 2.2.0. Nothing is stored now (an empty name), so the reader's own
// language can say it; older rows still hold these words.
const LegacyUnnamedDevice = "Unnamed device"

// GivenDeviceName is the name an app gave its device, or "" when it gave none,
// whichever way that was stored.
func GivenDeviceName(stored string) string {
	if stored == LegacyUnnamedDevice {
		return ""
	}
	return stored
}

// DeviceNamesFor reads an app device's names, revoked or not. DeviceName is empty
// when the app gave none.
func (tx *UserTx) DeviceNamesFor(ctx context.Context, sessionID ulid.ULID) (DeviceNames, bool, error) {
	var n DeviceNames
	err := tx.tx.QueryRow(ctx, `
		SELECT client_name, device_name, platform FROM app.sessions
		 WHERE user_id = $1 AND id = $2 AND kind = 'app'`,
		tx.userID.String(), sessionID.String()).Scan(&n.ClientName, &n.DeviceName, &n.Platform)
	if err != nil {
		if isNoRows(err) {
			return DeviceNames{}, false, nil
		}
		return DeviceNames{}, false, fmt.Errorf("store: device names: %w", err)
	}
	n.DeviceName = GivenDeviceName(n.DeviceName)
	return n, true, nil
}
