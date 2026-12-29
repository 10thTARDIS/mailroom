// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/oklog/ulid/v2"
)

func keyedDraft(key, subject string) map[string]any {
	d := map[string]any{
		"from":       []map[string]any{{"email": "me@example.com"}},
		"to":         []map[string]any{{"email": "friend@example.net"}},
		"subject":    subject,
		"bodyValues": map[string]any{"1": map[string]any{"value": "hi"}},
		"textBody":   []map[string]any{{"partId": "1"}},
	}
	if key != "" {
		d["idempotencyKey"] = key
	}
	return d
}

func createdDraft(t *testing.T, res map[string]any) (id string, again bool) {
	t.Helper()
	created, _ := res["created"].(map[string]any)
	obj, ok := created["d"].(map[string]any)
	if !ok {
		t.Fatalf("draft not created: %#v", res)
	}
	again, _ = obj["alreadySaved"].(bool)
	return obj["id"].(string), again
}

// A repeated create gets the draft the first one made (#306): one message, one
// APPEND to the mail server, and nothing changed.
func TestDraftCreateKey(t *testing.T) {
	h := newComposeHarness(t)
	a, b := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	ctx := context.Background()
	const key = "send-0123456789"
	counts := func() [3]int {
		return [3]int{
			sendCount(t, h, `SELECT count(*) FROM app.messages WHERE user_id = $1`, a.UserID.String()),
			sendCount(t, h, `SELECT count(*) FROM app.writeback_intents WHERE user_id = $1`, a.UserID.String()),
			sendCount(t, h, `SELECT count(*) FROM app.change_log WHERE user_id = $1`, a.UserID.String()),
		}
	}
	create := func(user ulid.ULID, d map[string]any) map[string]any {
		t.Helper()
		return call(t, h.api.emailSet, user, map[string]any{"create": map[string]any{"d": d}})
	}

	first, again := createdDraft(t, create(a.UserID, keyedDraft(key, "once")))
	if again {
		t.Fatal("the first create says it was saved before")
	}
	before := counts()
	repeat, again := createdDraft(t, create(a.UserID, keyedDraft(key, "once")))
	if repeat != first || !again {
		t.Fatalf("repeat: %s alreadySaved=%v, want %s", repeat, again, first)
	}
	if after := counts(); after != before {
		t.Fatalf("the repeat wrote something: messages, intents, changes %v, before %v", after, before)
	}

	// Another key, or none, is another draft.
	other, _ := createdDraft(t, create(a.UserID, keyedDraft(key+"-2", "once")))
	bare1, _ := createdDraft(t, create(a.UserID, keyedDraft("", "once")))
	bare2, _ := createdDraft(t, create(a.UserID, keyedDraft("", "once")))
	seen := map[string]bool{first: true, other: true, bare1: true, bare2: true}
	if len(seen) != 4 {
		t.Fatalf("creates without the same key share a draft: %v", seen)
	}

	// A key is one user's.
	seedSendable(t, h.super, b, "you@example.com", "")
	theirs := keyedDraft(key, "mine")
	theirs["from"] = []map[string]any{{"email": "you@example.com"}}
	if id, again := createdDraft(t, create(b.UserID, theirs)); id == first || again {
		t.Fatal("another user's key found this user's draft")
	}

	// Keys the column would not hold are refused, not cut short.
	for _, bad := range []string{"short", "ééééé", strings.Repeat("k", 201), "with\x00a zero byte"} {
		res := create(a.UserID, keyedDraft(bad, "bad"))
		nc, _ := res["notCreated"].(map[string]any)
		if e, _ := nc["d"].(map[string]any); e["type"] != setInvalidProps {
			t.Errorf("key %q: %#v", bad, res)
		}
	}

	// One key for two versions would lose the text of both: nothing happens.
	before = counts()
	_, mErr := h.api.emailSet(ctx, a.UserID, mustJSON(t, map[string]any{
		"create": map[string]any{"d": keyedDraft(key, "new text")}, "destroy": []string{first},
	}))
	if mErr == nil || mErr.Type != errInvalidArguments {
		t.Fatalf("a repeat that destroys its own draft: %+v", mErr)
	}
	if after := counts(); after != before {
		t.Fatalf("the refused call changed something: %v, before %v", after, before)
	}

	// A new version with its own key replaces the old one as before.
	res := call(t, h.api.emailSet, a.UserID, map[string]any{
		"create": map[string]any{"d": keyedDraft(key+"-3", "new text")}, "destroy": []string{first},
	})
	if id, again := createdDraft(t, res); id == first || again {
		t.Fatalf("new version: %#v", res)
	}
}

// The answer stays the same message once it was sent: a second draft of sent mail
// is what the key prevents. Draft and send may use one key.
func TestDraftCreateKeyAfterSending(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	const key = "send-0123456789"
	round := func() (draft, submission string) {
		t.Helper()
		draft, _ = createdDraft(t, call(t, h.api.emailSet, a.UserID,
			map[string]any{"create": map[string]any{"d": keyedDraft(key, "once")}}))
		res := call(t, h.api.submissionSet, a.UserID, map[string]any{
			"create": map[string]any{"s": map[string]any{"emailId": draft, "idempotencyKey": key}}})
		created, _ := res["created"].(map[string]any)
		obj, ok := created["s"].(map[string]any)
		if !ok {
			t.Fatalf("not submitted: %#v", res)
		}
		return draft, obj["id"].(string)
	}
	d1, s1 := round()
	if _, err := h.super.Exec(context.Background(), `UPDATE app.messages SET is_draft = false WHERE id = $1`, d1); err != nil {
		t.Fatal(err)
	}
	if d2, s2 := round(); d1 != d2 || s1 != s2 {
		t.Fatalf("the repeat made something new: %s %s, want %s %s", d2, s2, d1, s1)
	}
}

// Repeats that arrive at the same time still make one draft.
func TestDraftCreateKeyRace(t *testing.T) {
	h := newComposeHarness(t)
	a, _ := seedTwo(t, h.super)
	seedSendable(t, h.super, a, "me@example.com", "")
	args := mustJSON(t, map[string]any{"create": map[string]any{"d": keyedDraft("send-0123456789", "once")}})
	const n = 8
	var wg sync.WaitGroup
	ids := make([]string, n)
	for i := range n {
		wg.Go(func() {
			out, mErr := h.api.emailSet(context.Background(), a.UserID, args)
			if mErr != nil {
				t.Errorf("create %d: %+v", i, mErr)
				return
			}
			var res struct {
				Created map[string]struct{ ID string }
			}
			if err := json.Unmarshal(out, &res); err != nil {
				t.Error(err)
			}
			ids[i] = res.Created["d"].ID
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("not one draft: %v", ids)
		}
	}
}
