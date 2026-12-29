// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
)

const (
	// gaugeMaxAge is how long a measured size is built upon. A deletion, or something
	// stored by another process, is seen after it.
	gaugeMaxAge = time.Minute
	// gaugeMargin is how close to the limit the size is measured every time. It is far
	// more than anything not counted here can add in gaugeMaxAge.
	gaugeMargin = 1 << 30
)

// storageGauge remembers how much each user has stored (#598). The exact figure is a sum
// over one row per stored message, and the import of a mailbox asked for it at every
// message, so its cost grew with the square of the mailbox. What it answers is never less
// than what was measured and what this process admitted since.
type storageGauge struct {
	mu   sync.Mutex
	now  func() time.Time
	last map[ulid.ULID]gaugeReading
}

type gaugeReading struct {
	used int64
	at   time.Time
}

func newStorageGauge() *storageGauge {
	return &storageGauge{now: time.Now, last: map[ulid.ULID]gaugeReading{}}
}

// admit counts delta and says yes when it fits for certain. No means only that the size
// has to be measured.
func (g *storageGauge) admit(user ulid.ULID, limit, delta int64) (used int64, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	r, known := g.last[user]
	if !known || g.now().Sub(r.at) >= gaugeMaxAge || r.used+delta > limit-gaugeMargin {
		return 0, false
	}
	used = r.used
	r.used += delta
	g.last[user] = r
	return used, true
}

// measured takes note of the size before delta was admitted.
func (g *storageGauge) measured(user ulid.ULID, used, delta int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last[user] = gaugeReading{used: used + delta, at: g.now()}
}

// StorageRoom says whether delta more bytes fit within the user's limit, with the figures
// it judged by. A refusal always rests on the exact size. The caller must store the bytes
// in this transaction.
func (tx *UserTx) StorageRoom(ctx context.Context, delta int64) (limit, used int64, fits bool, err error) {
	if limit, err = tx.storageLimit(ctx); err != nil {
		return 0, 0, false, err
	}
	if limit <= 0 || delta <= 0 {
		return limit, 0, true, nil
	}
	if used, ok := tx.gauge.admit(tx.userID, limit, delta); ok {
		return limit, used, true, nil
	}
	if used, err = tx.storageUsed(ctx); err != nil {
		return 0, 0, false, err
	}
	if !QuotaAdmits(limit, used, delta) {
		return limit, used, false, nil
	}
	tx.gauge.measured(tx.userID, used, delta)
	return limit, used, true, nil
}
