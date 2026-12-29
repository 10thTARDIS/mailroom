// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"bytes"
	"cmp"
	"container/heap"
	"context"
	"errors"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
)

// wordEmbedder gives each word a direction of its own, so that texts are close when
// they share words.
type wordEmbedder struct {
	id   string
	dims int
	mu   sync.Mutex
	seen []string
	hold chan struct{} // when set, Embed waits for it to close
	fail error
}

func (e *wordEmbedder) ModelID() string { return e.id }
func (e *wordEmbedder) Dims() int       { return e.dims }
func (e *wordEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	hold, fail := e.hold, e.fail
	e.seen = append(e.seen, texts...)
	e.mu.Unlock()
	if fail != nil {
		return nil, fail
	}
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		v := make([]float32, e.dims)
		for _, w := range strings.Fields(strings.ToLower(text)) {
			h := fnv.New64a()
			_, _ = h.Write([]byte(w))
			r := rand.New(rand.NewPCG(h.Sum64(), 1)) //nolint:gosec // not a secret
			for j := range v {
				v[j] += float32(r.NormFloat64())
			}
		}
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if sum > 0 {
			for j := range v {
				v[j] /= float32(math.Sqrt(sum))
			}
		}
		out[i] = v
	}
	return out, nil
}

func words() *wordEmbedder { return &wordEmbedder{id: "words/1", dims: 64} }

type vectorFixture struct {
	t    *testing.T
	fs   *fakeStore
	root string
	user ulid.ULID
	ix   *Indexer
}

func newVectorFixture(t *testing.T, e *wordEmbedder) *vectorFixture {
	f := &vectorFixture{t: t, fs: newFakeStore(), root: t.TempDir(), user: testUser(t)}
	f.open(e)
	t.Cleanup(func() { _ = f.ix.Close() })
	return f
}

