// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/placement"
)

// ONE SENDER, SEVERAL KINDS OF MAIL (#627, ADR-032 amendment). A sender's newsletter and
// their sign-in codes come from one address and belong in different areas. So what the
// user filed teaches its own kind of mail only, and so does a correction:
//
//   - A message whose kind was filed goes by those filings.
//   - One whose kind was never filed goes by the sender's filings of no known kind, and
//     when there are none, learned sorting leaves it to the desk (placement.OtherKind).
//   - A sign-in code goes by filings of codes only. Otherwise the desk puts it in
//     Updates, whatever else the sender's mail taught (#628).
//   - A message of no known kind goes by all of them, as it did before.
//
// The kind is read from the message's stored headers each time (kind.StreamOf), so a
// better classifier needs no backfill, and every path below sees the same one.

// kindFactColumns are the columns of app.messages m that kind.Facts is made of, in the
// order of kindFactScan.
const kindFactColumns = `COALESCE(m.from_address::text, ''), COALESCE(m.subject, ''), COALESCE(m.snippet, ''),
		       COALESCE(m.list_id, ''), COALESCE(m.list_unsubscribe, ''),
		       COALESCE(m.list_unsubscribe_post, ''), COALESCE(m.auto_submitted, ''),
		       COALESCE(m.precedence, ''), COALESCE(m.feedback_id, ''),
		       COALESCE(m.dkim_domains, '{}'::text[]), COALESCE(m.return_path, ''),
		       COALESCE(m.recipient_count, 0),
		       (m.in_reply_to IS NOT NULL AND m.in_reply_to <> '')`

func kindFactScan(f *kind.Facts) []any {
	return []any{&f.FromAddress, &f.Subject, &f.Preview, &f.ListID, &f.ListUnsubscribe, &f.ListUnsubscribePost,
		&f.AutoSubmitted, &f.Precedence, &f.FeedbackID, &f.DKIMDomains, &f.ReturnPath, &f.RecipientCount, &f.IsReply}
}

func streamOfFacts(f kind.Facts) kind.Stream {
	f.FromDomain = addressDomain(f.FromAddress)
	return kind.StreamFor(f)
}

// messageStream is the stream of one stored message, and none when there is no such
// message.
func (tx *UserTx) messageStream(ctx context.Context, id ulid.ULID) (kind.Stream, error) {
	rows, err := tx.tx.Query(ctx, `SELECT `+kindFactColumns+` FROM app.messages m WHERE m.user_id = $1 AND m.id = $2`,
		tx.userID.String(), id.String())
	if err != nil {
		return kind.NoStream, fmt.Errorf("store: kind of a message: %w", err)
	}
	defer rows.Close()
	out := kind.NoStream
	for rows.Next() {
		var f kind.Facts
		if err := rows.Scan(kindFactScan(&f)...); err != nil {
			return kind.NoStream, fmt.Errorf("store: kind of a message (scan): %w", err)
		}
		out = streamOfFacts(f)
	}
	return out, rows.Err()
}

// learnedMemory is everything learned sorting goes by: the evidence of every key, for
// each kind of mail apart and for all of it.
type learnedMemory struct {
	streams map[kind.Stream]keyEvidence
	all     keyEvidence
	own     map[string]bool
}

type keyEvidence map[placement.Key]placement.Evidence

// memoryStreams are the parts a sender's mail is kept in.
var memoryStreams = []kind.Stream{kind.Code, kind.Bulk, kind.Event, kind.Person, kind.NoStream}

func newLearnedMemory(filings []placementFiling, corrections []placementCorrection, own map[string]bool) learnedMemory {
	part := func(in func(kind.Stream) bool) keyEvidence {
		out := keyEvidence{}
		byAddr, byDomain := aggregatePlacementEvidence(slices.DeleteFunc(slices.Clone(filings), func(f placementFiling) bool { return !in(f.Stream) }))
		for v, e := range byAddr {
			out[placement.Key{Kind: placement.KeyAddress, Value: v}] = e
		}
		for v, e := range byDomain {
			out[placement.Key{Kind: placement.KeyDomain, Value: v}] = e
		}
		for _, c := range corrections {
			if in(c.Stream) {
				e := out[c.Key]
				c.applyTo(&e)
				out[c.Key] = e
			}
		}
		return out
	}
	m := learnedMemory{streams: map[kind.Stream]keyEvidence{}, own: own}
	for _, s := range memoryStreams {
		m.streams[s] = part(func(o kind.Stream) bool { return o == s })
	}
	m.all = part(func(kind.Stream) bool { return true })
	return m
}

