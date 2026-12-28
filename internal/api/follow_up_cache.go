// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"container/list"
	"encoding/json"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/store"
)

// followUpAnswerUsers bounds the answer cache: one entry per user. An entry is
// the encoded FollowUp/get answer, which is a few kilobytes.
const followUpAnswerUsers = 512

// followUpAnswerMaxAge is how long an answer may be reused when nothing
// changed. A nudge also becomes due, or too old, as time passes, and that
// writes no change row. Nudges are counted in days, so ten minutes late is not
// noticeable.
const followUpAnswerMaxAge = 10 * time.Minute

// followUpKey is everything but the clock that a FollowUp/get answer depends
// on: the change sequences of the objects it reads, and the user's settings.
type followUpKey struct {
	states   store.FollowUpStates
	settings store.FollowUpSettings
}

// followUpAnswers keeps each user's latest FollowUp/get answer (#583). Clients
// ask again about once a minute, and working the answer out reads the whole
// mailbox, so an answer is reused until something it depends on changes.
//
// It is safe for the reason mailbox_cache.go gives: every mutation appends a
// change row in the same transaction, and the caller reads the sequences BEFORE
// the data. A commit between the two makes the stored answer newer than its
// key, never older, and the next call sees the new sequence and works it out
// again. Several server processes each keep their own.
type followUpAnswers struct {
	mu    sync.Mutex
	limit int
	items map[ulid.ULID]*list.Element
	order *list.List // front = most recently used
}

type followUpAnswer struct {
	userID ulid.ULID
	key    followUpKey
	at     time.Time
	body   json.RawMessage
}

func newFollowUpAnswers(limit int) *followUpAnswers {
	return &followUpAnswers{limit: limit, items: map[ulid.ULID]*list.Element{}, order: list.New()}
}

// get returns a copy of the user's answer if it was stored under exactly this
// key and is young enough. An answer from after now (the clock was set back) is
// not used.
func (c *followUpAnswers) get(userID ulid.ULID, key followUpKey, now time.Time) (json.RawMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, found := c.items[userID]
	if !found {
		return nil, false
	}
	e := el.Value.(*followUpAnswer)
	age := now.Sub(e.at)
	if e.key != key || age < 0 || age >= followUpAnswerMaxAge {
		return nil, false
	}
	c.order.MoveToFront(el)
	return append(json.RawMessage(nil), e.body...), true
}

// put replaces the user's answer and evicts the least recently used user beyond
// the bound.
func (c *followUpAnswers) put(userID ulid.ULID, key followUpKey, now time.Time, body json.RawMessage) {
	e := &followUpAnswer{userID: userID, key: key, at: now, body: append(json.RawMessage(nil), body...)}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, found := c.items[userID]; found {
		el.Value = e
		c.order.MoveToFront(el)
		return
	}
	c.items[userID] = c.order.PushFront(e)
	for c.order.Len() > c.limit {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*followUpAnswer).userID)
	}
}
