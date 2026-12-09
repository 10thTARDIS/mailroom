// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// Only PostgreSQL refusing a row's data is a per-message ingest error (#228):
// fail closed for everything else.
func TestIsPerMessageIngestError(t *testing.T) {
	wrap := func(code string) error {
		return fmt.Errorf("ingest: store: create thread: %w", &pgconn.PgError{Code: code})
	}
	for _, c := range []struct {
		err  error
		want bool
	}{
		{wrap("22021"), true},  // invalid byte sequence
		{wrap("23514"), true},  // check violation
		{wrap("54000"), true},  // program limit (an index row too large)
		{wrap("08006"), false}, // connection failure
		{wrap("57014"), false}, // statement timeout
		{wrap("53300"), false}, // too many connections
		{wrap("40001"), false}, // serialization failure
		{errors.New("blob store: connection refused"), false},
		{context.DeadlineExceeded, false},
		{nil, false},
	} {
		if got := IsPerMessageIngestError(c.err); got != c.want {
			t.Errorf("%v: %v, want %v", c.err, got, c.want)
		}
	}
}
