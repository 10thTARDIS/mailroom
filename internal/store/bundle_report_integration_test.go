// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

// bundle-report's read (#330): the sender key is the clean-up ranking's key, the
// same mail is excluded, the user's own behavior comes through, and the read
// writes nothing (no row changes and no change_log row).

import (
	"context"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func TestBundleReportRowsAgreeWithTheRankingAndWriteNothing(t *testing.T) {
	h := newHarness(t)
	st := h.appStore()
	ctx := context.Background()
	user := seedStatUser(t, h)
	ids := seedStatMsgs(t, h, user, []statMsg{
		{from: "a@news.example", listID: "Weekly <Weekly.News.Example>", unsub: true, daysOld: 1},
		{from: "b@news.example", listID: "<weekly.news.example>", daysOld: 1},
		{from: "solo@shop.example", daysOld: 1, seen: true},
		{from: "gone@shop.example", daysOld: 1, trashed: true},
		{from: "spam@shop.example", daysOld: 1, junk: true},
		{from: "draft@shop.example", daysOld: 1, draft: true},
		{from: "old@shop.example", daysOld: 400},
	})
	if _, err := h.super.Exec(ctx, `UPDATE app.messages SET is_answered = true WHERE id = $1`, ids[2].String()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.super.Exec(ctx, `UPDATE app.messages SET is_flagged = true WHERE id = $1`, ids[0].String()); err != nil {
		t.Fatal(err)
	}
	solo := seedContact(t, h, user, "solo@shop.example", false, false)
	if _, err := h.super.Exec(ctx, `UPDATE app.contact_addresses SET outbound_count = 2 WHERE contact_id = $1`, solo.String()); err != nil {
		t.Fatal(err)
	}

	count := func(q string) (n int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, q, user.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	messagesBefore := count(`SELECT count(*) FROM app.messages WHERE user_id = $1`)
	changesBefore := count(`SELECT count(*) FROM app.change_log WHERE user_id = $1`)

	since := time.Now().UTC().AddDate(0, 0, -30)
	var rows []BundleReportRow
	if err := st.UserTx(ctx, user, func(tx *UserTx) error {
		var e error
		rows, e = tx.BundleReportRowsAfter(ctx, &since, ulid.ULID{}, 2)
		if e != nil {
			return e
		}
		// A second page proves the keyset walk reaches the rest.
		more, e := tx.BundleReportRowsAfter(ctx, &since, rows[len(rows)-1].ID, 100)
		rows = append(rows, more...)
		return e
	}); err != nil {
		t.Fatal(err)
	}

	// Window 30 days: the 400-day-old message is out; trashed, junk and draft are out.
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (list mail x2, solo): %+v", len(rows), rows)
	}
	byID := map[ulid.ULID]BundleReportRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	// Same key as the clean-up ranking's "list" grouping, for both List-Id spellings.
	list, _ := senderStats(t, st, user, SenderStatsQuery{Group: SenderByList})
	if len(list) != 1 || byID[ids[0]].Key != list[0].Key || byID[ids[1]].Key != list[0].Key {
		t.Errorf("list key: rows %q and %q, ranking %+v", byID[ids[0]].Key, byID[ids[1]].Key, list)
	}
	if got := byID[ids[2]]; got.Key != "solo@shop.example" || !got.Answered || !got.Written || !got.Seen || got.Flagged {
		t.Errorf("solo row = %+v, want key solo@shop.example, answered, written, seen, not starred", got)
	}
	if got := byID[ids[0]]; !got.Flagged || got.Written || got.Answered || got.Facts.ListUnsubscribe == "" {
		t.Errorf("first list row = %+v, want starred, not written, not answered, with List-Unsubscribe", got)
	}

	if n := count(`SELECT count(*) FROM app.messages WHERE user_id = $1`); n != messagesBefore {
		t.Errorf("messages %d -> %d: the read wrote", messagesBefore, n)
	}
	if n := count(`SELECT count(*) FROM app.change_log WHERE user_id = $1`); n != changesBefore {
		t.Errorf("change_log %d -> %d: the read wrote", changesBefore, n)
	}
}
