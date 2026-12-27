// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// A forged message "from" the user is no proof that they wrote to anybody, and
// repair-contacts forgets such an address only when it is asked to, with --apply,
// and only when it could read everything.
func TestRepairContactsClearsUnproven(t *testing.T) {
	h := newUntangleHarness(t)
	ctx := context.Background()
	root := t.TempDir()
	keyFile := filepath.Join(root, "key")
	if err := os.WriteFile(keyFile, []byte(hex.EncodeToString(ptTestMaster)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAILROOM_DATABASE_URL", os.Getenv("MAILROOM_TEST_APP_URL"))
	t.Setenv("MAILROOM_MASTER_KEY_FILE", keyFile)
	t.Setenv("MAILROOM_BLOB_ROOT", filepath.Join(root, "blobs"))
	// The settings must name a way to sign in. Nothing here listens.
	t.Setenv("MAILROOM_DEV_AUTH_SUBJECT", "ada")
	t.Setenv("MAILROOM_DEV_AUTH_I_UNDERSTAND", "this-instance-has-no-authentication")
	d := &deps{log: quietDeleteUserLogger(), keys: fakeKeyProvider{key: ptTestMaster}, store: h.store, close: func() {}}

	tag := "repair-" + strings.ToLower(store.NewULID().String())
	s := newNudgeSeed(t, h, tag)
	uid, err := parseUserID(s.user)
	if err != nil {
		t.Fatal(err)
	}
	dek, err := crypto.DeriveKey(ptTestMaster, uid[:], syncrunner.MailBlobInfoV1)
	if err != nil {
		t.Fatal(err)
	}
	me := "me-" + tag + "@example.com"
	mail := func(to, extra string) {
		ptSeedMessage(t, ctx, d, h.super, uid, dek, []byte("From: "+me+"\r\nTo: "+to+"\r\n"+extra+"Subject: "+to+"\r\nMessage-ID: <"+to+">\r\n\r\nhi\r\n"))
	}
	mail("friend@example.org", "")
	mail("lookalike@example.org", "Received: from a.example.net by b.example.net; Mon, 12 Jul 2026 10:00:00 +0000\r\n")
	for _, a := range []string{"friend@example.org", "lookalike@example.org", "gone@example.org"} {
		cid := store.NewULID().String()
		s.exec(`INSERT INTO app.contacts (id, user_id, display_name) VALUES ($1,$2,'')`, cid, s.user)
		s.exec(`INSERT INTO app.contact_addresses (id, user_id, contact_id, address, outbound_count) VALUES ($1,$2,$3,$4,7)`,
			store.NewULID().String(), s.user, cid, a)
	}
	check := func(step, want string, args ...string) {
		t.Helper()
		if err := runRepairContacts(ctx, append([]string{"--user-id", s.user}, args...)); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		var got string
		if err := h.super.QueryRow(ctx, `SELECT string_agg(outbound_count::text, ' ' ORDER BY address) FROM app.contact_addresses WHERE user_id = $1`, s.user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want { // friend, gone, lookalike
			t.Errorf("%s: %s, want %s", step, got, want)
		}
	}
	check("report", "7 7 7")
	check("report of clearing", "7 7 7", "--clear-unproven")
	check("repair", "1 7 7", "--apply")

	// A message that cannot be read may be the one that was written to them.
	lost := s.add(nmsg{thread: s.thread(), daysAgo: 1, from: me, to: "gone@example.org", subject: "lost", body: "x", msgID: "<lost@x>"})
	check("something unreadable", "1 7 7", "--apply", "--clear-unproven")
	s.exec(`DELETE FROM app.messages WHERE id = $1`, lost)
	check("clear", "1 0 0", "--apply", "--clear-unproven")
}
