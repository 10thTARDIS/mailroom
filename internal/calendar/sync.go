// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/crypto"
	"mailroom/internal/ical"
	"mailroom/internal/store"
)

const (
	// maxCalendarBytes is what the copy of one calendar may take up.
	maxCalendarBytes = 256 << 20
	syncBatch        = 50
)

var (
	// ErrTooLarge: the copy would take up more than Mailroom keeps for one calendar.
	ErrTooLarge = fmt.Errorf("calendar: the calendar is larger than %d MB", maxCalendarBytes>>20)
	// ErrIncomplete: the server cut the first listing short.
	ErrIncomplete = errors.New("calendar: the server did not list the whole calendar")
)

// Server is what a sync needs of a CalDAV server. *carddav.Client satisfies it.
type Server interface {
	Changes(ctx context.Context, calendar, token string) (carddav.Changes, error)
	Card(ctx context.Context, url string) (carddav.Card, error)
	Cards(ctx context.Context, calendar string, urls []string, each func(carddav.Card) error) error
}

// Link reads a subscription link.
type Link interface {
	ReadLink(ctx context.Context, link, mark string) (carddav.Feed, error)
}

// Report counts what a sync did.
type Report struct {
	Listed, Saved, Removed int
	// NotFetched are events the server listed and then had trouble with. The next sync asks for
	// them again.
	NotFetched int
	// Unreadable are among Saved: kept, counted, and not shown.
	Unreadable int
}

type syncRun struct {
	st       *store.Store
	seal     *Sealer
	user     ulid.ULID
	calendar store.Calendar

	r     Report
	bytes int64
	limit int64
	// had is what Mailroom has, by address.
	had  map[string]store.CalendarObject
	save []store.CalendarObject
	gone []string
}

func newSyncRun(ctx context.Context, st *store.Store, keys crypto.KeyProvider, user ulid.ULID, c store.Calendar) (*syncRun, string, error) {
	var before store.CalendarSync
	if err := st.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
		before, err = tx.ReadCalendarSync(ctx, c.ID)
		return err
	}); err != nil {
		return nil, "", err
	}
	seal, err := NewSealer(ctx, keys, user)
	if err != nil {
		return nil, "", err
	}
	s := &syncRun{st: st, seal: seal, user: user, calendar: c, bytes: before.Bytes, limit: maxCalendarBytes, had: map[string]store.CalendarObject{}}
	for _, o := range before.Objects {
		s.had[o.Href] = o
	}
	return s, before.Token, nil
}

// SyncServer brings the copy of a calendar in line with its server. An error part way leaves
// the finished steps, and the next run goes on from there.
func SyncServer(ctx context.Context, st *store.Store, keys crypto.KeyProvider, user ulid.ULID, server Server, c store.Calendar) (Report, error) {
	s, token, err := newSyncRun(ctx, st, keys, user, c)
	if err != nil {
		return Report{}, err
	}
	defer s.seal.Close()
	err = s.server(ctx, server, token)
	return s.r, err
}

func (s *syncRun) server(ctx context.Context, server Server, token string) error {
	ch, err := server.Changes(ctx, s.calendar.Href, token)
	if err != nil {
		return err
	}
	if token == "" && !ch.Complete {
		return ErrIncomplete
	}
	s.r.Listed = len(ch.Cards)
	etags, listed := map[string]string{}, map[string]bool{}
	var read []string
	for _, ref := range ch.Cards {
		listed[ref.URL], etags[ref.URL] = true, ref.ETag
		if had, ok := s.had[ref.URL]; !ok || ref.ETag == "" || had.ETag != ref.ETag {
			read = append(read, ref.URL)
		}
	}
	slices.Sort(read)
	if err := server.Cards(ctx, s.calendar.Href, slices.Compact(read), func(c carddav.Card) error {
		switch {
		case c.Gone:
			return s.remove(ctx, c.URL)
		case c.Err != nil:
			s.r.NotFetched++
			return nil
		}
		// The listing's when the answer had none. If the event changed in between, that is out of
		// date, and the event is read again.
		return s.keep(ctx, c.URL, cmp.Or(c.ETag, etags[c.URL]), c.Raw)
	}); err != nil {
		return err
	}
	gone := ch.Gone
	if ch.Complete {
		for url := range s.had {
			if !listed[url] {
				gone = append(gone, url)
			}
		}
	}
	slices.Sort(gone)
	for _, url := range slices.Compact(gone) {
		if _, ok := s.had[url]; !ok || listed[url] {
			continue
		}
		// A listing alone removes nothing: a server that is being restored lists little.
		c, err := server.Card(ctx, url)
		switch {
		case err != nil:
			return err
		case c.Gone:
			if err := s.remove(ctx, url); err != nil {
				return err
			}
		case c.Err != nil:
			s.r.NotFetched++
		default:
			if err := s.keep(ctx, url, c.ETag, c.Raw); err != nil {
				return err
			}
		}
	}
	return s.finish(ctx, ch.Token)
}

