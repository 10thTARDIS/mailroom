// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// Calendar accounts, calendars and the copies of their events (#15, ADR-085).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

type calendarFixture struct {
	*savedFixture
	t   *testing.T
	ctx context.Context
}

func newCalendarFixture(t *testing.T) calendarFixture {
	return calendarFixture{newSavedFixture(t), t, context.Background()}
}

func (f calendarFixture) in(fn func(tx *UserTx) error) {
	f.t.Helper()
	if err := f.s.UserTx(f.ctx, f.aID, fn); err != nil {
		f.t.Fatal(err)
	}
}

// changed runs fn and reports how many rows it logged for accounts and for calendars.
func (f calendarFixture) changed(fn func(tx *UserTx) error) [2]int {
	f.t.Helper()
	a, c := stateOf(f.t, f.ctx, f.s, f.aID, ObjectCalendarAccount), stateOf(f.t, f.ctx, f.s, f.aID, ObjectCalendar)
	f.in(fn)
	return [2]int{changeRowsSince(f.t, f.ctx, f.h, f.a.ID, ObjectCalendarAccount, a), changeRowsSince(f.t, f.ctx, f.h, f.a.ID, ObjectCalendar, c)}
}

func (f calendarFixture) calendars(account ulid.ULID) map[string]Calendar {
	f.t.Helper()
	out := map[string]Calendar{}
	f.in(func(tx *UserTx) error {
		all, err := tx.ListCalendars(f.ctx)
		for _, c := range all {
			if c.AccountID == account {
				out[c.Href] = c
			}
		}
		return err
	})
	return out
}

func (f calendarFixture) between(from, to string) string {
	f.t.Helper()
	var out []string
	f.in(func(tx *UserTx) error {
		return tx.CalendarObjectsBetween(f.ctx, nil, *day(f.t, from), *day(f.t, to), func(o CalendarObject) (bool, error) {
			out = append(out, o.UID)
			return true, nil
		})
	})
	return strings.Join(out, " ")
}

func day(t *testing.T, s string) *time.Time {
	t.Helper()
	if s == "" {
		return nil
	}
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatal(err)
	}
	return &d
}

const (
	homeCal = "https://dav.example.com/a/home/"
	workCal = "https://dav.example.com/a/work/"
)

// connected makes an account with two calendars, the first one syncing.
func (f calendarFixture) connected() (CalendarAccount, ulid.ULID) {
	f.t.Helper()
	a := CalendarAccount{ID: NewULID(), Kind: CalendarServer, ServerURL: "https://dav.example.com/", Username: "ada",
		SecretCT: []byte{1}, HomeURL: "https://dav.example.com/a/"}
	if n := f.changed(func(tx *UserTx) error {
		return tx.CreateCalendarAccount(f.ctx, a, "dav.example.com",
			[]FoundCalendar{{Href: homeCal, Name: "Home", Color: "#aabbcc"}, {Href: workCal, Name: "Work", ReadOnly: true}})
	}); n != [2]int{1, 2} {
		f.t.Errorf("create logged %v, want one account and two calendars", n)
	}
	id := f.calendars(a.ID)[homeCal].ID
	if n := f.changed(func(tx *UserTx) error { return f.sync(tx, id, true) }); n != [2]int{0, 1} {
		f.t.Errorf("sync on logged %v", n)
	}
	return a, id
}

func (f calendarFixture) sync(tx *UserTx, id ulid.ULID, on bool) error {
	found, err := tx.UpdateCalendar(f.ctx, id, CalendarPatch{SyncEnabled: &on})
	if !found && err == nil {
		return errors.New("calendar not found")
	}
	return err
}

