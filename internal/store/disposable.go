// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// DISPOSABLE ADDRESSES (#17, ADR-084): the services a person connected, and the addresses
// Mailroom made. The API key is sealed bytes here. Neither is a JMAP-synced object, so a
// write appends no change_log row; an identity made for an address is one, and goes through
// CreateIdentity.

// How many there can be.
const (
	MaxDisposableServices  = 5
	MaxDisposableAddresses = 1000
)

// DisposableService is one connected service.
type DisposableService struct {
	ID        ulid.ULID
	AccountID ulid.ULID
	Kind      string
	URL       string // "" is the hosted one
	Username  string
	Mailbox   string
	KeyCT     []byte
	CreatedAt time.Time
}

// DisposableAddress is one address Mailroom made.
type DisposableAddress struct {
	ID        ulid.ULID
	AccountID ulid.ULID
	ServiceID *ulid.ULID // nil: the person's own domain
	Ref       string
	Address   string
	Note      string
	Enabled   bool
	// IdentityID is the identity made for it, or nil.
	IdentityID *ulid.ULID
	CreatedAt  time.Time
}

func parseNullULID(s *string) (*ulid.ULID, error) {
	if s == nil {
		return nil, nil
	}
	id, err := ulid.Parse(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

const disposableServiceColumns = `id, account_id, kind, url, username, mailbox, key_ct, created_at`

func scanDisposableService(r pgx.CollectableRow) (DisposableService, error) {
	var s DisposableService
	var id, acct string
	err := r.Scan(&id, &acct, &s.Kind, &s.URL, &s.Username, &s.Mailbox, &s.KeyCT, &s.CreatedAt)
	if err != nil {
		return s, err
	}
	if s.ID, err = ulid.Parse(id); err != nil {
		return s, err
	}
	s.AccountID, err = ulid.Parse(acct)
	return s, err
}

// ListDisposableServices returns the caller's services, oldest first.
func (tx *UserTx) ListDisposableServices(ctx context.Context) ([]DisposableService, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+disposableServiceColumns+`
		  FROM app.disposable_services WHERE user_id = $1 ORDER BY created_at, id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list disposable address services: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanDisposableService)
	if err != nil {
		return nil, fmt.Errorf("store: list disposable address services: %w", err)
	}
	return out, nil
}

// LockDisposable keeps everybody else from adding a service or an address until the
// transaction ends: the caller counts first.
func (tx *UserTx) LockDisposable(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"disposable:"+tx.userID.String()); err != nil {
		return fmt.Errorf("store: lock disposable addresses: %w", err)
	}
	return nil
}

// LockDisposableService reads one of the caller's services and keeps it until the
// transaction ends.
func (tx *UserTx) LockDisposableService(ctx context.Context, id ulid.ULID) (DisposableService, bool, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+disposableServiceColumns+`
		  FROM app.disposable_services WHERE user_id = $1 AND id = $2 FOR UPDATE`, tx.userID.String(), id.String())
	if err != nil {
		return DisposableService{}, false, fmt.Errorf("store: read disposable address service: %w", err)
	}
	s, err := pgx.CollectExactlyOneRow(rows, scanDisposableService)
	if isNoRows(err) {
		return DisposableService{}, false, nil
	}
	if err != nil {
		return DisposableService{}, false, fmt.Errorf("store: read disposable address service: %w", err)
	}
	return s, true, nil
}

// CreateDisposableService adds a service. AccountID must be the caller's: it comes from one
// of their identities.
func (tx *UserTx) CreateDisposableService(ctx context.Context, s DisposableService) error {
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.disposable_services (id, user_id, account_id, kind, url, username, mailbox, key_ct)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		s.ID.String(), tx.userID.String(), s.AccountID.String(), s.Kind, s.URL, s.Username, s.Mailbox, s.KeyCT); err != nil {
		return fmt.Errorf("store: create disposable address service: %w", err)
	}
	return nil
}

// UpdateDisposableServiceKey replaces how Mailroom signs in to a service.
func (tx *UserTx) UpdateDisposableServiceKey(ctx context.Context, id ulid.ULID, username string, keyCT []byte) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `UPDATE app.disposable_services SET username = $3, key_ct = $4
		 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String(), username, keyCT)
	if err != nil {
		return false, fmt.Errorf("store: update disposable address service: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteDisposableService forgets a service, its key and its addresses, and takes back the
// identities made for them. At the service the addresses stay as they are.
func (tx *UserTx) DeleteDisposableService(ctx context.Context, id ulid.ULID) (bool, error) {
	all, err := tx.ListDisposableAddresses(ctx)
	if err != nil {
		return false, err
	}
	for _, a := range all {
		if a.ServiceID != nil && *a.ServiceID == id {
			if err := tx.retireDisposableIdentity(ctx, a); err != nil {
				return false, err
			}
		}
	}
	tag, err := tx.tx.Exec(ctx, `DELETE FROM app.disposable_services WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), id.String())
	if err != nil {
		return false, fmt.Errorf("store: delete disposable address service: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

const disposableAddressColumns = `id, account_id, service_id, service_ref, address::text, note, enabled, identity_id, created_at`

func scanDisposableAddress(r pgx.CollectableRow) (DisposableAddress, error) {
	var a DisposableAddress
	var id, acct string
	var service, identity *string
	err := r.Scan(&id, &acct, &service, &a.Ref, &a.Address, &a.Note, &a.Enabled, &identity, &a.CreatedAt)
	if err != nil {
		return a, err
	}
	if a.ID, err = ulid.Parse(id); err != nil {
		return a, err
	}
	if a.AccountID, err = ulid.Parse(acct); err != nil {
		return a, err
	}
	if a.ServiceID, err = parseNullULID(service); err != nil {
		return a, err
	}
	a.IdentityID, err = parseNullULID(identity)
	return a, err
}

// ListDisposableAddresses returns the caller's addresses, newest first.
func (tx *UserTx) ListDisposableAddresses(ctx context.Context) ([]DisposableAddress, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+disposableAddressColumns+`
		  FROM app.disposable_addresses WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list disposable addresses: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanDisposableAddress)
	if err != nil {
		return nil, fmt.Errorf("store: list disposable addresses: %w", err)
	}
	return out, nil
}

// LockDisposableAddress reads one of the caller's addresses and keeps it until the
// transaction ends.
func (tx *UserTx) LockDisposableAddress(ctx context.Context, id ulid.ULID) (DisposableAddress, bool, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+disposableAddressColumns+`
		  FROM app.disposable_addresses WHERE user_id = $1 AND id = $2 FOR UPDATE`, tx.userID.String(), id.String())
	if err != nil {
		return DisposableAddress{}, false, fmt.Errorf("store: read disposable address: %w", err)
	}
	a, err := pgx.CollectExactlyOneRow(rows, scanDisposableAddress)
	if isNoRows(err) {
		return DisposableAddress{}, false, nil
	}
	if err != nil {
		return DisposableAddress{}, false, fmt.Errorf("store: read disposable address: %w", err)
	}
	return a, true, nil
}

// CreateDisposableAddress adds an address. sendAs also makes it an identity of its mail
// account; only a service whose host is fixed may ask for that (ADR-084 section 4). An
// address that is an identity already stays as it is.
func (tx *UserTx) CreateDisposableAddress(ctx context.Context, a DisposableAddress, sendAs bool) (DisposableAddress, error) {
	if sendAs {
		// No name with it: a disposable address should not tell who is behind it.
		id, err := tx.CreateIdentity(ctx, IdentityRow{AccountID: a.AccountID, Kind: IdentityFixed, Address: a.Address, Enabled: true})
		switch {
		case err == nil:
			a.IdentityID = &id
		case !errors.Is(err, ErrIdentityExists):
			return a, err
		}
	}
	var service, identity *string
	if a.ServiceID != nil {
		s := a.ServiceID.String()
		service = &s
	}
	if a.IdentityID != nil {
		s := a.IdentityID.String()
		identity = &s
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.disposable_addresses (id, user_id, account_id, service_id, service_ref, address, note, enabled, identity_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		a.ID.String(), tx.userID.String(), a.AccountID.String(), service, a.Ref, a.Address, a.Note, a.Enabled, identity); err != nil {
		return a, fmt.Errorf("store: create disposable address: %w", err)
	}
	return a, nil
}

// UpdateDisposableAddress writes an address's note and whether it is on.
func (tx *UserTx) UpdateDisposableAddress(ctx context.Context, id ulid.ULID, note string, enabled bool) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `UPDATE app.disposable_addresses SET note = $3, enabled = $4
		 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String(), note, enabled)
	if err != nil {
		return false, fmt.Errorf("store: update disposable address: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// DeleteDisposableAddress forgets an address and takes back the identity made for it.
func (tx *UserTx) DeleteDisposableAddress(ctx context.Context, a DisposableAddress) (bool, error) {
	if err := tx.retireDisposableIdentity(ctx, a); err != nil {
		return false, err
	}
	tag, err := tx.tx.Exec(ctx, `DELETE FROM app.disposable_addresses WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), a.ID.String())
	if err != nil {
		return false, fmt.Errorf("store: delete disposable address: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// SMTPHostForGrant is the SMTP server an account sends through. It stays that until the
// transaction ends, so a right to send that depends on it is given to what was checked.
func (tx *UserTx) SMTPHostForGrant(ctx context.Context, account ulid.ULID) (string, error) {
	var host string
	if err := tx.tx.QueryRow(ctx, `SELECT smtp_host FROM app.accounts WHERE user_id = $1 AND id = $2 FOR SHARE`,
		tx.userID.String(), account.String()).Scan(&host); err != nil {
		return "", fmt.Errorf("store: read the account's SMTP server: %w", err)
	}
	return host, nil
}

// retireAccountDisposables takes back every identity made for a disposable address of the
// account. The addresses stay, and only receive.
func (tx *UserTx) retireAccountDisposables(ctx context.Context, account ulid.ULID) error {
	all, err := tx.ListDisposableAddresses(ctx)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.AccountID != account || a.ServiceID == nil {
			continue
		}
		if err := tx.retireDisposableIdentity(ctx, a); err != nil {
			return err
		}
		if _, err := tx.tx.Exec(ctx, `UPDATE app.disposable_addresses SET identity_id = NULL WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), a.ID.String()); err != nil {
			return fmt.Errorf("store: update disposable address: %w", err)
		}
	}
	return nil
}

// retireDisposableIdentity takes back the right to send that came with a, for good: the
// identity Mailroom made for it, and those that followed from it.
func (tx *UserTx) retireDisposableIdentity(ctx context.Context, a DisposableAddress) error {
	if a.ServiceID == nil {
		return nil // an address of the person's own domain came with no right
	}
	if a.IdentityID != nil {
		if err := tx.revokeIdentity(ctx, *a.IdentityID); err != nil {
			return err
		}
	}
	// Also without an identity: the person can have deleted it and kept x+shop@d.
	switch _, err := tx.ResolveSendIdentity(ctx, a.Address); {
	case err == nil:
		return nil // something else covers it, like their whole domain
	case !errors.Is(err, ErrFromNotVerified):
		return err
	}
	return tx.revokeSubaddresses(ctx, a.Address)
}

// SentToDisposableOff reports whether a new message came in through an address that is
// turned off. all are the addresses it may have been delivered to, trace headers included;
// visible are those of To and Cc. A message that was also written to another address of the
// person is not one: they still want it there.
//
// Only visible addresses count for that, because Delivered-To often names the mailbox behind
// every address of a domain.
func (tx *UserTx) SentToDisposableOff(ctx context.Context, all, visible []string) (sent bool, err error) {
	if len(all) == 0 {
		return false, nil
	}
	err = tx.inSavepoint(ctx, func() error { // so that an error leaves the ingest usable
		rows, err := tx.tx.Query(ctx, `SELECT address::text FROM app.disposable_addresses
			 WHERE user_id = $1 AND NOT enabled AND address = ANY($2::citext[])`, tx.userID.String(), all)
		if err != nil {
			return fmt.Errorf("store: look for disposable addresses: %w", err)
		}
		off, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("store: look for disposable addresses: %w", err)
		}
		if len(off) == 0 {
			return nil
		}
		others := slices.DeleteFunc(slices.Clone(visible), func(v string) bool {
			return slices.ContainsFunc(off, func(o string) bool { return NormalizeAddress(o) == NormalizeAddress(v) })
		})
		_, mine, err := tx.MatchVerifiedAddress(ctx, others)
		sent = !mine
		return err
	})
	return sent && err == nil, err
}

// AuditDisposable records what happened to a service or an address. Never the key.
func (tx *UserTx) AuditDisposable(ctx context.Context, action, objectType string, id ulid.ULID, detail map[string]any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("store: audit disposable address: %w", err)
	}
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.audit_log (user_id, actor, action, object_type, object_id, detail)
		VALUES ($1, 'user', $2, $3, $4, $5)`,
		tx.userID.String(), action, objectType, id.String(), b); err != nil {
		return fmt.Errorf("store: audit disposable address: %w", err)
	}
	return nil
}
