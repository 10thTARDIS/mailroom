// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"fmt"
	"testing"
	"time"

	"mailroom/internal/addressbook"
	"mailroom/internal/store"
)

func TestContactFileRunsAreBounded(t *testing.T) {
	var runs contactFileRuns
	user, now := store.NewULID(), time.Now()
	key := func(file int, writes bool) contactFileKey { return contactFileKey{user, fmt.Sprint(file), writes} }
	begin := func(k contactFileKey, want bool) {
		t.Helper()
		if _, run, ok := runs.start(k, true, now); run != want || ok != want {
			t.Fatalf("start %v: %v, %v", k, run, ok)
		}
	}
	for i := range 50 {
		for _, writes := range []bool{false, true} {
			begin(key(i, writes), true)
			begin(key(i+1000, writes), false) // one at a time
			runs.finish(key(i, writes), addressbook.FileReport{}, "", now)
		}
	}
	// The preview went with the import of its file.
	if len(runs.all) != 1 {
		t.Errorf("%d answers are kept", len(runs.all))
	}
	begin(key(1, false), true)
	runs.finish(key(1, false), addressbook.FileReport{}, "", now)
	if _, found := runs.get(key(49, true)); !found || len(runs.all) != 2 {
		t.Error("a preview of another file took the answer to the import")
	}

	for range maxContactFileRuns {
		if _, run, _ := runs.start(contactFileKey{store.NewULID(), "x", false}, false, now); !run {
			t.Fatal("not started")
		}
	}
	if _, _, ok := runs.start(contactFileKey{store.NewULID(), "x", false}, false, now); ok {
		t.Error("more than may run at once")
	}
}