func TestCalendarAccountLifecycle(t *testing.T) {
	f := newCalendarFixture(t)
	acct, home := f.connected()
	got := f.calendars(acct.ID)
	if len(got) != 2 || !got[homeCal].SyncEnabled || got[workCal].SyncEnabled || !got[workCal].ReadOnly || !got[workCal].Shown || got[homeCal].Color != "#aabbcc" {
		t.Fatalf("created %+v", got)
	}
	f.in(func(tx *UserTx) error {
		again := acct
		again.ID = NewULID()
		var exists *CalendarAccountExistsError
		if err := tx.CreateCalendarAccount(f.ctx, again, "x", nil); !errors.As(err, &exists) || exists.ID != acct.ID {
			t.Errorf("the same sign-in: %v, want the existing account", err)
		}
		again.Username, again.Name = "bob", "dav.example.com"
		if err := tx.CreateCalendarAccount(f.ctx, again, "x", nil); !errors.Is(err, ErrCalendarAccountName) {
			t.Errorf("a taken name: %v", err)
		}
		again.Name = ""
		if err := tx.CreateCalendarAccount(f.ctx, again, "dav.example.com", nil); err != nil {
			return err
		}
		second, _, err := tx.GetCalendarAccount(f.ctx, again.ID)
		if second.Name != "dav.example.com (2)" {
			t.Errorf("the default name when taken = %q", second.Name)
		}
		return err
	})
	if n := f.changed(func(tx *UserTx) error { return f.sync(tx, home, true) }); n != [2]int{} {
		t.Errorf("sync on again logged %v", n)
	}
	// Hidden is not switched off: the copy stays.
	if n := f.changed(func(tx *UserTx) error {
		off := false
		_, err := tx.UpdateCalendar(f.ctx, home, CalendarPatch{Shown: &off})
		return err
	}); n != [2]int{0, 1} || !f.calendars(acct.ID)[homeCal].SyncEnabled || f.calendars(acct.ID)[homeCal].Shown {
		t.Errorf("hiding logged %v and left %+v", n, f.calendars(acct.ID)[homeCal])
	}

	// The server lists only a new one now.
	const extra = "https://dav.example.com/a/extra/"
	reconnect := func(found ...FoundCalendar) func(tx *UserTx) error {
		return func(tx *UserTx) error {
			ok, err := tx.ReconnectCalendarAccount(f.ctx, acct, found)
			if !ok {
				t.Error("account not found")
			}
			return err
		}
	}
	if n := f.changed(reconnect(FoundCalendar{Href: extra, Name: "Extra"})); n != [2]int{1, 3} {
		t.Errorf("reconnect logged %v, want the account and one removed, one marked, one new", n)
	}
	got = f.calendars(acct.ID)
	if _, there := got[workCal]; there || got[homeCal].State != CalendarError || got[homeCal].StateDetail != CalendarNotListed || !got[homeCal].SyncEnabled {
		t.Errorf("after the server dropped two: %+v", got)
	}
	f.in(reconnect(FoundCalendar{Href: homeCal, Name: "Home 2", Color: "#000000"}, FoundCalendar{Href: extra, Name: "Extra"}))
	if c := f.calendars(acct.ID)[homeCal]; c.State != CalendarIdle || c.StateDetail != "" || c.Name != "Home 2" || c.Color != "#000000" {
		t.Errorf("back again: %+v", c)
	}

	// A sync that signed in with an old password says nothing about the new one.
	if n := f.changed(func(tx *UserTx) error {
		return tx.SetCalendarAccountState(f.ctx, acct.ID, []byte{9}, CalendarAccountNeedsPassword, "")
	}); n != [2]int{} {
		t.Errorf("an outdated state logged %v", n)
	}
	for i, want := range []int{1, 0} {
		if n := f.changed(func(tx *UserTx) error {
			return tx.SetCalendarAccountState(f.ctx, acct.ID, []byte{1}, CalendarAccountNeedsPassword, "")
		}); n != [2]int{want, 0} {
			t.Errorf("state %d logged %v", i, n)
		}
	}

	if n := f.changed(func(tx *UserTx) error {
		found, err := tx.DeleteCalendarAccount(f.ctx, acct.ID)
		if !found {
			t.Error("not found")
		}
		return err
	}); n != [2]int{1, 2} {
		t.Errorf("delete logged %v, want the account and both calendars", n)
	}
	if left := f.calendars(acct.ID); len(left) != 0 {
		t.Errorf("left %+v", left)
	}
}

// Whoever subscribes to a link wants its calendar, and there is only one.
func TestALinkSyncsFromTheStart(t *testing.T) {
	f := newCalendarFixture(t)
	a := CalendarAccount{ID: NewULID(), Kind: CalendarLink, ServerURL: "https://feeds.example.com", SecretCT: []byte{1}}
	f.in(func(tx *UserTx) error {
		return tx.CreateCalendarAccount(f.ctx, a, "Holidays", []FoundCalendar{{Name: "Holidays", ReadOnly: true}})
	})
	if c := f.calendars(a.ID)[""]; !c.SyncEnabled || !c.ReadOnly {
		t.Errorf("subscribed: %+v", c)
	}
	// Two links can be on one host, with no name to tell them apart.
	b := a
	b.ID = NewULID()
	f.in(func(tx *UserTx) error {
		return tx.CreateCalendarAccount(f.ctx, b, "Holidays", []FoundCalendar{{ReadOnly: true}})
	})
}

