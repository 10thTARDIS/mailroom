// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package syncrunner

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// A scheduled bundle's delivery (ADR-083) is one notification for a device, by its own
// choice and quiet hours.
func TestNotifyBundle(t *testing.T) {
	f := newPushFixture(t)
	high := 0.95
	ids := []ulid.ULID{f.message(t, "a@example.com", nil), f.message(t, "b@example.com", &high)}
	all, above, vip := f.device(t, "all", "all"), f.device(t, "above", "above_line"), f.device(t, "vip", "vip")
	f.exec(t, `UPDATE app.push_subscriptions SET show_message = true WHERE endpoint = $1`, all)
	send := func(ids []ulid.ULID) *recordingSender {
		t.Helper()
		s := &recordingSender{sent: map[string]string{}}
		p := NewStorePushNotifier(f.st, s, nil).WithClock(func() time.Time { return time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC) })
		if err := p.NotifyBundle(context.Background(), f.user, ulid.Make(), "Letters", ids); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := send(ids)
	if len(s.all[all]) != 1 || s.sent[all] != "2 new messages in Letters" {
		t.Errorf("every message: %+v", s.all[all])
	}
	if s.sent[above] != "1 new message in Letters" {
		t.Errorf("important only: %q", s.sent[above])
	}
	if len(s.all[vip]) != 0 {
		t.Errorf("VIPs only: told %+v", s.all[vip])
	}
	if s := send(nil); len(s.sent) != 0 {
		t.Errorf("nothing came in, and %v was sent", s.sent)
	}
	q := store.QuietHours{Enabled: true, Start: 11 * 60, End: 13 * 60, Days: 0x7f, Timezone: "UTC", AllowVIP: true}
	if err := f.st.UserTx(context.Background(), f.user, func(tx *store.UserTx) error {
		return tx.UpdateDeskPreferences(context.Background(), store.DeskPreferencesPatch{QuietHours: &q})
	}); err != nil {
		t.Fatal(err)
	}
	if s := send(ids); len(s.sent) != 0 {
		t.Errorf("quiet hours: %v was sent", s.sent)
	}
}
