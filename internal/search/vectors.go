// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"bytes"
	"container/heap"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
)

// The vectors of search by meaning (ADR-067 §3): one file in the user's index
// directory, next to the full-text index, written by the same indexer from the same
// changes and before the same cursor moves. It is as much a disposable cache as the
// rest, and as much message content: the directory's mode protects both.
//
// The file is a list of slots of one size: message id, checksum, one number to
// compare lengths with, and the vector as 8-bit numbers. A message has a slot for
// each piece of its text. A slot whose id is zero, or whose checksum is wrong, is
// free. The second is what a crash in the middle of a write leaves, and the changes
// that were being written are applied again after it, because the cursor did not move.

const (
	vectorsFile = "vectors.bin"

	// How a message is cut up (ADR-067 §4).
	pieceChars = 500
	maxPieces  = 8
	// cutting names how a message is made into vectors: aboutText and pieces. It is part
	// of what an index records, and has to change when they give something else.
	cutting = "cut2"

	slotHead = 24 // id, checksum, scale
	// maxScanners is how many goroutines compare at the same time for one search.
	maxScanners = 4
)

var crcTable = crc32.MakeTable(crc32.Castagnoli)

// vectorStore is one user's vectors. Its caller serializes writes against
// everything else (userIndex.mu).
type vectorStore struct {
	f     *os.File
	dims  int
	size  int    // bytes of a slot
	data  []byte // the file, mapped; whole slots only
	slots map[ulid.ULID][]int
	free  []int
}

// openVectors opens the vectors in dir. Only a new index makes the file: one that
// should have it and does not has lost its vectors, and must be built again.
func openVectors(dir string, dims int, create bool) (*vectorStore, error) {
	if dims <= 0 {
		return nil, fmt.Errorf("search: vectors of %d numbers", dims)
	}
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(filepath.Join(dir, vectorsFile), flags, 0o600) //nolint:gosec // our own index directory
	if err != nil {
		return nil, fmt.Errorf("search: open vectors: %w", err)
	}
	v := &vectorStore{f: f, dims: dims, size: slotHead + dims, slots: map[ulid.ULID][]int{}}
	if err := v.remap(); err != nil {
		_ = f.Close()
		return nil, err
	}
	for i := range v.count() {
		slot := v.slot(i)
		id := ulid.ULID(slot[:16])
		if id == (ulid.ULID{}) || binary.LittleEndian.Uint32(slot[16:]) != slotSum(slot) {
			v.free = append(v.free, i)
			continue
		}
		v.slots[id] = append(v.slots[id], i)
	}
	return v, nil
}

func (v *vectorStore) count() int        { return len(v.data) / v.size }
func (v *vectorStore) slot(i int) []byte { return v.data[i*v.size : (i+1)*v.size] }

// slotSum is the checksum of a slot: of everything but itself.
func slotSum(slot []byte) uint32 {
	return crc32.Update(crc32.Update(0, crcTable, slot[:16]), crcTable, slot[20:])
}

// remap maps the file as long as it is now, less a slot that was not written whole.
func (v *vectorStore) remap() error {
	st, err := v.f.Stat()
	if err != nil {
		return fmt.Errorf("search: vectors: %w", err)
	}
	if err := v.unmap(); err != nil {
		return err
	}
	whole := st.Size() / int64(v.size) * int64(v.size)
	if whole == 0 {
		return nil
	}
	if v.data, err = syscall.Mmap(int(v.f.Fd()), 0, int(whole), syscall.PROT_READ, syscall.MAP_SHARED); err != nil {
		v.data = nil
		return fmt.Errorf("search: map vectors: %w", err)
	}
	return nil
}

func (v *vectorStore) unmap() error {
	if v.data == nil {
		return nil
	}
	err := syscall.Munmap(v.data)
	v.data = nil
	if err != nil {
		return fmt.Errorf("search: unmap vectors: %w", err)
	}
	return nil
}

func (v *vectorStore) close() error {
	return errors.Join(v.unmap(), v.f.Close())
}

