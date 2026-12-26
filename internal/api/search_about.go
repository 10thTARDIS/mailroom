// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"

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
	// within, when not nil, holds the messages that pass the clauses beside it which
	// the index answers. The other two lists have them applied already.
	within map[ulid.ULID]bool
	capped bool
}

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
	q.Fuzzy = true
	if out.near, capped, mErr = runIndex(ctx, svc, userID, q, limit); mErr != nil {
		return nil, mErr
	}
	out.capped = out.capped || capped
	if _, all := p.index.Root.(search.All); !all {
		ids, capped, mErr := runIndex(ctx, svc, userID, p.index, search.MaxLimit)
		if mErr != nil {
			return nil, mErr
		}
		out.capped = out.capped || capped
		out.within = make(map[ulid.ULID]bool, len(ids))
		for _, id := range ids {
			out.within[id] = true
		}
	}
	var err error
	if out.byMean, err = svc.RankByMeaning(ctx, userID, p.about); err != nil {
		return nil, &MethodError{Type: errServerFail, Description: err.Error()}
	}
	return out, nil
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
	for size := 2 * search.MaxByMeaning; len(byMeaning) < search.MaxByMeaning; size *= 4 {
		closest := s.byMean.Next(size)
		if len(closest) == 0 {
			break
		}
		check.RestrictIDs = check.RestrictIDs[:0:0]
		for _, c := range closest {
			if !seen[c.ID] && (s.within == nil || s.within[c.ID]) {
				check.RestrictIDs = append(check.RestrictIDs, c.ID)
			}
		}
		if len(check.RestrictIDs) == 0 {
			continue
		}
		check.Limit = len(check.RestrictIDs)
		found, _, err := tx.QueryEmails(ctx, check)
		if err != nil {
			return nil, nil, false, err
		}
		pass := make(map[ulid.ULID]bool, len(found))
		for _, id := range found {
			pass[id] = true
		}
		for _, id := range check.RestrictIDs {
			if pass[id] && len(byMeaning) < search.MaxByMeaning && add(id) {
				byMeaning[id] = true
			}
		}
	}
	filled = len(byMeaning) >= search.MaxByMeaning
	for _, id := range s.near {
		add(id)
		// It has nearly the words: that is why it is here, whatever it means.
		delete(byMeaning, id)
	}
	return ids, byMeaning, filled, nil
}
