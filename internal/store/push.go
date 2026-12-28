// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"
)

// Web Push device registrations (spec §12, mailroom#42). A push_subscriptions row
// is a browser's push endpoint plus the keys needed to encrypt to it. Like
// account_sync_status, it is OPERATIONAL data read on demand (WebPushSubscription/
// get and the sync-loop notifier), NOT a JMAP-synced object: a write here appends
// NO change_log row and it is not a store ObjectType (CLAUDE.md, ADR-016).
//
// Every method runs inside a UserTx, so RLS (app.push_subscriptions FORCE ROW
// LEVEL SECURITY on app.current_user_id()) scopes every read and write to the
// caller's own rows — no identity, no rows (fail closed). The sync-loop notifier
// reaches these through a per-user UserTx opened from the sync fan-out's userID,
// never a bypass (ADR-016).

// PushSubscription is one stored device registration. The encryption keys
// (KeysP256dh, KeysAuth) are WRITE-ONLY at the JMAP surface — they are read only
// by the server-side sender and never returned to a client.
type PushSubscription struct {
	ID         ulid.ULID
	Endpoint   string
	KeysP256dh string
	KeysAuth   string
	DeviceName string
	// NotifyMode is this device's push mode (#59): one of the PushMode*
	// constants. It replaces important_only, which nothing ever read (#626
	// §E) and which this package no longer reads or writes either.
	NotifyMode string
	// ShowMessage is whether this device's notifications name the sender and the
	// subject of each message (#365, ADR-073). Off unless someone turned it on.
	ShowMessage bool
	// Collects is whether the phone fetches its notifications (KeepPush, WaitingPush)
	// because nothing can send to it. Endpoint is then no address, and there are no keys.
	Collects  bool
	CreatedAt time.Time
	ExpiredAt *time.Time
	// SessionID is the browser session or app device that registered it. Nil when
	// nothing did (dev-auth).
	SessionID *ulid.ULID
}

// The per-device push modes (app.push_subscriptions.notify_mode, #59). What
// each one lets through is internal/notify's decision; the store only stores
// the word and counts the mail (PushCounts).
const (
	PushModeAll            = "all"
	PushModeAboveLine      = "above_line"
	PushModeVIP            = "vip"
	PushModeAboveLineOrVIP = "above_line_or_vip"
)

// ValidPushMode reports whether m is one of the four modes the schema accepts.
func ValidPushMode(m string) bool {
	switch m {
	case PushModeAll, PushModeAboveLine, PushModeVIP, PushModeAboveLineOrVIP:
		return true
	}
	return false
}

// ErrPushModeInvalid is returned for a mode outside the closed set, before any
// statement runs.
var ErrPushModeInvalid = errors.New("store: unknown push mode")

// PushSubscriptionInput is the create/upsert payload.
type PushSubscriptionInput struct {
	Endpoint   string
	KeysP256dh string
	KeysAuth   string
	DeviceName string
	// NotifyMode, when non-nil, sets the device's mode. Nil leaves the mode of
	// a re-subscribed endpoint exactly as the user last chose it, and gives a
	// new one the column default ('all') — the browser re-subscribes the same
	// endpoint on every "turn on", and that must not silently reset a choice.
	NotifyMode *string
	// ShowMessage follows NotifyMode's rule: nil keeps a re-subscribed device's
	// choice, and gives a new one the column default (off).
	ShowMessage *bool
	// Collects registers a phone that fetches: SetDevicePush gives it its endpoint.
	Collects bool
	// SessionID is the browser session registering the subscription (ADR-048
	// section 6), so signing that device out can delete it. Nil for dev-auth and
	// for anything with no session. A re-registration OVERWRITES it, including
	// with nil: the subscription belongs to whoever registered it last.
	SessionID *ulid.ULID
}

