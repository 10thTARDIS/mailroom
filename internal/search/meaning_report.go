// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/embed"
)

// MeaningReport is what search by meaning costs for one user and what it reaches
// (ADR-067, #351). It is worked out from the messages themselves, so it says the same
// before the feature is on as after.
type MeaningReport struct {
	Messages int // read for this report

	// Why a message is found less well by meaning, or not at all. One message counts in
	// at most one of these.
	Encrypted  int // only the subject: what is inside is never indexed (ADR-037)
	Unreadable int // only the subject and the preview: its file could not be read
	NoBody     int // only the subject: there is no text in it
	Empty      int // not at all: no subject either

	// ByPieces is how many messages are cut into that many pieces.
	ByPieces [maxPieces + 1]int
	Longer   int // messages with more text than is used

	Pieces int64         // in all
	Bytes  int64         // that they take on disk
	Took   time.Duration // making the vectors, on one thread; 0 without a model
}

// ReportMeaning reads all of a user's messages and works out a MeaningReport, with
// some goroutines at a time. It writes nothing. The model can be nil. encrypted says
// whether a message's text is inside encryption; this package must not learn how to
// tell (TestIndexerCannotDecrypt).
func ReportMeaning(ctx context.Context, src Source, content Content, model embed.Embedder, encrypted func(raw []byte) bool, userID ulid.ULID, workers int) (MeaningReport, error) {
	const page = 200
	ix := &Indexer{src: src, content: content}
	var (
		mu    sync.Mutex
		out   MeaningReport
		wg    sync.WaitGroup
		pages = make(chan []ulid.ULID)
		errs  = make(chan error, max(1, workers))
	)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	for range max(1, workers) {
		wg.Go(func() {
			for ids := range pages {
				r, err := ix.reportPage(ctx, model, encrypted, userID, ids)
				if err != nil {
					errs <- err
					stop()
					return
				}
				mu.Lock()
				out.add(r)
				mu.Unlock()
			}
		})
	}
	walk := func() error {
		var after ulid.ULID
		for {
			ids, err := src.MessageIDsAfter(ctx, userID, after, page)
			if err != nil {
				return fmt.Errorf("search: walk messages: %w", err)
			}
			if len(ids) == 0 {
				return nil
			}
			select {
			case pages <- ids:
			case <-ctx.Done():
				return ctx.Err()
			}
			after = ids[len(ids)-1]
		}
	}
	err := walk()
	close(pages)
	wg.Wait()
	select {
	case e := <-errs: // the reason, where the walk only saw that it had to stop
		err = e
	default:
	}
	return out, err
}

func (r *MeaningReport) add(o MeaningReport) {
	r.Messages += o.Messages
	r.Encrypted += o.Encrypted
	r.Unreadable += o.Unreadable
	r.NoBody += o.NoBody
	r.Empty += o.Empty
	for i, n := range o.ByPieces {
		r.ByPieces[i] += n
	}
	r.Longer += o.Longer
	r.Pieces += o.Pieces
	r.Bytes += o.Bytes
	r.Took += o.Took
}

func (ix *Indexer) reportPage(ctx context.Context, model embed.Embedder, encrypted func([]byte) bool, userID ulid.ULID, ids []ulid.ULID) (MeaningReport, error) {
	var r MeaningReport
	msgs, err := ix.src.Messages(ctx, userID, ids)
	if err != nil {
		return r, fmt.Errorf("search: load messages: %w", err)
	}
	for _, m := range msgs {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		r.Messages++
		raw, rawErr := ix.content.Raw(ctx, userID, m.ContentHash)
		if rawErr != nil {
			raw = nil
		}
		// The document is the one the index gets, so that the numbers are its numbers.
		d := buildDocument(m, raw)
		cut := pieces(d)
		switch {
		case len(cut) == 0:
			r.Empty++
		case rawErr != nil:
			r.Unreadable++
		case encrypted(raw):
			r.Encrypted++
		case strings.TrimSpace(d.Body) == "":
			r.NoBody++
		}
		used := 0
		for _, p := range cut {
			used += len(strings.Join(strings.Fields(p), ""))
		}
		if used < len(strings.Join(strings.Fields(d.Subject+"\n"+d.Body), "")) {
			r.Longer++
		}
		r.ByPieces[len(cut)]++
		r.Pieces += int64(len(cut))
		if model != nil {
			start := time.Now()
			if _, err := model.Embed(ctx, cut); err != nil {
				return r, fmt.Errorf("search: make vectors: %w", err)
			}
			r.Took += time.Since(start)
		}
	}
	r.Bytes = r.Pieces * int64(slotHead+embed.Dims)
	return r, nil
}

// MeaningIndex is what a user's index has on disk for search by meaning.
type MeaningIndex struct {
	Model    string // what made the vectors; "" when there are none
	Messages int    // that can be found by meaning
	Pieces   int
	Cursor   int64 // the change the index is at
	Exists   bool  // that there is an index at all
	Rebuilt  bool  // false while an index is being made again, or was interrupted
}

// ReadMeaningIndex reads the files of a user's index without opening it: the server
// that is running has it open. root is the server's search directory.
func ReadMeaningIndex(root string, userID ulid.ULID) (MeaningIndex, error) {
	dir := (&Indexer{root: root}).liveDir(userID)
	m, err := readMeta(dir)
	if err != nil {
		return MeaningIndex{}, err
	}
	out := MeaningIndex{Model: m.Model, Cursor: m.Cursor, Exists: m.SchemaVersion != 0, Rebuilt: !m.Rebuilding}
	if m.Model == "" {
		return out, nil
	}
	f, err := os.Open(filepath.Join(dir, vectorsFile)) //nolint:gosec // our own index directory
	if errors.Is(err, os.ErrNotExist) {
		out.Model = ""
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("search: open vectors: %w", err)
	}
	defer func() { _ = f.Close() }()
	have := map[ulid.ULID]bool{}
	slot := make([]byte, slotHead+embed.Dims)
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		if _, err := io.ReadFull(r, slot); errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		} else if err != nil {
			return out, fmt.Errorf("search: read vectors: %w", err)
		}
		id := ulid.ULID(slot[:16])
		if id != (ulid.ULID{}) && binary.LittleEndian.Uint32(slot[16:]) == slotSum(slot) {
			have[id] = true
			out.Pieces++
		}
	}
	out.Messages = len(have)
	return out, nil
}
