// SPDX-License-Identifier: AGPL-3.0-only

package calendar

import (
	"bytes"
	"context"
	"testing"

	"github.com/oklog/ulid/v2"
)

type fixedKey struct{}

func (fixedKey) MasterKey(context.Context) ([]byte, error) { return bytes.Repeat([]byte{7}, 32), nil }

// A sealed value opens for its own row, user and use only: someone who can write to the
// database can't move one person's calendar to another.
func TestSealedForOneRow(t *testing.T) {
	sealer := func(user ulid.ULID) *Sealer {
		s, err := NewSealer(context.Background(), fixedKey{}, user)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	ada, row := sealer(ulid.Make()), ulid.Make()
	event, err := ada.SealEvent(row, []byte("BEGIN:VCALENDAR"))
	if err != nil || bytes.Contains(event, []byte("VCALENDAR")) {
		t.Fatalf("sealed %q, %v", event, err)
	}
	if got, err := ada.OpenEvent(row, event); err != nil || string(got) != "BEGIN:VCALENDAR" {
		t.Errorf("opened %q, %v", got, err)
	}
	if _, err := ada.OpenEvent(ulid.Make(), event); err == nil {
		t.Error("it opens for another row")
	}
	if _, err := sealer(ulid.Make()).OpenEvent(row, event); err == nil {
		t.Error("it opens for another person")
	}
	if _, err := ada.OpenSecret(row, event); err == nil {
		t.Error("an event opens as a password")
	}
	secret, err := ada.SealSecret(row, "hunter2")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ada.OpenSecret(row, secret); err != nil || got != "hunter2" {
		t.Errorf("opened %q, %v", got, err)
	}
}