// open starts the indexer again, as after a restart; e nil is the feature off.
func (f *vectorFixture) open(e *wordEmbedder) {
	f.t.Helper()
	if f.ix != nil {
		if err := f.ix.Close(); err != nil {
			f.t.Fatal(err)
		}
	}
	opts := []Option{WithBatch(2)}
	if e != nil {
		opts = append(opts, WithEmbedder(e))
	}
	var err error
	if f.ix, err = NewIndexer(f.root, MemoryFactory, f.fs, f.fs, opts...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *vectorFixture) sync() Progress {
	f.t.Helper()
	p, err := f.ix.Sync(f.t.Context(), f.user)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *vectorFixture) similar(text string, limit int) []Similar {
	f.t.Helper()
	got, err := f.ix.Rank(f.t.Context(), f.user, text)
	if err != nil {
		f.t.Fatal(err)
	}
	return got.Next(limit)
}

func (f *vectorFixture) first(text string) ulid.ULID {
	f.t.Helper()
	if got := f.similar(text, 1); len(got) == 1 {
		return got[0].ID
	}
	return ulid.ULID{}
}

func (f *vectorFixture) file() string { return filepath.Join(f.ix.liveDir(f.user), vectorsFile) }

func (f *vectorFixture) bytes() []byte {
	f.t.Helper()
	raw, err := os.ReadFile(f.file())
	if err != nil {
		f.t.Fatal(err)
	}
	return raw
}

func (f *vectorFixture) stats() Stats {
	f.t.Helper()
	s, err := f.ix.Stats(f.t.Context(), f.user)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestVectorsFollowTheMailbox(t *testing.T) {
	f := newVectorFixture(t, words())
	plumber, lunch := msg(t, 1, "Plumber", "the leak under the sink"), msg(t, 2, "Lunch", "tomorrow at noon")
	f.fs.put(f.user, plumber, "created")
	f.fs.put(f.user, lunch, "created")
	f.sync()
	if got := f.first("leak sink"); got != plumber.ID {
		t.Errorf("leak: %s", got)
	}
	if st := f.stats(); st.Embedded != 2 || st.Pieces != 2 || st.Lag != 0 {
		t.Errorf("stats: %+v", st)
	}
	info, err := os.Stat(f.file())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v, %v", info.Mode(), err)
	}

	// A change to its flags leaves its vectors alone.
	before := f.bytes()
	plumber.Seen = true
	f.fs.put(f.user, plumber, "updated")
	f.sync()
	if !bytes.Equal(before, f.bytes()) {
		t.Error("a message marked read was written again")
	}

	// A message that changes is found by what it says now.
	plumber.Subject, plumber.Snippet = "Electrician", "the fuse box"
	f.fs.put(f.user, plumber, "updated")
	third := msg(t, 3, "Holiday", "flights to Lisbon")
	f.fs.put(f.user, third, "created")
	f.sync()
	if got := f.first("fuse box"); got != plumber.ID {
		t.Errorf("fuse box: %s", got)
	}
	if st := f.stats(); st.Embedded != 3 || st.Pieces != 3 {
		t.Errorf("after a change: %+v", st)
	}

	// One that is gone is not found, and nothing of it is left on the disk.
	f.fs.put(f.user, plumber, "destroyed")
	f.sync()
	for _, s := range f.similar("fuse box", 10) {
		if s.ID == plumber.ID {
			t.Error("a deleted message is found")
		}
	}
	if bytes.Contains(f.bytes(), plumber.ID[:]) {
		t.Error("a deleted message is in the file")
	}
	// Its room is used again.
	size := len(f.bytes())
	f.fs.put(f.user, msg(t, 4, "Garden", "roses"), "created")
	f.sync()
	if got := len(f.bytes()); got != size {
		t.Errorf("the file went from %d to %d bytes", size, got)
	}
}

// The same changes again leave the same vectors, also after a restart, and also when
// a crash left half of what was being written.
func TestVectorsReplay(t *testing.T) {
	f := newVectorFixture(t, words())
	long := msg(t, 2, "Long", strings.Repeat("a first part ", 80)+strings.Repeat("another second ", 80))
	f.fs.put(f.user, msg(t, 1, "Plumber", "the leak"), "created")
	f.fs.put(f.user, long, "created")
	f.fs.put(f.user, msg(t, 3, "Lunch", "at noon"), "created")
	f.sync()
	want, file := f.similar("leak at noon", 10), f.bytes()
	if st := f.stats(); st.Embedded != 3 || st.Pieces != 7 {
		t.Fatalf("%+v", st)
	}
	again := func(step string) {
		t.Helper()
		dir := f.ix.liveDir(f.user)
		m, err := readMeta(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Cursor = 0
		if err := writeMeta(dir, m); err != nil {
			t.Fatal(err)
		}
		f.open(words())
		if p := f.sync(); p.Rebuilt {
			t.Errorf("%s: rebuilt, not caught up", step)
		}
		if got := f.similar("leak at noon", 10); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", step, got, want)
		}
		if st := f.stats(); st.Embedded != 3 || st.Pieces != 7 {
			t.Errorf("%s: %+v", step, st)
		}
	}
	again("the same changes")
	if !bytes.Equal(file, f.bytes()) {
		t.Error("the same changes wrote something")
	}
	size := slotHead + 64
	for name, damage := range map[string]func([]byte) []byte{
		"half a slot at the end": func(b []byte) []byte { return append(b, b[:size/2]...) },
		"half a slot inside":     func(b []byte) []byte { clear(b[size+size/2 : 2*size]); return b },
		"another id":             func(b []byte) []byte { b[2*size]++; return b },
		"a shorter file":         func(b []byte) []byte { return b[:len(b)-size-1] },
		"an empty file":          func([]byte) []byte { return nil },
	} {
		if err := os.WriteFile(f.file(), damage(f.bytes()), 0o600); err != nil {
			t.Fatal(err)
		}
		again(name)
	}
}

// Another model means a rebuild, and full-text search works meanwhile.
func TestVectorsOfAnotherModel(t *testing.T) {
	f := newVectorFixture(t, words())
	m := msg(t, 1, "Plumber", "the leak")
	f.fs.put(f.user, m, "created")
	f.sync()

	hold := make(chan struct{})
	next := &wordEmbedder{id: "words/2", dims: 32, hold: hold}
	f.open(next)
	// The memory backend forgets on a restart; put back what a real one would have.
	ui, err := f.ix.index(t.Context(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	if err := ui.backend.Upsert(t.Context(), []Document{buildDocument(m, nil)}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		p, err := f.ix.Sync(context.Background(), f.user)
		if err == nil && !p.Rebuilt {
			err = errors.New("not rebuilt")
		}
		done <- err
	}()
	for waiting := false; !waiting; time.Sleep(time.Millisecond) {
		next.mu.Lock()
		waiting = len(next.seen) > 0 // the rebuild asked for its first vector
		next.mu.Unlock()
		select {
		case err := <-done:
			t.Fatalf("no rebuild: %v", err)
		default:
		}
	}
	if res, err := f.ix.Search(t.Context(), f.user, Parse("leak", ParseOptions{})); err != nil || len(res.Hits) != 1 {
		t.Errorf("full text during the rebuild: %d, %v", len(res.Hits), err)
	}
	// The old vectors mean nothing to the new model.
	ui.mu.RLock()
	if ui.vectors != nil {
		t.Error("the vectors of the old model are open")
	}
	ui.mu.RUnlock()
	next.mu.Lock()
	next.hold = nil
	next.mu.Unlock()
	if _, err := f.ix.Rank(t.Context(), f.user, "leak"); !errors.Is(err, ErrNoVectors) {
		t.Errorf("by meaning during the rebuild: %v", err)
	}
	select {
	case err := <-done:
		t.Fatalf("the rebuild did not wait: %v", err)
	default:
	}
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := f.first("leak"); got != m.ID {
		t.Errorf("after the rebuild: %s", got)
	}
	if got := len(f.bytes()); got != slotHead+32 {
		t.Errorf("%d bytes", got)
	}
}

func TestVectorsOffAndLost(t *testing.T) {
	f := newVectorFixture(t, words())
	m := msg(t, 1, "Plumber", "the leak")
	f.fs.put(f.user, m, "created")
	f.sync()

	// Lost: built again.
	if err := os.Remove(f.file()); err != nil {
		t.Fatal(err)
	}
	f.open(words())
	if _, err := f.ix.Rank(t.Context(), f.user, "leak"); !errors.Is(err, ErrNoVectors) {
		t.Errorf("lost: %v", err)
	}
	if p := f.sync(); !p.Rebuilt || f.first("leak") != m.ID {
		t.Errorf("lost: %+v", p)
	}
	// Off: deleted, without a rebuild.
	f.open(nil)
	if p := f.sync(); p.Rebuilt {
		t.Error("off: rebuilt")
	}
	if _, err := os.Stat(f.file()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("off: the file is still there: %v", err)
	}
	if _, err := f.ix.Rank(t.Context(), f.user, "leak"); !errors.Is(err, ErrNoVectors) {
		t.Errorf("off: %v", err)
	}
	f.fs.put(f.user, msg(t, 2, "Lunch", "at noon"), "created")
	f.sync()
	// On again: all of them, also what came while it was off.
	f.open(words())
	if p := f.sync(); !p.Rebuilt || f.stats().Embedded != 2 {
		t.Errorf("on again: %+v, %+v", p, f.stats())
	}
	// A model that fails keeps the cursor where it was.
	bad := words()
	bad.fail = errors.New("no")
	f.open(bad)
	f.fs.put(f.user, msg(t, 3, "Garden", "roses"), "created")
	if _, err := f.ix.Sync(t.Context(), f.user); err == nil {
		t.Error("a failing model: no error")
	}
	f.open(words())
	f.sync()
	if got := f.stats().Embedded; got != 3 {
		t.Errorf("after a failing model: %d messages", got)
	}
}

// One user's search never sees another's mail. The second half shows that the test
// would notice: with one directory for both, it does.
func TestVectorsArePerUser(t *testing.T) {
	leaks := func(shared bool) bool {
		f := newVectorFixture(t, words())
		other := ulid.MustNew(2, strings.NewReader("OTHER123456789abcdefghijk"))
		secret := msg(t, 1, "Secret", "the merger")
		f.fs.put(other, secret, "created")
		f.fs.put(f.user, msg(t, 2, "Lunch", "at noon"), "created")
		if _, err := f.ix.Sync(t.Context(), other); err != nil {
			t.Fatal(err)
		}
		if shared {
			if err := os.Symlink(f.ix.userRoot(other), f.ix.userRoot(f.user)); err != nil {
				t.Fatal(err)
			}
		}
		f.sync()
		return slices.ContainsFunc(f.similar("the merger", 10), func(s Similar) bool { return s.ID == secret.ID })
	}
	if leaks(false) {
		t.Error("another user's message is found")
	}
	if !leaks(true) {
		t.Error("control: with one directory for both users, nothing is found either")
	}
}

// attached gives every message with an attachment the same text for it.
type attached string

func (a attached) Texts(_ context.Context, _ ulid.ULID, ids []ulid.ULID) (map[ulid.ULID]string, error) {
	out := map[ulid.ULID]string{}
	for _, id := range ids {
		out[id] = string(a)
	}
	return out, nil
}

// Only the subject and the text of the message, which is what the full-text index
// gets: not the text of attachments, and nothing of an encrypted message but its
// envelope (this package cannot decrypt: TestIndexerCannotDecrypt).
func TestWhatIsEmbedded(t *testing.T) {
	e := words()
	f := newVectorFixture(t, e)
	m := msg(t, 1, "", "")
	m.ContentHash = []byte("one")
	m.HasAttachment = true
	f.ix.attach = attached("inside the attachment")
	f.fs.raw["one"] = []byte("Subject: Report\r\nTo: Bo <bo@example.com>\r\nContent-Type: text/html\r\n\r\n<p>The <b>numbers</b></p><script>x()</script>")
	f.fs.put(f.user, m, "created")
	f.sync()
	if !slices.Equal(e.seen, []string{"Report\nThe numbers"}) {
		t.Errorf("%q", e.seen)
	}
	// The full-text index did get it.
	if res, err := f.ix.Search(t.Context(), f.user, Parse("inside", ParseOptions{})); err != nil || len(res.Hits) != 1 {
		t.Errorf("control: the attachment's text is not in the full-text index: %d, %v", len(res.Hits), err)
	}
}

func TestPieces(t *testing.T) {
	if got := pieces(Document{Body: "only for full text"}); got != nil {
		t.Errorf("nothing: %q", got)
	}
	if got := pieces(Document{Subject: "Hi", About: "there"}); !slices.Equal(got, []string{"Hi\nthere"}) {
		t.Errorf("short: %q", got)
	}
	if got := pieces(Document{Subject: " Hi "}); !slices.Equal(got, []string{"Hi"}) {
		t.Errorf("only a subject: %q", got)
	}
	long := strings.Repeat("wörd ", 3000)
	got := pieces(Document{Subject: "Über", About: long})
	if len(got) != maxPieces {
		t.Fatalf("%d pieces", len(got))
	}
	for i, p := range got {
		n := utf8.RuneCountInString(p)
		p, ok := strings.CutPrefix(p, "Über\n")
		if !ok || n > pieceChars || n < pieceChars-5 || strings.Trim(p, " ") != p || !strings.HasSuffix(p, "wörd") {
			t.Errorf("piece %d: %d characters, %.20q…", i, n, p)
		}
		got[i] = p
	}
	if !strings.HasPrefix(long, strings.Join(got, " ")) {
		t.Error("something is missing between the pieces")
	}
	if got := pieces(Document{About: strings.Repeat("日", 1250)}); len(got) != 3 || utf8.RuneCountInString(got[0]) != pieceChars {
		t.Errorf("without spaces: %d pieces", len(got))
	}
	// A subject as long as a piece leaves room for the text.
	if got := pieces(Document{Subject: strings.Repeat("s", 5000), About: "the point"}); len(got) != 1 || !strings.HasSuffix(got[0], "\nthe point") {
		t.Errorf("a long subject: %d pieces", len(got))
	}
}

func TestRankingOrder(t *testing.T) {
	f := newVectorFixture(t, words())
	for i := range int64(50) {
		f.fs.put(f.user, msg(t, i+1, "leak", "leak"), "created")
	}
	far := msg(t, 60, "Lunch", "at noon")
	f.fs.put(f.user, far, "created")
	f.sync()
	r, err := f.ix.Rank(t.Context(), f.user, "leak")
	if err != nil {
		t.Fatal(err)
	}
	if a, b, c := r.Next(20), r.Next(100), r.Next(5); len(a) != 20 || len(b) != 31 || b[30].ID != far.ID || len(c) != 0 {
		t.Errorf("%d, %d, %d messages", len(a), len(b), len(c))
	}
	// Equals: newest first.
	if got := f.similar("leak", 2); len(got) != 2 || got[0].ID.Compare(got[1].ID) < 0 || got[0].Score != got[1].Score || got[0].Score < 0.99 {
		t.Errorf("%v", got)
	}
	if got := f.similar("", 5); len(got) != 0 {
		t.Errorf("no words: %v", got)
	}
}

// Many random changes, against the plain way of doing the same.
func TestVectorStoreAgainstAList(t *testing.T) {
	const dims = 16
	dir := t.TempDir()
	v, err := openVectors(dir, dims, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = v.close() }()
	r := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // a test
	random := func() []float32 {
		x := make([]float32, dims)
		for i := range x {
			x[i] = float32(r.NormFloat64())
		}
		return x
	}
	want := map[ulid.ULID][][]float32{}
	for step := range 3000 {
		id := mkID(t, int64(r.IntN(200)+1))
		if r.IntN(3) == 0 {
			delete(want, id)
			err = v.remove(id)
		} else {
			vectors := make([][]float32, r.IntN(maxPieces+1))
			for i := range vectors {
				vectors[i] = random()
			}
			if want[id] = vectors; len(vectors) == 0 {
				delete(want, id)
			}
			err = v.put(id, vectors)
		}
		if err != nil {
			t.Fatal(err)
		}
		if step%500 == 499 { // a restart
			if err := errors.Join(v.flush(), v.close()); err != nil {
				t.Fatal(err)
			}
			if v, err = openVectors(dir, dims, false); err != nil {
				t.Fatal(err)
			}
		}
		if step%100 != 99 {
			continue
		}
		x := random()
		r, err := v.rank(t.Context(), x)
		if err != nil {
			t.Fatal(err)
		}
		got := r.Next(len(want) + 1)
		if len(got) != len(want) {
			t.Fatalf("step %d: %d messages, want %d", step, len(got), len(want))
		}
		cos := func(a, b []float32) float64 {
			var ab, aa, bb float64
			for i := range a {
				ab, aa, bb = ab+float64(a[i])*float64(b[i]), aa+float64(a[i])*float64(a[i]), bb+float64(b[i])*float64(b[i])
			}
			return ab / math.Sqrt(aa*bb)
		}
		for i, s := range got {
			best := -2.0
			for _, y := range want[s.ID] {
				best = max(best, cos(x, y))
			}
			if math.Abs(best-float64(s.Score)) > 0.02 {
				t.Fatalf("step %d: %s scores %f, want %f", step, s.ID, s.Score, best)
			}
			if i > 0 && s.Score > got[i-1].Score {
				t.Fatalf("step %d: not in order", step)
			}
		}
	}
	if err := v.put(mkID(t, 1), [][]float32{{1}}); err == nil {
		t.Error("a vector of another length is taken")
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := v.rank(stopped, random()); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// 100,000 messages of four pieces each, the most ADR-067 plans for.
func BenchmarkVectorSearch(b *testing.B) {
	const dims, messages = 256, 100_000
	dir := b.TempDir()
	v := &vectorStore{dims: dims, size: slotHead + dims}
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a benchmark
	random := func() []float32 {
		x := make([]float32, dims)
		for i := range x {
			x[i] = float32(r.NormFloat64())
		}
		return x
	}
	f, err := os.Create(filepath.Join(dir, vectorsFile))
	if err != nil {
		b.Fatal(err)
	}
	for i := range messages {
		var id ulid.ULID
		_ = id.SetTime(uint64(i + 1))
		for range maxPieces {
			if _, err := f.Write(v.encode(id, random())); err != nil {
				b.Fatal(err)
			}
		}
	}
	if err := f.Close(); err != nil {
		b.Fatal(err)
	}
	b.Run("open", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := openVectors(dir, dims, false)
			if err != nil {
				b.Fatal(err)
			}
			_ = v.close()
		}
	})
	if v, err = openVectors(dir, dims, false); err != nil {
		b.Fatal(err)
	}
	defer func() { _ = v.close() }()
	x := random()
	b.Run("search", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if r, err := v.rank(b.Context(), x); err != nil || len(r.Next(100)) != 100 {
				b.Fatal(err)
			}
		}
	})
}

// pausing waits before its call number at.
type pausing struct {
	embed.Embedder
	at, calls       int
	reached, resume chan struct{}
}

func (p *pausing) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if p.calls++; p.calls == p.at {
		close(p.reached)
		<-p.resume
	}
	return p.Embedder.Embed(ctx, texts)
}