func TestCalendarObjectsAndTheirChangeRows(t *testing.T) {
	f := newCalendarFixture(t)
	acct, home := f.connected()
	object := func(uid, first, last string) CalendarObject {
		return CalendarObject{ID: NewULID(), Href: homeCal + uid + ".ics", UID: uid, ETag: `"1"`, RawCT: []byte{1, 2, 3},
			First: day(t, first), Last: day(t, last)}
	}
	june, forever, unreadable := object("june", "2026-06-01", "2026-06-05"), object("forever", "2026-05-01", ""), object("odd", "", "")
	task := object("task", "", "")
	task.NotEvent = true
	save := func(gone []string, save ...CalendarObject) func(tx *UserTx) error {
		return func(tx *UserTx) error { return tx.ChangeCalendarObjects(f.ctx, home, 0, save, gone) }
	}
	if n := f.changed(save(nil, june, forever, unreadable, task)); n != [2]int{0, 1} {
		t.Errorf("new events logged %v, want one row for their calendar", n)
	}
	if n := f.changed(save([]string{homeCal + "never.ics"})); n != [2]int{} {
		t.Errorf("removing nothing logged %v", n)
	}
	for _, c := range []struct{ from, to, want string }{
		{"2026-06-02", "2026-06-03", "forever june"},
		{"2026-06-05", "2026-06-09", "forever june"},
		{"2026-05-20", "2026-06-01", "forever june"},
		{"2026-06-06", "2026-06-09", "forever"},
		{"2090-01-01", "2090-01-02", "forever"},
		{"2026-04-01", "2026-04-30", ""},
	} {
		if got := f.between(c.from, c.to); got != c.want {
			t.Errorf("%s to %s = %q, want %q", c.from, c.to, got, c.want)
		}
	}
	f.in(func(tx *UserTx) error {
		seen, stop := 0, errors.New("stop")
		look := func(more bool, err error) error {
			seen = 0
			return tx.CalendarObjectsBetween(f.ctx, nil, *day(t, "2026-06-02"), *day(t, "2026-06-03"), func(CalendarObject) (bool, error) {
				seen++
				return more, err
			})
		}
		if err := look(false, nil); err != nil || seen != 1 {
			t.Errorf("stopped at the first: %d, %v", seen, err)
		}
		if err := look(true, stop); !errors.Is(err, stop) || seen != 1 {
			t.Errorf("an error at the first: %d, %v", seen, err)
		}
		if err := look(true, nil); err != nil || seen != 2 {
			t.Errorf("not stopped: %d, %v", seen, err)
		}
		return nil
	})
	if c := f.calendars(acct.ID)[homeCal]; c.Unreadable != 1 {
		t.Errorf("unreadable = %d, want 1", c.Unreadable)
	}

	// A new version, at another address, with bytes a text column refuses.
	june.Href, june.ETag, june.First, june.Last = homeCal+"moved.ics", "W/\"\xff\x002\"", day(t, "2026-07-01"), day(t, "2026-07-02")
	f.in(save(nil, june))
	if got := f.between("2026-06-01", "2026-06-06"); got != "forever" {
		t.Errorf("June after the move = %q", got)
	}
	f.in(func(tx *UserTx) error {
		s, err := tx.ReadCalendarSync(f.ctx, home)
		if len(s.Objects) != 4 || s.Bytes != 12 || s.Token != "" {
			t.Errorf("sync state = %+v", s)
		}
		if !slices.ContainsFunc(s.Objects, func(o CalendarObject) bool { return o.ID == june.ID && o.Href == june.Href && o.ETag == `W/"2"` }) {
			t.Errorf("the moved one is not there: %+v", s.Objects)
		}
		return err
	})

	// A mark changes the ETag, and nothing that can be seen.
	mark := CalendarObject{ID: june.ID, ETag: "marked", Mark: true}
	if n := f.changed(save(nil, mark)); n[0] != 0 {
		t.Errorf("a mark logged %v", n)
	}
	f.in(func(tx *UserTx) error {
		o, _, err := tx.GetCalendarObject(f.ctx, june.ID)
		if o.ETag != "marked" || o.Href != june.Href || !slices.Equal(o.RawCT, june.RawCT) || o.First == nil {
			t.Errorf("after the mark: %+v", o)
		}
		return err
	})

	// How a sync ends is one row when it changed, and none when it didn't.
	token := "t1"
	for i, want := range []int{1, 0} {
		if n := f.changed(func(tx *UserTx) error { return tx.FinishCalendarSync(f.ctx, home, 0, &token, CalendarOK, "") }); n != [2]int{0, want} {
			t.Errorf("finish %d logged %v", i, n)
		}
	}
	f.in(func(tx *UserTx) error {
		if err := tx.FinishCalendarSync(f.ctx, home, 0, nil, CalendarError, "x"); err != nil {
			return err
		}
		s, err := tx.ReadCalendarSync(f.ctx, home)
		if s.Token != "t1" {
			t.Errorf("a failed sync lost the token: %q", s.Token)
		}
		return err
	})

	// Off: the copy goes, and a sync that was on its way can't bring it back.
	if n := f.changed(func(tx *UserTx) error { return f.sync(tx, home, false) }); n != [2]int{0, 1} {
		t.Errorf("sync off logged %v", n)
	}
	// The fixture has one of its own in January.
	if got := f.between("2026-04-01", "2090-01-01"); got != "" {
		t.Errorf("after switching off = %q", got)
	}
	f.in(func(tx *UserTx) error {
		if err := save(nil, june)(tx); !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("storing into a calendar that is off: %v", err)
		}
		if err := tx.FinishCalendarSync(f.ctx, home, 0, &token, CalendarOK, ""); !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("finishing a calendar that is off: %v", err)
		}
		_, err := tx.ReadCalendarSync(f.ctx, home)
		if !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("reading a calendar that is off: %v", err)
		}
		return nil
	})
	f.in(func(tx *UserTx) error { return f.sync(tx, home, true) })
	// Nor when it is on again by then: what that sync knows is of the copy that is gone.
	f.in(func(tx *UserTx) error {
		if err := save(nil, june)(tx); !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("storing for a copy that is gone: %v", err)
		}
		if err := tx.FinishCalendarSync(f.ctx, home, 0, &token, CalendarOK, ""); !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("finishing for a copy that is gone: %v", err)
		}
		return nil
	})
	f.in(func(tx *UserTx) error {
		s, err := tx.ReadCalendarSync(f.ctx, home)
		if s.Generation != 1 || f.calendars(acct.ID)[homeCal].Generation != 1 {
			t.Errorf("the second copy has generation %d", s.Generation)
		}
		if s.Token != "" || len(s.Objects) != 0 {
			t.Errorf("on again, it must read everything: %+v", s)
		}
		return err
	})
}

