// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package calendar

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"

	"mailroom/internal/carddav"
	"mailroom/internal/store"
)

const home = "https://dav.example.com/ada/home/"

type fixture struct {
	t     *testing.T
	ctx   context.Context
	super *pgxpool.Pool
	st    *store.Store
	user  ulid.ULID
	a     store.CalendarAccount
	srv   *fakeServer
}

func newFixture(t *testing.T, kind, secret string) *fixture {
	t.Helper()
	superURL, appURL := os.Getenv("MAILROOM_TEST_SUPER_URL"), os.Getenv("MAILROOM_TEST_APP_URL")
	if superURL == "" || appURL == "" {
		t.Skip("integration database not configured")
	}
	f := &fixture{t: t, ctx: context.Background(), user: ulid.Make(), srv: &fakeServer{events: map[string]carddav.Card{}, broken: map[string]error{}}}
	var err error
	if f.super, err = pgxpool.New(f.ctx, superURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.super.Close)
	if f.st, err = store.Open(f.ctx, appURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.st.Close)
	if _, err := f.super.Exec(f.ctx, `INSERT INTO app.users (id, oidc_subject, email) VALUES ($1, $2, $3)`,
		f.user.String(), "sub-"+f.user.String(), f.user.String()+"@example.com"); err != nil {
		t.Fatal(err)
	}
	f.a = store.CalendarAccount{ID: store.NewULID(), Kind: kind, ServerURL: "https://dav.example.com/", Username: "ada"}
	seal, err := NewSealer(f.ctx, fixedKey{}, f.user)
	if err != nil {
		t.Fatal(err)
	}
	defer seal.Close()
	if f.a.SecretCT, err = seal.SealSecret(f.a.ID, secret); err != nil {
		t.Fatal(err)
	}
	found := store.FoundCalendar{Href: home, Name: "Home"}
	if kind == store.CalendarLink {
		found = store.FoundCalendar{Name: "Team", ReadOnly: true}
	}
	f.tx(func(tx *store.UserTx) error {
		return tx.CreateCalendarAccount(f.ctx, f.a, "x", []store.FoundCalendar{found})
	})
	on := true
	f.tx(func(tx *store.UserTx) error {
		_, err := tx.UpdateCalendar(f.ctx, f.calendar().ID, store.CalendarPatch{SyncEnabled: &on})
		return err
	})
	return f
}

func (f *fixture) tx(fn func(tx *store.UserTx) error) {
	f.t.Helper()
	if err := f.st.UserTx(f.ctx, f.user, fn); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) calendar() (c store.Calendar) {
	f.t.Helper()
	f.tx(func(tx *store.UserTx) error {
		all, err := tx.ListCalendars(f.ctx)
		if len(all) > 0 {
			c = all[0]
		}
		return err
	})
	return c
}

func (f *fixture) sync() (Report, error) {
	return SyncServer(f.ctx, f.st, fixedKey{}, f.user, f.srv, f.calendar())
}

// want syncs and compares what was done, and then what happens in January 2026.
func (f *fixture) want(name string, saved, removed int, events string) {
	f.t.Helper()
	r, err := f.sync()
	if err != nil || r.Saved != saved || r.Removed != removed {
		f.t.Errorf("%s: %+v, %v; want %d saved, %d removed", name, r, err, saved, removed)
	}
	if got := f.january(); got != events {
		f.t.Errorf("%s: %q, want %q", name, got, events)
	}
}

