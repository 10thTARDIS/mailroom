// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// CALENDARS (#15, ADR-085): the servers and subscription links a user connected, the calendars
// there, and a copy of their events. The store keeps passwords, links and events only as the
// sealed bytes it is given. An event is part of its calendar: what changes one appends a change
// row for the calendar.

// Limits per user.
const (
	MaxCalendarAccounts = 10
	MaxSyncedCalendars  = 30
)

// Kinds of calendar account.
const (
	CalendarServer = "caldav"
	CalendarLink   = "link"
)

// Calendar account states (calendar_accounts.state).
const (
	CalendarAccountOK            = "ok"
	CalendarAccountNeedsPassword = "needs_password"
	CalendarAccountNeedsHost     = "needs_host"
	CalendarAccountError         = "error"
)

// Calendar states (calendars.state).
const (
	CalendarIdle  = "idle"
	CalendarOK    = "ok"
	CalendarError = "error"
)

// CalendarNotListed is state_detail for a synced calendar the server stopped listing.
const CalendarNotListed = "the server no longer lists this calendar"

var (
	// ErrCalendarAccountName: the user has another one with that name.
	ErrCalendarAccountName = errors.New("store: a calendar account with that name already exists")
	// ErrCalendarLimit: one more would pass a limit above.
	ErrCalendarLimit = errors.New("store: too many calendars")
	// ErrCalendarNotSyncing: the calendar is gone, or Mailroom does not keep a copy of it.
	ErrCalendarNotSyncing = errors.New("store: that calendar is not synced")
)

// CalendarAccountExistsError: the user is already signed in there with the same user name.
type CalendarAccountExistsError struct{ ID ulid.ULID }

func (e *CalendarAccountExistsError) Error() string {
	return "store: that calendar account is already connected"
}

// CalendarAccount is a server a user signs in to, or a link they subscribed to.
type CalendarAccount struct {
	ID           ulid.ULID
	Kind         string
	Name         string
	ServerURL    string
	Username     string
	SecretCT     []byte
	HomeURL      string
	AllowedHosts []string
	State        string
	StateDetail  string
	CheckedAt    *time.Time
}

// Calendar is one calendar there.
type Calendar struct {
	ID           ulid.ULID
	AccountID    ulid.ULID
	Href         string
	Name         string
	Color        string
	SyncEnabled  bool
	Shown        bool
	ReadOnly     bool
	State        string
	StateDetail  string
	LastSyncedAt *time.Time
	// Unreadable is how many of its events can't be shown.
	Unreadable int
	// Generation is of the copy: a sync is good only for the one it began with.
	Generation int
}

// FoundCalendar is a calendar as the server lists it.
type FoundCalendar struct {
	Href, Name, Color string
	ReadOnly          bool
}

// ListCalendarAccounts returns the user's accounts, by name.
func (tx *UserTx) ListCalendarAccounts(ctx context.Context) ([]CalendarAccount, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id, kind, name, server_url, username, secret_ct, home_url, allowed_hosts, state, state_detail, checked_at
		  FROM app.calendar_accounts WHERE user_id = $1 ORDER BY lower(name), id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list calendar accounts: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (a CalendarAccount, err error) {
		var id string
		if err = row.Scan(&id, &a.Kind, &a.Name, &a.ServerURL, &a.Username, &a.SecretCT, &a.HomeURL,
			&a.AllowedHosts, &a.State, &a.StateDetail, &a.CheckedAt); err == nil {
			a.ID, err = ulid.Parse(id)
		}
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list calendar accounts: %w", err)
	}
	return out, nil
}

// GetCalendarAccount returns one account, and false if the user has no such account.
func (tx *UserTx) GetCalendarAccount(ctx context.Context, id ulid.ULID) (CalendarAccount, bool, error) {
	all, err := tx.ListCalendarAccounts(ctx)
	if err != nil {
		return CalendarAccount{}, false, err
	}
	for _, a := range all {
		if a.ID == id {
			return a, true, nil
		}
	}
	return CalendarAccount{}, false, nil
}

