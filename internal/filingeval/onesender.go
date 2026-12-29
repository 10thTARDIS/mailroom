// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"cmp"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/placement"
)

// ONE SENDER, SEVERAL AREAS (#380). Where one address sends mail that the user files into
// several areas, and the kind of mail doesn't tell them apart, would the meaning of the
// message? Each message is asked about as it was when it came: only what the user had filed
// from that sender before then is known.
//
// It is a replay and not a log. The filings and the text are there anyway, so what would
// have been decided can be worked out at any time, and there is no second copy of
// anything to keep, to protect or to delete.

// Placed is a message and the area it is in.
type Placed struct {
	Filing
	// Stream is the kind of mail (kind.Stream), "" when it is not known.
	Stream string
}

// BySender decides among the areas one sender's mail was filed into.
type BySender struct {
	// Clear is how much closer the best area has to be than the next.
	Clear float64
}

const (
	// minEach is how many of the sender's messages an area needs to be one to choose.
	minEach = 2
	// closestIn is how many of an area's messages say how close it is.
	closestIn = 3
)

// Decision is what would have been done with one message, and why.
type Decision struct {
	Message Placed
	Area    ulid.ULID
	// Like is the closest message that the user filed into Area.
	Like ulid.ULID
}

// Decide names the area whose mail is closest to the message, of the user's earlier
// filings from the same sender. asked is false when there is nothing to choose between.
func (b BySender) Decide(m Placed, before []Placed) (d Decision, asked, ok bool) {
	areas := map[ulid.ULID][]Placed{}
	for _, f := range before {
		if m.Stream == "" || f.Stream == m.Stream {
			areas[f.Area] = append(areas[f.Area], f)
		}
	}
	for id, fs := range areas {
		if len(fs) < minEach {
			delete(areas, id)
		}
	}
	if len(areas) < 2 {
		return d, false, false
	}
	if m.Content == nil || m.Content.Vector == nil {
		return d, true, false
	}
	d.Message = m
	best, next := math.Inf(-1), math.Inf(-1)
	for id, fs := range areas {
		type near struct {
			id   ulid.ULID
			like float64
		}
		var all []near
		for _, f := range fs {
			if f.Content != nil && len(f.Content.Vector) == len(m.Content.Vector) {
				n := near{id: f.Message}
				for i, x := range f.Content.Vector {
					n.like += float64(x * m.Content.Vector[i])
				}
				all = append(all, n)
			}
		}
		if len(all) < minEach {
			continue
		}
		slices.SortFunc(all, func(a, b near) int { return cmp.Or(cmp.Compare(b.like, a.like), a.id.Compare(b.id)) })
		sum := 0.0
		few := all[:min(closestIn, len(all))]
		for _, n := range few {
			sum += n.like
		}
		switch like := sum / float64(len(few)); {
		case like > best || like == best && id.Compare(d.Area) < 0:
			best, next, d.Area, d.Like = like, best, id, all[0].id
		case like > next:
			next = like
		}
	}
	// With one area left there is nothing it was closer than.
	return d, true, !math.IsInf(next, -1) && best-next >= b.Clear
}

// Trial is how it did.
type Trial struct {
	// Mail that arrived in the time looked at, by what there was to go by.
	Arrived, OneArea, Asked, Answered int
	// Filed is the asked mail that the user then filed: the answer is known.
	Filed, FiledAnswered, FiledRight int
	Areas                            map[ulid.ULID]AreaResult
	// NowAnswered and NowRight are what learned sorting does today with the same mail,
	// and UsualRight what the sender's most usual area would get.
	NowAnswered, NowRight, UsualRight int
	// Left is the asked mail that the user left where Mailroom had put it. Answering
	// anything else would have moved mail nobody complained about.
	Left, LeftAnswered, LeftSame int
	// Chance is how often FiledRight would come up if the answers had nothing to do with
	// the messages, given which areas each sender's mail goes to.
	Chance    float64
	Decisions []Decision
}

