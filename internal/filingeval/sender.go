// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"slices"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/placement"
)

// SenderOnly files a message where the user filed most of that sender's mail, and the
// newest of them on a tie. It knows nothing else, so it is what any content model has to
// beat (#376).
type SenderOnly struct{ areas map[string]ulid.ULID }

// Learn implements Model.
func (m *SenderOnly) Learn(fs []Filing) {
	m.areas = map[string]ulid.ULID{}
	for sender, mine := range bySender(fs) {
		m.areas[sender] = usual(mine)
	}
}

// File implements Model.
func (m *SenderOnly) File(q Question) (ulid.ULID, bool) {
	a, ok := m.areas[q.Sender]
	return a, ok
}

func bySender(fs []Filing) map[string][]Filing {
	out := map[string][]Filing{}
	for _, f := range fs {
		out[f.Sender] = append(out[f.Sender], f)
	}
	return out
}

// usual is the area with the most filings, and the one filed into last on a tie.
func usual(fs []Filing) ulid.ULID {
	fs = slices.Clone(fs)
	slices.SortFunc(fs, order)
	n := map[ulid.ULID]int{}
	most := 0
	for _, f := range fs {
		n[f.Area]++
		most = max(most, n[f.Area])
	}
	for _, f := range slices.Backward(fs) {
		if n[f.Area] == most {
			return f.Area
		}
	}
	return ulid.ULID{}
}

// Residual is what the sender does not explain about later mail, for one area. Every
// filed message is in exactly one of the first four.
type Residual struct {
	// Explained: the sender's usual area was right.
	Explained int
	// Mixed: the sender had been filed into several areas, and the usual one was wrong.
	Mixed int
	// Changed: the sender had always been filed into one other area.
	Changed int
	// NewSender: nothing had been filed from this address.
	NewSender int
	// NewSameDomain is the part of NewSender whose domain had been filed, and whose
	// domain's usual area was right. Free mail domains never count.
	NewSameDomain int
}

// Filed is all of the area's later mail.
func (r Residual) Filed() int { return r.Explained + r.Mixed + r.Changed + r.NewSender }

// Left is what the sender does not explain.
func (r Residual) Left() int { return r.Mixed + r.Changed + r.NewSender }

func (r *Residual) add(o Residual) {
	r.Explained += o.Explained
	r.Mixed += o.Mixed
	r.Changed += o.Changed
	r.NewSender += o.NewSender
	r.NewSameDomain += o.NewSameDomain
}

// Residuals classifies the later mail of a split by area, and in total.
func Residuals(s Split) (areas map[ulid.ULID]Residual, all Residual) {
	senders := bySender(s.Train)
	domains := map[string][]Filing{}
	for _, f := range s.Train {
		if _, d, ok := placement.KeysFor(f.Sender); ok && !placement.IsFreemail(d.Value) {
			domains[d.Value] = append(domains[d.Value], f)
		}
	}
	areas = map[ulid.ULID]Residual{}
	for _, f := range s.Test {
		var one Residual
		mine := senders[f.Sender]
		switch {
		case len(mine) == 0:
			one.NewSender = 1
			if _, d, ok := placement.KeysFor(f.Sender); ok && len(domains[d.Value]) > 0 && usual(domains[d.Value]) == f.Area {
				one.NewSameDomain = 1
			}
		case usual(mine) == f.Area:
			one.Explained = 1
		case distinctAreas(mine) > 1:
			one.Mixed = 1
		default:
			one.Changed = 1
		}
		r := areas[f.Area]
		r.add(one)
		areas[f.Area] = r
		all.add(one)
	}
	return areas, all
}

func distinctAreas(fs []Filing) int {
	seen := map[ulid.ULID]bool{}
	for _, f := range fs {
		seen[f.Area] = true
	}
	return len(seen)
}

// Topics is how senders divide over areas, over all filings and without a split: it
// describes and predicts nothing.
type Topics struct {
	Senders, Filings int
	// OneArea are the senders always filed into one area.
	OneArea int
	// Moved are the senders that went from one area to another once and stayed. That is
	// a changed mind, which recency already handles.
	Moved int
	// Alternating are the senders that went back and forth: one sender, several topics.
	// This is the mail that only its content can tell apart.
	Alternating int
	// AlternatingFilings is their mail, and OutsideUsual the part of it not in the
	// sender's usual area.
	AlternatingFilings, OutsideUsual int
}

// MeasureTopics counts them.
func MeasureTopics(s Set) Topics {
	t := Topics{Filings: len(s.Filings)}
	for _, fs := range bySender(s.Filings) {
		t.Senders++
		slices.SortFunc(fs, order)
		switches := 0
		for i := 1; i < len(fs); i++ {
			if fs[i].Area != fs[i-1].Area {
				switches++
			}
		}
		switch switches {
		case 0:
			t.OneArea++
		case 1:
			t.Moved++
		default:
			t.Alternating++
			t.AlternatingFilings += len(fs)
			u := usual(fs)
			for _, f := range fs {
				if f.Area != u {
					t.OutsideUsual++
				}
			}
		}
	}
	return t
}