// SyncLink brings the copy of a subscribed calendar in line with its link.
func SyncLink(ctx context.Context, st *store.Store, keys crypto.KeyProvider, user ulid.ULID, l Link, link string, c store.Calendar) (Report, error) {
	s, mark, err := newSyncRun(ctx, st, keys, user, c)
	if err != nil {
		return Report{}, err
	}
	defer s.seal.Close()
	feed, err := l.ReadLink(ctx, link, mark)
	if err != nil {
		return s.r, err
	}
	if feed.Unchanged {
		return s.r, s.finish(ctx, mark)
	}
	err = s.feed(ctx, feed)
	return s.r, err
}

func (s *syncRun) feed(ctx context.Context, feed carddav.Feed) error {
	events, err := split(feed.Body)
	if err != nil {
		return err
	}
	s.r.Listed = len(events)
	there := map[string]bool{}
	for _, e := range events {
		there[e.Key] = true
		if had, ok := s.had[e.Key]; ok && had.ETag == e.Mark {
			continue
		}
		if err := s.keep(ctx, e.Key, e.Mark, e.raw()); err != nil {
			return err
		}
	}
	for key := range s.had {
		if !there[key] {
			if err := s.remove(ctx, key); err != nil {
				return err
			}
		}
	}
	return s.finish(ctx, feed.Mark)
}

// keep stores a version of an event. One that can't be read is kept too, and counted: the
// person is told that something is missing.
func (s *syncRun) keep(ctx context.Context, href, etag string, raw []byte) error {
	raw = trim(raw)
	o := store.CalendarObject{ID: s.had[href].ID, Href: href, ETag: etag}
	if _, ok := s.had[href]; !ok {
		o.ID = store.NewULID()
	}
	if cal, err := ical.Parse(raw); err == nil {
		if first, last, ok := Span(cal); ok && (last == nil || !last.Before(first)) {
			o.First, o.Last = &first, last
		}
		if events := cal.ChildrenNamed("VEVENT"); len(events) > 0 {
			o.UID = ical.Text(events[0].Prop("UID"), maxText)
		} else {
			o.NotEvent, raw = true, nil
		}
	}
	if o.First == nil && !o.NotEvent {
		s.r.Unreadable++
	}
	var err error
	if o.RawCT, err = s.seal.SealEvent(o.ID, raw); err != nil {
		return err
	}
	// What it had is not taken off: too much is the safe side, and the next run counts anew.
	if s.bytes += int64(len(o.RawCT)); s.bytes > s.limit {
		return ErrTooLarge
	}
	s.save = append(s.save, o)
	s.r.Saved++
	return s.flush(ctx, syncBatch)
}

func (s *syncRun) remove(ctx context.Context, href string) error {
	if _, ok := s.had[href]; !ok {
		return nil
	}
	s.gone = append(s.gone, href)
	s.r.Removed++
	return s.flush(ctx, syncBatch)
}

func (s *syncRun) flush(ctx context.Context, from int) error {
	if len(s.save)+len(s.gone) < from {
		return nil
	}
	err := s.st.UserTx(ctx, s.user, func(tx *store.UserTx) error {
		return tx.ChangeCalendarObjects(ctx, s.calendar.ID, s.save, s.gone)
	})
	s.save, s.gone = nil, nil
	return err
}

// finish stores what is left, and then where the next sync starts. A server names a change
// once: with the old token it names the ones that failed again.
func (s *syncRun) finish(ctx context.Context, token string) error {
	if err := s.flush(ctx, 1); err != nil {
		return err
	}
	next := &token
	if s.r.NotFetched > 0 {
		next = nil
	}
	return s.st.UserTx(ctx, s.user, func(tx *store.UserTx) error {
		return tx.FinishCalendarSync(ctx, s.calendar.ID, next, store.CalendarOK, "")
	})
}