// ListCalendars returns every calendar of the user, by account and name. On an instance that
// only receives (ADR-028) each of them is ReadOnly.
func (tx *UserTx) ListCalendars(ctx context.Context) ([]Calendar, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT c.id, c.account_id, c.href, c.name, c.color, c.sync_enabled, c.shown, c.read_only, c.state, c.state_detail,
		       c.last_synced_at, (SELECT count(*) FROM app.calendar_objects o
		                           WHERE o.user_id = $1 AND o.calendar_id = c.id AND o.is_event AND o.first_at IS NULL), c.generation
		  FROM app.calendars c WHERE c.user_id = $1 ORDER BY c.account_id, lower(c.name), c.id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: list calendars: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Calendar, err error) {
		var id, account string
		if err = row.Scan(&id, &account, &c.Href, &c.Name, &c.Color, &c.SyncEnabled, &c.Shown, &c.ReadOnly,
			&c.State, &c.StateDetail, &c.LastSyncedAt, &c.Unreadable, &c.Generation); err != nil {
			return c, err
		}
		c.ReadOnly = c.ReadOnly || tx.writebackDisabled
		if c.ID, err = ulid.Parse(id); err == nil {
			c.AccountID, err = ulid.Parse(account)
		}
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: list calendars: %w", err)
	}
	return out, nil
}

