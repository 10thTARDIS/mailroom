// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// CalendarObject is one event with its changed occurrences, as Mailroom keeps it.
type CalendarObject struct {
	ID       ulid.ULID
	Calendar ulid.ULID
	Href     string
	UID      string
	ETag     string
	RawCT    []byte
	// First and Last bound when it happens. No First: it can't be read. No Last: it repeats
	// without an end.
	First, Last *time.Time
	// NotEvent: it is a task or a note.
	NotEvent bool
	// Bytes is how much RawCT takes up, where that is not read (CalendarSync).
	Bytes int64
	// Mark stores only the ETag, of an object that is there: the version stays.
	Mark bool
}

// CalendarSync is where the last sync of a calendar left off. Its objects have an ID, an Href,
// an ETag and Bytes only.
type CalendarSync struct {
	Token      string
	Generation int
	Objects    []CalendarObject
	// Bytes is how much the objects take up.
	Bytes int64
}

// ReadCalendarSync reads it.
func (tx *UserTx) ReadCalendarSync(ctx context.Context, calendar ulid.ULID) (out CalendarSync, err error) {
	if err := tx.tx.QueryRow(ctx, `
		SELECT sync_token, generation, (SELECT COALESCE(sum(octet_length(raw_ct)), 0) FROM app.calendar_objects o
		                     WHERE o.user_id = c.user_id AND o.calendar_id = c.id)
		  FROM app.calendars c WHERE user_id = $1 AND id = $2 AND sync_enabled`,
		tx.userID.String(), calendar.String()).Scan(&out.Token, &out.Generation, &out.Bytes); isNoRows(err) {
		return out, ErrCalendarNotSyncing
	} else if err != nil {
		return out, fmt.Errorf("store: read calendar sync: %w", err)
	}
	rows, err := tx.tx.Query(ctx, `SELECT id, href, etag, octet_length(raw_ct) FROM app.calendar_objects WHERE user_id = $1 AND calendar_id = $2 ORDER BY href`,
		tx.userID.String(), calendar.String())
	if err != nil {
		return out, fmt.Errorf("store: read calendar objects: %w", err)
	}
	out.Objects, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (o CalendarObject, err error) {
		var id string
		if err = row.Scan(&id, &o.Href, &o.ETag, &o.Bytes); err == nil {
			o.ID, err = ulid.Parse(id)
		}
		o.Calendar = calendar
		return o, err
	})
	if err != nil {
		return out, fmt.Errorf("store: read calendar objects: %w", err)
	}
	return out, nil
}

// ChangeCalendarObjects stores the given versions of objects and removes those at the addresses
// in gone, with one change row for the calendar if that changed anything. An object is stored
// under the ID it has already, since RawCT is sealed to it; a new one brings its own. When
// another writer stored the same address meanwhile, theirs stays, and the next sync reads the
// event again if it is another version. generation is
// the one the sync began with: ErrCalendarNotSyncing when that copy is gone.
func (tx *UserTx) ChangeCalendarObjects(ctx context.Context, calendar ulid.ULID, generation int, save []CalendarObject, gone []string) error {
	if err := tx.lockCalendars(ctx); err != nil {
		return err
	}
	return tx.inSavepoint(ctx, func() error {
		// Held until the end, so that switching the calendar off or disconnecting it waits, and
		// then removes these too.
		if err := tx.tx.QueryRow(ctx, `SELECT FROM app.calendars WHERE user_id = $1 AND id = $2 AND sync_enabled AND generation = $3 FOR NO KEY UPDATE`,
			tx.userID.String(), calendar.String(), generation).Scan(); isNoRows(err) {
			return ErrCalendarNotSyncing
		} else if err != nil {
			return fmt.Errorf("store: hold a calendar: %w", err)
		}
		var changed int64
		if len(gone) > 0 {
			tag, err := tx.tx.Exec(ctx, `DELETE FROM app.calendar_objects WHERE user_id = $1 AND calendar_id = $2 AND href = ANY($3::text[])`,
				tx.userID.String(), calendar.String(), gone)
			if err != nil {
				return fmt.Errorf("store: remove calendar objects: %w", err)
			}
			changed += tag.RowsAffected()
		}
		for _, o := range save {
			if o.Mark {
				if _, err := tx.tx.Exec(ctx, `UPDATE app.calendar_objects SET etag = $4 WHERE user_id = $1 AND calendar_id = $2 AND id = $3`,
					tx.userID.String(), calendar.String(), o.ID.String(), storable(o.ETag)); err != nil {
					return fmt.Errorf("store: mark a calendar object: %w", err)
				}
				continue
			}
			tag, err := tx.tx.Exec(ctx, `
				INSERT INTO app.calendar_objects AS o (id, user_id, calendar_id, href, uid, etag, raw_ct, first_at, last_at, is_event)
				SELECT $1::text, $2::text, $3::text, $4::text, $5::text, $6::text, $7::bytea, $8::timestamptz, $9::timestamptz, $10::boolean
				 WHERE NOT EXISTS (SELECT FROM app.calendar_objects x WHERE x.user_id = $2::text AND x.calendar_id = $3::text AND x.href = $4::text AND x.id <> $1::text)
				ON CONFLICT (id) DO UPDATE
				   SET href = EXCLUDED.href, uid = EXCLUDED.uid, etag = EXCLUDED.etag, raw_ct = EXCLUDED.raw_ct,
				       first_at = EXCLUDED.first_at, last_at = EXCLUDED.last_at, is_event = EXCLUDED.is_event, updated_at = now()
				 WHERE o.user_id = $2::text AND o.calendar_id = $3::text`,
				o.ID.String(), tx.userID.String(), calendar.String(), o.Href, storable(o.UID), storable(o.ETag), o.RawCT, o.First, o.Last, !o.NotEvent)
			if err != nil {
				return fmt.Errorf("store: save a calendar object: %w", err)
			}
			changed += tag.RowsAffected()
		}
		if changed == 0 {
			return nil
		}
		_, err := tx.AppendChange(ctx, ObjectCalendar, calendar, OpUpdated)
		return err
	})
}

