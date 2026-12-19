// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

// smime-report against a real database and blob store: the walk reads only the
// right user's mail through RLS, counts each form once, reports examined and
// unreadable, and writes nothing.

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

func TestSMIMEReportWalksOneUsersMail(t *testing.T) {
	h := newUntangleHarness(t)
	ctx := context.Background()
	t.Setenv("MAILROOM_BLOB_ROOT", t.TempDir())
	d := &deps{log: quietDeleteUserLogger(), keys: fakeKeyProvider{key: ptTestMaster}, store: h.store, close: func() {}}

	userID := seedUntangleUser(t, h.super, "smime-"+store.NewULID().String())
	other := seedUntangleUser(t, h.super, "smime-other-"+store.NewULID().String())
	dekFor := func(u ulid.ULID) []byte {
		k, err := crypto.DeriveKey(ptTestMaster, u[:], syncrunner.MailBlobInfoV1)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	cases := smimeCases()
	for _, c := range cases {
		ptSeedMessage(t, ctx, d, h.super, userID, dekFor(userID), c.raw)
	}
	// Another user's S/MIME message must not reach this user's count.
	ptSeedMessage(t, ctx, d, h.super, other, dekFor(other), cases[0].raw)

	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	agg := newSMIMEAgg()
	if err := smimeScanUser(ctx, d, blobs, userID, dekFor(userID), 3, agg); err != nil {
		t.Fatal(err)
	}
	if agg.examined != len(cases) || agg.unreadable != 0 || agg.unparsable != 0 {
		t.Errorf("examined/unreadable/unparsable = %d/%d/%d, want %d/0/0", agg.examined, agg.unreadable, agg.unparsable, len(cases))
	}
	if agg.enveloped != 3 || agg.signedOp != 2 || agg.otherMIME != 1 || agg.detached != 2 || agg.smime != 8 {
		t.Errorf("counts = %+v", agg)
	}
	if agg.byYear["2023"] != 8 {
		t.Errorf("byYear = %v, want 8 in 2023 (Date header)", agg.byYear)
	}

	var n int
	if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.messages WHERE user_id = $1`, userID.String()).Scan(&n); err != nil || n != len(cases) {
		t.Errorf("messages after the report = %d (%v), want %d", n, err, len(cases))
	}
}
