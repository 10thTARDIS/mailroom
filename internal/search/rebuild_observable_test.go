// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/metrics"
)

// gaugeValues reads the three search-index series back out of the registry, the
// way a scrape would, so the test sees what an operator sees.
func gaugeValues(t *testing.T, m *metrics.Metrics, allowEmpty bool) (rebuilding, lo, hi float64) {
	t.Helper()
	fams, err := m.Registry().Gather()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range fams {
		for _, mt := range f.GetMetric() {
			switch f.GetName() {
			case "mailroom_search_index_rebuilding":
				rebuilding = mt.GetGauge().GetValue()
				seen++
			case "mailroom_search_index_schema_version":
				for _, l := range mt.GetLabel() {
					if l.GetName() != "bound" {
						t.Errorf("unexpected label %q: the gauge must carry no user id", l.GetName())
					}
					switch l.GetValue() {
					case "min":
						lo = mt.GetGauge().GetValue()
					case "max":
						hi = mt.GetGauge().GetValue()
					}
				}
				seen++
			}
		}
	}
	// Before any index has reported, the labelled series do not exist yet; that
	// is the only moment fewer than three are acceptable.
	if seen != 3 && !allowEmpty {
		t.Fatalf("expected 3 search-index series, found %d", seen)
	}
	return
}

// midRebuildSource records the gauges while the rebuild is walking messages.
type midRebuildSource struct {
	Source
	probe func()
}

func (s *midRebuildSource) MessageIDsAfter(ctx context.Context, u ulid.ULID, after ulid.ULID, n int) ([]ulid.ULID, error) {
	s.probe()
	return s.Source.MessageIDsAfter(ctx, u, after, n)
}

// A schema-version bump is observable: a start line, an end line carrying both
// versions, the document count and the duration, and gauges that read
// "rebuilding" during and the new version after (#207).
func TestRebuildIsObservable(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	fs.put(user, msg(t, 1, "Invoice 42", "payment due"), "created")

	ix, root := newTestIndexer(t, fs, nil)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	_ = ix.Close()
	dir := filepath.Join(root, user.String(), "live")
	if err := writeMeta(dir, meta{SchemaVersion: schemaVersion - 1, Cursor: 1}); err != nil {
		t.Fatal(err)
	}

	m := metrics.New()
	tr := metrics.NewIndexStateTracker(m)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	var during [3]float64
	src := &midRebuildSource{Source: fs}
	src.probe = func() { during[0], during[1], during[2] = gaugeValues(t, m, false) }

	ix2, err := NewIndexer(root, MemoryFactory, src, nil, WithBatch(2), WithLogger(logger),
		WithIndexStateSink(func(u ulid.ULID, s IndexState) { tr.Set(u.String(), s.SchemaVersion, s.Rebuilding) }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ix2.Close() }()

	// Before: the first thing the indexer learns about this user is the rebuild's
	// start, so before any pass the gauges are zero.
	if r, lo, hi := gaugeValues(t, m, true); r != 0 || lo != 0 || hi != 0 {
		t.Fatalf("before: rebuilding=%v min=%v max=%v, want all 0", r, lo, hi)
	}

	if prog, err := ix2.Sync(ctx, user); err != nil || !prog.Rebuilt {
		t.Fatalf("Sync: rebuilt=%v err=%v", prog.Rebuilt, err)
	}

	want := float64(schemaVersion - 1)
	if during[0] != 1 || during[1] != want || during[2] != want {
		t.Errorf("during: rebuilding=%v min=%v max=%v, want 1 / %v / %v (old version still serving)",
			during[0], during[1], during[2], want, want)
	}
	if r, lo, hi := gaugeValues(t, m, false); r != 0 || lo != float64(schemaVersion) || hi != float64(schemaVersion) {
		t.Errorf("after: rebuilding=%v min=%v max=%v, want 0 / %d / %d", r, lo, hi, schemaVersion, schemaVersion)
	}

	out := logs.String()
	for _, frag := range []string{
		"msg=\"search: rebuilding index\"",
		"msg=\"search: index rebuilt\"",
		"user_id=" + user.String(),
		"from_version=3", "to_version=4", "documents=1", "took=",
	} {
		if !strings.Contains(out, frag) {
			t.Errorf("log is missing %q:\n%s", frag, out)
		}
	}
	if strings.Contains(out, "abandoned") {
		t.Errorf("a successful rebuild must not log an abandonment:\n%s", out)
	}
}

// failingSource fails the message walk, abandoning the rebuild.
type failingSource struct{ Source }

func (failingSource) MessageIDsAfter(context.Context, ulid.ULID, ulid.ULID, int) ([]ulid.ULID, error) {
	return nil, context.DeadlineExceeded
}

// An abandoned rebuild logs a WARN and stops reading as "rebuilding".
func TestAbandonedRebuildWarnsAndClearsTheGauge(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs := newFakeStore()
	fs.put(user, msg(t, 1, "Invoice 42", "payment due"), "created")

	m := metrics.New()
	tr := metrics.NewIndexStateTracker(m)
	var logs bytes.Buffer
	ix, err := NewIndexer(t.TempDir(), MemoryFactory, failingSource{fs}, nil,
		WithLogger(slog.New(slog.NewTextHandler(&logs, nil))),
		WithIndexStateSink(func(u ulid.ULID, s IndexState) { tr.Set(u.String(), s.SchemaVersion, s.Rebuilding) }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ix.Close() }()

	if _, err := ix.Sync(ctx, user); err == nil {
		t.Fatal("expected the rebuild to fail")
	}
	if !strings.Contains(logs.String(), "level=WARN msg=\"search: index rebuild abandoned") {
		t.Errorf("no abandonment WARN:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "search: index rebuilt") {
		t.Errorf("an abandoned rebuild must not log completion:\n%s", logs.String())
	}
	if r, _, _ := gaugeValues(t, m, false); r != 0 {
		t.Errorf("rebuilding=%v after abandonment, want 0", r)
	}
}