// Every object comes once, also where a page ends between two that start together.
func TestCalendarObjectsComeInPages(t *testing.T) {
	f := newCalendarFixture(t)
	_, home := f.connected()
	const n = 2*calendarPage + 7
	var save []CalendarObject
	for i := range n {
		save = append(save, CalendarObject{ID: NewULID(), Href: fmt.Sprint(homeCal, i), UID: fmt.Sprint(i), RawCT: []byte{1},
			First: day(t, []string{"2026-06-01", "2026-06-02"}[i/(n-3)]), Last: day(t, "2026-06-03")})
	}
	f.in(func(tx *UserTx) error { return tx.ChangeCalendarObjects(f.ctx, home, 0, save, nil) })
	seen := map[string]int{}
	for _, uid := range strings.Fields(f.between("2026-06-01", "2026-06-09")) {
		seen[uid]++
	}
	if len(seen) != n {
		t.Errorf("%d of %d came", len(seen), n)
	}
	for uid, times := range seen {
		if times != 1 {
			t.Errorf("%s came %d times", uid, times)
		}
	}
}

// One request changes two calendars while a sync stores into the second: neither waits for the other
// for ever.
func TestChangingCalendarsDuringASync(t *testing.T) {
	f := newCalendarFixture(t)
	a, home := f.connected()
	work := f.calendars(a.ID)[workCal].ID
	f.in(func(tx *UserTx) error { return f.sync(tx, work, true) })
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	shown := func(tx *UserTx, id ulid.ULID) error {
		no := false
		_, err := tx.UpdateCalendar(ctx, id, CalendarPatch{Shown: &no})
		return err
	}
	started, synced := make(chan struct{}), make(chan error, 1)
	go func() {
		<-started
		synced <- f.s.UserTx(ctx, f.aID, func(tx *UserTx) error {
			return tx.ChangeCalendarObjects(ctx, work, 0, []CalendarObject{{ID: NewULID(), Href: "1", UID: "1", RawCT: []byte{1}}}, nil)
		})
	}()
	if err := f.s.UserTx(ctx, f.aID, func(tx *UserTx) error {
		if err := shown(tx, home); err != nil {
			return err
		}
		close(started)
		time.Sleep(500 * time.Millisecond) // the sync gets as far as it can
		return shown(tx, work)
	}); err != nil {
		t.Errorf("the request: %v", err)
	}
	if err := <-synced; err != nil {
		t.Errorf("the sync: %v", err)
	}
}