// storable is s without what PostgreSQL refuses in a text. An ETag that changes by it is not
// the server's, and only makes the object be read again.
func storable(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}

// FinishCalendarSync records how a sync of a calendar ended. A nil token leaves the one from
// the last complete sync.
func (tx *UserTx) FinishCalendarSync(ctx context.Context, calendar ulid.ULID, generation int, token *string, state, detail string) error {
	return tx.calendarSavepoint(ctx, "finish syncing", func() error {
		var changed bool
		if err := tx.tx.QueryRow(ctx, `
			WITH old AS (SELECT id, state, state_detail, last_synced_at FROM app.calendars WHERE user_id = $1 AND id = $2 AND sync_enabled AND generation = $6 FOR UPDATE)
			UPDATE app.calendars c
			   SET sync_token = COALESCE($3, c.sync_token), state = $4, state_detail = $5,
			       last_synced_at = CASE WHEN $4 = 'ok' THEN now() ELSE c.last_synced_at END
			  FROM old WHERE c.user_id = $1 AND c.id = old.id
			RETURNING (old.state, old.state_detail) IS DISTINCT FROM (c.state, c.state_detail)`,
			tx.userID.String(), calendar.String(), token, state, detail, generation).Scan(&changed); isNoRows(err) {
			return ErrCalendarNotSyncing
		} else if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		_, err := tx.AppendChange(ctx, ObjectCalendar, calendar, OpUpdated)
		return err
	})
}

// calendarPage objects are at most 13 MB, and mostly 100 KB.
const calendarPage = 50

// CalendarObjectsBetween gives each the objects of the given calendars, or of all when calendars
// is nil, that can have something from from to to, the ones that started first at the front, until
// it says false. They are read a few at a time, as all of them can be more than fits in memory. Which
// occurrences are really in that time is internal/calendar's to say.
func (tx *UserTx) CalendarObjectsBetween(ctx context.Context, calendars []ulid.ULID, from, to time.Time, each func(CalendarObject) (bool, error)) error {
	var in []string // NULL for all
	if calendars != nil {
		in = make([]string, len(calendars))
		for i, c := range calendars {
			in[i] = c.String()
		}
	}
	// In pages: whoever stops early would otherwise still be sent all the rest.
	var after CalendarObject
	for {
		page, err := tx.calendarObjects(ctx, `first_at <= $3 AND (last_at IS NULL OR last_at >= $2)
			  AND ($4::text[] IS NULL OR calendar_id = ANY($4::text[]))
			  AND ($5::timestamptz IS NULL OR (first_at, id::text) > ($5, $6)) ORDER BY first_at, id::text LIMIT $7`,
			from, to, in, after.First, after.ID.String(), calendarPage)
		if err != nil {
			return err
		}
		for _, o := range page {
			if more, err := each(o); err != nil || !more {
				return err
			}
		}
		if len(page) < calendarPage {
			return nil
		}
		after = page[len(page)-1]
	}
}

// CalendarObjectsOfUID returns the copies of one event: the same one can be in several calendars.
func (tx *UserTx) CalendarObjectsOfUID(ctx context.Context, uid string) ([]CalendarObject, error) {
	return tx.calendarObjects(ctx, `uid = $2 ORDER BY id LIMIT 100`, storable(uid))
}

// GetCalendarObject returns one object, and false if the user has no such object.
func (tx *UserTx) GetCalendarObject(ctx context.Context, id ulid.ULID) (CalendarObject, bool, error) {
	out, err := tx.calendarObjects(ctx, `id = $2`, id.String())
	if err != nil || len(out) == 0 {
		return CalendarObject{}, false, err
	}
	return out[0], true, nil
}

const calendarObjectColumns = `SELECT id, calendar_id, href, uid, etag, raw_ct, first_at, last_at, NOT is_event FROM app.calendar_objects`

func scanCalendarObject(row pgx.CollectableRow) (o CalendarObject, err error) {
	var id, calendar string
	if err = row.Scan(&id, &calendar, &o.Href, &o.UID, &o.ETag, &o.RawCT, &o.First, &o.Last, &o.NotEvent); err != nil {
		return o, err
	}
	if o.ID, err = ulid.Parse(id); err == nil {
		o.Calendar, err = ulid.Parse(calendar)
	}
	return o, err
}

// calendarObjects reads the objects that where picks. $1 is the user.
func (tx *UserTx) calendarObjects(ctx context.Context, where string, args ...any) ([]CalendarObject, error) {
	rows, err := tx.tx.Query(ctx, calendarObjectColumns+` WHERE user_id = $1 AND `+where, append([]any{tx.userID.String()}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("store: read calendar objects: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanCalendarObject)
	if err != nil {
		return nil, fmt.Errorf("store: read calendar objects: %w", err)
	}
	return out, nil
}
