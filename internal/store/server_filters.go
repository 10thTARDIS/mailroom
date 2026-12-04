// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/serverfilter"
)

// ObjectServerFilters is one mail account's server-side filter list (#29,
// ADR-057, migration 00105). Its change_log object id is the ACCOUNT id: there
// is one list per account, and it is changed as a whole.
const ObjectServerFilters ObjectType = "ServerFilters"

// ServerScript mirrors one app.server_script row: what Mailroom last knew of
// the one Sieve script it keeps on an account's mail server. A Get for an
// account with no row returns the defaults with Stored false.
type ServerScript struct {
	AccountID ulid.ULID
	Stored    bool
	// InstalledSHA256 is the SHA-256 of the exact "mailroom" script stored.
	InstalledSHA256 []byte
	// LegacySHA256 is the SHA-256 of the old "mailroom-vacation" script until
	// it is deleted (ADR-057 §1). Set when the first write after upgrade
	// finds a reply installed the old way.
	LegacySHA256 []byte
	// LegacyKept: the old script was edited outside Mailroom and was left in
	// place, inactive.
	LegacyKept   bool
	ServerState  string
	ServerDetail string
	CheckedAt    *time.Time
	UpdatedAt    time.Time
}

// DefaultServerScript is the state before anything was installed.
func DefaultServerScript(accountID ulid.ULID) ServerScript {
	return ServerScript{AccountID: accountID, ServerState: "off"}
}

const serverScriptColumns = `account_id, installed_sha256, legacy_sha256, legacy_kept, server_state,
	server_detail, checked_at, updated_at`

func scanServerScript(row pgx.Row) (ServerScript, error) {
	var (
		s   ServerScript
		acc string
	)
	if err := row.Scan(&acc, &s.InstalledSHA256, &s.LegacySHA256, &s.LegacyKept, &s.ServerState,
		&s.ServerDetail, &s.CheckedAt, &s.UpdatedAt); err != nil {
		return ServerScript{}, err
	}
	id, err := ulid.Parse(acc)
	if err != nil {
		return ServerScript{}, fmt.Errorf("store: server_script account id: %w", err)
	}
	s.AccountID, s.Stored = id, true
	return s, nil
}

// GetServerScript returns the account's script state, or the defaults. An
// account that is not this user's is ErrAccountNotFound (RLS).
func (tx *UserTx) GetServerScript(ctx context.Context, accountID ulid.ULID) (ServerScript, error) {
	if _, err := tx.GetAccount(ctx, accountID); err != nil {
		return ServerScript{}, err
	}
	s, err := scanServerScript(tx.tx.QueryRow(ctx, `
		SELECT `+serverScriptColumns+` FROM app.server_script
		 WHERE user_id = $1 AND account_id = $2`, tx.userID.String(), accountID.String()))
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultServerScript(accountID), nil
	}
	if err != nil {
		return ServerScript{}, fmt.Errorf("store: get server script: %w", err)
	}
	return s, nil
}

