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

const (
	// MaxWindow is the longest time that can be asked for at once.
	MaxWindow = 100 * 24 * time.Hour
	// maxEvents bounds an answer, and the others what it takes to give it: a subscription can be
	// made to be slow, or large.
	maxEvents      = 5000
	maxWindowBytes = 64 << 20
	maxWindowWork  = 5 * time.Second
)

// Event is an occurrence with the calendar and the object that it is in.
type Event struct {
	Occurrence
	Calendar, Object ulid.ULID
}

// Window is what the calendars have from From to To.
type Window struct {
	Events []Event
	// Incomplete: something is missing. A ceiling was reached, or an event repeats in a way
	// that Mailroom doesn't follow.
	Incomplete bool
}

// ReadWindow gives what happens from from to to in the given calendars, or in all of them when
// calendars is nil, by start. reader is the zone for times that have none.
func ReadWindow(ctx context.Context, tx *store.UserTx, keys crypto.KeyProvider, user ulid.ULID, calendars []ulid.ULID, from, to time.Time, reader *time.Location) (Window, error) {
	if !from.Before(to) || to.Sub(from) > MaxWindow {
		return Window{}, fmt.Errorf("calendar: a window of %v", to.Sub(from))
	}
	seal, err := NewSealer(ctx, keys, user)
	if err != nil {
		return Window{}, err
	}
	defer seal.Close()
	var out Window
	stop, bytes := time.Now().Add(maxWindowWork), 0
	if err := tx.CalendarObjectsBetween(ctx, calendars, from, to, func(o store.CalendarObject) (bool, error) {
		if bytes += len(o.RawCT); bytes > maxWindowBytes || len(out.Events) >= maxEvents || time.Now().After(stop) {
			out.Incomplete = true
			return false, nil
		}
		raw, err := seal.OpenEvent(o.ID, o.RawCT)
		if err != nil {
			return false, err
		}
		cal, err := ical.Parse(raw)
		if err != nil { // it could be read when it was stored
			out.Incomplete = true
			return true, nil
		}
		res := Occurrences(cal, from, to, reader)
		out.Incomplete = out.Incomplete || res.Incomplete
		for _, x := range res.Occurrences {
			out.Events = append(out.Events, Event{Occurrence: x, Calendar: o.Calendar, Object: o.ID})
		}
		return true, nil
	}); err != nil {
		return Window{}, err
	}
	if len(out.Events) > maxEvents {
		out.Events, out.Incomplete = out.Events[:maxEvents], true
	}
	slices.SortStableFunc(out.Events, func(a, b Event) int { return a.Start.Compare(b.Start) })
	return out, nil
}