// put makes these the vectors of a message, and nothing else its vectors. When they
// are already, nothing is written: most changes to a message are to its flags.
func (v *vectorStore) put(id ulid.ULID, vectors [][]float32) error {
	have := v.slots[id]
	want := make([][]byte, len(vectors))
	for i, x := range vectors {
		if len(x) != v.dims {
			return fmt.Errorf("search: a vector of %d numbers, not %d", len(x), v.dims)
		}
		want[i] = v.encode(id, x)
	}
	// In no particular order: the slots of a message are wherever there was room.
	now := make([][]byte, len(have))
	for i, at := range have {
		now[i] = v.slot(at)
	}
	slices.SortFunc(now, bytes.Compare)
	slices.SortFunc(want, bytes.Compare)
	if slices.EqualFunc(now, want, bytes.Equal) {
		return nil
	}
	if err := v.remove(id); err != nil {
		return err
	}
	at := make([]int, 0, len(want))
	next := v.count()
	for _, slot := range want {
		i := next
		if n := len(v.free); n > 0 {
			i, v.free = v.free[n-1], v.free[:n-1]
		} else {
			next++
		}
		if _, err := v.f.WriteAt(slot, int64(i)*int64(v.size)); err != nil {
			return fmt.Errorf("search: write a vector: %w", err)
		}
		at = append(at, i)
	}
	if next > v.count() {
		if err := v.remap(); err != nil {
			return err
		}
	}
	if len(at) > 0 {
		v.slots[id] = at
	}
	return nil
}

// remove takes a message's vectors out of the file, not only out of the list: they
// are made from its text.
func (v *vectorStore) remove(id ulid.ULID) error {
	for _, i := range v.slots[id] {
		if _, err := v.f.WriteAt(make([]byte, v.size), int64(i)*int64(v.size)); err != nil {
			return fmt.Errorf("search: remove a vector: %w", err)
		}
		v.free = append(v.free, i)
	}
	delete(v.slots, id)
	return nil
}

// flush makes what was written last.
func (v *vectorStore) flush() error {
	if err := v.f.Sync(); err != nil {
		return fmt.Errorf("search: save vectors: %w", err)
	}
	return nil
}

func (v *vectorStore) encode(id ulid.ULID, x []float32) []byte {
	slot := make([]byte, v.size)
	copy(slot, id[:])
	numbers, scale := toBytes(x)
	binary.LittleEndian.PutUint32(slot[20:], math.Float32bits(scale))
	for i, n := range numbers {
		slot[slotHead+i] = byte(n)
	}
	binary.LittleEndian.PutUint32(slot[16:], slotSum(slot))
	return slot
}

// toBytes gives a vector as 8-bit numbers that use their whole range, and what to
// multiply them with to get a vector of length 1.
func toBytes(x []float32) (out []int8, scale float32) {
	var most float64
	for _, n := range x {
		most = max(most, math.Abs(float64(n)))
	}
	out = make([]int8, len(x))
	if most == 0 {
		return out, 0
	}
	var sum int64
	for i, n := range x {
		out[i] = int8(math.Round(float64(n) / most * 127))
		sum += int64(out[i]) * int64(out[i])
	}
	return out, float32(1 / math.Sqrt(float64(sum)))
}

// Similar is a message found by meaning. A higher score is closer; the number means
// nothing by itself (ADR-067: no cutoff works), and must not leave the server.
type Similar struct {
	ID    ulid.ULID
	Score float32
}

