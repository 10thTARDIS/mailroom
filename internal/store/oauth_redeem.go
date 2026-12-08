// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// The token endpoint's redemption (migration 00107, ADR-050 section 11).
//
// A code or refresh token is stamped used INSIDE the user's own transaction, in
// the same transaction as whatever the caller does next (issuing the new token
// pair). Anything that fails after the stamp rolls the stamp back, so the secret
// stays redeemable and the client's retry is a first use and not a replay. The
// user is not known until the secret has been looked up, so the lookup is a
// separate, read-only step (app.oauth_presented_user).

// ErrOAuthRedeemRefused is returned by a redemption callback to refuse the
// grant without a fault: the transaction rolls back (so the stamp is undone) and
// the redemption reports OAuthRedeemRefused.
var ErrOAuthRedeemRefused = errors.New("store: OAuth redemption refused")

// Outcomes of redeeming an authorization code. Everything but OAuthCodeRedeemed
// leaves the code exactly as it was, except OAuthCodeReplay, which describes a
// code that an earlier SUCCESSFUL redemption had already used.
const (
	OAuthCodeRedeemed = "redeemed"
	OAuthCodeReplay   = "replay"
	OAuthCodeExpired  = "expired"
	OAuthCodeUser     = "user"
	OAuthCodeClient   = "client"
	OAuthCodeRedirect = "redirect"
	OAuthCodeVerifier = "verifier"
	// OAuthRedeemRefused: the callback refused (ErrOAuthRedeemRefused).
	OAuthRedeemRefused = "refused"
)

// OAuthCodeRedemption is the result of RedeemOAuthCode.
type OAuthCodeRedemption struct {
	// Found is false for an unknown code.
	Found  bool
	Status string
	// Code carries the ids, resource and scopes (ClientID, RedirectURI and
	// CodeChallenge are the presented values only after a redemption).
	Code OAuthCode
}

func (s *Store) presentedUser(ctx context.Context, kind string, hash [32]byte) (user ulid.ULID, found bool, err error) {
	err = s.SystemTx(ctx, func(tx *SystemTx) error {
		var id *string
		if qerr := tx.tx.QueryRow(ctx, `SELECT app.oauth_presented_user($1, $2)`, kind, hash[:]).Scan(&id); qerr != nil {
			return fmt.Errorf("store: look up OAuth %s: %w", kind, qerr)
		}
		if id == nil {
			return nil
		}
		u, perr := ulid.Parse(*id)
		if perr != nil {
			return fmt.Errorf("store: parse OAuth %s owner: %w", kind, perr)
		}
		user, found = u, true
		return nil
	})
	return user, found, err
}

// RedeemOAuthCode redeems an authorization code. challenge is the S256 of the
// presented verifier. The code is locked, the client, redirect URI and
// challenge are compared, and the code is stamped used ONLY when all of them
// match, then fn runs in the same transaction. A mismatch leaves the code live.
// fn may return ErrOAuthRedeemRefused to undo the stamp, or any other error for
// a fault (also undone).
func (s *Store) RedeemOAuthCode(ctx context.Context, hash [32]byte, clientID, redirectURI, challenge string,
	fn func(tx *UserTx, c OAuthCode) error) (OAuthCodeRedemption, error) {
	user, found, err := s.presentedUser(ctx, "code", hash)
	if err != nil || !found {
		return OAuthCodeRedemption{}, err
	}
	var out OAuthCodeRedemption
	err = s.UserTx(ctx, user, func(tx *UserTx) error {
		out = OAuthCodeRedemption{}
		var id, uid, key string
		var c OAuthCode
		qerr := tx.tx.QueryRow(ctx, `
			SELECT id, user_id, api_key_id, resource, scopes, status
			  FROM app.oauth_code_redeem($1, $2, $3, $4)`, hash[:], clientID, redirectURI, challenge).
			Scan(&id, &uid, &key, &c.Resource, &c.Scopes, &out.Status)
		if qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: redeem OAuth code: %w", qerr)
		}
		var perr error
		if c.ID, perr = ulid.Parse(id); perr != nil {
			return perr
		}
		if c.UserID, perr = ulid.Parse(uid); perr != nil {
			return perr
		}
		if c.APIKeyID, perr = ulid.Parse(key); perr != nil {
			return perr
		}
		c.Scopes = nonNilStrings(c.Scopes)
		c.ClientID, c.RedirectURI, c.CodeChallenge = clientID, redirectURI, challenge
		out.Found, out.Code = true, c
		if out.Status != OAuthCodeRedeemed {
			return nil
		}
		return fn(tx, c)
	})
	if errors.Is(err, ErrOAuthRedeemRefused) {
		out.Status = OAuthRedeemRefused
		return out, nil
	}
	if err != nil {
		return OAuthCodeRedemption{}, err
	}
	return out, nil
}

// OAuthRefreshRedemption is the result of RotateOAuthRefresh.
type OAuthRefreshRedemption struct {
	// Found is false for an unknown token.
	Found bool
	// Stamped: the token was live and was marked used, and the callback ran and
	// committed (unless Refused).
	Stamped bool
	// Refused: the callback returned ErrOAuthRedeemRefused; nothing was stamped.
	Refused bool
	Token   OAuthRefresh
}

// RotateOAuthRefresh redeems a refresh token. The row is locked; a live token
// is stamped used and fn runs in the SAME transaction (it inserts the new pair),
// so a fault anywhere leaves the token unstamped and redeemable. A token that
// was already used reports Token.Reuse; a revoked one Token.Revoked; neither
// runs fn.
func (s *Store) RotateOAuthRefresh(ctx context.Context, hash [32]byte,
	fn func(tx *UserTx, r OAuthRefresh) error) (OAuthRefreshRedemption, error) {
	user, found, err := s.presentedUser(ctx, "refresh", hash)
	if err != nil || !found {
		return OAuthRefreshRedemption{}, err
	}
	var out OAuthRefreshRedemption
	err = s.UserTx(ctx, user, func(tx *UserTx) error {
		out = OAuthRefreshRedemption{}
		var id, uid, key, fam string
		var r OAuthRefresh
		qerr := tx.tx.QueryRow(ctx, `
			SELECT id, user_id, api_key_id, family_id, resource, scopes, expires_at, revoked, reuse, user_ok, stamped
			  FROM app.oauth_refresh_redeem($1)`, hash[:]).
			Scan(&id, &uid, &key, &fam, &r.Resource, &r.Scopes, &r.ExpiresAt, &r.Revoked, &r.Reuse, &r.UserOK, &out.Stamped)
		if qerr != nil {
			if isNoRows(qerr) {
				return nil
			}
			return fmt.Errorf("store: redeem OAuth refresh token: %w", qerr)
		}
		var perr error
		if r.ID, perr = ulid.Parse(id); perr != nil {
			return perr
		}
		if r.UserID, perr = ulid.Parse(uid); perr != nil {
			return perr
		}
		if r.APIKeyID, perr = ulid.Parse(key); perr != nil {
			return perr
		}
		if r.FamilyID, perr = ulid.Parse(fam); perr != nil {
			return perr
		}
		r.Scopes = nonNilStrings(r.Scopes)
		out.Found, out.Token = true, r
		if !out.Stamped {
			return nil
		}
		return fn(tx, r)
	})
	if errors.Is(err, ErrOAuthRedeemRefused) {
		return OAuthRefreshRedemption{Found: true, Refused: true, Token: out.Token}, nil
	}
	if err != nil {
		return OAuthRefreshRedemption{}, err
	}
	return out, nil
}
