// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openBook(t *testing.T, path string) *Book {
	t.Helper()
	b, err := OpenBook(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

func TestBookKeepsWhatItWasTold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	b := openBook(t, path)
	for i := range 4 {
		if err := b.Add(Entry{Name: fmt.Sprint("n", i), Token: "t", Key: "k", Sandbox: i == 1, Day: int64(i)}, 20); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Used("n0", 9); err != nil {
		t.Fatal(err)
	}
	if found, err := b.Delete("n2"); !found || err != nil {
		t.Fatal(found, err)
	}
	if found, _ := b.Delete("n2"); found {
		t.Error("deleted twice")
	}
	if _, err := OpenBook(path); err == nil {
		t.Error("a second process could open the file")
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the file can be read by others: %v", info.Mode())
	}
	_ = b.Close()

	b = openBook(t, path)
	if n, err := b.Sweep(3); n != 1 || err != nil { // n1; n0 was used on day 9
		t.Fatalf("sweep: %d %v", n, err)
	}
	_ = b.Close()
	b = openBook(t, path)
	if e, ok := b.Get("n0"); !ok || e.Day != 9 || e.Token != "t" || e.Key != "k" {
		t.Errorf("n0 = %+v %v", e, ok)
	}
	if _, ok := b.Get("n3"); !ok || b.Len() != 2 {
		t.Errorf("%d entries, want n0 and n3", b.Len())
	}
}

func TestBookAfterACrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	b := openBook(t, path)
	_ = b.Add(Entry{Name: "a", Token: "t", Key: "k"}, 20)
	_ = b.Close()
	add := func(s string) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		_ = f.Close()
	}
	add(`{"add":{"name":"half`)
	b = openBook(t, path)
	if err := b.Add(Entry{Name: "b", Token: "t", Key: "k"}, 20); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	b = openBook(t, path)
	if _, ok := b.Get("b"); !ok || b.Len() != 2 {
		t.Errorf("after a half line: %d entries, b=%v", b.Len(), ok)
	}
	_ = b.Close()

	add("not json\n")
	if _, err := OpenBook(path); err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Errorf("a damaged line was passed over: %v", err)
	}
}

// A phone that keeps asking does not fill the book: its least used endpoints go.
func TestBookPerPhone(t *testing.T) {
	b := openBook(t, filepath.Join(t.TempDir(), "book"))
	_ = b.Add(Entry{Name: "other", Token: "u", Day: 0}, 3)
	for i, day := range []int64{5, 1, 7, 8} {
		_ = b.Add(Entry{Name: fmt.Sprint(i), Token: "t", Day: day}, 3)
	}
	for name, want := range map[string]bool{"0": true, "1": false, "2": true, "3": true, "other": true} {
		if _, ok := b.Get(name); ok != want {
			t.Errorf("%s kept = %v, want %v", name, ok, want)
		}
	}
}

func TestBookRewritesItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book")
	b := openBook(t, path)
	_ = b.Add(Entry{Name: "a", Token: "t"}, 20)
	for day := int64(1); day <= compactAbove+10; day++ {
		if err := b.Used("a", day); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(path)
	if n := strings.Count(string(raw), "\n"); n > 20 {
		t.Errorf("%d lines for one entry", n)
	}
	_ = b.Close()
	if e, _ := openBook(t, path).Get("a"); e.Day != compactAbove+10 {
		t.Errorf("day %d after the rewrite", e.Day)
	}
}
