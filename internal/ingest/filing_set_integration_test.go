// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/filingeval"
	"mailroom/internal/store"
)

// The filings `mailroom-admin filing-report` reads (#375, #376), from real ingested
// mail: the user's teach, everyone else's are counted and left out, Trash is not read,
// and another person's are invisible.
func TestFilingSet(t *testing.T) {
	w := newMMWorld(t)
	read := func(userID ulid.ULID) (set filingeval.Set, names map[ulid.ULID]string) {
		t.Helper()
		if err := w.f.st.UserReadTx(context.Background(), userID, func(tx *store.UserTx) error {
			var e error
			set, names, e = tx.FilingSet(context.Background())
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return set, names
	}

	mine := w.file(t, "Shop@Example.com", "Updates", 60)
	w.desk(t, "desk@example.com", "Updates", 60)
	learned := w.ingest(t, "learned@example.com", 60)
	w.place(t, learned, "Updates", store.LabelByLearned, w.ago(60))
	binned := w.file(t, "binned@example.com", "Updates", 60)
	w.exec(t, `UPDATE app.messages SET trashed_at = now() WHERE id = $1`, binned.String())
	w.file(t, "shop@example.com", "Primary", 10)

	set, names := read(w.f.userID)
	if len(set.Filings) != 2 || set.NotUser[store.LabelByDesk] != 1 || set.NotUser[store.LabelByLearned] != 1 {
		t.Fatalf("%d filings, others %v; want 2, one of the desk and one learned", len(set.Filings), set.NotUser)
	}
	first := set.Filings[0]
	if first.Message != mine || first.Sender != "shop@example.com" || names[first.Area] != "Updates" ||
		first.Thread == (ulid.ULID{}) || !first.At.Equal(w.ago(60)) || !first.Arrived.Before(first.At) {
		t.Errorf("the first filing is %+v into %q", first, names[first.Area])
	}
	split := set.Split(w.ago(45), filingeval.Later)
	if len(split.Train) != 1 || len(split.Test) != 1 || split.Check() != nil {
		t.Errorf("split: %d teach, %d score, %v", len(split.Train), len(split.Test), split.Check())
	}

	// Only what a scan found clean may be looked at (#377).
	for i, status := range []string{"clean", "flagged", "unknown", "unscanned"} {
		w.exec(t, `INSERT INTO app.attachments (id, user_id, message_id, part_path, content_type, size_bytes, scan_status) VALUES ($1, $2, $3, $4, $5, 1, $6)`,
			store.NewULID().String(), w.f.userID.String(), mine.String(), fmt.Sprint(i+2), "Application/"+status, status)
	}
	types := func(userID ulid.ULID) (got map[ulid.ULID][]string) {
		t.Helper()
		if err := w.f.st.UserReadTx(context.Background(), userID, func(tx *store.UserTx) error {
			var e error
			got, e = tx.CleanAttachmentTypes(context.Background(), []ulid.ULID{mine, learned})
			return e
		}); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := types(w.f.userID); len(got) != 1 || !slices.Equal(got[mine], []string{"application/clean"}) {
		t.Errorf("attachment types = %v, want only the clean one", got)
	}

	other := newMMWorld(t)
	if got := types(other.f.userID); len(got) != 0 {
		t.Errorf("another person sees the attachment types %v", got)
	}
	if set, _ := read(other.f.userID); len(set.Filings) != 0 || len(set.NotUser) != 0 {
		t.Errorf("another person sees %d filings and %v", len(set.Filings), set.NotUser)
	}
	// Both are in the one database: the first person's are still there.
	if set, _ := read(w.f.userID); len(set.Filings) != 2 {
		t.Errorf("the first person now has %d filings, want 2", len(set.Filings))
	}
}
