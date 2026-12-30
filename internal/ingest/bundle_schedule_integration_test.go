// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

// SCHEDULED BUNDLES (#336, ADR-083): new mail in a bundle with a schedule stays out of the
// Inbox, its counts and the push until the time, and out of nothing else. A VIP's mail
// never waits, nor does mail that was filed by hand.

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/bundledelivery"
	"mailroom/internal/store"
	"mailroom/internal/weekly"
)

func (f *fixture) schedule(t *testing.T, area ulid.ULID, s *weekly.Time) {
	t.Helper()
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		found, err := tx.UpdateArea(ctx, area, store.AreaPatch{SetSchedule: true, Schedule: s})
		if err == nil && !found {
			t.Fatal("no such area")
		}
		return err
	})
}

func (f *fixture) tx(t *testing.T, fn func(context.Context, *store.UserTx) error) {
	t.Helper()
	ctx := context.Background()
	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error { return fn(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
}

// deskState is what the Inbox says about one area: its rows, its count, how many wait.
func (f *fixture) deskState(t *testing.T, area ulid.ULID) (rows, count, held int) {
	t.Helper()
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		yes, no := true, false
		ids, total, err := tx.QueryEmails(ctx, store.EmailQuery{InArea: &area, OnDesk: &yes, Snoozed: &no, Limit: 50, LimitSet: true})
		if err != nil {
			return err
		}
		if total != len(ids) {
			t.Errorf("total %d for %d ids", total, len(ids))
		}
		rows = len(ids)
		sum, err := tx.AreaSummary(ctx, store.DeskScope{Threshold: 0.5})
		if err != nil {
			return err
		}
		for _, c := range sum {
			if c.AreaID != nil && *c.AreaID == area {
				count = c.Surface + c.Drawer + c.Unscored
			}
		}
		snap, err := tx.DeskSnapshot(ctx, store.DeskSnapshotQuery{Scope: store.DeskScope{Threshold: 0.5}})
		if err != nil {
			return err
		}
		for _, c := range snap.Summary {
			if c.AreaID != nil && *c.AreaID == area && c.Surface+c.Drawer+c.Unscored != count {
				t.Errorf("the snapshot counts %+v, the summary %d", c, count)
			}
		}
		h, err := tx.HeldCounts(ctx, store.DeskScope{})
		held = h[area]
		return err
	})
	return rows, count, held
}

func (f *fixture) wantDesk(t *testing.T, when string, area ulid.ULID, shown, held int) {
	t.Helper()
	if r, c, h := f.deskState(t, area); r != shown || c != shown || h != held {
		t.Errorf("%s: %d rows, count %d, %d waiting; want %d, %d, %d", when, r, c, h, shown, shown, held)
	}
}

type told struct {
	name string
	ids  []ulid.ULID
}

type fakeNotifier struct{ calls []told }

func (n *fakeNotifier) NotifyBundle(_ context.Context, _, _ ulid.ULID, name string, ids []ulid.ULID) error {
	n.calls = append(n.calls, told{name, ids})
	return nil
}

