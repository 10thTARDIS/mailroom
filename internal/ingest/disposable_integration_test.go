// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// Mail to a disposable address that is turned off goes to Trash (#17, ADR-084), and every
// other line of the table is a message that must stay in the Inbox.
func TestMailToATurnedOffDisposableAddress(t *testing.T) {
	f, _, _ := blockFixture(t)
	ctx := context.Background()
	add := func(address string, on bool) {
		t.Helper()
		if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
			_, err := tx.CreateDisposableAddress(ctx, store.DisposableAddress{ID: store.NewULID(), AccountID: f.accountID, Address: address, Enabled: on}, false)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	tag := ulid.Make().String()
	domain := "own" + tag + ".example"
	if err := f.st.UserTx(ctx, f.userID, func(tx *store.UserTx) error {
		_, err := tx.CreateIdentity(ctx, store.IdentityRow{AccountID: f.accountID, Kind: store.IdentityWildcard, Domain: domain, Enabled: true})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	add("shop.off@"+domain, false)
	add("bank.off@"+domain, false)
	add("shop.on@"+domain, true)

	for i, c := range []struct {
		name, headers string
		trashed       bool
	}{
		{"to it", "To: shop.off@" + domain, true},
		{"written in capitals", "To: Shop.OFF@" + domain, true},
		{"a copy to it", "To: list@elsewhere.example\r\nCc: shop.off@" + domain, true},
		{"only in the trace: a blind copy", "To: undisclosed@elsewhere.example\r\nDelivered-To: shop.off@" + domain, true},
		{"the trace names the mailbox behind the domain", "To: shop.off@" + domain + "\r\nDelivered-To: me@" + domain, true},
		{"to two that are off", "To: shop.off@" + domain + ", bank.off@" + domain, true},
		{"to one that is on", "To: shop.on@" + domain, false},
		{"to one Mailroom did not make", "To: other@" + domain, false},
		{"also written to another of their addresses", "To: shop.off@" + domain + "\r\nCc: me@" + domain, false},
		{"also to one that is on", "To: shop.off@" + domain + ", shop.on@" + domain, false},
	} {
		id := ulid.Make().String()
		raw := []byte("From: Sender <s" + id + "@store.example>\r\n" + c.headers + "\r\nSubject: Offer\r\nMessage-ID: <" + id + "@store.example>\r\nDate: Mon, 02 Mar 2026 10:00:00 +0000\r\n\r\nHello " + id + "\r\n")
		res, err := f.ing.Ingest(ctx, f.userID, f.dek, f.dekID, raw, f.prov(f.mailboxA, int64(100+i), nil))
		if err != nil || !res.Created {
			t.Fatalf("%s: %+v %v", c.name, res, err)
		}
		trashed := f.scalar(t, `SELECT (trashed_at IS NOT NULL)::int FROM app.messages WHERE id = $1`, res.MessageID.String()) == 1
		if trashed != c.trashed || res.Blocked != c.trashed || f.inView(t, f.mailboxA, res.MessageID) == c.trashed {
			t.Errorf("%s: trashed %v, no notification %v, want %v", c.name, trashed, res.Blocked, c.trashed)
		}
	}
}
