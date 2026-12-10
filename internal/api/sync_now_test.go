// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// Account/syncNow's answer (#251): started, notBefore (UTC, RFC 3339) and
// notSyncable, from the runner's outcomes; no runner wired is a failure, not a
// silent "started".
func TestAccountSyncNowAnswers(t *testing.T) {
	user := ulid.Make()
	started, waiting, off := ulid.Make(), ulid.Make(), ulid.Make()
	at := time.Date(2026, 12, 10, 21, 30, 0, 0, time.FixedZone("x", 3600))
	a := &API{}
	var gotOnly *ulid.ULID
	a.SetSyncNow(func(u ulid.ULID, only *ulid.ULID) ([]SyncNowOutcome, error) {
		if u != user {
			t.Errorf("runner asked for user %s", u)
		}
		gotOnly = only
		return []SyncNowOutcome{
			{AccountID: started, Started: true},
			{AccountID: waiting, NotBefore: at},
			{AccountID: off, NotSyncable: true},
		}, nil
	})
	raw, mErr := a.accountSyncNow(context.Background(), user, json.RawMessage(`{"accountId":"`+user.String()+`"}`))
	if mErr != nil {
		t.Fatalf("syncNow: %+v", mErr)
	}
	var out struct {
		Started     []string          `json:"started"`
		NotBefore   map[string]string `json:"notBefore"`
		NotSyncable []string          `json:"notSyncable"`
		NotFound    []string          `json:"notFound"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if gotOnly != nil {
		t.Errorf("no mailAccountId, but the runner was asked for one account")
	}
	if len(out.Started) != 1 || out.Started[0] != started.String() {
		t.Errorf("started = %v", out.Started)
	}
	if out.NotBefore[waiting.String()] != "2026-12-10T20:30:00Z" {
		t.Errorf("notBefore = %v, want the time in UTC", out.NotBefore)
	}
	if len(out.NotSyncable) != 1 || out.NotSyncable[0] != off.String() || out.NotFound == nil || len(out.NotFound) != 0 {
		t.Errorf("notSyncable = %v, notFound = %v", out.NotSyncable, out.NotFound)
	}

	none := &API{}
	if _, mErr := none.accountSyncNow(context.Background(), user, json.RawMessage(`{"accountId":"`+user.String()+`"}`)); mErr == nil {
		t.Error("with no runner wired, syncNow answered as if it had started something")
	}
	if _, mErr := a.accountSyncNow(context.Background(), user, json.RawMessage(`{"accountId":"`+ulid.Make().String()+`"}`)); mErr == nil {
		t.Error("another user's JMAP account id was accepted")
	}
}