// CreatePushSubscription upserts a device registration keyed on (user_id,
// endpoint): re-subscribing the same endpoint UPDATES the stored keys and name
// (and clears any prior expired_at) rather than creating a duplicate row, and
// returns the SAME id. This matches the browser's behavior of re-subscribing
// the same endpoint after a key rotation. The push mode is updated only when
// the input names one (PushSubscriptionInput.NotifyMode).
func (tx *UserTx) CreatePushSubscription(ctx context.Context, in PushSubscriptionInput) (PushSubscription, error) {
	if in.NotifyMode != nil && !ValidPushMode(*in.NotifyMode) {
		return PushSubscription{}, ErrPushModeInvalid
	}
	if in.SessionID != nil {
		if _, err := tx.lockLiveSession(ctx, *in.SessionID); err != nil {
			return PushSubscription{}, err
		}
	}
	id := NewULID()
	var (
		returnedID string
		createdAt  time.Time
		mode       string
		show       bool
		sessionID  *string
	)
	if in.SessionID != nil {
		sid := in.SessionID.String()
		sessionID = &sid
	}
	err := tx.tx.QueryRow(ctx, `
		INSERT INTO app.push_subscriptions
			(id, user_id, endpoint, keys_p256dh, keys_auth, device_name, notify_mode, session_id, show_message, collects)
		VALUES ($1, $2, $3, $4, $5, $6, COALESCE($7, 'all'), $8, COALESCE($9, false), $10)
		ON CONFLICT (user_id, endpoint) DO UPDATE SET
			keys_p256dh = EXCLUDED.keys_p256dh,
			keys_auth   = EXCLUDED.keys_auth,
			device_name = EXCLUDED.device_name,
			notify_mode = COALESCE($7, app.push_subscriptions.notify_mode),
			session_id  = EXCLUDED.session_id,
			show_message = COALESCE($9, app.push_subscriptions.show_message),
			expired_at  = NULL
		RETURNING id, created_at, notify_mode, show_message`,
		id.String(), tx.userID.String(), in.Endpoint, in.KeysP256dh, in.KeysAuth,
		in.DeviceName, in.NotifyMode, sessionID, in.ShowMessage, in.Collects).Scan(&returnedID, &createdAt, &mode, &show)
	if err != nil {
		return PushSubscription{}, fmt.Errorf("store: create push subscription: %w", err)
	}
	rid, err := ulid.Parse(returnedID)
	if err != nil {
		return PushSubscription{}, fmt.Errorf("store: create push subscription id %q: %w", returnedID, err)
	}
	return PushSubscription{
		ID:          rid,
		Endpoint:    in.Endpoint,
		KeysP256dh:  in.KeysP256dh,
		KeysAuth:    in.KeysAuth,
		DeviceName:  in.DeviceName,
		NotifyMode:  mode,
		ShowMessage: show,
		Collects:    in.Collects,
		CreatedAt:   createdAt,
		SessionID:   in.SessionID,
	}, nil
}

// ErrSessionEnded is returned when the session registering for notifications is no
// longer signed in.
var ErrSessionEnded = errors.New("store: this session is no longer signed in")

// lockLiveSession takes a share lock on one of the caller's live sessions and returns
// its row. A sign-out updates that row, so the two run one after the other: either the
// sign-out sees the new registration and deletes it, or the registration sees the
// sign-out and is refused. Without the lock a registration that began before the
// sign-out could be stored after it, and a signed-out phone would go on being told
// about mail.
func (tx *UserTx) lockLiveSession(ctx context.Context, id ulid.ULID) (SessionRow, error) {
	r := SessionRow{ID: id}
	err := tx.tx.QueryRow(ctx, `
		SELECT kind, COALESCE(device_name, '') FROM app.sessions
		 WHERE user_id = $1 AND id = $2 AND revoked_at IS NULL
		   FOR SHARE`, tx.userID.String(), id.String()).Scan(&r.Kind, &r.DeviceName)
	if isNoRows(err) {
		return SessionRow{}, ErrSessionEnded
	}
	if err != nil {
		return SessionRow{}, fmt.Errorf("store: lock session: %w", err)
	}
	return r, nil
}

// ErrNotAppDevice is returned when a session that is not an app's tries to register
// a phone.
var ErrNotAppDevice = errors.New("store: this session is not an app device")

