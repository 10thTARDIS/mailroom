// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mime"
	"mailroom/internal/store"
)

// unsubscribe-report (#390) against a real Postgres: it reads messages through
// the same list-key SQL the clean-up ranking groups by, classifies them from
// fixture blobs through the real MIME parser, and WRITES NOTHING: the message
// and change_log row counts are the same after as before.
func TestUnsubscribeReportReadsAndWritesNothing(t *testing.T) {
	h := newUntangleHarness(t)
	tag := "unsub-" + strings.ToLower(store.NewULID().String())
	s := newNudgeSeed(t, h, tag)
	me := "me-" + tag + "@example.com"
	th := s.thread()

	covered := unsubAR(arPassSnd) + unsubSig("sender.example", unsubAllHeaders) + hdrHTTPS + hdrOneClk
	s.add(nmsg{thread: th, daysAgo: 3, from: "a@news.example", to: me, subject: "a", body: "a", msgID: "<a@x>", extraHeaders: covered})
	idB := s.add(nmsg{thread: th, daysAgo: 2, from: "b@news.example", to: me, subject: "b", body: "b", msgID: "<b@x>", extraHeaders: hdrMailto})
	s.add(nmsg{thread: th, daysAgo: 1, from: "c@news.example", to: me, subject: "c", body: "c", msgID: "<c@x>", draft: true})
	s.exec(`UPDATE app.messages SET list_id = $1 WHERE id = $2`, `"News" <News.List@Lists.Example.com>`, idB)

	ctx := context.Background()
	uid := ulid.MustParse(s.user)
	counts := func() (msgs, log int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, `SELECT (SELECT count(*) FROM app.messages WHERE user_id=$1),
		                                        (SELECT count(*) FROM app.change_log WHERE user_id=$1)`, s.user).Scan(&msgs, &log); err != nil {
			t.Fatalf("count: %v", err)
		}
		return
	}
	m0, l0 := counts()

	var all []store.UnsubRef
	var after ulid.ULID
	for {
		var page []store.UnsubRef
		if err := h.store.UserTx(ctx, uid, func(tx *store.UserTx) error {
			var e error
			page, e = tx.UnsubRefsAfter(ctx, after, 2)
			return e
		}); err != nil {
			t.Fatalf("walk: %v", err)
		}
		if len(page) == 0 {
			break
		}
		all = append(all, page...)
		after = page[len(page)-1].ID
	}
	if len(all) != 3 {
		t.Fatalf("walked %d messages, want 3", len(all))
	}

	agg := newUnsubAgg()
	for _, r := range all {
		raw, err := s.reader()(ctx, r.ContentHash)
		if err != nil {
			t.Fatalf("blob: %v", err)
		}
		msg, err := mime.ParseBytes(raw)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		// The seeded Authentication-Results id is a trusted one for this test.
		agg.addMessage(r, msg, raw, unsubTrustedIDs)
	}
	if agg.skipped != 1 || agg.examined != 2 {
		t.Errorf("examined/skipped = %d/%d, want 2/1 (the draft is skipped)", agg.examined, agg.skipped)
	}
	if agg.msgs[formOneClickCovered] != 1 || agg.msgs[formMailtoOnly] != 1 {
		t.Errorf("messages by form = %v, want one covered and one mailto-only", agg.msgs)
	}
	// B is keyed by the ranking's list key, normalized by the same SQL.
	if agg.senders["list:news.list.lists.example.com"] == nil || agg.senders["address:a@news.example"] == nil {
		t.Errorf("sender keys = %v", agg.senders)
	}
	if m1, l1 := counts(); m1 != m0 || l1 != l0 {
		t.Errorf("the report wrote: messages %d -> %d, change_log %d -> %d", m0, m1, l0, l1)
	}
}
