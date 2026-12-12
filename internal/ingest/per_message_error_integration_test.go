// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"testing"

	"mailroom/internal/store"
)

// A ROW POSTGRESQL REFUSES REACHES SYNC AS A PER-MESSAGE ERROR (#228). Sync
// steps over a message only when store.IsPerMessageIngestError says the error
// is about that message's data; that needs the database's error to survive
// every wrap between the store and Ingest's caller. A test-only CHECK
// constraint stands in for whatever real input next makes PostgreSQL refuse a
// row. The control: an error that is not the database's (a cancelled context)
// is not per-message.
func TestARefusedRowIsAPerMessageIngestError(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.super.Exec(ctx, `ALTER TABLE app.threads ADD CONSTRAINT test_refuse_thread
		CHECK (subject IS DISTINCT FROM 'Refused by the database') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.super.Exec(context.Background(), `ALTER TABLE app.threads DROP CONSTRAINT IF EXISTS test_refuse_thread`)
	})
	raw := []byte("From: a@example.com\r\nSubject: Refused by the database\r\nMessage-ID: <refused-228@example.com>\r\n\r\nbody\r\n")
	_, err := f.ing.Ingest(ctx, f.userID, f.dek, f.dekID, raw, f.prov(f.mailboxA, 228, nil))
	if err == nil {
		t.Fatal("the refused message was ingested: the fixture is not exercising the path")
	}
	if !store.IsPerMessageIngestError(err) {
		t.Errorf("a refused row is not classified per-message: %v", err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = f.ing.Ingest(cancelled, f.userID, f.dek, f.dekID,
		[]byte("From: a@example.com\r\nSubject: fine\r\nMessage-ID: <fine-228@example.com>\r\n\r\nbody\r\n"),
		f.prov(f.mailboxA, 229, nil))
	if err == nil {
		t.Fatal("a cancelled ingest succeeded")
	}
	if store.IsPerMessageIngestError(err) {
		t.Errorf("a cancelled ingest was classified per-message: %v", err)
	}
}