// SetDevicePush registers the phone an app device runs on, replacing whatever that
// device registered before (#293, ADR-075). A phone's endpoint changes now and then, and
// that must not undo a choice: an absent NotifyMode or ShowMessage keeps what this
// device had. in.SessionID is the device; the name is the device's own.
func (tx *UserTx) SetDevicePush(ctx context.Context, in PushSubscriptionInput) (PushSubscription, error) {
	if in.SessionID == nil {
		return PushSubscription{}, ErrNotAppDevice
	}
	dev, err := tx.lockLiveSession(ctx, *in.SessionID)
	if err != nil {
		return PushSubscription{}, err
	}
	if dev.Kind != SessionKindApp {
		return PushSubscription{}, ErrNotAppDevice
	}
	if in.Collects {
		// No address: nothing may ever try to send there.
		in.Endpoint, in.KeysP256dh, in.KeysAuth = "collect:"+in.SessionID.String(), "", ""
	}
	old, err := tx.DevicePush(ctx, *in.SessionID)
	if err != nil {
		return PushSubscription{}, err
	}
	if old != nil {
		if in.NotifyMode == nil {
			in.NotifyMode = &old.NotifyMode
		}
		if in.ShowMessage == nil {
			in.ShowMessage = &old.ShowMessage
		}
		if old.Endpoint != in.Endpoint {
			if _, err := tx.deleteSessionPush(ctx, []ulid.ULID{*in.SessionID}); err != nil {
				return PushSubscription{}, err
			}
		}
	}
	in.DeviceName = GivenDeviceName(dev.DeviceName)
	return tx.CreatePushSubscription(ctx, in)
}

// DevicePush is what one session registered, or nil. An app device has at most one.
func (tx *UserTx) DevicePush(ctx context.Context, session ulid.ULID) (*PushSubscription, error) {
	all, err := tx.ListPushSubscriptions(ctx)
	if err != nil {
		return nil, err
	}
	return PushOfSession(all, session), nil
}

// PushOfSession picks the newest registration of a session from a list, or nil.
func PushOfSession(all []PushSubscription, session ulid.ULID) *PushSubscription {
	var found *PushSubscription
	for i := range all {
		if s := all[i].SessionID; s != nil && *s == session {
			found = &all[i] // the list is oldest first
		}
	}
	return found
}

// ClearDevicePush removes what a device registered. found is false when it had nothing.
func (tx *UserTx) ClearDevicePush(ctx context.Context, session ulid.ULID) (found bool, err error) {
	n, err := tx.deleteSessionPush(ctx, []ulid.ULID{session})
	return n > 0, err
}

