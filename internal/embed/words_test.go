// SPDX-License-Identifier: AGPL-3.0-only

package embed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	dir := os.Getenv("MAILROOM_TEST_SEARCH_MODEL_DIR")
	if dir == "" {
		t.Skip("MAILROOM_TEST_SEARCH_MODEL_DIR is not set")
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	words := func(query string, texts ...string) []float32 {
		t.Helper()
		got, err := m.Words(t.Context(), query, texts)
		if err != nil || len(got) != len(texts) {
			t.Fatalf("%v, %v", got, err)
		}
		return got
	}
	const other = " We also talked about the garden, the holiday and what to cook on Sunday."
	got := words("the plumber's invoice",
		"INVOICE of the plumber, for the's sake",      // every word
		"The plumber came."+strings.Repeat(other, 30), // one of them, among much else
		"The electrician sent a bill.",                // close to them
		"The the the the.",                            // the common one only
		"", "🙂 …",                                     // nothing
	)
	if got[0] < 0.99 || got[0] > 1.001 {
		t.Errorf("every word: %v", got[0])
	}
	if !(got[0] > got[1] && got[1] > got[3] && got[2] > got[3]) {
		t.Errorf("order: %v", got)
	}
	if got[4] != 0 || got[5] != 0 {
		t.Errorf("no words: %v", got[4:])
	}
	// What surrounds the words does not matter, unlike with vectors.
	if a := words("plumber", "plumber", strings.Repeat(other, 50)+" plumber"); a[0] != a[1] {
		t.Errorf("surrounded: %v", a)
	}
	if a := words("plumber plumber leak", "plumber"); a[0] != words("plumber leak", "plumber")[0] {
		t.Errorf("a word twice counts twice: %v", a)
	}
	if a := words("!?", "plumber"); a[0] != 0 {
		t.Errorf("a query without words: %v", a)
	}
	// Only the first words of a very long query count.
	long := "plumber"
	for i := range 2 * maxAsked {
		long += fmt.Sprintf(" invoice%d", i)
	}
	if a, b := words(long, "plumber"), words(long+" garden", "plumber garden"); a[0] == 0 || a[0] != b[0] {
		t.Errorf("a long query: %v, %v", a, b)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Words(ctx, "plumber", []string{"plumber"}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}
