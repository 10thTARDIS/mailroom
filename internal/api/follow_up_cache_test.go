// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"testing"
	"time"

	"mailroom/internal/store"
)

func TestFollowUpAnswers(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a, b, d := store.NewULID(), store.NewULID(), store.NewULID()
	key := followUpKey{
		states:   store.FollowUpStates{Email: 1, Mailbox: 2, Thread: 3, Identity: 4, Submission: 5},
		settings: store.FollowUpSettings{Outbound: true, InboundDays: 3},
	}
	c := newFollowUpAnswers(2)
	c.put(a, key, now, json.RawMessage(`{"a":1}`))

	got, ok := c.get(a, key, now.Add(followUpAnswerMaxAge-time.Second))
	if !ok || string(got) != `{"a":1}` {
		t.Fatalf("same key, young enough: %s %v", got, ok)
	}
	got[0] = 'x'
	if again, _ := c.get(a, key, now); string(again) != `{"a":1}` {
		t.Fatalf("a caller changed the stored answer: %s", again)
	}
	if _, ok := c.get(b, key, now); ok {
		t.Fatal("another user got the answer")
	}
	if _, ok := c.get(a, key, now.Add(followUpAnswerMaxAge)); ok {
		t.Fatal("an old answer was reused")
	}
	if _, ok := c.get(a, key, now.Add(-time.Second)); ok {
		t.Fatal("an answer from the future was reused")
	}
	for name, change := range map[string]func(*followUpKey){
		"email":        func(k *followUpKey) { k.states.Email++ },
		"mailbox":      func(k *followUpKey) { k.states.Mailbox++ },
		"thread":       func(k *followUpKey) { k.states.Thread++ },
		"identity":     func(k *followUpKey) { k.states.Identity++ },
		"submission":   func(k *followUpKey) { k.states.Submission++ },
		"outbound":     func(k *followUpKey) { k.settings.Outbound = false },
		"inbound":      func(k *followUpKey) { k.settings.Inbound = true },
		"inbound days": func(k *followUpKey) { k.settings.InboundDays++ },
	} {
		k := key
		change(&k)
		if _, ok := c.get(a, k, now); ok {
			t.Errorf("%s changed, and the old answer was reused", name)
		}
	}

	// The bound drops the user who asked longest ago.
	c.put(b, key, now, json.RawMessage(`{}`))
	c.get(a, key, now)
	c.put(d, key, now, json.RawMessage(`{}`))
	if _, ok := c.get(b, key, now); ok {
		t.Fatal("over the bound, the least recently used user is still kept")
	}
	if _, ok := c.get(a, key, now); !ok {
		t.Fatal("the recently used user was dropped")
	}
}