func (f *fixture) runDelivery(t *testing.T, n bundledelivery.Notifier, now time.Time) {
	t.Helper()
	w := bundledelivery.NewWorker(f.st, n, nil).WithClock(func() time.Time { return now })
	if err := w.Handle(context.Background(), store.Job{UserID: &f.userID}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) deliveryJobs(t *testing.T) int {
	return f.scalar(t, `SELECT count(*) FROM app.jobs WHERE user_id=$1 AND kind='bundle_deliver' AND state='pending'`, f.userID.String())
}

func TestScheduledBundleWaitsAndIsDelivered(t *testing.T) {
	f := newFixture(t)
	news := f.bundle(t, "Letters", true, addrMember("news@example.com"), addrMember("vip@example.com"))
	f.makeVIP(t, "vip@example.com")
	first := f.ingestBundled(t, "News <news@example.com>")
	if first.BundleQuiet {
		t.Error("without a schedule, a bundle that notifies was quiet")
	}
	// Two hours from now, so that the test decides when.
	local := time.Now().UTC().Add(2 * time.Hour)
	at := weekly.Time{Minute: local.Hour()*60 + local.Minute(), Days: weekly.AllDays, Zone: "UTC"}
	f.schedule(t, news.ID, &at)
	if n := f.deliveryJobs(t); n != 1 {
		t.Fatalf("%d delivery jobs, want 1", n)
	}
	f.wantDesk(t, "what was there before the schedule stays", news.ID, 1, 0)

	emails := f.changeCount(t, "Email", "updated")
	held := f.ingestBundled(t, "News <news@example.com>")
	f.ingestBundled(t, "News <news@example.com>")
	if !held.BundleQuiet {
		t.Error("a message that waits was not kept out of the push")
	}
	f.wantDesk(t, "before the time", news.ID, 1, 2)
	if vip := f.ingestBundled(t, "Vip <vip@example.com>"); vip.BundleQuiet {
		t.Error("a VIP's message was kept out of the push")
	}
	f.wantDesk(t, "a VIP's message does not wait", news.ID, 2, 2)

	// Waiting is not hiding: the same question without "in the Inbox" finds it.
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		ids, _, err := tx.QueryEmails(ctx, store.EmailQuery{InArea: &news.ID, Limit: 50, LimitSet: true})
		// Five with the VIP's first message, which is in Archive.
		if len(ids) != 5 {
			t.Errorf("outside the Inbox %d messages are found, want 5", len(ids))
		}
		return err
	})

	n := &fakeNotifier{}
	f.runDelivery(t, n, time.Now())
	f.wantDesk(t, "a job that is early", news.ID, 2, 2)

	areas := f.changeCount(t, "Area", "updated")
	due := time.Now().Add(26 * time.Hour) // a day late: the server was down
	f.runDelivery(t, n, due)
	f.wantDesk(t, "after the time", news.ID, 4, 0)
	if len(n.calls) != 1 || n.calls[0].name != "Letters" || len(n.calls[0].ids) != 2 {
		t.Fatalf("told %+v, want one notification about the 2 that waited", n.calls)
	}
	if got := f.changeCount(t, "Area", "updated") - areas; got != 1 {
		t.Errorf("%d Area change rows for a delivery, want 1", got)
	}
	if got := f.changeCount(t, "Email", "updated") - emails; got != 0 {
		t.Errorf("a delivery wrote %d Email change rows, want 0", got)
	}
	f.runDelivery(t, n, due)
	if len(n.calls) != 1 {
		t.Error("the same job a second time told the devices again")
	}
}

func TestScheduledBundleWithoutNotificationsIsSilent(t *testing.T) {
	f := newFixture(t)
	news := f.bundle(t, "Quiet letters", false, addrMember("news@example.com"))
	f.schedule(t, news.ID, &weekly.Time{Minute: 60, Days: weekly.AllDays, Zone: "UTC"})
	f.ingestBundled(t, "News <news@example.com>")
	n := &fakeNotifier{}
	f.runDelivery(t, n, time.Now().Add(26*time.Hour))
	f.wantDesk(t, "after the time", news.ID, 1, 0)
	if len(n.calls) != 0 {
		t.Errorf("told %+v, want nothing", n.calls)
	}
}

