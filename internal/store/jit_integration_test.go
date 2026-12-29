// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package store

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The just-in-time compiler is off on every connection, and the DSN can turn it on (#589).
func TestJITIsOffUnlessTheURLSaysOtherwise(t *testing.T) {
	dsn := os.Getenv("MAILROOM_TEST_APP_URL")
	if dsn == "" {
		t.Skip("MAILROOM_TEST_APP_URL is not set")
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	for url, want := range map[string]string{dsn: "off", dsn + sep + "jit=on": "on"} {
		st, err := Open(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		if err := st.pool.QueryRow(context.Background(), "SHOW jit").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("jit is %s, want %s", got, want)
		}
		st.Close()
	}
}
