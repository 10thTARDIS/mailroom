// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func TestStorageGauge(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	g := newStorageGauge()
	g.now = func() time.Time { return now }
	a, b := ulid.Make(), ulid.Make()
	const limit = 10 * gaugeMargin
	no := func(what string, user ulid.ULID, delta int64) {
		t.Helper()
		if used, ok := g.admit(user, limit, delta); ok {
			t.Errorf("%s: said yes at %d without measuring", what, used)
		}
	}
	yes := func(what string, delta, want int64) {
		t.Helper()
		if used, ok := g.admit(a, limit, delta); !ok || used != want {
			t.Errorf("%s: %d, %v; want %d", what, used, ok, want)
		}
	}
	no("nothing measured", a, 1)
	g.measured(a, 100, 5)
	no("another user", b, 1)
	yes("after a measurement", 10, 105)
	yes("what was admitted counts", 10, 115)
	yes("up to the margin", limit-gaugeMargin-125, 125)
	no("within the margin", a, 1)
	g.measured(a, 100, 0)
	yes("a refusal counts nothing", 1, 100)
	now = now.Add(gaugeMaxAge - time.Second)
	yes("still young, and using it does not renew it", 1, 101)
	now = now.Add(time.Second)
	no("too old", a, 1)
}
