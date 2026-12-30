// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/weekly"
)

// SCHEDULED BUNDLES (#336, ADR-083). A bundle can have a time: its mail then waits, and
// comes into the Inbox together.
//
// WAITING IS WORKED OUT, NOT WRITTEN. A message waits when a bundle with a schedule took it
// in on arrival (messages.held_on_arrival), it is still in that bundle, and it came in after
// the bundle's delivered_through. Delivering moves that one time forward, with the Area
// change row a client already reacts to. So a bundle of five hundred messages costs one
// write, and turning the schedule off lets everything in at once.
//
// WAITING IS NOT HIDING. Only deskLiveSQL reads it: the Inbox, its counts and the drawer
// sweep. Search, folders, the thread view and every other mail app show the message as soon
// as it is there.

// BundleDeliverJobKind is the durable-job kind of a bundle delivery (internal/bundledelivery).
const BundleDeliverJobKind = "bundle_deliver"

// ErrAreaScheduleInvalid is returned for a schedule that names no usable time.
var ErrAreaScheduleInvalid = errors.New("store: invalid schedule")

// ErrAreaScheduleNeedsBundle is returned for a schedule on an area that is a list.
var ErrAreaScheduleNeedsBundle = errors.New("store: only a bundle can have a schedule")

// notWaitingSQL is "message m does not wait for its bundle's time". True or false for every
// row, never NULL, because deskMessageSQL is also negated.
//
// The schedules are one object, read once for the statement (an uncorrelated subquery),
// and only a message that was held on arrival is looked up in it: a subquery for each message
// would run the row policy for each message (deskLiveSQL).
func notWaitingSQL(userPH string) string {
	return `(NOT m.held_on_arrival OR m.area_id IS NULL OR m.created_at <= COALESCE(
	          ((SELECT jsonb_object_agg(sa.id::text, sa.delivered_through)
	              FROM app.areas sa
	             WHERE sa.user_id = ` + userPH + ` AND sa.delivered_through IS NOT NULL)
	           ->> m.area_id::text)::timestamptz, 'infinity'::timestamptz))`
}

// heldSlackSQL is how much longer than its area's period a message stays before the drawer
// sweep takes it. The period counts from the message's arrival, and one that waited could
// be archived the moment it comes in. A schedule is weekly at the least, so a week covers
// every wait.
const heldSlackSQL = `(CASE WHEN m.held_on_arrival THEN interval '7 days' ELSE interval '0' END)`

// HeldCounts counts the messages that wait, for each bundle that has any. scope narrows it
// to one mail account, as it does the Inbox. A user without a schedule costs one small read.
func (tx *UserTx) HeldCounts(ctx context.Context, scope DeskScope) (map[ulid.ULID]int, error) {
	out := map[ulid.ULID]int{}
	var scheduled bool
	if err := tx.tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM app.areas WHERE user_id = $1 AND delivered_through IS NOT NULL)`,
		tx.userID.String()).Scan(&scheduled); err != nil {
		return nil, fmt.Errorf("store: held counts (schedules): %w", err)
	}
	if !scheduled {
		return out, nil
	}
	args := []any{tx.userID.String()}
	bind := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT a.id::text, count(*)
		  FROM app.areas a
		  JOIN app.messages m ON m.user_id = a.user_id AND m.area_id = a.id
		 WHERE a.user_id = $1 AND a.delivered_through IS NOT NULL
		   AND `+waitingMessageSQL(bind, tx.userID, scope.AccountID)+`
		   AND m.created_at > a.delivered_through
		 GROUP BY a.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("store: held counts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("store: scan held count: %w", err)
		}
		parsed, err := ulid.Parse(id)
		if err != nil {
			return nil, fmt.Errorf("store: parse held area id %q: %w", id, err)
		}
		out[parsed] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: held counts: %w", err)
	}
	return out, nil
}

// waitingMessageSQL is everything about "m would come into the Inbox if it did not have to
// wait" except the time.
func waitingMessageSQL(bind func(any) string, userID ulid.ULID, accountID *ulid.ULID) string {
	return `m.held_on_arrival AND NOT m.is_junk AND m.trashed_at IS NULL AND m.vanished_at IS NULL
	        AND NOT m.is_draft AND m.snoozed_until IS NULL AND ` + deskPlacedSQL(bind, userID, accountID)
}

// BundleDelivery is one bundle whose mail just came in.
type BundleDelivery struct {
	AreaID ulid.ULID
	Name   string
	Notify bool
	// Messages is how many came in. NotifyIDs are those a device may be told about: unread,
	// and in a mail account that notifies.
	Messages  int
	NotifyIDs []ulid.ULID
}

// DeliverBundle brings a bundle's waiting mail in now. Without a schedule there is nothing
// to do and found is false. One Area change row, also when nothing waited: the next time
// moved.
func (tx *UserTx) DeliverBundle(ctx context.Context, areaID ulid.ULID, now time.Time) (d BundleDelivery, found bool, err error) {
	var through *time.Time
	if err := tx.tx.QueryRow(ctx, `
		SELECT name, notify, delivered_through FROM app.areas
		 WHERE user_id = $1 AND id = $2 FOR UPDATE`,
		tx.userID.String(), areaID.String()).Scan(&d.Name, &d.Notify, &through); err != nil {
		if isNoRows(err) {
			return BundleDelivery{}, false, ErrAreaNotFound
		}
		return BundleDelivery{}, false, fmt.Errorf("store: deliver bundle (read): %w", err)
	}
	d.AreaID = areaID
	if through == nil {
		return d, false, nil
	}
	if !now.After(*through) {
		return d, true, nil // another delivery was faster
	}
	args := []any{tx.userID.String(), areaID.String(), *through, now.UTC()}
	bind := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT m.id::text, NOT m.is_seen AND EXISTS (
		         SELECT 1 FROM app.message_provenance np
		           JOIN app.accounts na ON na.user_id = np.user_id AND na.id = np.account_id
		          WHERE np.user_id = m.user_id AND np.message_id = m.id AND np.state = 'live' AND na.notify_push)
		  FROM app.messages m
		 WHERE m.user_id = $1 AND m.area_id = $2 AND m.created_at > $3 AND m.created_at <= $4
		   AND `+waitingMessageSQL(bind, tx.userID, nil)+`
		 ORDER BY m.received_at, m.id`, args...)
	if err != nil {
		return BundleDelivery{}, false, fmt.Errorf("store: deliver bundle (messages): %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var tell bool
		if err := rows.Scan(&id, &tell); err != nil {
			return BundleDelivery{}, false, fmt.Errorf("store: scan delivered message: %w", err)
		}
		d.Messages++
		if tell {
			parsed, err := ulid.Parse(id)
			if err != nil {
				return BundleDelivery{}, false, fmt.Errorf("store: parse delivered message id %q: %w", id, err)
			}
			d.NotifyIDs = append(d.NotifyIDs, parsed)
		}
	}
	if err := rows.Err(); err != nil {
		return BundleDelivery{}, false, fmt.Errorf("store: deliver bundle (messages): %w", err)
	}
	rows.Close()
	if _, err := tx.tx.Exec(ctx, `
		UPDATE app.areas SET delivered_through = $3, updated_at = now() WHERE user_id = $1 AND id = $2`,
		tx.userID.String(), areaID.String(), now.UTC()); err != nil {
		return BundleDelivery{}, false, fmt.Errorf("store: deliver bundle: %w", err)
	}
	if _, err := tx.AppendChange(ctx, ObjectArea, areaID, OpUpdated); err != nil {
		return BundleDelivery{}, false, err
	}
	return d, true, nil
}