// Keep takes messages out of the middle of a heap, which has to be put right after.
func TestRankingKeep(t *testing.T) {
	r := &Ranking{}
	keep := map[ulid.ULID]bool{}
	var want []float32
	for i := range 200 {
		s := Similar{ID: ulid.ULID{byte(i)}, Score: float32((i*73)%200) / 200}
		heap.Push(&r.rest, s)
		if i%3 == 1 {
			keep[s.ID] = true
			want = append(want, s.Score)
		}
	}
	slices.SortFunc(want, func(a, b float32) int { return cmp.Compare(b, a) })
	r.Keep(keep)
	got := r.Next(1000)
	if len(got) != len(want) {
		t.Fatalf("%d messages, want %d", len(got), len(want))
	}
	for i, s := range got {
		if s.Score != want[i] || !keep[s.ID] {
			t.Fatalf("place %d: %v, want %v", i, s.Score, want[i])
		}
	}
}

// Two messages with the same footer are not alike because of it.
func TestMiddleOfAMessage(t *testing.T) {
	v, err := openVectors(t.TempDir(), 3, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = v.close() }()
	topic, footer, other := []float32{1, 0, 0}, []float32{0, 1, 0}, []float32{0, 0, 1}
	asked, same, footed := ulid.Make(), ulid.Make(), ulid.Make()
	for id, x := range map[ulid.ULID][][]float32{
		asked: {topic, topic, footer}, same: {topic, other}, footed: {other, footer},
	} {
		if err := v.put(id, x); err != nil {
			t.Fatal(err)
		}
	}
	r, err := v.rank(context.Background(), v.middle(asked))
	if err != nil {
		t.Fatal(err)
	}
	if r.Of() != 3 {
		t.Errorf("%d compared", r.Of())
	}
	if got := r.Next(3); got[2].ID != footed {
		t.Errorf("the message with only the footer is not last: %v", got)
	}
	if v.middle(ulid.Make()) != nil {
		t.Error("a message that is not there has a middle")
	}
}
