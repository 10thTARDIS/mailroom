// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"slices"

	"github.com/oklog/ulid/v2"
	"golang.org/x/sync/errgroup"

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
	// order puts the closest messages in a better order, once it is known which they are.
	order func(ctx context.Context, found []search.Similar) ([]search.Similar, error)

	// The clauses beside it that the index answers, when there are any. The lists of
	// words have them applied already; byMean does not. among says which of some
	// messages pass them, and list which messages do, unless they are more than
	// maxListed: then ok is false.
	among func(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID]bool, error)
	list  func(ctx context.Context) (ids []ulid.ULID, ok bool, _ error)
	// states are those of them that the database answers for byMean instead, because
	// it is faster (search.SplitStates); nil for none.
	states search.Node
}

// How the closest messages are held against the other clauses. On a 2013 server the
// index takes 0.05 ms to answer about one message and 0.25 ms to list one, so what is
// faster depends on how much mail a clause matches, and the first batch shows that.
const (
	firstBatch     = 150
	maxNear        = 200  // of the messages with nearly the words, which come after a hundred others
	maxListed      = 1000 // by the index
	maxStoreListed = 5000 // by the database, which is faster
	// Below this share of messages that pass, the matches are listed.
	listBelow      = 0.05
	listStoreBelow = 0.2
)

// findAbout asks the index. The clauses beside `about:` narrow all three lists.
func findAbout(ctx context.Context, svc *search.Service, userID ulid.ULID, p searchPlan, limit int) (*aboutSearch, *MethodError) {
	if !svc.FindsByMeaning() {
		return nil, &MethodError{Type: errUnsupportedFilter, Description: "about: and like: need search by meaning, which is off on this server"}
	}
	if p.about.Text == "" {
		return findLike(ctx, svc, userID, p)
	}
	out := &aboutSearch{order: func(ctx context.Context, found []search.Similar) ([]search.Similar, error) {
		return svc.OrderByWords(ctx, userID, p.about.Text, found)
	}}
	q := p.index
	q.Root = search.And{Nodes: []search.Node{p.index.Root, search.AboutWords(p.about.Text)}}
	strict, loose := q, q
	strict.Fuzzy, loose.Fuzzy = false, true
	// None of them needs what another finds, so they run at the same time.
	var g errgroup.Group
	var strictErr, looseErr, meanErr *MethodError
	g.Go(func() error {
		out.exact, out.capped, strictErr = runIndex(ctx, svc, userID, strict, limit)
		return nil
	})
	g.Go(func() error {
		out.near, _, looseErr = runIndex(ctx, svc, userID, loose, maxNear)
		return nil
	})
	g.Go(func() error {
		var err error
		if out.byMean, err = svc.RankByMeaning(ctx, userID, p.about.Text); err != nil {
			meanErr = meaningError(err)
		}
		return nil
	})
	_ = g.Wait()
	for _, mErr := range []*MethodError{meanErr, strictErr, looseErr} {
		if mErr != nil {
			return nil, mErr
		}
	}

	out.narrow(svc, userID, p)
	return out, nil
}

// findLike asks for the messages closest to one of the user's own (#629). It has no words
// to look for. The message itself is first, unless another clause leaves it out: it is
// what the others are compared with, and it is most often to be moved along with them.
func findLike(ctx context.Context, svc *search.Service, userID ulid.ULID, p searchPlan) (*aboutSearch, *MethodError) {
	out := &aboutSearch{order: func(_ context.Context, found []search.Similar) ([]search.Similar, error) { return found, nil }}
	var err error
	if out.byMean, err = svc.RankLike(ctx, userID, p.about.Like); err != nil {
		return nil, meaningError(err)
	}
	out.narrow(svc, userID, p)
	// Against every clause of the index: candidates takes this list as checked, and
	// among leaves out those that the database answers for the others (states).
	in, err := svc.Among(ctx, userID, p.index, []ulid.ULID{p.about.Like})
	if err != nil {
		return nil, searchError(err)
	}
	if in[p.about.Like] {
		out.exact = []ulid.ULID{p.about.Like}
	}
	return out, nil
}

func meaningError(err error) *MethodError {
	switch {
	case errors.Is(err, search.ErrNoVectors):
		return &MethodError{Type: errServerUnavailable, Description: "search by meaning is not ready yet: this mailbox is still being prepared for it"}
	case errors.Is(err, search.ErrNothingToCompare):
		return &MethodError{Type: errInvalidArguments, Description: "like: there is no such message, or it has no text to compare", NothingToCompare: true}
	}
	return &MethodError{Type: errServerFail, Description: err.Error()}
}

// narrow sets how the closest messages are held against the clauses beside it.
func (s *aboutSearch) narrow(svc *search.Service, userID ulid.ULID, p searchPlan) {
	rest := p.index
	rest.Root, s.states = search.SplitStates(p.index.Root)
	if _, all := rest.Root.(search.All); !all {
		s.among = func(ctx context.Context, ids []ulid.ULID) (map[ulid.ULID]bool, error) {
			return svc.Among(ctx, userID, rest, ids)
		}
		s.list = func(ctx context.Context) ([]ulid.ULID, bool, error) {
			q := rest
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
func (s *aboutSearch) candidates(ctx context.Context, tx *store.UserTx, q store.EmailQuery) (ids []ulid.ULID, byMeaning map[ulid.ULID]bool, filled bool, err error) {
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
	if s.states != nil {
		p, err := storePredicate(ctx, tx, s.states)
		if err != nil {
			return nil, nil, false, err
		}
		if check.Search != nil {
			p = store.SearchPredicate{Op: store.SearchAnd, Kids: []store.SearchPredicate{*check.Search, p}}
		}
		check.Search = &p
	}
	var near []search.Similar // the closest that pass
	score := map[ulid.ULID]float32{}
	var asked, inIndex, inStore int // of the closest: all, those that pass the index, and then the database
	listed, listedStore := s.list == nil, false
	for size := firstBatch; ; {
		batch := make([]ulid.ULID, 0, size)
		closest := s.byMean.Next(size)
		for _, c := range closest {
			score[c.ID] = c.Score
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
				if pass[id] && len(near) < search.MaxByMeaning {
					near = append(near, search.Similar{ID: id, Score: score[id]})
				}
			}
		}
		need := search.MaxByMeaning - len(near)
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
	filled = len(near) >= search.MaxByMeaning
	if near, err = s.order(ctx, near); err != nil {
		return nil, nil, false, err
	}
	byMeaning = make(map[ulid.ULID]bool, len(near))
	for _, c := range near {
		add(c.ID)
		byMeaning[c.ID] = true
	}
	for _, id := range s.near {
		add(id)
		// It has nearly the words: that is why it is here, whatever it means.
		delete(byMeaning, id)
	}
	return ids, byMeaning, filled, nil
}