// CreateCalendarAccount stores an account that signed in, with the calendars found there. The
// caller chose a.ID, because the secret is sealed to it. An empty a.Name takes fallbackName,
// numbered when that is taken. A link's one calendar syncs from the start; for a server, the
// user chooses.
func (tx *UserTx) CreateCalendarAccount(ctx context.Context, a CalendarAccount, fallbackName string, found []FoundCalendar) error {
	have, err := tx.ListCalendarAccounts(ctx)
	if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, h := range have {
		if a.Kind == CalendarServer && h.Kind == a.Kind && h.Username == a.Username && h.HomeURL == a.HomeURL {
			return &CalendarAccountExistsError{ID: h.ID}
		}
		names[h.Name] = true
	}
	if len(have) >= MaxCalendarAccounts {
		return fmt.Errorf("%w: at most %d accounts", ErrCalendarLimit, MaxCalendarAccounts)
	}
	if a.Name == "" {
		if r := []rune(fallbackName); len(r) > 190 { // room for the number
			fallbackName = string(r[:190])
		}
		a.Name = fallbackName
		for n := 2; names[a.Name]; n++ {
			a.Name = fmt.Sprintf("%s (%d)", fallbackName, n)
		}
	}
	return tx.calendarSavepoint(ctx, "create", func() error {
		if _, err := tx.tx.Exec(ctx, `
			INSERT INTO app.calendar_accounts
			  (id, user_id, kind, name, server_url, username, secret_ct, home_url, allowed_hosts, checked_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())`,
			a.ID.String(), tx.userID.String(), a.Kind, a.Name, a.ServerURL, a.Username, a.SecretCT, a.HomeURL,
			nonNilStrings(a.AllowedHosts)); err != nil {
			return err
		}
		if _, err := tx.AppendChange(ctx, ObjectCalendarAccount, a.ID, OpCreated); err != nil {
			return err
		}
		if err := tx.saveFoundCalendars(ctx, a.ID, found); err != nil || a.Kind != CalendarLink {
			return err
		}
		all, err := tx.ListCalendars(ctx)
		if err != nil {
			return err
		}
		for _, c := range all {
			if c.AccountID == a.ID {
				on := true
				if _, err := tx.UpdateCalendar(ctx, c.ID, CalendarPatch{SyncEnabled: &on}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// RenameCalendarAccount reports false when the user has no such account.
func (tx *UserTx) RenameCalendarAccount(ctx context.Context, id ulid.ULID, name string) (found bool, err error) {
	err = tx.calendarSavepoint(ctx, "rename", func() error {
		found, err = tx.changeCalendarAccount(ctx, id, OpUpdated,
			`UPDATE app.calendar_accounts SET name = $3 WHERE user_id = $1 AND id = $2`, name)
		return err
	})
	return found, err
}

// ReconnectCalendarAccount stores what a new sign-in to an existing account used and found. A
// calendar the server no longer lists is removed only if it was never synced; one that was
// stays, marked, with its events.
func (tx *UserTx) ReconnectCalendarAccount(ctx context.Context, a CalendarAccount, calendars []FoundCalendar) (found bool, err error) {
	err = tx.calendarSavepoint(ctx, "reconnect", func() error {
		if found, err = tx.changeCalendarAccount(ctx, a.ID, OpUpdated, `
			UPDATE app.calendar_accounts
			   SET server_url = $3, secret_ct = $4, home_url = $5, allowed_hosts = $6, state = 'ok', state_detail = '', checked_at = now()
			 WHERE user_id = $1 AND id = $2`,
			a.ServerURL, a.SecretCT, a.HomeURL, nonNilStrings(a.AllowedHosts)); err != nil || !found {
			return err
		}
		return tx.saveFoundCalendars(ctx, a.ID, calendars)
	})
	return found, err
}

// SetCalendarAccountState records what a sync found out about an account. It changes nothing
// when the user signed in again meanwhile: used is the sealed secret the sync had.
func (tx *UserTx) SetCalendarAccountState(ctx context.Context, id ulid.ULID, used []byte, state, detail string) error {
	return tx.calendarSavepoint(ctx, "update", func() error {
		if _, err := tx.tx.Exec(ctx, `UPDATE app.calendar_accounts SET checked_at = now() WHERE user_id = $1 AND id = $2 AND secret_ct = $3`,
			tx.userID.String(), id.String(), used); err != nil {
			return err
		}
		_, err := tx.changeCalendarAccount(ctx, id, OpUpdated, `
			UPDATE app.calendar_accounts SET state = $4, state_detail = $5
			 WHERE user_id = $1 AND id = $2 AND secret_ct = $3 AND (state, state_detail) IS DISTINCT FROM ($4, $5)`, used, state, detail)
		return err
	})
}

// DeleteCalendarAccount removes the account, its secret and the copies of its calendars from
// Mailroom. Nothing is sent to the server.
func (tx *UserTx) DeleteCalendarAccount(ctx context.Context, id ulid.ULID) (found bool, err error) {
	err = tx.calendarSavepoint(ctx, "delete", func() error {
		// Deleted here and not by the foreign key, to know which. A sync holds the calendar's row,
		// so what it stores is there to be deleted with it.
		calendars, err := tx.calendarIDs(ctx, `DELETE FROM app.calendars WHERE user_id = $1 AND account_id = $2 RETURNING id`, id.String())
		if err != nil {
			return err
		}
		if err := tx.AppendChanges(ctx, ObjectCalendar, calendars, OpDestroyed); err != nil {
			return err
		}
		found, err = tx.changeCalendarAccount(ctx, id, OpDestroyed, `DELETE FROM app.calendar_accounts WHERE user_id = $1 AND id = $2`)
		return err
	})
	return found, err
}

// CalendarPatch is what a user can change about a calendar. Nil leaves it.
type CalendarPatch struct{ SyncEnabled, Shown *bool }

// UpdateCalendar reports false when the user has no such calendar. Switching the sync off
// removes the copy of its events.
func (tx *UserTx) UpdateCalendar(ctx context.Context, id ulid.ULID, p CalendarPatch) (found bool, err error) {
	all, err := tx.ListCalendars(ctx)
	if err != nil {
		return false, err
	}
	syncing := 0
	var was Calendar
	for _, c := range all {
		if c.SyncEnabled {
			syncing++
		}
		if c.ID == id {
			found, was = true, c
		}
	}
	if !found {
		return false, nil
	}
	sync, shown := was.SyncEnabled, was.Shown
	if p.SyncEnabled != nil {
		sync = *p.SyncEnabled
	}
	if p.Shown != nil {
		shown = *p.Shown
	}
	if sync == was.SyncEnabled && shown == was.Shown {
		return true, nil
	}
	if sync && !was.SyncEnabled && syncing >= MaxSyncedCalendars {
		return true, fmt.Errorf("%w: at most %d can sync", ErrCalendarLimit, MaxSyncedCalendars)
	}
	return true, tx.calendarSavepoint(ctx, "update", func() error {
		// The calendar first: a sync that is storing events holds it.
		if _, err := tx.tx.Exec(ctx, `
			UPDATE app.calendars SET sync_enabled = $3, shown = $4,
			       sync_token = CASE WHEN $3 THEN sync_token ELSE '' END,
			       generation = generation + CASE WHEN $3 THEN 0 ELSE 1 END,
			       state = CASE WHEN $3 THEN state ELSE 'idle' END,
			       state_detail = CASE WHEN $3 THEN state_detail ELSE '' END,
			       last_synced_at = CASE WHEN $3 THEN last_synced_at END
			 WHERE user_id = $1 AND id = $2`, tx.userID.String(), id.String(), sync, shown); err != nil {
			return err
		}
		if !sync {
			if _, err := tx.tx.Exec(ctx, `DELETE FROM app.calendar_objects WHERE user_id = $1 AND calendar_id = $2`,
				tx.userID.String(), id.String()); err != nil {
				return err
			}
		}
		_, err := tx.AppendChange(ctx, ObjectCalendar, id, OpUpdated)
		return err
	})
}

// saveFoundCalendars makes the account's rows match what the server lists, touching only the
// rows that differ.
func (tx *UserTx) saveFoundCalendars(ctx context.Context, account ulid.ULID, found []FoundCalendar) error {
	n := len(found)
	hrefs, names, colors, readOnly, ids := make([]string, n), make([]string, n), make([]string, n), make([]bool, n), make([]string, n)
	for i, c := range found {
		hrefs[i], names[i], colors[i], readOnly[i], ids[i] = c.Href, c.Name, c.Color, c.ReadOnly, NewULID().String()
	}
	for _, q := range []struct {
		op   ChangeOp
		sql  string
		args []any
	}{
		{OpDestroyed, `
			DELETE FROM app.calendars c
			 WHERE user_id = $1 AND account_id = $2 AND NOT href = ANY($3::text[]) AND NOT sync_enabled
			RETURNING id`, []any{hrefs}},
		{OpUpdated, `
			UPDATE app.calendars SET state = 'error', state_detail = $4
			 WHERE user_id = $1 AND account_id = $2 AND NOT href = ANY($3::text[]) AND state_detail <> $4
			RETURNING id`, []any{hrefs, CalendarNotListed}},
		{OpUpdated, `
			UPDATE app.calendars c
			   SET name = f.name, color = f.color, read_only = f.read_only,
			       state = CASE WHEN c.state_detail = $7 THEN 'idle' ELSE c.state END,
			       state_detail = CASE WHEN c.state_detail = $7 THEN '' ELSE c.state_detail END
			  FROM unnest($3::text[], $4::text[], $5::text[], $6::bool[]) AS f(href, name, color, read_only)
			 WHERE c.user_id = $1 AND c.account_id = $2 AND c.href = f.href
			   AND ((c.name, c.color, c.read_only) IS DISTINCT FROM (f.name, f.color, f.read_only) OR c.state_detail = $7)
			RETURNING c.id`, []any{hrefs, names, colors, readOnly, CalendarNotListed}},
		{OpCreated, `
			INSERT INTO app.calendars (id, user_id, account_id, href, name, color, read_only)
			SELECT f.id, $1, $2, f.href, f.name, f.color, f.read_only
			  FROM unnest($3::text[], $4::text[], $5::text[], $6::bool[], $7::text[]) AS f(href, name, color, read_only, id)
			ON CONFLICT (user_id, account_id, href) DO NOTHING
			RETURNING id`, []any{hrefs, names, colors, readOnly, ids}},
	} {
		changed, err := tx.calendarIDs(ctx, q.sql, append([]any{account.String()}, q.args...)...)
		if err != nil {
			return err
		}
		if err := tx.AppendChanges(ctx, ObjectCalendar, changed, q.op); err != nil {
			return err
		}
	}
	return nil
}

// changeCalendarAccount runs one statement on an account, with the change row if it did
// anything. $1 is the user and $2 the account.
func (tx *UserTx) changeCalendarAccount(ctx context.Context, id ulid.ULID, op ChangeOp, sql string, args ...any) (bool, error) {
	tag, err := tx.tx.Exec(ctx, sql, append([]any{tx.userID.String(), id.String()}, args...)...)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	_, err = tx.AppendChange(ctx, ObjectCalendarAccount, id, op)
	return true, err
}

// calendarIDs runs a statement that returns ids. $1 is the user.
func (tx *UserTx) calendarIDs(ctx context.Context, sql string, args ...any) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, sql, append([]any{tx.userID.String()}, args...)...)
	if err != nil {
		return nil, err
	}
	return collectULIDs(rows)
}

// lockCalendars makes the user's calendars change one transaction at a time. A change takes a
// calendar and then the change log's counter, and one transaction can make several: two of them
// would wait for each other.
func (tx *UserTx) lockCalendars(ctx context.Context) error {
	if _, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('calendars:' || $1, 0))`, tx.userID.String()); err != nil {
		return fmt.Errorf("store: lock calendars: %w", err)
	}
	return nil
}

// calendarSavepoint runs fn so that a refusal leaves the transaction usable for the other
// objects of the same call.
func (tx *UserTx) calendarSavepoint(ctx context.Context, what string, fn func() error) error {
	if err := tx.lockCalendars(ctx); err != nil {
		return err
	}
	err := tx.inSavepoint(ctx, fn)
	switch {
	case err == nil:
		return nil
	case isUniqueViolation(err):
		return ErrCalendarAccountName
	case errors.Is(err, ErrCalendarNotSyncing), errors.Is(err, ErrCalendarLimit):
		return err
	}
	return fmt.Errorf("store: %s calendars: %w", what, err)
}
