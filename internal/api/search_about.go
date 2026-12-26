// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/search"
	"mailroom/internal/store"
)

// aboutSearch is what the index says to a search with `about:` (ADR-067 §5): three
// lists, which are read in this order.
type aboutSearch struct {
	exact  []ulid.ULID     // messages with all of its words
	byMean *search.Ranking // every message, closest in meaning first
	near   []ulid.ULID     // messages with nearly its words
	capped bool

	// The clauses beside it that the index answers, when there are any. The lists of
	// words have them applied already; byMean does not. among says which of some
	// messages pass them, and list which messages do, unless they are more than
	// maxListed: then ok is false.
	among func(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID]bool, error)
	list  func(ctx context.Context) (ids []ulid.ULID, ok bool, _ error)
}

// How the closest messages are held against the other clauses. On a 2013 server the
// index takes 0.05 ms to answer about one message and 0.25 ms to list one, so what is
// faster depends on how much mail a clause matches, and the first batch shows that.
const (
	firstBatch     = 150
	maxListed      = 1000 // by the index
	maxStoreListed = 5000 // by the database, which is faster
	// Below this share of messages that pass, the matches are listed.
	listBelow      = 0.05
	listStoreBelow = 0.2
)

// findAbout asks the index. The clauses beside `about:` narrow all three lists.
func findAbout(ctx context.Context, svc *search.Service, userID ulid.ULID, p searchPlan, limit int) (*aboutSearch, *MethodError) {
	if !svc.FindsByMeaning() {
		return nil, &MethodError{Type: errUnsupportedFilter, Description: "about: needs search by meaning, which is off on this server"}
	}
	out := &aboutSearch{}
	q := p.index
	q.Root = search.And{Nodes: []search.Node{p.index.Root, search.AboutWords(p.about)}}
	var capped bool
	var mErr *MethodError
	q.Fuzzy = false
	if out.exact, capped, mErr = runIndex(ctx, svc, userID, q, limit); mErr != nil {
		return nil, mErr
	}
	out.capped = out.capped || capped
	if !capped { // else there is no room after them
		q.Fuzzy = true
		if out.near, capped, mErr = runIndex(ctx, svc, userID, q, limit); mErr != nil {
			return nil, mErr
		}
		out.capped = out.capped || capped
	}
	var err error
	if out.byMean, err = svc.RankByMeaning(ctx, userID, p.about); errors.Is(err, search.ErrNoVectors) {
		return nil, &MethodError{Type: errServerUnavailable, Description: "search by meaning is not ready yet: this mailbox is still being prepared for it"}
	} else if err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	if _, all := p.index.Root.(search.All); !all {
		out.among = func(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID]bool, error) {
			return svc.Among(ctx, userID, p.index, ids)
		}
		out.list = func(ctx context.Context) ([]ulid.ULID, bool, error) {
			q := p.index
			q.Limit = maxListed + 1
			res, err := svc.Run(ctx, userID, q)
			if err != nil || len(res.Hits) > maxListed {
				return nil, false, err
			}
			ids := make([]ulid.ULID, len(res.Hits))
			for i, h := range res.Hits {
				ids[i] = h.ID
			}
			return ids, true, nil
		}
	}
	return out, nil
}

func inSet(ids []ulid.ULID) map[ulid.ULID]bool {
	out := make(map[ulid.ULID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// candidates puts the lists together for a query: its RestrictIDs, best first, and
// which of them were found only by meaning. filled reports that there were as many of
// those as one search finds.
//
// The closest messages are checked against the whole query, a batch at a time, until
// enough pass. Taking the first hundred and filtering those would find nothing for a
// filter that matches little mail (ADR-067 §6).
func (s *aboutSearch) candidates(ctx context.Context, tx *store.UserTx, q store.EmailQuery) (ids []ulid.ULID, byMeaning map[ulid.ULID]bool, filled bool, _ error) {
	seen := make(map[ulid.ULID]bool, len(s.exact))
	ids = make([]ulid.ULID, 0, len(s.exact)+search.MaxByMeaning+len(s.near))
	add := func(id ulid.ULID) bool {
		if seen[id] {
			return false
		}
		seen[id] = true
		ids = append(ids, id)
		return true
	}
	for _, id := range s.exact {
		add(id)
	}

	check := q
	check.SortByRank, check.SortKeys, check.CollapseThreads = false, nil, false
	check.Position, check.LimitSet = 0, true
	byMeaning = map[ulid.ULID]bool{}
	var asked, inIndex, inStore int // of the closest: all, those that pass the index, and then the database
	listed, listedStore := s.list == nil, false
	for size := firstBatch; ; {
		batch := make([]ulid.ULID, 0, size)
		closest := s.byMean.Next(size)
		for _, c := range closest {
			if !seen[c.ID] {
				batch = append(batch, c.ID)
			}
		}
		if len(closest) == 0 {
			break
		}
		asked += len(batch)
		if s.among != nil && len(batch) > 0 {
			in, err := s.among(ctx, batch)
			if err != nil {
				return nil, nil, false, err
			}
			batch = slices.DeleteFunc(batch, func(id ulid.ULID) bool { return !in[id] })
		}
		inIndex += len(batch)
		if len(batch) > 0 {
			check.RestrictIDs, check.Limit = batch, len(batch)
			found, _, err := tx.QueryEmails(ctx, check)
			if err != nil {
				return nil, nil, false, err
			}
			inStore += len(found)
			pass := inSet(found)
			for _, id := range batch {
				if pass[id] && len(byMeaning) < search.MaxByMeaning && add(id) {
					byMeaning[id] = true
				}
			}
		}
		need := search.MaxByMeaning - len(byMeaning)
		if need == 0 {
			break
		}

		if !listed && float64(inIndex) < listBelow*float64(asked) {
			listed = true
			ids, ok, err := s.list(ctx)
			if err != nil {
				return nil, nil, false, err
			}
			if ok {
				s.byMean.Keep(inSet(ids))
				s.among = nil
			}
		}
		if !listedStore && float64(inStore) < listStoreBelow*float64(inIndex) {
			listedStore = true
			all := check
			all.RestrictIDs, all.Limit = nil, maxStoreListed+1
			ids, _, err := tx.QueryEmails(ctx, all)
			if err != nil {
				return nil, nil, false, err
			}
			if len(ids) <= maxStoreListed {
				s.byMean.Keep(inSet(ids))
			}
		}
		// As many as should do, from what passed so far.
		next := size * 4
		if inStore > 0 {
			next = min(next, need*asked/inStore*5/4)
		}
		size = max(next, firstBatch)
	}
	filled = len(byMeaning) >= search.MaxByMeaning
	for _, id := range s.near {
		add(id)
		// It has nearly the words: that is why it is here, whatever it means.
		delete(byMeaning, id)
	}
	return ids, byMeaning, filled, nil
}
