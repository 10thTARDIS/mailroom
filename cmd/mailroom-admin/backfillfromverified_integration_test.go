// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// The report writes nothing, --apply writes what it said with a change row for each
// sender vouched for, and a second run finds only what can't be read.
func TestBackfillFromVerified(t *testing.T) {
	h := newUntangleHarness(t)
	tag := "fromver-" + strings.ToLower(store.NewULID().String())
	s, other := newNudgeSeed(t, h, tag), newNudgeSeed(t, h, tag+"-2")
	th := s.thread()
	const pass = "Authentication-Results: mx.provider.example; dmarc=pass header.from="
	add := func(n, headers string) string {
		return s.add(nmsg{thread: th, from: "ann@corp.example", to: "me@example.com", subject: n, body: n, msgID: "<" + n + "@x>", extraHeaders: headers})
	}
	yes := add("yes", pass+"corp.example\r\n")
	no := add("no", "")
	forged := add("forged", "Authentication-Results: evil.example; dmarc=pass header.from=corp.example\r\n")
	otherDomain := add("other", pass+"evil.example\r\n")
	gone := add("gone", pass+"corp.example\r\n")
	theirs := other.add(nmsg{thread: other.thread(), from: "ann@corp.example", to: "x@example.com", subject: "x", body: "x", msgID: "<o@x>", extraHeaders: pass + "corp.example\r\n"})
	ctx := context.Background()
	s.exec(`UPDATE app.messages SET from_verified = NULL WHERE user_id = ANY($1)`, []string{s.user, other.user})
	var hash []byte
	if err := h.super.QueryRow(ctx, `SELECT content_hash FROM app.messages WHERE id = $1`, gone).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	delete(s.raw, string(hash))
	state := func() (out string) {
		t.Helper()
		for _, id := range []string{yes, no, forged, otherDomain, gone, theirs} {
			var v string
			if err := h.super.QueryRow(ctx, `SELECT COALESCE(from_verified::text, '-') FROM app.messages WHERE id = $1`, id).Scan(&v); err != nil {
				t.Fatal(err)
			}
			out += v[:1]
		}
		return out
	}
	changes := func() (n int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1`, s.user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(apply bool) (fromVerifiedAgg, string) {
		t.Helper()
		agg := fromVerifiedAgg{users: 1}
		if err := backfillFromVerified(ctx, h.store, ulid.MustParse(s.user), s.reader(), []string{"mx.provider.example"}, apply, 2, &agg); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		printFromVerified(&b, agg, apply)
		return agg, b.String()
	}
	before := changes()
	if a, text := run(false); a != (fromVerifiedAgg{users: 1, candidates: 5, verified: 1, not: 3, unreadable: 1}) || !strings.Contains(text, "REPORT ONLY") {
		t.Errorf("report: %+v\n%s", a, text)
	}
	if state() != "------" || changes() != before {
		t.Fatalf("the report wrote: %s", state())
	}
	if a, _ := run(true); a.written != 4 || state() != "tfff--" || changes() != before+1 {
		t.Errorf("apply: %+v, %s, %d change rows", a, state(), changes()-before)
	}
	if a, _ := run(true); a.candidates != 1 || a.written != 0 || changes() != before+1 {
		t.Errorf("again: %+v", a)
	}
}