// rank compares the vector with every one there is.
func (v *vectorStore) rank(ctx context.Context, x []float32) (*Ranking, error) {
	if len(x) != v.dims {
		return nil, fmt.Errorf("search: a vector of %d numbers, not %d", len(x), v.dims)
	}
	query, scale := toBytes(x)
	if scale == 0 {
		return &Ranking{}, nil
	}
	n := v.count()
	workers := min(maxScanners, runtime.GOMAXPROCS(0), n/4096+1)
	scores := make([]float32, n)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := n * w / workers; i < n*(w+1)/workers; i++ {
				if i%4096 == 0 && ctx.Err() != nil {
					return
				}
				slot := v.slot(i)
				scores[i] = float32(dot(query, slot[slotHead:])) * scale * math.Float32frombits(binary.LittleEndian.Uint32(slot[20:]))
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// A message is as close as its closest piece.
	best := make(closest, 0, len(v.slots))
	for id, at := range v.slots {
		s := Similar{ID: id, Score: float32(math.Inf(-1))}
		for _, i := range at {
			s.Score = max(s.Score, scores[i])
		}
		best = append(best, s)
	}
	heap.Init(&best)
	return &Ranking{rest: best, of: len(best)}, nil
}

// middle is the middle of a message's vectors, which is what the whole of it is about.
// Its single pieces would find everything with the same footer. Nil when it has none.
func (v *vectorStore) middle(id ulid.ULID) []float32 {
	at := v.slots[id]
	if len(at) == 0 {
		return nil
	}
	out := make([]float32, v.dims)
	for _, i := range at {
		slot := v.slot(i)
		scale := math.Float32frombits(binary.LittleEndian.Uint32(slot[20:]))
		for j, n := range slot[slotHead:] {
			out[j] += float32(int8(n)) * scale
		}
	}
	return out
}

// dot multiplies number by number and adds up. b holds 8-bit numbers with a sign.
func dot(a []int8, b []byte) int32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 int32
	for len(a) >= 8 && len(b) >= 8 {
		s0 += int32(a[0])*int32(int8(b[0])) + int32(a[4])*int32(int8(b[4]))
		s1 += int32(a[1])*int32(int8(b[1])) + int32(a[5])*int32(int8(b[5]))
		s2 += int32(a[2])*int32(int8(b[2])) + int32(a[6])*int32(int8(b[6]))
		s3 += int32(a[3])*int32(int8(b[3])) + int32(a[7])*int32(int8(b[7]))
		a, b = a[8:], b[8:]
	}
	for i, n := range a {
		s0 += int32(n) * int32(int8(b[i]))
	}
	return s0 + s1 + s2 + s3
}

// closest is a heap with the closest message on top. Newer comes first among equals,
// and the order is always the same.
type closest []Similar

func (c closest) Len() int { return len(c) }
func (c closest) Less(i, j int) bool {
	if c[i].Score != c[j].Score {
		return c[i].Score > c[j].Score
	}
	return c[i].ID.Compare(c[j].ID) > 0
}
func (c closest) Swap(i, j int) { c[i], c[j] = c[j], c[i] }
func (c *closest) Push(x any)   { *c = append(*c, x.(Similar)) }
func (c *closest) Pop() any {
	last := (*c)[len(*c)-1]
	*c = (*c)[:len(*c)-1]
	return last
}

// pieces cuts what is embedded of a document: its subject and its text for search by
// meaning, in pieces of about pieceChars characters, the first maxPieces. Each piece
// has the subject in front, which often says best what a message is about. The text of
// attachments is not embedded (ADR-067 §4).
func pieces(d Document) []string {
	subject := clipRunes(strings.TrimSpace(d.Subject), pieceChars/2)
	text := strings.TrimSpace(d.About)
	if text == "" {
		if subject == "" {
			return nil
		}
		return []string{subject}
	}
	if subject != "" {
		subject += "\n"
	}
	room := pieceChars - utf8.RuneCountInString(subject)
	var out []string
	for text != "" && len(out) < maxPieces {
		end := len(clipRunes(text, room))
		if end < len(text) {
			// Between words, unless there is no space near the end.
			if i := strings.LastIndexAny(text[:end], " \n\t"); i > end/2 {
				end = i
			}
		}
		out = append(out, subject+strings.TrimSpace(text[:end]))
		text = strings.TrimSpace(text[end:])
	}
	return out
}

// clipRunes is the first n characters of s.
func clipRunes(s string, n int) string {
	for i := range s {
		if n--; n < 0 {
			return s[:i]
		}
	}
	return s
}