func (f *fixture) january() string {
	f.t.Helper()
	var out []string
	f.tx(func(tx *store.UserTx) error {
		w, err := ReadWindow(f.ctx, tx, fixedKey{}, f.user, nil, at(f.t, "2026-01-01"), at(f.t, "2026-02-01"), time.UTC)
		for _, e := range w.Events {
			out = append(out, e.Summary)
		}
		return err
	})
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (f *fixture) token() (token string) {
	f.t.Helper()
	if err := f.super.QueryRow(f.ctx, `SELECT sync_token FROM app.calendars WHERE user_id = $1`, f.user.String()).Scan(&token); err != nil {
		f.t.Fatal(err)
	}
	return token
}

// fakeServer lists everything each time, unless delta is set.
type fakeServer struct {
	events map[string]carddav.Card
	broken map[string]error
	token  int
	hide   bool // the listing is empty, and the events are there
	delta  *carddav.Changes
	asked  []string // the token of each listing
	read   int
}

func (s *fakeServer) put(name, etag, summary string) {
	raw := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:" + name + "\r\nDTSTART:20260105T090000Z\r\nSUMMARY:" + summary + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	s.events[home+name] = carddav.Card{URL: home + name, ETag: etag, Raw: []byte(raw)}
}

func (s *fakeServer) Changes(_ context.Context, _, token string) (carddav.Changes, error) {
	s.asked = append(s.asked, token)
	s.token++
	if s.delta != nil {
		d := *s.delta
		d.Token = fmt.Sprint(s.token)
		return d, nil
	}
	out := carddav.Changes{Complete: true, Token: fmt.Sprint(s.token)}
	for url, c := range s.events {
		if !s.hide {
			out.Cards = append(out.Cards, carddav.Ref{URL: url, ETag: c.ETag})
		}
	}
	return out, nil
}

func (s *fakeServer) Card(_ context.Context, url string) (carddav.Card, error) {
	s.read++
	if err := s.broken[url]; err != nil {
		return carddav.Card{URL: url, Err: err}, nil
	}
	c, ok := s.events[url]
	c.URL, c.Gone = url, !ok
	return c, nil
}

func (s *fakeServer) Cards(ctx context.Context, _ string, urls []string, each func(carddav.Card) error) error {
	for _, u := range urls {
		c, _ := s.Card(ctx, u)
		if err := each(c); err != nil {
			return err
		}
	}
	return nil
}

func TestSyncingWithAServer(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.put("a", `"1"`, "a1")
	f.srv.put("b", `"1"`, "b1")
	f.srv.events[home+"task"] = carddav.Card{ETag: `"1"`, Raw: []byte("BEGIN:VCALENDAR\r\nBEGIN:VTODO\r\nUID:t\r\nEND:VTODO\r\nEND:VCALENDAR\r\n")}
	f.srv.events[home+"odd"] = carddav.Card{ETag: `"1"`, Raw: []byte("not a calendar")}
	f.want("first", 4, 0, "a1 b1")
	if c := f.calendar(); c.State != store.CalendarOK || c.LastSyncedAt == nil || c.Unreadable != 1 {
		t.Errorf("after the first: %+v, want one that can't be read, and the task not counted", c)
	}
	f.srv.read = 0
	f.want("nothing new", 0, 0, "a1 b1")
	if f.srv.read != 0 {
		t.Errorf("read %d events that did not change", f.srv.read)
	}
	f.srv.put("a", `"2"`, "a2")
	delete(f.srv.events, home+"b")
	f.want("one changed, one deleted", 1, 1, "a2")

	// A server that is being restored lists nothing. The events are still there when asked for.
	f.srv.hide = true
	f.want("an empty listing", 3, 0, "a2")
	f.srv.hide = false

	// One event that can't be had now: the rest goes on, and the token stays, so that the server
	// names it again.
	before := f.token()
	f.srv.put("c", `"1"`, "c1")
	f.srv.put("d", `"1"`, "d1")
	f.srv.broken[home+"c"] = errors.New("500")
	f.want("one with trouble", 2, 0, "a2 d1")
	if f.token() != before {
		t.Error("the token moved past an event that was not fetched")
	}
	f.srv.broken = map[string]error{}
	f.want("it is over", 1, 0, "a2 c1 d1")
	if f.token() == before {
		t.Error("the token stayed")
	}

	// Only what changed, by token.
	f.srv.put("a", `"3"`, "a3")
	delete(f.srv.events, home+"d")
	f.srv.delta = &carddav.Changes{Cards: []carddav.Ref{{URL: home + "a", ETag: `"3"`}}, Gone: []string{home + "d", home + "never"}}
	last := f.token()
	f.want("by token", 1, 1, "a3 c1")
	if got := f.srv.asked[len(f.srv.asked)-1]; got != last {
		t.Errorf("asked since %q, want %q", got, last)
	}
}

// An event the server never gives is asked for twice, and then the person is told.
func TestAnEventTheServerNeverGives(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.put("a", `"1"`, "a1")
	f.srv.put("b", `"1"`, "b1")
	f.want("first", 2, 0, "a1 b1")
	f.srv.put("a", `"2"`, "a2")
	f.srv.put("c", `"1"`, "c1")
	f.srv.broken = map[string]error{home + "a": errors.New("500"), home + "c": errors.New("500")}
	step := func(name string, notFetched, unreadable int, moves bool, events string) {
		t.Helper()
		before := f.token()
		r, err := f.sync()
		if err != nil || r.NotFetched != notFetched || f.calendar().Unreadable != unreadable || (f.token() != before) != moves {
			t.Errorf("%s: %+v, %v, %d unreadable, token moved %v", name, r, err, f.calendar().Unreadable, f.token() != before)
		}
		if got := f.january(); got != events {
			t.Errorf("%s: %q, want %q", name, got, events)
		}
	}
	step("once", 2, 1, false, "a1 b1")
	step("twice", 0, 2, true, "b1")
	f.srv.read = 0
	step("settled", 0, 2, true, "b1")
	if f.srv.read != 0 {
		t.Errorf("still asked %d times", f.srv.read)
	}
	f.srv.broken = nil
	f.srv.put("a", `"3"`, "a3")
	f.srv.put("c", `"2"`, "c2")
	step("a new version", 0, 0, true, "a3 b1 c2")
}

// Off and on again during a sync: what it stores and its token are of the copy that is gone.
func TestACopyThatWasRemovedDuringTheSync(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.put("a", `"1"`, "a1")
	s, token, err := newSyncRun(f.ctx, f.st, fixedKey{}, f.user, f.calendar())
	if err != nil {
		t.Fatal(err)
	}
	defer s.seal.Close()
	for _, on := range []bool{false, true} {
		f.tx(func(tx *store.UserTx) error {
			_, err := tx.UpdateCalendar(f.ctx, s.calendar.ID, store.CalendarPatch{SyncEnabled: &on})
			return err
		})
	}
	if err := s.server(f.ctx, f.srv, token); !errors.Is(err, store.ErrCalendarNotSyncing) {
		t.Errorf("got %v", err)
	}
	if f.token() != "" || f.january() != "" {
		t.Errorf("token %q, events %q", f.token(), f.january())
	}
	f.want("the next one", 1, 0, "a1")
}

func TestAFirstListingMustBeWhole(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.delta = &carddav.Changes{}
	if _, err := f.sync(); !errors.Is(err, ErrIncomplete) {
		t.Errorf("got %v", err)
	}
	if c := f.calendar(); c.LastSyncedAt != nil {
		t.Error("it counts as synced")
	}
}

type fakeLink struct {
	f    carddav.Feed
	err  error
	got  string // the link
	mark string
}

func (l *fakeLink) ReadLink(_ context.Context, link, mark string) (carddav.Feed, error) {
	l.got, l.mark = link, mark
	return l.f, l.err
}

func TestSyncingWithALink(t *testing.T) {
	f := newFixture(t, store.CalendarLink, "https://cal.example.com/secret")
	l := &fakeLink{}
	want := func(name, body, mark string, saved, removed int, events string) {
		t.Helper()
		l.f = carddav.Feed{Body: crlf(body), Mark: mark}
		r, err := SyncLink(f.ctx, f.st, fixedKey{}, f.user, l, "x", f.calendar())
		if err != nil || r.Saved != saved || r.Removed != removed {
			t.Errorf("%s: %+v, %v; want %d saved, %d removed", name, r, err, saved, removed)
		}
		if got := f.january(); got != events {
			t.Errorf("%s: %q, want %q", name, got, events)
		}
	}
	ev := func(uid, summary string) string {
		return "BEGIN:VEVENT\nUID:" + uid + "\nDTSTART:20260105T090000Z\nSUMMARY:" + summary + "\nEND:VEVENT\n"
	}
	const open, end = "BEGIN:VCALENDAR\n", "END:VCALENDAR\n"
	want("first", open+ev("a", "a1")+ev("b", "b1")+end, "etag:1", 2, 0, "a1 b1")
	want("one changed, one gone, one new", open+ev("c", "c1")+ev("a", "a2")+end, "etag:2", 2, 1, "a2 c1")
	if l.mark != "etag:1" {
		t.Errorf("asked since %q", l.mark)
	}
	l.f = carddav.Feed{Unchanged: true}
	if r, err := SyncLink(f.ctx, f.st, fixedKey{}, f.user, l, "x", f.calendar()); err != nil || r != (Report{}) || f.token() != "etag:2" {
		t.Errorf("unchanged: %+v, %v, token %q", r, err, f.token())
	}
	// Half an answer, or a page to sign in, takes nothing away.
	for _, body := range []string{open + ev("a", "a2"), "<html>"} {
		l.f = carddav.Feed{Body: crlf(body), Mark: "etag:3"}
		if _, err := SyncLink(f.ctx, f.st, fixedKey{}, f.user, l, "x", f.calendar()); !errors.Is(err, ErrNotACalendar) || f.january() != "a2 c1" || f.token() != "etag:2" {
			t.Errorf("%.10q: %v, %q left, token %q", body, err, f.january(), f.token())
		}
	}
	want("an emptied calendar", open+end, "etag:4", 0, 2, "")
}

// One event with a start or an end far out does not cost the others.
func TestAnEventOfAllTimes(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.put("a", `"1"`, "a1")
	for name, when := range map[string]string{
		"b": "DTSTART:00010101T000000Z\r\nDTEND:99991231T235959Z", "c": "DTSTART:99991231T000000Z\r\nDURATION:P99999W",
		"d": "DTSTART:20260105T000000Z\r\nDTEND:99991231T235959Z\r\nRRULE:FREQ=DAILY;UNTIL=99991231T235959Z", "e": "DTSTART:20260105T000000Z\r\nDTEND:19000101T000000Z",
	} {
		f.srv.put(name, `"1"`, name)
		c := f.srv.events[home+name]
		c.Raw = []byte(strings.Replace(string(c.Raw), "DTSTART:20260105T090000Z", when, 1))
		f.srv.events[home+name] = c
	}
	if r, err := f.sync(); err != nil || r.Saved != 5 || r.Unreadable != 0 {
		t.Errorf("%+v, %v", r, err)
	}
	if got := f.january(); !strings.HasPrefix(got, "a1 d") || !strings.HasSuffix(got, " e") || strings.Count(got, "d") != 27 {
		t.Errorf("January has %q", got)
	}
}

// A calendar can hold far more than one answer may load.
func TestAWindowHasALimit(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	for i := range 300 {
		f.srv.put(fmt.Sprintf("%03d", i), `"1"`, "x")
		c := f.srv.events[home+fmt.Sprintf("%03d", i)]
		c.Raw = []byte(strings.Replace(string(c.Raw), "SUMMARY", strings.Repeat("X-A:"+strings.Repeat("a", 10_000)+"\r\n", 25)+"SUMMARY", 1))
		f.srv.events[home+fmt.Sprintf("%03d", i)] = c
	}
	if r, err := f.sync(); err != nil || r.Saved != 300 {
		t.Fatalf("%+v, %v", r, err)
	}
	f.tx(func(tx *store.UserTx) error {
		w, err := ReadWindow(f.ctx, tx, fixedKey{}, f.user, nil, at(t, "2026-01-01"), at(t, "2026-02-01"), time.UTC)
		if n := len(w.Events); len(w.Incomplete) != 1 || n < 200 || n > 268 {
			t.Errorf("%d events, incomplete %v", n, w.Incomplete)
		}
		return err
	})
}

// One calendar with too much in it takes nothing from the others, wherever it is in the list.
func TestACalendarTakesOnlyItsShare(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	on := true
	var ids []ulid.ULID
	f.tx(func(tx *store.UserTx) error {
		a := f.a
		a.ID, a.Username = store.NewULID(), "other"
		if err := tx.CreateCalendarAccount(f.ctx, a, "y", []store.FoundCalendar{{Href: "1", Name: "A"}, {Href: "2", Name: "B"}, {Href: "3", Name: "C"}, {Href: "4", Name: "Off"}}); err != nil {
			return err
		}
		all, err := tx.ListCalendars(f.ctx)
		for _, c := range all {
			if c.AccountID != a.ID || c.Name == "Off" {
				continue
			}
			if _, err := tx.UpdateCalendar(f.ctx, c.ID, store.CalendarPatch{SyncEnabled: &on}); err != nil {
				return err
			}
			ids = append(ids, c.ID)
		}
		return err
	})
	seal, err := NewSealer(f.ctx, fixedKey{}, f.user)
	if err != nil {
		t.Fatal(err)
	}
	defer seal.Close()
	fill := func(id ulid.ULID, n int) (size int) {
		var save []store.CalendarObject
		start := at(t, "2026-01-05")
		for i := range n {
			o := store.CalendarObject{ID: store.NewULID(), Href: fmt.Sprint(i), UID: fmt.Sprint(i), First: &start, Last: &start}
			raw := "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:u\r\nDTSTART:20260105T000000Z\r\nSUMMARY:x\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
			if o.RawCT, err = seal.SealEvent(o.ID, []byte(raw)); err != nil {
				t.Fatal(err)
			}
			size = len(o.RawCT)
			save = append(save, o)
		}
		f.tx(func(tx *store.UserTx) error { return tx.ChangeCalendarObjects(f.ctx, id, 0, save, nil) })
		return size
	}
	fill(ids[1], 40)
	fill(ids[2], 5)
	size := fill(ids[0], 200)
	for name, c := range map[string]struct {
		most limits
		want [3]int
		cut  []ulid.ULID
	}{
		"room for all":   {limits{1000, 1 << 20, time.Minute}, [3]int{200, 40, 5}, nil},
		"events":         {limits{100, 1 << 20, time.Minute}, [3]int{55, 40, 5}, ids[:1]},
		"bytes":          {limits{1000, 300 * size, time.Minute}, [3]int{180, 40, 5}, ids[:1]},
		"two cut":        {limits{61, 1 << 20, time.Minute}, [3]int{28, 30, 5}, ids[:2]},
		"nothing at all": {limits{1000, 1 << 20, 0}, [3]int{}, ids},
	} {
		f.tx(func(tx *store.UserTx) error {
			w, err := readWindow(f.ctx, tx, fixedKey{}, f.user, nil, at(t, "2026-01-01"), at(t, "2026-02-01"), time.UTC, c.most)
			var got [3]int
			for _, e := range w.Events {
				got[slices.Index(ids, e.Calendar)]++
			}
			t.Logf("%s: %v", name, got)
			ok := slices.Equal(w.Incomplete, c.cut)
			if name == "nothing at all" { // the empty calendar of the fixture is whole
				ok = len(w.Incomplete) == 3
			}
			for i := range got {
				if i == 0 && name == "bytes" {
					ok = ok && got[0] >= 100 && got[0] < 200 // its first turn was paid for too
				} else {
					ok = ok && got[i] == c.want[i]
				}
			}
			if !ok {
				t.Errorf("%s: %v of %v, incomplete %v", name, got, c.want, w.Incomplete)
			}
			return err
		})
	}
}

func TestACalendarHasALimit(t *testing.T) {
	f := newFixture(t, store.CalendarServer, "pw")
	f.srv.put("a", `"1"`, "a1")
	s, _, err := newSyncRun(f.ctx, f.st, fixedKey{}, f.user, f.calendar())
	if err != nil {
		t.Fatal(err)
	}
	defer s.seal.Close()
	s.limit = 100
	if err := s.server(f.ctx, f.srv, ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("got %v", err)
	}

	// A new version takes the place of the old one, and counts once.
	if r, err := f.sync(); err != nil || r.Saved != 1 {
		t.Fatal(r, err)
	}
	for i := range 3 {
		f.srv.put("a", fmt.Sprintf(`"n%d"`, i), "a2")
		s, token, err := newSyncRun(f.ctx, f.st, fixedKey{}, f.user, f.calendar())
		if err != nil {
			t.Fatal(err)
		}
		s.limit = s.bytes + 20
		if err := s.server(f.ctx, f.srv, token); err != nil {
			t.Errorf("version %d: %v", i, err)
		}
		s.seal.Close()
	}
}

// The schedule, on a clock the test moves.
func TestTheSchedule(t *testing.T) {
	for _, kind := range []string{store.CalendarServer, store.CalendarLink} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t, kind, "pw")
			now, runs := time.Now(), 0
			var fail error
			r := &Runner{Store: f.st, Log: slog.New(slog.DiscardHandler),
				Sync: func(_ context.Context, _ ulid.ULID, a store.CalendarAccount, c store.Calendar) (Report, error) {
					runs++
					if fail != nil {
						return Report{}, fail
					}
					return Report{}, f.st.UserTx(f.ctx, f.user, func(tx *store.UserTx) error {
						return tx.FinishCalendarSync(f.ctx, c.ID, c.Generation, nil, store.CalendarOK, "")
					})
				}}
			step := func(name string, later time.Duration, wantRuns int, account, calendar string) {
				t.Helper()
				now, runs = now.Add(later), 0
				if err := r.Pass(f.ctx, f.user, now); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				var gotA, gotC string
				if err := f.super.QueryRow(f.ctx, `SELECT concat_ws(' ', a.state, NULLIF(a.state_detail, '')), concat_ws(' ', c.state, NULLIF(c.state_detail, ''))
					FROM app.calendar_accounts a JOIN app.calendars c ON c.account_id = a.id WHERE a.user_id = $1`, f.user.String()).Scan(&gotA, &gotC); err != nil {
					t.Fatal(err)
				}
				if runs != wantRuns || gotA != account || gotC != calendar {
					t.Errorf("%s: %d runs, account %q, calendar %q\nwant %d, %q, %q", name, runs, gotA, gotC, wantRuns, account, calendar)
				}
			}
			signIn := func() {
				t.Helper()
				f.tx(func(tx *store.UserTx) error {
					return tx.SetCalendarAccountState(f.ctx, f.a.ID, f.a.SecretCT, store.CalendarAccountOK, "")
				})
			}
			gap := every(f.a)
			const unreachable = "error the server could not be reached, or its answer could not be read"
			step("just switched on", 0, 1, "ok", "ok")
			step("not due", gap-time.Minute, 0, "ok", "ok")
			step("due", time.Minute, 1, "ok", "ok")
			fail = errors.New("dial tcp 10.0.0.7:443: refused")
			step("one failure", gap, 1, "ok", "ok")
			step("two", gap, 1, "ok", "ok")
			step("waits longer", 2*gap-time.Minute, 0, "ok", "ok")
			step("three: they are told, without what the network said", time.Minute, 1, unreachable, "ok")
			for range 8 {
				step("more", 6*time.Hour, 1, unreachable, "ok")
			}
			signIn()
			fail = nil
			step("signed in again: at once", 0, 1, "ok", "ok")
			fail = fmt.Errorf("sync: %w", carddav.ErrPassword)
			step("password refused", gap, 1, "needs_password", "ok")
			step("not tried again", 24*time.Hour, 0, "needs_password", "ok")
			signIn()
			fail = &carddav.HostError{Host: "dav.example.net"}
			step("another host", 0, 1, "needs_host dav.example.net", "ok")
			step("not tried again", 24*time.Hour, 0, "needs_host dav.example.net", "ok")
			signIn()
			fail = ErrTooManyEvents
			step("too many: the calendar's own trouble", 0, 1, "ok", "error "+DetailTooMany)
			step("a long wait", 5*time.Hour, 0, "ok", "error "+DetailTooMany)
			fail = nil
			step("fits again", time.Hour, 1, "ok", "ok")

			// What is in a calendar can't stop the server.
			good := r.Sync
			r.Sync = func(context.Context, ulid.ULID, store.CalendarAccount, store.Calendar) (Report, error) {
				panic("index out of range")
			}
			step("a panic", gap, 0, "ok", "error "+DetailBroken)
			r.Sync = good
			step("and later", 6*time.Hour, 1, "ok", "ok")

			// After a restart, what is not due waits.
			r.next = nil
			var last time.Time
			if err := f.super.QueryRow(f.ctx, `SELECT last_synced_at FROM app.calendars WHERE user_id = $1`, f.user.String()).Scan(&last); err != nil {
				t.Fatal(err)
			}
			now = last
			step("restarted", gap-time.Minute, 0, "ok", "ok")
			step("due", time.Minute, 1, "ok", "ok")
		})
	}
}