// SetPushSubscriptionMode changes one device's push mode (#59). found is false
// when the id does not exist for the caller (another user's id included, by
// RLS). Not a change_log object (see the file header), so no change row.
func (tx *UserTx) SetPushSubscriptionMode(ctx context.Context, id ulid.ULID, mode string) (found bool, err error) {
	if !ValidPushMode(mode) {
		return false, ErrPushModeInvalid
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.push_subscriptions SET notify_mode = $3
		 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id.String(), mode)
	if err != nil {
		return false, fmt.Errorf("store: set push subscription mode: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// SetPushSubscriptionShowMessage changes whether one device's notifications name
// the sender and the subject (#365). found is false when the id does not exist for
// the caller, as for SetPushSubscriptionMode.
func (tx *UserTx) SetPushSubscriptionShowMessage(ctx context.Context, id ulid.ULID, show bool) (found bool, err error) {
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.push_subscriptions SET show_message = $3
		 WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id.String(), show)
	if err != nil {
		return false, fmt.Errorf("store: set push subscription show message: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ListActivePushSubscriptions returns the caller's subscriptions that have not
// been marked expired (expired_at IS NULL) — the set the sync-loop notifier
// actually sends to. Keys are included: the sender needs them.
//
// One registered from a session counts only while that session could still call:
// not signed out, and for an app, not lapsed (no live refresh token). A phone the
// server would refuse must not be told who writes to its former user.
func (tx *UserTx) ListActivePushSubscriptions(ctx context.Context) ([]PushSubscription, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, endpoint, keys_p256dh, keys_auth, device_name, notify_mode, show_message, collects, created_at, expired_at, session_id
		  FROM app.push_subscriptions p
		 WHERE user_id = $1 AND expired_at IS NULL
		   AND (session_id IS NULL OR EXISTS (
		          SELECT 1 FROM app.sessions s
		           WHERE s.user_id = p.user_id AND s.id = p.session_id AND s.revoked_at IS NULL
		             AND (s.kind <> 'app' OR EXISTS (
		                    SELECT 1 FROM app.device_tokens t
		                     WHERE t.user_id = s.user_id AND t.session_id = s.id AND t.kind = 'refresh'
		                       AND t.revoked_at IS NULL AND t.expires_at > now()))))
		 ORDER BY created_at, id`,
		tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list active push subscriptions: %w", err)
	}
	defer rows.Close()
	return scanPushSubscriptions(rows)
}

// ListPushSubscriptions returns ALL of the caller's subscriptions (active and
// expired), ordered stably — the WebPushSubscription/get "ids:null" surface.
func (tx *UserTx) ListPushSubscriptions(ctx context.Context) ([]PushSubscription, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, endpoint, keys_p256dh, keys_auth, device_name, notify_mode, show_message, collects, created_at, expired_at, session_id
		  FROM app.push_subscriptions
		 WHERE user_id = $1
		 ORDER BY created_at, id`,
		tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list push subscriptions: %w", err)
	}
	defer rows.Close()
	return scanPushSubscriptions(rows)
}

// GetPushSubscriptions returns the caller's subscriptions for the requested ids
// (RLS-scoped: another user's id is absent). Order is unspecified; the
// caller re-associates by id.
func (tx *UserTx) GetPushSubscriptions(ctx context.Context, ids []ulid.ULID) ([]PushSubscription, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, endpoint, keys_p256dh, keys_auth, device_name, notify_mode, show_message, collects, created_at, expired_at, session_id
		  FROM app.push_subscriptions
		 WHERE user_id = $1 AND id = ANY($2)`,
		tx.userID.String(), ulidStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("store: get push subscriptions: %w", err)
	}
	defer rows.Close()
	return scanPushSubscriptions(rows)
}

// DeletePushSubscription removes a subscription. found is false when the id does
// not exist for the caller (indistinguishable from another user's, by RLS).
func (tx *UserTx) DeletePushSubscription(ctx context.Context, id ulid.ULID) (found bool, err error) {
	var deleted string
	err = tx.tx.QueryRow(ctx,
		`DELETE FROM app.push_subscriptions WHERE user_id = $1 AND id = $2 RETURNING id`,
		tx.userID.String(), id.String()).Scan(&deleted)
	if err != nil {
		if isNoRows(err) {
			return false, nil
		}
		return false, fmt.Errorf("store: delete push subscription: %w", err)
	}
	return true, nil
}

// MarkPushSubscriptionExpired stamps expired_at on a subscription the push
// service reported as gone (HTTP 404/410). It is idempotent (a no-op if already
// expired) and RLS-scoped, so the sync-loop notifier can retire a dead endpoint
// in the same per-user transaction it discovered the death in (ADR-016).
func (tx *UserTx) MarkPushSubscriptionExpired(ctx context.Context, id ulid.ULID) error {
	_, err := tx.tx.Exec(ctx, `
		UPDATE app.push_subscriptions
		   SET expired_at = now()
		 WHERE user_id = $1 AND id = $2 AND expired_at IS NULL`,
		tx.userID.String(), id.String())
	if err != nil {
		return fmt.Errorf("store: mark push subscription expired: %w", err)
	}
	return nil
}

func scanPushSubscriptions(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]PushSubscription, error) {
	var out []PushSubscription
	for rows.Next() {
		var (
			ps  PushSubscription
			id  string
			sid *string
		)
		if err := rows.Scan(&id, &ps.Endpoint, &ps.KeysP256dh, &ps.KeysAuth,
			&ps.DeviceName, &ps.NotifyMode, &ps.ShowMessage, &ps.Collects, &ps.CreatedAt, &ps.ExpiredAt, &sid); err != nil {
			return nil, fmt.Errorf("store: scan push subscription: %w", err)
		}
		var err error
		if ps.ID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse push subscription id %q: %w", id, err)
		}
		if sid != nil {
			s, err := ulid.Parse(*sid)
			if err != nil {
				return nil, fmt.Errorf("store: parse push subscription session %q: %w", *sid, err)
			}
			ps.SessionID = &s
		}
		out = append(out, ps)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: scan push subscriptions: %w", err)
	}
	return out, nil
}