// Replay asks about every message that arrived since then. all is every message that is in
// an area; By says who put it there.
func (b BySender) Replay(all []Placed, since time.Time) Trial {
	out := Trial{Areas: map[ulid.ULID]AreaResult{}}
	senders := map[string][]Placed{}
	for _, m := range all {
		if m.Sender != "" {
			senders[m.Sender] = append(senders[m.Sender], m)
		}
	}
	expected := 0.0
	for _, mail := range senders {
		said, actual, n := map[ulid.ULID]int{}, map[ulid.ULID]int{}, 0
		for _, m := range mail {
			if m.Arrived.Before(since) {
				continue
			}
			out.Arrived++
			var before []Placed
			for _, f := range mail {
				if f.By == ByUser && f.Message != m.Message && f.At.Before(m.Arrived) {
					before = append(before, f)
				}
			}
			d, asked, ok := b.Decide(m, before)
			if !asked {
				if len(before) > 0 {
					out.OneArea++
				}
				continue
			}
			out.Asked++
			if ok {
				out.Answered++
				out.Decisions = append(out.Decisions, d)
			}
			if m.By != ByUser {
				out.Left++
				if ok {
					out.LeftAnswered++
					if d.Area == m.Area {
						out.LeftSame++
					}
				}
				continue
			}
			out.Filed++
			now, usual := today(m, before)
			if now != (ulid.ULID{}) {
				out.NowAnswered++
				if now == m.Area {
					out.NowRight++
				}
			}
			if usual == m.Area {
				out.UsualRight++
			}
			a := out.Areas[m.Area]
			a.Filed++
			out.Areas[m.Area] = a
			if !ok {
				continue
			}
			out.FiledAnswered++
			said[d.Area]++
			actual[m.Area]++
			n++
			a = out.Areas[d.Area]
			if d.Area == m.Area {
				out.FiledRight++
				a.Right++
			} else {
				a.Wrong++
			}
			out.Areas[d.Area] = a
		}
		for id, k := range said {
			expected += float64(k) * float64(actual[id]) / float64(n)
		}
	}
	out.Chance = math.NaN()
	if out.FiledAnswered > 0 {
		out.Chance = expected / float64(out.FiledAnswered)
	}
	for id, a := range out.Areas {
		a.Gate = placement.Gate(placement.GateCounts{Kept: a.Right, Corrected: a.Wrong})
		out.Areas[id] = a
	}
	slices.SortFunc(out.Decisions, func(a, b Decision) int { return a.Message.Message.Compare(b.Message.Message) })
	return out
}

// today is what learned sorting decides on the sender's address, zero for nothing, and the
// area most of the sender's mail went to. Both go by the kind of mail.
func today(m Placed, before []Placed) (now, usual ulid.ULID) {
	e := placement.Evidence{Filings: map[ulid.ULID]int{}, Addresses: 1}
	for _, f := range before {
		if m.Stream != "" && f.Stream != m.Stream {
			continue
		}
		e.Filings[f.Area]++
		if f.At.After(e.LatestFiling) {
			e.LatestFiling = f.At
		}
		e.Timeline = append(e.Timeline, placement.TimedFiling{Area: f.Area, At: f.At})
	}
	for id, n := range e.Filings {
		if had := e.Filings[usual]; n > had || n == had && id.Compare(usual) < 0 {
			usual = id
		}
	}
	if v := placement.Judge(placement.KeyAddress, e); v.Reason == placement.Confident && v.Area != nil {
		now = *v.Area
	}
	return now, usual
}

// Shuffled is Replay where each sender's filings teach each other's areas, many times
// over: how often it is right then, and how often chance would be. A trial that is still
// better than chance knows the answers from somewhere it should not.
func (b BySender) Shuffled(all []Placed, since time.Time) Control {
	return shuffledTrial(all, func(mixed []Placed) Trial { return b.Replay(mixed, since) })
}

func shuffledTrial(all []Placed, replay func([]Placed) Trial) Control {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a repeatable measurement, not a secret
	var got, want []float64
	answers := 0
	for range shuffles {
		mixed := slices.Clone(all)
		bySender := map[string][]int{}
		for i, m := range mixed {
			if m.By == ByUser {
				bySender[m.Sender] = append(bySender[m.Sender], i)
			}
		}
		names := make([]string, 0, len(bySender))
		for s := range bySender {
			names = append(names, s)
		}
		slices.Sort(names)
		for _, s := range names {
			at := bySender[s]
			r.Shuffle(len(at), func(i, j int) { mixed[at[i]].Area, mixed[at[j]].Area = mixed[at[j]].Area, mixed[at[i]].Area })
		}
		if t := replay(mixed); t.FiledAnswered > 0 {
			got = append(got, float64(t.FiledRight)/float64(t.FiledAnswered))
			want = append(want, t.Chance)
			answers += t.FiledAnswered
		}
	}
	c := Control{Verdict: TooFew, Got: mean(got), Want: mean(want)}
	if len(got) < shuffles/2 || answers < minAnswers*len(got) {
		return c
	}
	c.Verdict = Passed
	spread := 0.0
	for i := range got {
		x := got[i] - want[i] - (c.Got - c.Want)
		spread += x * x
	}
	if c.Got-c.Want > shuffleSlack+3*math.Sqrt(spread)/float64(len(got)) {
		c.Verdict = Failed
	}
	return c
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}
