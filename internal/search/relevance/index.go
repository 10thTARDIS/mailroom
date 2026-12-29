// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"sort"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mime"
	"mailroom/internal/search"
)

// corpusUser owns the index the corpus is measured in.
var corpusUser = ulid.MustNew(1, zeroReader{})

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// source serves the corpus to the real indexer, in place of Postgres and the
// blob store. The indexer's own parsing and projection run unchanged, so the
// harness measures what a delivered message would be found by.
type source struct {
	ids  []ulid.ULID // ascending
	msgs map[ulid.ULID]search.Message
	raw  map[string][]byte
}

func newSource(c Corpus) (*source, error) {
	s := &source{msgs: map[ulid.ULID]search.Message{}, raw: map[string][]byte{}}
	for _, m := range c.Messages {
		p, err := mime.ParseBytes(m.Raw)
		if err != nil {
			return nil, fmt.Errorf("relevance: parse %s: %w", m.ID, err)
		}
		from := p.Header.From()
		if len(from) != 1 {
			return nil, fmt.Errorf("relevance: message %s has %d senders, want 1", m.ID, len(from))
		}
		hash := sha256.Sum256(m.Raw)
		s.raw[string(hash[:])] = m.Raw
		s.ids = append(s.ids, m.ID)
		s.msgs[m.ID] = search.Message{
			ID: m.ID, ThreadID: m.ID, ContentHash: hash[:],
			Subject: p.Header.Subject(), FromName: from[0].Name, FromAddress: from[0].Address,
			ReceivedAt: m.Date, SentAt: m.Date, Size: int64(len(m.Raw)), Seen: true,
			ListID: p.Header.Get("List-Id"), ListUnsubscribe: p.Header.Get("List-Unsubscribe"),
		}
	}
	sort.Slice(s.ids, func(i, j int) bool { return s.ids[i].Compare(s.ids[j]) < 0 })
	return s, nil
}

func (s *source) EmailState(context.Context, ulid.ULID) (int64, error) { return 1, nil }

func (s *source) EmailChanges(context.Context, ulid.ULID, int64, int) (search.Changes, error) {
	return search.Changes{NewState: 1}, nil
}

func (s *source) Messages(_ context.Context, _ ulid.ULID, ids []ulid.ULID) ([]search.Message, error) {
	out := make([]search.Message, 0, len(ids))
	for _, id := range ids {
		if m, ok := s.msgs[id]; ok {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *source) MessageIDsAfter(_ context.Context, _ ulid.ULID, after ulid.ULID, limit int) ([]ulid.ULID, error) {
	i := sort.Search(len(s.ids), func(i int) bool { return s.ids[i].Compare(after) > 0 })
	return s.ids[i:min(i+limit, len(s.ids))], nil
}

func (s *source) Raw(_ context.Context, _ ulid.ULID, hash []byte) ([]byte, error) {
	raw, ok := s.raw[string(hash)]
	if !ok {
		return nil, fmt.Errorf("relevance: no message with hash %x", hash)
	}
	return raw, nil
}

// noNames resolves no label or account: the corpus has neither.
type noNames struct{}

func (noNames) LabelIDByName(context.Context, ulid.ULID, string) (ulid.ULID, bool, error) {
	return ulid.ULID{}, false, nil
}

func (noNames) AccountIDByName(context.Context, ulid.ULID, string) (ulid.ULID, bool, error) {
	return ulid.ULID{}, false, nil
}

func (noNames) GroupAddresses(context.Context, ulid.ULID, string, int) ([]string, bool, error) {
	return nil, false, nil
}

// Index is the corpus in a search backend, behind the real indexer and search
// service. Close releases it; the directory is the caller's to remove.
type Index struct {
	svc *search.Service
	ix  *search.Indexer
}

// NewIndex indexes the corpus in dir with the given engine. It fails if any
// message is missing from the index or was indexed without its body, because a
// baseline over part of the corpus would read as a worse ranking.
func NewIndex(ctx context.Context, dir string, open search.BackendFactory, c Corpus, opts ...search.Option) (*Index, error) {
	src, err := newSource(c)
	if err != nil {
		return nil, err
	}
	ix, err := search.NewIndexer(dir, open, src, src, append(opts, search.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))...)
	if err != nil {
		return nil, err
	}
	out := &Index{svc: search.NewService(ix, noNames{}), ix: ix}
	prog, err := ix.Reindex(ctx, corpusUser)
	if err == nil && prog.BodiesMissing > 0 {
		err = fmt.Errorf("relevance: %d messages were indexed without their body", prog.BodiesMissing)
	}
	if err == nil {
		var st search.Stats
		if st, err = ix.Stats(ctx, corpusUser); err == nil && st.Documents != uint64(len(c.Messages)) {
			err = fmt.Errorf("relevance: the index holds %d of %d messages", st.Documents, len(c.Messages))
		}
	}
	if err != nil {
		_ = ix.Close()
		return nil, err
	}
	return out, nil
}

// Meaning ranks by how close messages are in meaning, as a search does. The index needs an embedder.
func (x *Index) Meaning() Ranker {
	return RankerFunc(func(ctx context.Context, query string, k int) ([]ulid.ULID, error) {
		r, err := x.ix.Rank(ctx, corpusUser, query)
		if err != nil {
			return nil, err
		}
		found, err := x.svc.OrderByWords(ctx, corpusUser, query, r.Next(search.MaxByMeaning))
		if err != nil {
			return nil, err
		}
		found = found[:min(k, len(found))]
		ids := make([]ulid.ULID, len(found))
		for i, s := range found {
			ids[i] = s.ID
		}
		return ids, nil
	})
}

// Close releases the engine.
func (x *Index) Close() error { return x.ix.Close() }

// search returns the ids that match, best first.
func (x *Index) search(ctx context.Context, query string, opts search.SearchOptions) ([]ulid.ULID, error) {
	res, err := x.svc.Search(ctx, corpusUser, query, opts)
	if err != nil {
		return nil, err
	}
	ids := make([]ulid.ULID, len(res.Hits))
	for i, h := range res.Hits {
		ids[i] = h.ID
	}
	return ids, nil
}
