// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/compose"
	"mailroom/internal/store"
)

type recordedAlert struct {
	title, body, url string
	urgent           bool
}

type deviceAlertSink struct{ got []recordedAlert }

func (f *deviceAlertSink) NotifyAgentAlert(_ context.Context, _ ulid.ULID, title, body, url string, urgent bool) error {
	f.got = append(f.got, recordedAlert{title, body, url, urgent})
	return nil
}

// A DEVICE EVENT TELLS THE USER (ADR-061 section 5): the event's audit row
// queues one alert job in the same transaction; running it emails the user's
// own address (drafted and submitted, once, whatever the retries) and pushes
// to their devices, urgent. A sign-out the user made queues nothing. With no
// address that can send, the push still goes.
func TestDeviceAlertEmailsAndPushes(t *testing.T) {
	h := newComposeHarness(t)
	alerts := &deviceAlertSink{}
	h.api = New(h.store, WithComposer(compose.NewComposer(h.blobs, fakeKeys{}, 0)), WithAlertNotifier(alerts))
	ctx := context.Background()
	u := seedAPIUser(t, h.super, "devalert-"+store.NewULID().String())
	seedSendable(t, h.super, u, "owner@example.com", "")

	sessionID := store.NewULID()
	if _, err := h.super.Exec(ctx, `INSERT INTO app.sessions (id, user_id, kind, client_id, client_name, client_host, device_name, platform)
		VALUES ($1,$2,'app','https://apps.example.com/ios.json','Mailroom for iPhone','apps.example.com','Kitchen iPad','ios')`,
		sessionID.String(), u.UserID.String()); err != nil {
		t.Fatal(err)
	}
	audit := func(action string) {
		t.Helper()
		if err := h.store.UserTx(ctx, u.UserID, func(tx *store.UserTx) error {
			return tx.AuditDevice(ctx, action, sessionID, map[string]any{})
		}); err != nil {
			t.Fatal(err)
		}
	}
	jobs := func() []store.Job {
		t.Helper()
		rows, err := h.super.Query(ctx, `SELECT id, user_id, payload FROM app.jobs WHERE kind = $1 AND user_id = $2 ORDER BY id`,
			store.DeviceAlertJobKind, u.UserID.String())
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []store.Job
		for rows.Next() {
			var id, uid string
			var p []byte
			if err := rows.Scan(&id, &uid, &p); err != nil {
				t.Fatal(err)
			}
			user := ulid.MustParse(uid)
			out = append(out, store.Job{ID: ulid.MustParse(id), UserID: &user, Kind: store.DeviceAlertJobKind, Payload: p})
		}
		return out
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := h.super.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	audit(store.DeviceAuditSignOut) // the user's own sign-out: no alert
	if n := len(jobs()); n != 0 {
		t.Fatalf("a sign-out queued %d alerts", n)
	}
	audit(store.DeviceAuditSignIn)
	js := jobs()
	if len(js) != 1 {
		t.Fatalf("a sign-in queued %d alerts, want 1", len(js))
	}
	run := h.api.DeviceAlertHandler(nil)
	for i := 0; i < 2; i++ { // a retried job sends nothing twice
		if err := run(ctx, js[0]); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if n := count(`SELECT count(*) FROM app.submissions WHERE user_id = $1 AND idempotency_key LIKE 'device-alert:%'`, u.UserID.String()); n != 1 {
		t.Errorf("submissions = %d, want 1", n)
	}
	if n := count(`SELECT count(*) FROM app.messages WHERE user_id = $1 AND subject = 'Mailroom: Mailroom for iPhone was signed in'`, u.UserID.String()); n != 1 {
		t.Errorf("notice messages = %d, want 1 (no second draft on a retry)", n)
	}
	var env string
	if err := h.super.QueryRow(ctx, `SELECT from_address || ' ' || array_to_string(envelope_to, ',') FROM app.submissions
		WHERE user_id = $1 AND idempotency_key LIKE 'device-alert:%'`, u.UserID.String()).Scan(&env); err != nil {
		t.Fatal(err)
	}
	if env != "owner@example.com owner@example.com" {
		t.Errorf("from and to = %q, want the user's own address both ways", env)
	}
	if len(alerts.got) == 0 || !alerts.got[0].urgent || alerts.got[0].url != devicesAlertURL ||
		alerts.got[0].title != "A new device signed in" || strings.Contains(alerts.got[0].body, "Kitchen iPad") {
		t.Errorf("push = %+v", alerts.got)
	}

	// No address that can send: the push still goes, and no mail is drafted.
	if _, err := h.super.Exec(ctx, `UPDATE app.identities SET enabled = false WHERE user_id = $1`, u.UserID.String()); err != nil {
		t.Fatal(err)
	}
	audit(store.DeviceAuditReuse)
	js = jobs()
	before := len(alerts.got)
	if err := run(ctx, js[len(js)-1]); err != nil {
		t.Fatal(err)
	}
	if len(alerts.got) != before+1 {
		t.Error("with no sending address the push was not sent")
	}
	if n := count(`SELECT count(*) FROM app.submissions WHERE user_id = $1 AND idempotency_key LIKE 'device-alert:%'`, u.UserID.String()); n != 1 {
		t.Errorf("submissions after a no-address alert = %d, want still 1", n)
	}
}