// evidence is what a message of stream s goes by for key k. other is true when there is
// nothing, because the user filed only other kinds of mail from there.
func (m learnedMemory) evidence(k placement.Key, s kind.Stream) (e placement.Evidence, other bool) {
	if s == kind.NoStream {
		return m.all[k], false
	}
	own := m.streams[s][k]
	if own.Total() > 0 {
		return own, false
	}
	if e := m.streams[kind.NoStream][k]; e.Total() > 0 && s != kind.Code {
		// A correction of this kind of mail still blocks it: the user may have taken
		// the label off without filing the message anywhere.
		placementCorrection{Latest: own.LatestCorrection, LatestSingle: own.LatestSingleCorrection}.applyTo(&e)
		return e, false
	}
	return placement.Evidence{}, m.all[k].Total() > 0
}

// decide is placement.Decide for a message of stream s: THE decision of ingest, the
// backfill, the reports and the sender card.
func (m learnedMemory) decide(address, domain placement.Key, s kind.Stream) (placement.Decision, LearnedEvidence) {
	ev := LearnedEvidence{Stream: s, DomainFallbackBlocked: placement.DomainFallbackBlocked(domain.Value, m.own)}
	ev.Address, ev.AddressOtherKind = m.evidence(address, s)
	ev.Domain, ev.DomainOtherKind = m.evidence(domain, s)
	ev.AddressVerdict = judgeKind(placement.KeyAddress, ev.Address, ev.AddressOtherKind)
	ev.DomainVerdict = judgeKind(placement.KeyDomain, ev.Domain, ev.DomainOtherKind)
	switch {
	case ev.AddressOtherKind:
		// The address decides whenever it has any evidence, so its domain is not asked.
		return placement.Decision{Key: address, Reason: placement.OtherKind}, ev
	case ev.Address.Total() == 0 && ev.DomainOtherKind && !ev.DomainFallbackBlocked:
		return placement.Decision{Key: domain, Reason: placement.OtherKind}, ev
	}
	return placement.Decide(address, domain, ev.Address, ev.Domain, m.own), ev
}

func judgeKind(k placement.KeyKind, e placement.Evidence, other bool) placement.Verdict {
	if other {
		return placement.Verdict{Reason: placement.OtherKind}
	}
	return placement.Judge(k, e)
}

// filedInto are the streams of the key's mail that the user filed into area.
func (m learnedMemory) filedInto(k placement.Key, area ulid.ULID) []kind.Stream {
	return slices.DeleteFunc(slices.Clone(memoryStreams), func(s kind.Stream) bool {
		return m.streams[s][k].Filings[area] == 0
	})
}

// learnedMemory reads what learned sorting goes by. keys and domain narrow it to one
// sender; nil and "" read everything. asOf, when not zero, leaves out what is newer.
func (tx *UserTx) learnedMemory(ctx context.Context, domain string, keys []placement.Key, asOf time.Time) (learnedMemory, []placementFiling, error) {
	filings, err := tx.placementFilings(ctx, domain, asOf)
	if err != nil {
		return learnedMemory{}, nil, err
	}
	m, err := tx.learnedMemoryOf(ctx, filings, keys, asOf)
	return m, filings, err
}

func (tx *UserTx) learnedMemoryOf(ctx context.Context, filings []placementFiling, keys []placement.Key, asOf time.Time) (learnedMemory, error) {
	corrections, err := tx.placementCorrections(ctx, keys, asOf)
	if err != nil {
		return learnedMemory{}, err
	}
	own, err := tx.ownIdentityDomains(ctx)
	if err != nil {
		return learnedMemory{}, err
	}
	return newLearnedMemory(filings, corrections, own), nil
}