// BundleTime is when a bundle delivers next.
type BundleTime struct {
	AreaID ulid.ULID
	At     time.Time
}

// NextBundleTimes is the next delivery of every bundle with a schedule, counted from its
// last one: a time that passed while the server was down is still there, once. A schedule
// that names no usable time (a zone that is gone) is returned in broken.
func (tx *UserTx) NextBundleTimes(ctx context.Context) (times []BundleTime, broken []ulid.ULID, err error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT id::text, deliver_minute, deliver_days, deliver_timezone, delivered_through
		  FROM app.areas WHERE user_id = $1 AND delivered_through IS NOT NULL ORDER BY id`, tx.userID.String())
	if err != nil {
		return nil, nil, fmt.Errorf("store: bundle times: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id           string
			minute, days int
			zone         string
			through      time.Time
		)
		if err := rows.Scan(&id, &minute, &days, &zone, &through); err != nil {
			return nil, nil, fmt.Errorf("store: scan bundle time: %w", err)
		}
		areaID, err := ulid.Parse(id)
		if err != nil {
			return nil, nil, fmt.Errorf("store: parse bundle id %q: %w", id, err)
		}
		at, nerr := weekly.Time{Minute: minute, Days: uint8(days), Zone: zone}.Next(through) // #nosec G115 -- 1 to 127 by the table's check
		if nerr != nil {
			broken = append(broken, areaID)
			continue
		}
		times = append(times, BundleTime{AreaID: areaID, At: at})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("store: bundle times: %w", err)
	}
	return times, broken, nil
}

// EnsureBundleDeliverJob puts the user's next delivery in the queue, once for each minute
// (EnsureSnoozeWakeJob's shape). Without a schedule it does nothing. A job left over from an
// earlier setting finds nothing due and does no harm.
func (tx *UserTx) EnsureBundleDeliverJob(ctx context.Context) (bool, error) {
	times, _, err := tx.NextBundleTimes(ctx)
	if err != nil || len(times) == 0 {
		return false, err
	}
	first := times[0].At
	for _, t := range times[1:] {
		if t.At.Before(first) {
			first = t.At
		}
	}
	at := first.UTC()
	key := fmt.Sprintf("%s:%s:%s", BundleDeliverJobKind, tx.userID.String(), at.Truncate(time.Minute).Format(time.RFC3339))
	tag, err := tx.tx.Exec(ctx, `
		INSERT INTO app.jobs (id, user_id, kind, fire_at, payload, idempotency_key)
		VALUES ($1, $2, $3, $4, '{}'::jsonb, $5)
		ON CONFLICT (idempotency_key) WHERE state IN ('pending', 'running')
		DO NOTHING`,
		NewULID().String(), tx.userID.String(), BundleDeliverJobKind, at, key)
	if err != nil {
		return false, fmt.Errorf("store: ensure bundle delivery job: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