// A long address can be an account's name, and there can be two of it.
func TestALongFallbackName(t *testing.T) {
	f := newCalendarFixture(t)
	long := strings.Repeat("ä", 400)
	for i := range 2 {
		a := CalendarAccount{ID: NewULID(), Kind: CalendarServer, ServerURL: "https://dav.example.com/", Username: fmt.Sprint(i), SecretCT: []byte{1}}
		f.in(func(tx *UserTx) error { return tx.CreateCalendarAccount(f.ctx, a, long, nil) })
	}
}

// An ID that belongs to somebody else's event changes nothing of theirs.
func TestCalendarObjectsOfAnotherUser(t *testing.T) {
	f := newCalendarFixture(t)
	_, home := f.connected()
	mine := CalendarObject{ID: NewULID(), Href: homeCal + "1.ics", UID: "same", RawCT: []byte{1}, First: day(t, "2026-06-01"), Last: day(t, "2026-06-02")}
	f.in(func(tx *UserTx) error { return tx.ChangeCalendarObjects(f.ctx, home, 0, []CalendarObject{mine}, nil) })
	if err := f.s.UserTx(f.ctx, f.bID, func(tx *UserTx) error {
		if err := tx.CalendarObjectsBetween(f.ctx, nil, *day(t, "2026-06-01"), *day(t, "2026-06-02"), func(o CalendarObject) (bool, error) {
			t.Errorf("the other user's window has %+v", o)
			return true, nil
		}); err != nil {
			t.Error(err)
		}
		if all, err := tx.CalendarObjectsOfUID(f.ctx, "same"); err != nil || len(all) != 0 {
			t.Errorf("by UID: %+v, %v", all, err)
		}
		if _, found, err := tx.GetCalendarObject(f.ctx, mine.ID); err != nil || found {
			t.Errorf("by ID: %v, %v", found, err)
		}
		if err := tx.ChangeCalendarObjects(f.ctx, home, 0, nil, []string{mine.Href}); !errors.Is(err, ErrCalendarNotSyncing) {
			t.Errorf("removing from a stranger's calendar: %v", err)
		}
		if found, err := tx.DeleteCalendarAccount(f.ctx, home); found || err != nil {
			t.Errorf("delete: %v, %v", found, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.in(func(tx *UserTx) error {
		o, found, err := tx.GetCalendarObject(f.ctx, mine.ID)
		if !found || o.UID != "same" || o.Calendar != home {
			t.Errorf("mine is %+v, %v", o, found)
		}
		return err
	})
}

func TestCalendarLimits(t *testing.T) {
	f := newCalendarFixture(t)
	a := CalendarAccount{ID: NewULID(), Kind: CalendarServer, ServerURL: "https://dav.example.com/", Username: "ada", SecretCT: []byte{1}}
	var found []FoundCalendar
	for i := range MaxSyncedCalendars + 1 {
		found = append(found, FoundCalendar{Href: fmt.Sprintf("https://dav.example.com/%d/", i)})
	}
	f.in(func(tx *UserTx) error { return tx.CreateCalendarAccount(f.ctx, a, "x", found) })
	all, on := f.calendars(a.ID), 0
	// The fixture has one that syncs already.
	f.in(func(tx *UserTx) error {
		for _, c := range all {
			err := f.sync(tx, c.ID, true)
			if err != nil && !errors.Is(err, ErrCalendarLimit) {
				return err
			}
			if err == nil {
				on++
			}
		}
		return nil
	})
	if on != MaxSyncedCalendars-1 {
		t.Errorf("%d were switched on, want %d", on, MaxSyncedCalendars-1)
	}
	f.in(func(tx *UserTx) error {
		var err error
		for i := 0; err == nil && i < 20; i++ {
			b := a
			b.ID, b.Username = NewULID(), fmt.Sprint("user", i)
			err = tx.CreateCalendarAccount(f.ctx, b, "x", nil)
		}
		if !errors.Is(err, ErrCalendarLimit) {
			t.Errorf("without a limit on accounts: %v", err)
		}
		return nil
	})
}
