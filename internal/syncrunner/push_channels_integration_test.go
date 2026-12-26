// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package syncrunner

// Every channel is told the same (#296, ADR-075 section 3): a browser, an Android phone
// with a distributor of its own, and an iPhone behind the publisher's relay. One table,
// each case for all three.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
	"mailroom/internal/webpush"
)

// channels registers one device of each kind the way that kind registers, all with the
// same choices.
func (f *pushFixture) channels(t *testing.T, mode string, show bool) map[string]string {
	t.Helper()
	ctx := context.Background()
	out := map[string]string{}
	hash := func(s string) (h [32]byte) { copy(h[:], s+ulid.Make().String()); return h }
	if err := f.st.UserTx(ctx, f.user, func(tx *store.UserTx) error {
		in := func(name string, sid ulid.ULID) store.PushSubscriptionInput {
			out[name] = "https://" + name + ".example.com/" + sid.String()
			return store.PushSubscriptionInput{Endpoint: out[name], KeysP256dh: "k", KeysAuth: "a",
				NotifyMode: &mode, ShowMessage: &show, SessionID: &sid}
		}
		browser := ulid.Make()
		if err := tx.CreateSession(ctx, store.NewSession{ID: browser, TokenHash: hash("b")}); err != nil {
			return err
		}
		if _, err := tx.CreatePushSubscription(ctx, in("browser", browser)); err != nil {
			return err
		}
		for _, c := range []struct{ name, platform string }{{"distributor", "android"}, {"relay", "ios"}} {
			id := ulid.Make()
			if err := tx.CreateDeviceSession(ctx, store.NewDevice{ID: id, ClientID: "https://apps.example.com/m.json",
				ClientName: "Mailroom app", ClientHost: "apps.example.com", DeviceName: c.name, Platform: c.platform}); err != nil {
				return err
			}
			if err := tx.InsertDeviceTokens(ctx, id,
				store.NewDeviceToken{Kind: store.DeviceTokenAccess, Hash: hash("a"), ExpiresAt: time.Now().Add(time.Hour)},
				store.NewDeviceToken{Kind: store.DeviceTokenRefresh, Hash: hash("r"), ExpiresAt: time.Now().Add(24 * time.Hour)}); err != nil {
				return err
			}
			if _, err := tx.SetDevicePush(ctx, in(c.name, id)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// differences compares what each channel got with what the case wants.
func differences(rec *recordingSender, channels map[string]string, want string) []string {
	var bad []string
	for name, endpoint := range channels {
		var told []string
		for _, p := range rec.all[endpoint] {
			told = append(told, p.Body)
		}
		if got := strings.Join(told, " | "); got != want {
			bad = append(bad, fmt.Sprintf("%s was told %q, want %q", name, got, want))
		}
	}
	return bad
}

func TestEveryChannelIsToldTheSame(t *testing.T) {
	ctx := context.Background()
	noon := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	night := time.Date(2026, 10, 15, 23, 0, 0, 0, time.UTC)
	mail := func(n *StorePushNotifier, f *pushFixture, ids []ulid.ULID) error {
		return n.NotifyNewMail(ctx, f.user, f.account, len(ids), ids)
	}
	alert := func(urgent bool) func(*StorePushNotifier, *pushFixture, []ulid.ULID) error {
		return func(n *StorePushNotifier, f *pushFixture, _ []ulid.ULID) error {
			return n.NotifyAgentAlert(ctx, f.user, "Title", "the alert", "/#/x", urgent)
		}
	}
	reconnect := func(n *StorePushNotifier, f *pushFixture, _ []ulid.ULID) error {
		_, err := n.PushReconnectNeeded(ctx, f.user, f.account.ID, "")
		return err
	}
	const signIn = "Sign in to one of your accounts again so Mailroom can keep syncing it. Nothing is lost while you wait."

	// The batch: one from a VIP below the line, one above it, one plain.
	for _, c := range []struct {
		name     string
		mode     string
		show     bool
		at       time.Time
		allowVIP bool
		off      bool
		event    func(*StorePushNotifier, *pushFixture, []ulid.ULID) error
		want     string
	}{
		{name: "every message", mode: "all", at: noon, event: mail, want: "3 new messages in Work"},
		{name: "above the line", mode: "above_line", at: noon, event: mail, want: "1 new message in Work"},
		{name: "VIPs", mode: "vip", at: noon, event: mail, want: "1 new message in Work"},
		{name: "either", mode: "above_line_or_vip", at: noon, event: mail, want: "2 new messages in Work"},
		{name: "VIPs by name", mode: "vip", show: true, at: noon, event: mail, want: "from the boss"},
		{name: "quiet, VIPs allowed", mode: "all", at: night, allowVIP: true, event: mail, want: "1 new message in Work"},
		{name: "quiet, VIPs allowed, by name", mode: "all", show: true, at: night, allowVIP: true, event: mail, want: "from the boss"},
		{name: "quiet, nobody allowed", mode: "vip", at: night, event: mail, want: ""},
		{name: "the account is switched off", mode: "all", at: noon, off: true, event: mail, want: ""},
		{name: "security alert", mode: "vip", at: noon, event: alert(true), want: "the alert"},
		{name: "security alert in quiet hours", mode: "vip", at: night, event: alert(true), want: "the alert"},
		{name: "approval", mode: "vip", at: noon, event: alert(false), want: "the alert"},
		{name: "approval in quiet hours", mode: "all", at: night, event: alert(false), want: ""},
		{name: "reconnect", mode: "vip", at: noon, event: reconnect, want: signIn},
		{name: "reconnect in quiet hours", mode: "all", at: night, event: reconnect, want: ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newPushFixture(t)
			f.vip(t, "boss@example.com")
			ch := f.channels(t, c.mode, c.show)
			if len(ch) != 3 {
				t.Fatalf("%d channels, want 3", len(ch))
			}
			ids := []ulid.ULID{
				f.written(t, "Boss", "boss@example.com", "from the boss", f64(0.1)),
				f.written(t, "News", "news@example.com", "important news", f64(0.9)),
				f.written(t, "Shop", "shop@example.com", "a sale", f64(0.1)),
			}
			f.quiet(t, store.QuietHours{Enabled: true, Start: 22 * 60, End: 7 * 60, Days: 127, Timezone: "UTC", AllowVIP: c.allowVIP})
			f.account.NotifyPush = !c.off
			rec := &recordingSender{sent: map[string]string{}}
			n := NewStorePushNotifier(f.st, rec, discardLogger()).WithClock(func() time.Time { return c.at })
			if err := c.event(n, f, ids); err != nil {
				t.Fatal(err)
			}
			for _, d := range differences(rec, ch, c.want) {
				t.Error(d)
			}
		})
	}
}

// The control for the table above: a channel that sends by itself, past the shared
// decision, is noticed.
func TestAChannelOfItsOwnIsNoticed(t *testing.T) {
	f := newPushFixture(t)
	ch := f.channels(t, "all", false)
	ids := []ulid.ULID{f.message(t, "news@example.com", f64(0.9))}
	f.quiet(t, store.QuietHours{Enabled: true, Start: 22 * 60, End: 7 * 60, Days: 127, Timezone: "UTC"})
	rec := f.record(t, time.Date(2026, 10, 15, 23, 0, 0, 0, time.UTC), ids, webpush.Delivered)
	if d := differences(rec, ch, ""); len(d) != 0 {
		t.Fatalf("before the bypass: %v", d)
	}
	if _, err := rec.Send(context.Background(), webpush.Subscription{Endpoint: ch["relay"]}, []byte(`{"body":"1 new message in Work"}`)); err != nil {
		t.Fatal(err)
	}
	if d := differences(rec, ch, ""); len(d) != 1 {
		t.Errorf("a notification sent past the decision in quiet hours: %v, want one difference", d)
	}
}