// ListServerScripts returns every saved script state of this user's.
func (tx *UserTx) ListServerScripts(ctx context.Context) ([]ServerScript, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT `+serverScriptColumns+` FROM app.server_script
		 WHERE user_id = $1 ORDER BY account_id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list server scripts: %w", err)
	}
	defer rows.Close()
	var out []ServerScript
	for rows.Next() {
		s, err := scanServerScript(rows)
		if err != nil {
			return nil, fmt.Errorf("store: list server scripts: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func sameServerScript(a, b ServerScript) bool {
	return bytes.Equal(a.InstalledSHA256, b.InstalledSHA256) && bytes.Equal(a.LegacySHA256, b.LegacySHA256) &&
		a.LegacyKept == b.LegacyKept && a.ServerState == b.ServerState && a.ServerDetail == b.ServerDetail &&
		sameTime(a.CheckedAt, b.CheckedAt)
}

// ListServerFilters returns one account's filters in evaluation order, with
// their conditions and actions. The account must be this user's.
func (tx *UserTx) ListServerFilters(ctx context.Context, accountID ulid.ULID) ([]serverfilter.Filter, error) {
	if _, err := tx.GetAccount(ctx, accountID); err != nil {
		return nil, err
	}
	m, err := tx.serverFilters(ctx, &accountID)
	if err != nil {
		return nil, err
	}
	return m[accountID], nil
}

// ListAllServerFilters returns every account's filters, keyed by account id.
func (tx *UserTx) ListAllServerFilters(ctx context.Context) (map[ulid.ULID][]serverfilter.Filter, error) {
	return tx.serverFilters(ctx, nil)
}

func (tx *UserTx) serverFilters(ctx context.Context, account *ulid.ULID) (map[ulid.ULID][]serverfilter.Filter, error) {
	var acct any
	if account != nil {
		acct = account.String()
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT id, account_id, name, enabled, match_all
		  FROM app.server_filters
		 WHERE user_id = $1 AND ($2::text IS NULL OR account_id = $2::text)
		 ORDER BY account_id, position`, tx.userID.String(), acct)
	if err != nil {
		return nil, fmt.Errorf("store: list server filters: %w", err)
	}
	type owned struct {
		account ulid.ULID
		f       serverfilter.Filter
	}
	var list []owned
	byID := map[ulid.ULID]int{}
	for rows.Next() {
		var id, ac string
		var f serverfilter.Filter
		var all bool
		if err := rows.Scan(&id, &ac, &f.Name, &f.Enabled, &all); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: list server filters: %w", err)
		}
		fid, e1 := ulid.Parse(id)
		aid, e2 := ulid.Parse(ac)
		if err := errors.Join(e1, e2); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: server filter ids: %w", err)
		}
		f.ID, f.Match = fid, serverfilter.MatchAny
		if all {
			f.Match = serverfilter.MatchAll
		}
		byID[fid] = len(list)
		list = append(list, owned{aid, f})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	crows, err := tx.tx.Query(ctx, `
		SELECT c.filter_id, c.field, c.header_name, c.op, c.value
		  FROM app.server_filter_conditions c
		  JOIN app.server_filters f ON f.user_id = c.user_id AND f.id = c.filter_id
		 WHERE c.user_id = $1 AND ($2::text IS NULL OR f.account_id = $2::text)
		 ORDER BY c.filter_id, c.position`, tx.userID.String(), acct)
	if err != nil {
		return nil, fmt.Errorf("store: list server filter conditions: %w", err)
	}
	for crows.Next() {
		var fid string
		var c serverfilter.Condition
		var field, op string
		if err := crows.Scan(&fid, &field, &c.Header, &op, &c.Value); err != nil {
			crows.Close()
			return nil, err
		}
		c.Field, c.Op = serverfilter.Field(field), serverfilter.Op(op)
		id, err := ulid.Parse(fid)
		if err != nil {
			crows.Close()
			return nil, err
		}
		i := byID[id]
		list[i].f.Conditions = append(list[i].f.Conditions, c)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, err
	}

	arows, err := tx.tx.Query(ctx, `
		SELECT a.filter_id, a.kind, a.mailbox_id, a.folder_name
		  FROM app.server_filter_actions a
		  JOIN app.server_filters f ON f.user_id = a.user_id AND f.id = a.filter_id
		 WHERE a.user_id = $1 AND ($2::text IS NULL OR f.account_id = $2::text)
		 ORDER BY a.filter_id, a.position`, tx.userID.String(), acct)
	if err != nil {
		return nil, fmt.Errorf("store: list server filter actions: %w", err)
	}
	for arows.Next() {
		var fid, kind string
		var mb *string
		var a serverfilter.Action
		if err := arows.Scan(&fid, &kind, &mb, &a.FolderName); err != nil {
			arows.Close()
			return nil, err
		}
		a.Kind = serverfilter.ActionKind(kind)
		if mb != nil {
			id, err := ulid.Parse(*mb)
			if err != nil {
				arows.Close()
				return nil, err
			}
			a.MailboxID = id
		}
		id, err := ulid.Parse(fid)
		if err != nil {
			arows.Close()
			return nil, err
		}
		i := byID[id]
		list[i].f.Actions = append(list[i].f.Actions, a)
	}
	arows.Close()
	if err := arows.Err(); err != nil {
		return nil, err
	}
	out := map[ulid.ULID][]serverfilter.Filter{}
	for _, o := range list {
		out[o.account] = append(out[o.account], o.f)
	}
	return out, nil
}

// SaveServerFilters writes an account's filter list (filters non-nil: the
// whole list replaces what is stored) and/or its script state (script
// non-nil), and appends ONE ServerFilters change_log row if anything changed,
// in the same transaction. A write identical to what is stored writes nothing
// and appends nothing. Filter ids must be set (the caller mints them); the
// list is NOT validated here (internal/serverfilter does that before the
// server is contacted). It reports whether anything changed.
func (tx *UserTx) SaveServerFilters(ctx context.Context, accountID ulid.ULID, filters *[]serverfilter.Filter, script *ServerScript) (bool, error) {
	curFilters, err := tx.ListServerFilters(ctx, accountID) // also proves the account is ours
	if err != nil {
		return false, err
	}
	curScript, err := tx.GetServerScript(ctx, accountID)
	if err != nil {
		return false, err
	}
	changed := false
	if filters != nil {
		if !reflect.DeepEqual(normFilters(curFilters), normFilters(*filters)) {
			if err := tx.replaceServerFilters(ctx, accountID, *filters); err != nil {
				return false, err
			}
			changed = true
		}
	}
	if script != nil {
		next := *script
		next.AccountID = accountID
		// A default state of a script that was never stored is not worth a row
		// (and a change): "nothing is installed" is what no row means.
		nothing := !curScript.Stored && next.ServerState == "off" && next.InstalledSHA256 == nil &&
			next.LegacySHA256 == nil && !next.LegacyKept && next.ServerDetail == ""
		if !nothing && (!curScript.Stored || !sameServerScript(curScript, next)) {
			if _, err := tx.tx.Exec(ctx, `
				INSERT INTO app.server_script (user_id, account_id, installed_sha256, legacy_sha256,
				       legacy_kept, server_state, server_detail, checked_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, now())
				ON CONFLICT (user_id, account_id) DO UPDATE SET
				       installed_sha256 = EXCLUDED.installed_sha256, legacy_sha256 = EXCLUDED.legacy_sha256,
				       legacy_kept = EXCLUDED.legacy_kept, server_state = EXCLUDED.server_state,
				       server_detail = EXCLUDED.server_detail, checked_at = EXCLUDED.checked_at,
				       updated_at = now()`,
				tx.userID.String(), accountID.String(), next.InstalledSHA256, next.LegacySHA256,
				next.LegacyKept, next.ServerState, next.ServerDetail, next.CheckedAt); err != nil {
				return false, fmt.Errorf("store: put server script: %w", err)
			}
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	op := OpUpdated
	if len(curFilters) == 0 && !curScript.Stored {
		op = OpCreated
	}
	if _, err := tx.AppendChange(ctx, ObjectServerFilters, accountID, op); err != nil {
		return false, err
	}
	return true, nil
}

// normFilters makes a nil and an empty slice compare equal.
func normFilters(fs []serverfilter.Filter) []serverfilter.Filter {
	out := make([]serverfilter.Filter, len(fs))
	for i, f := range fs {
		if len(f.Conditions) == 0 {
			f.Conditions = nil
		}
		if len(f.Actions) == 0 {
			f.Actions = nil
		}
		out[i] = f
	}
	return out
}

func (tx *UserTx) replaceServerFilters(ctx context.Context, accountID ulid.ULID, fs []serverfilter.Filter) error {
	uid, aid := tx.userID.String(), accountID.String()
	if _, err := tx.tx.Exec(ctx, `DELETE FROM app.server_filters WHERE user_id = $1 AND account_id = $2`, uid, aid); err != nil {
		return fmt.Errorf("store: clear server filters: %w", err)
	}
	for pos, f := range fs {
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.server_filters (user_id, id, account_id, position, name, enabled, match_all)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			uid, f.ID.String(), aid, pos, f.Name, f.Enabled, f.Match == serverfilter.MatchAll); err != nil {
			return fmt.Errorf("store: insert server filter: %w", err)
		}
		for i, c := range f.Conditions {
			if _, err := tx.tx.Exec(ctx, `
				INSERT INTO app.server_filter_conditions (user_id, filter_id, position, field, header_name, op, value)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				uid, f.ID.String(), i, string(c.Field), c.Header, string(c.Op), c.Value); err != nil {
				return fmt.Errorf("store: insert server filter condition: %w", err)
			}
		}
		for i, a := range f.Actions {
			var mb any
			if a.Kind == serverfilter.ActionMove {
				mb = a.MailboxID.String()
			}
			if _, err := tx.tx.Exec(ctx, `
				INSERT INTO app.server_filter_actions (user_id, filter_id, position, kind, mailbox_id, folder_name)
				VALUES ($1, $2, $3, $4, $5, $6)`,
				uid, f.ID.String(), i, string(a.Kind), mb, a.FolderName); err != nil {
				return fmt.Errorf("store: insert server filter action: %w", err)
			}
		}
	}
	return nil
}

// AccountMailboxNames returns the server (IMAP) name of every mailbox of one
// account, by mailbox id: what a server filter's move target resolves to.
func (tx *UserTx) AccountMailboxNames(ctx context.Context, accountID ulid.ULID) (map[ulid.ULID]string, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, imap_name FROM app.mailboxes
		 WHERE user_id = $1 AND account_id = $2`, tx.userID.String(), accountID.String())
	if err != nil {
		return nil, fmt.Errorf("store: account mailbox names: %w", err)
	}
	defer rows.Close()
	out := map[ulid.ULID]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		u, err := ulid.Parse(id)
		if err != nil {
			return nil, err
		}
		out[u] = name
	}
	return out, rows.Err()
}
