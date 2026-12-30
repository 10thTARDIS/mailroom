// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

// MaxWindow is the longest time that can be asked for at once.
const MaxWindow = 100 * 24 * time.Hour

// limits bound an answer, and what it takes to give it: a subscription can be made to be slow, or
// large.
type limits struct {
	events, bytes int
	work          time.Duration
}

var windowLimits = limits{events: 5000, bytes: 64 << 20, work: 5 * time.Second}

// Event is an occurrence with the calendar and the object that it is in.
type Event struct {
	Occurrence
	Calendar, Object ulid.ULID
}

// Window is what the calendars have from From to To.
type Window struct {
	Events []Event
	// Incomplete are the calendars of which something is missing. A ceiling was reached, or an
	// event repeats in a way that Mailroom doesn't follow.
	Incomplete []ulid.ULID
}

// ReadWindow gives what happens from from to to in the given calendars, or in all of them when
// calendars is nil, by start. reader is the zone for times that have none.
func ReadWindow(ctx context.Context, tx *store.UserTx, keys crypto.KeyProvider, user ulid.ULID, calendars []ulid.ULID, from, to time.Time, reader *time.Location) (Window, error) {
	return readWindow(ctx, tx, keys, user, calendars, from, to, reader, windowLimits)
}

func readWindow(ctx context.Context, tx *store.UserTx, keys crypto.KeyProvider, user ulid.ULID, calendars []ulid.ULID, from, to time.Time, reader *time.Location, left limits) (Window, error) {
	if !from.Before(to) || to.Sub(from) > MaxWindow {
		return Window{}, fmt.Errorf("calendar: a window of %v", to.Sub(from))
	}
	all, err := tx.ListCalendars(ctx)
	if err != nil {
		return Window{}, err
	}
	var todo []ulid.ULID
	for _, c := range all {
		if c.SyncEnabled && (calendars == nil || slices.Contains(calendars, c.ID)) {
			todo = append(todo, c.ID)
		}
	}
	seal, err := NewSealer(ctx, keys, user)
	if err != nil {
		return Window{}, err
	}
	defer seal.Close()

	// Each calendar has its share of what is left, so that one can't keep the others out. Those
	// that need more get another turn after the rest, with all that the rest had no use for. The
	// larger of the two counts, so the whole can be a little over the limit.
	got := map[ulid.ULID]part{}
	for turn := range 2 {
		var again []ulid.ULID
		for i, c := range todo {
			n := len(todo) - i
			began := time.Now()
			p, err := readCalendar(ctx, tx, seal, c, from, to, reader, limits{left.events / n, left.bytes / n, left.work / time.Duration(n)})
			if err != nil {
				return Window{}, err
			}
			left.bytes -= p.bytes
			left.work -= time.Since(began)
			if len(p.events) >= len(got[c].events) {
				got[c] = p
			}
			if p.cut && turn == 0 {
				again = append(again, c)
			} else {
				left.events -= len(got[c].events)
			}
		}
		todo = again
	}

	var out Window
	for _, c := range all {
		p := got[c.ID]
		out.Events = append(out.Events, p.events...)
		if p.cut || p.unclear {
			out.Incomplete = append(out.Incomplete, c.ID)
		}
	}
	slices.SortStableFunc(out.Events, func(a, b Event) int { return a.Start.Compare(b.Start) })
	return out, nil
}

// part is what one calendar adds to a window.
type part struct {
	events []Event
	bytes  int
	// cut: a limit was reached. unclear: something in it can't be followed.
	cut, unclear bool
}

func readCalendar(ctx context.Context, tx *store.UserTx, seal *Sealer, calendar ulid.ULID, from, to time.Time, reader *time.Location, most limits) (part, error) {
	var out part
	stop := time.Now().Add(most.work)
	err := tx.CalendarObjectsBetween(ctx, []ulid.ULID{calendar}, from, to, func(o store.CalendarObject) (bool, error) {
		if out.bytes+len(o.RawCT) > most.bytes || len(out.events) >= most.events || time.Now().After(stop) {
			out.cut = true
			return false, nil
		}
		out.bytes += len(o.RawCT)
		raw, err := seal.OpenEvent(o.ID, o.RawCT)
		if err != nil {
			return false, err
		}
		cal, err := ical.Parse(raw)
		if err != nil { // it could be read when it was stored
			out.unclear = true
			return true, nil
		}
		res := Occurrences(cal, from, to, reader)
		out.unclear = out.unclear || res.Incomplete
		for _, x := range res.Occurrences {
			out.events = append(out.events, Event{Occurrence: x, Calendar: o.Calendar, Object: o.ID})
		}
		return true, nil
	})
	if len(out.events) > most.events {
		out.events, out.cut = out.events[:max(most.events, 0)], true
	}
	return out, err
}
