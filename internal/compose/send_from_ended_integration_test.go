// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package compose

import (
	"context"
	"strings"
	"testing"

	"mailroom/internal/store"
)

// A message that waits is checked again when its time comes (#17, ADR-084): the right to send
// from its address can have ended, or belong to another account by then.
func TestAWaitingMessageNeedsTheRightWhenItGoes(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change string
		sent   bool
	}{
		"nothing changed": {`SELECT $1::text, $2::text, $3::text`, true},
		"revoked":         {`UPDATE app.identities SET enabled = false, revoked_at = now() WHERE id = $1::text AND $2::text <> $3::text`, false},
		"another account's": {`WITH a AS (INSERT INTO app.accounts (id, user_id, name, imap_host, smtp_host, credentials_ct, credentials_dek)
			SELECT $3::text, $2::text, 'other', 'mail.example.net', 'smtp.example.net', '\x00', credentials_dek FROM app.accounts WHERE user_id = $2::text)
			UPDATE app.identities SET account_id = $3::text WHERE id = $1::text`, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSendGateFixture(t)
			sender := &fakeSender{}
			w := NewSendWorker(f.st, f.blobs, fakeKeys{}, sender, nil)
			sub := f.seedSubmission(t, f.seedMessage(t, "one", []byte("Subject: one\r\n\r\nx\r\n")), "them@example.net")
			if _, err := f.super.Exec(ctx, c.change, f.identity.String(), f.userID.String(), store.NewULID().String()); err != nil {
				t.Fatal(err)
			}
			if err := w.Handle(ctx, f.job(sub)); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			got := f.getSubmission(t, sub)
			if c.sent {
				if got.State != store.SubmissionSent || sender.callCount() != 1 {
					t.Fatalf("state %s, %d calls", got.State, sender.callCount())
				}
				return
			}
			if got.State != store.SubmissionFailed || !strings.Contains(got.SMTPResponse, "no longer send from this address") || sender.callCount() != 0 {
				t.Errorf("state %s, %q, %d calls", got.State, got.SMTPResponse, sender.callCount())
			}
			var used int
			if err := f.super.QueryRow(ctx, `SELECT COALESCE(sum(sent_count), 0) FROM app.outbound_ledger WHERE account_id = $1`, f.account.String()).Scan(&used); err != nil {
				t.Fatal(err)
			}
			if used != 0 {
				t.Errorf("it counts toward the day's limit: %d", used)
			}
		})
	}
}