func TestScheduledBundleLetsGo(t *testing.T) {
	f := newFixture(t)
	news := f.bundle(t, "Letters", false, addrMember("news@example.com"))
	at := &weekly.Time{Minute: 60, Days: weekly.AllDays, Zone: "UTC"}
	f.schedule(t, news.ID, at)
	f.ingestBundled(t, "News <news@example.com>")
	f.wantDesk(t, "waiting", news.ID, 0, 1)
	f.schedule(t, news.ID, nil)
	f.wantDesk(t, "the schedule was turned off", news.ID, 1, 0)

	f.schedule(t, news.ID, at)
	f.wantDesk(t, "turned on again: what is in the Inbox stays", news.ID, 1, 0)
	f.ingestBundled(t, "News <news@example.com>")
	f.wantDesk(t, "a new one waits", news.ID, 1, 1)

	// "Show now".
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		d, found, err := tx.DeliverBundle(ctx, news.ID, time.Now())
		if !found || d.Messages != 1 {
			t.Errorf("show now: found %v, %d messages, want 1", found, d.Messages)
		}
		return err
	})
	f.wantDesk(t, "after Show now", news.ID, 2, 0)

	// Filed by hand into a scheduled bundle: the person just put it there.
	other := f.bundle(t, "Other", false, addrMember("other@example.com"))
	f.schedule(t, other.ID, at)
	plain := f.ingestBundled(t, "Friend <friend@example.com>")
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		_, _, err := tx.ApplyEmailUpdate(ctx, plain.MessageID, store.EmailUpdate{AddLabelIDs: []ulid.ULID{other.LabelID}})
		return err
	})
	f.wantDesk(t, "filed by hand", other.ID, 1, 0)

	// Moved to a list while it waits, with a schedule still on two bundles.
	list := f.bundle(t, "Reading", false)
	away := f.ingestBundled(t, "News <news@example.com>")
	f.wantDesk(t, "waiting again", news.ID, 2, 1)
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		_, _, err := tx.ApplyEmailUpdate(ctx, away.MessageID, store.EmailUpdate{
			AddLabelIDs: []ulid.ULID{list.LabelID}, RemoveLabelIDs: []ulid.ULID{news.LabelID}})
		return err
	})
	f.wantDesk(t, "moved to an area without a schedule", list.ID, 1, 0)

	// Taken out of the bundle while it waits: it does not wait anywhere else.
	waiting := f.ingestBundled(t, "News <news@example.com>")
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		_, _, err := tx.ApplyEmailUpdate(ctx, waiting.MessageID, store.EmailUpdate{RemoveLabelIDs: []ulid.ULID{news.LabelID}})
		return err
	})
	f.wantDesk(t, "taken out of the bundle", news.ID, 2, 0)
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		yes := true
		ids, _, err := tx.QueryEmails(ctx, store.EmailQuery{OnDesk: &yes, Limit: 50, LimitSet: true})
		for _, id := range ids {
			if id == waiting.MessageID {
				return err
			}
		}
		t.Error("a message taken out of a scheduled bundle is not in the Inbox")
		return err
	})
}

// A bundle that archives after one day and comes in once a week: its mail must not be
// archived the moment it is shown.
func TestScheduledBundleIsNotArchivedOnDelivery(t *testing.T) {
	f := newFixture(t)
	news := f.bundle(t, "Letters", false, addrMember("news@example.com"))
	res := f.ingestBundled(t, "News <news@example.com>")
	due := func(age time.Duration) int {
		t.Helper()
		if _, err := f.super.Exec(context.Background(), `UPDATE app.messages SET received_at = now() - $2::interval, line_side = 'drawer' WHERE id = $1`,
			res.MessageID.String(), age.String()); err != nil {
			t.Fatal(err)
		}
		var n int
		f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
			r, err := tx.DrawerReport(ctx, time.Now())
			for _, a := range r.Areas {
				if a.AreaID != nil && *a.AreaID == news.ID {
					n = a.Candidates + a.Excluded.NoArchiveFolder
				}
			}
			return err
		})
		return n
	}
	one := 1
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		_, err := tx.UpdateArea(ctx, news.ID, store.AreaPatch{SetAutoArchiveDays: true, AutoArchiveDays: &one})
		return err
	})
	if n := due(6 * 24 * time.Hour); n != 1 {
		t.Fatalf("control: %d old enough without a schedule, want 1", n)
	}
	if _, err := f.super.Exec(context.Background(), `UPDATE app.messages SET held_on_arrival = true WHERE id = $1`, res.MessageID.String()); err != nil {
		t.Fatal(err)
	}
	if n := due(6 * 24 * time.Hour); n != 0 {
		t.Errorf("%d old enough six days after a wait, want 0", n)
	}
	if n := due(9 * 24 * time.Hour); n != 1 {
		t.Errorf("%d old enough after nine days, want 1", n)
	}
}

func TestScheduleNeedsABundleAndGoesWithIt(t *testing.T) {
	f := newFixture(t)
	at := &weekly.Time{Minute: 60, Days: weekly.AllDays, Zone: "UTC"}
	news := f.bundle(t, "Letters", false)
	list := store.AreaPresentationList
	f.schedule(t, news.ID, at)
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		_, err := tx.UpdateArea(ctx, news.ID, store.AreaPatch{Presentation: &list})
		return err
	})
	f.tx(t, func(ctx context.Context, tx *store.UserTx) error {
		v, err := tx.GetAreas(ctx, []ulid.ULID{news.ID})
		if err != nil {
			return err
		}
		if v[0].Schedule != nil || v[0].DeliveredThrough != nil {
			t.Errorf("a list kept its schedule: %+v", v[0])
		}
		if _, err := tx.UpdateArea(ctx, news.ID, store.AreaPatch{SetSchedule: true, Schedule: at}); err == nil {
			t.Error("a list took a schedule")
		}
		return nil
	})
}