// removeVectors deletes the vectors in dir, if there are any.
func removeVectors(dir string) error {
	if err := os.Remove(filepath.Join(dir, vectorsFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("search: remove vectors: %w", err)
	}
	return nil
}

// ErrNoVectors is returned for a search by meaning when the user's index has no
// vectors of the current model: the feature is off, or the index is being rebuilt.
var ErrNoVectors = errors.New("search: no vectors to compare with")

// ErrNothingToCompare is returned for a message that has no vectors: there is no such
// message, it is encrypted or empty, or it came a moment ago.
var ErrNothingToCompare = errors.New("search: the message has nothing to compare")

// WithEmbedder turns on the vectors that search by meaning needs. An index without
// them, or with those of another model, is rebuilt; it serves full-text search
// meanwhile. Without an embedder the vectors an index has are deleted.
func WithEmbedder(e embed.Embedder) Option {
	return func(ix *Indexer) { ix.embedder = e }
}

// model names the vectors an index should have; "" for none.
func (ix *Indexer) model() string {
	if ix.embedder == nil {
		return ""
	}
	return MeaningModel(ix.embedder)
}

// MeaningModel names everything the vectors of an index depend on.
func MeaningModel(e embed.Embedder) string { return e.ModelID() + "/" + cutting }

// messageVectors are the vectors of one message.
type messageVectors struct {
	id      ulid.ULID
	vectors [][]float32
}

// embed makes the vectors of documents. It takes a while, so not under a lock.
func (ix *Indexer) embed(ctx context.Context, docs []Document) ([]messageVectors, error) {
	if ix.embedder == nil {
		return nil, nil
	}
	out := make([]messageVectors, len(docs))
	for i, d := range docs {
		vectors, err := ix.embedder.Embed(ctx, pieces(d))
		if err != nil {
			return nil, fmt.Errorf("search: make vectors: %w", err)
		}
		out[i] = messageVectors{d.ID, vectors}
	}
	return out, nil
}

// apply writes and removes vectors, and returns when the disk has them.
func (v *vectorStore) apply(put []messageVectors, remove []ulid.ULID) error {
	for _, m := range put {
		if err := v.put(m.id, m.vectors); err != nil {
			return err
		}
	}
	for _, id := range remove {
		if err := v.remove(id); err != nil {
			return err
		}
	}
	return v.flush()
}

// dropVectors deletes an index's vectors when search by meaning is off. The file goes
// first: metadata that names a model without a file means a rebuild, while a file
// that nothing names would stay for good.
func (ix *Indexer) dropVectors(ui *userIndex) error {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ui.vectors != nil {
		_ = ui.vectors.close()
		ui.vectors = nil
	}
	if err := removeVectors(ui.dir); err != nil {
		return err
	}
	m := ui.meta
	m.Model = ""
	if err := writeMeta(ui.dir, m); err != nil {
		return err
	}
	ui.meta = m
	return nil
}

// Rank orders all of the user's messages by how close in meaning they are to a text.
// There is always a closest one: it need not be close.
func (ix *Indexer) Rank(ctx context.Context, userID ulid.ULID, text string) (*Ranking, error) {
	ui, err := ix.index(ctx, userID)
	if err != nil {
		return nil, err
	}
	if ix.embedder == nil {
		return nil, ErrNoVectors
	}
	x, err := ix.embedder.Embed(ctx, []string{text})
	if err != nil {
		return nil, fmt.Errorf("search: make the vector of a query: %w", err)
	}
	ui.mu.RLock()
	defer ui.mu.RUnlock()
	if ui.vectors == nil {
		return nil, ErrNoVectors
	}
	return ui.vectors.rank(ctx, x[0])
}

// RankLike orders all of the user's messages by how close in meaning they are to one of
// them, which is most often first itself. The vectors it needs are there already.
func (ix *Indexer) RankLike(ctx context.Context, userID, id ulid.ULID) (*Ranking, error) {
	ui, err := ix.index(ctx, userID)
	if err != nil {
		return nil, err
	}
	ui.mu.RLock()
	defer ui.mu.RUnlock()
	if ix.embedder == nil || ui.vectors == nil {
		return nil, ErrNoVectors
	}
	x := ui.vectors.middle(id)
	if x == nil {
		return nil, ErrNothingToCompare
	}
	return ui.vectors.rank(ctx, x)
}
