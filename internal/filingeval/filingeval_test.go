// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/placement"
)

var day = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

func id(n int) (u ulid.ULID) {
	u[14], u[15] = byte(n>>8), byte(n)
	return u
}

var bills, news, family = id(9001), id(9002), id(9003)

// filed is mail n from sender, filed by the user on the day it arrived, d days after D.
func filed(n int, sender string, area ulid.ULID, d int) Filing {
	at := day.AddDate(0, 0, d)
	return Filing{Message: id(n), Thread: id(5000 + n), Sender: sender, Area: area, By: ByUser, At: at.Add(time.Hour), Arrived: at}
}

func TestOnlyTheUsersNewestFilingCounts(t *testing.T) {
	learned, desk := filed(1, "a@x.example", bills, -9), filed(2, "a@x.example", bills, -9)
	learned.By, desk.By = "learned", "desk"
	later := filed(3, "a@x.example", news, -9)
	later.At = later.At.Add(time.Hour)
	s := NewSet([]Filing{learned, desk, later, filed(3, "a@x.example", bills, -9), filed(4, "", bills, -9)})
	if len(s.Filings) != 1 || s.Filings[0].Area != news {
		t.Fatalf("filings = %+v, want the newest one of message 3", s.Filings)
	}
	if s.NotUser["learned"] != 1 || s.NotUser["desk"] != 1 || s.NoSender != 1 || s.Refiled != 1 {
		t.Errorf("left out: %+v, no sender %d, refiled %d", s.NotUser, s.NoSender, s.Refiled)
	}
}

func TestSplits(t *testing.T) {
	late := filed(2, "a@x.example", bills, -3)
	late.At = day.AddDate(0, 0, 2)
	reply := filed(5, "new@y.example", family, 4)
	reply.Thread = id(5001)
	s := NewSet([]Filing{
		filed(1, "a@x.example", bills, -5), late,
		filed(3, "a@x.example", bills, 1), filed(4, "b@y.example", news, 0), reply,
	})
	got := s.Split(day, Later)
	if len(got.Train) != 1 || len(got.Test) != 3 || got.FiledLate != 1 || got.Known != 0 {
		t.Errorf("later: %d teach, %d score, %d filed late, %d known", len(got.Train), len(got.Test), got.FiledLate, got.Known)
	}
	got = s.Split(day, NewSenders)
	if len(got.Test) != 1 || got.Test[0].Message != id(4) || got.Known != 2 {
		t.Errorf("new senders: %d score, %d known, want only message 4", len(got.Test), got.Known)
	}
	for _, k := range []Kind{Later, NewSenders} {
		if err := s.Split(day, k).Check(); err != nil {
			t.Errorf("%s: %v", k, err)
		}
	}
}

// Every way to leak is refused, and nothing is scored.
func TestALeakIsRefused(t *testing.T) {
	good := NewSet([]Filing{filed(1, "a@x.example", bills, -5), filed(4, "b@y.example", news, 1)})
	for name, leak := range map[string]func(*Split){
		"the sender": func(s *Split) { s.Test = append(s.Test, filed(9, "a@x.example", bills, 2)) },
		"the conversation": func(s *Split) {
			f := filed(9, "c@z.example", bills, 2)
			f.Thread = id(5001)
			s.Test = append(s.Test, f)
		},
		"the message":         func(s *Split) { f := filed(1, "c@z.example", bills, 2); s.Test = append(s.Test, f) },
		"a later filing":      func(s *Split) { s.Train = append(s.Train, filed(9, "c@z.example", bills, 2)) },
		"earlier mail scores": func(s *Split) { s.Test = append(s.Test, filed(9, "c@z.example", bills, -2)) },
		"a rule's own filing": func(s *Split) { f := filed(9, "c@z.example", bills, -2); f.By = "rule"; s.Train = append(s.Train, f) },
		"learned scores":      func(s *Split) { f := filed(9, "c@z.example", bills, 2); f.By = "learned"; s.Test = append(s.Test, f) },
	} {
		s := good.Split(day, NewSenders)
		if _, err := Evaluate(s, &SenderOnly{}); err != nil {
			t.Fatalf("the clean split: %v", err)
		}
		leak(&s)
		if _, err := Evaluate(s, &SenderOnly{}); !errors.Is(err, ErrLeak) {
			t.Errorf("%s: err = %v, want ErrLeak", name, err)
		}
		if _, err := Controls(s, func() Model { return &SenderOnly{} }); !errors.Is(err, ErrLeak) {
			t.Errorf("%s: controls ran on a split that leaks", name)
		}
	}
}

func TestPrecisionIsAboutWhatTheModelPutThere(t *testing.T) {
	s := NewSet([]Filing{
		filed(1, "a@x.example", bills, -5), filed(2, "b@y.example", news, -5),
		filed(3, "a@x.example", bills, 1), filed(4, "a@x.example", bills, 2), filed(5, "a@x.example", news, 3),
		filed(6, "b@y.example", news, 1), filed(7, "new@z.example", family, 1),
	})
	r, err := Evaluate(s.Split(day, Later), &SenderOnly{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Train != 2 || r.Test != 5 || r.Answered != 4 || r.Right != 3 {
		t.Errorf("result = %+v", r)
	}
	b, n, f := r.Areas[bills], r.Areas[news], r.Areas[family]
	if b.Filed != 2 || b.Right != 2 || b.Wrong != 1 || n.Filed != 2 || n.Right != 1 || n.Wrong != 0 || f.Filed != 1 || f.Right+f.Wrong != 0 {
		t.Errorf("areas: bills %+v, news %+v, family %+v", b, n, f)
	}
	if want := placement.Gate(placement.GateCounts{Kept: 2, Corrected: 1}); b.Gate != want {
		t.Errorf("gate = %+v, want %+v", b.Gate, want)
	}
	// It said bills 3 times of 4 and news once; the user said 2 and 2.
	if want := 0.75*0.5 + 0.25*0.5; math.Abs(r.Chance-want) > 1e-9 {
		t.Errorf("chance = %v, want %v", r.Chance, want)
	}
}

// mailbox is forty senders with one usual area each, over two years, that changes for a
// quarter of them on the split day.
func mailbox() Set {
	rng := rand.New(rand.NewPCG(7, 7))
	var fs []Filing
	areas := []ulid.ULID{bills, news, family, bills, news}
	for n := range 1200 {
		k := rng.IntN(40)
		area, d := areas[k%5], n-600
		if d >= 0 && k%4 == 0 {
			area = areas[(k+1)%5]
		}
		fs = append(fs, filed(n+1, fmt.Sprintf("s%d@x.example", k), area, d))
	}
	return NewSet(fs)
}

func TestControlsPassForAnHonestModel(t *testing.T) {
	s := mailbox().Split(day, Later)
	r, _ := Evaluate(s, &SenderOnly{})
	c, err := Controls(s, func() Model { return &SenderOnly{} })
	if err != nil {
		t.Fatal(err)
	}
	if !c.OK() || c.Shuffled.Verdict != Passed || c.NoSplit.Verdict != Passed {
		t.Fatalf("controls = %+v", c)
	}
	if r.Rate() < 0.6 || c.Shuffled.Got > r.Rate()-0.2 {
		t.Errorf("score %.2f, shuffled %.2f: the shuffle took nothing away", r.Rate(), c.Shuffled.Got)
	}
	if c.NoSplit.Got < r.Rate()+0.05 {
		t.Errorf("without the time split %.2f, with it %.2f: want it visibly higher", c.NoSplit.Got, r.Rate())
	}
}

// peek knows the answers whatever it is taught: the leak a feature can smuggle in, such
// as one computed after the message was filed.
type peek struct {
	SenderOnly
	answers map[ulid.ULID]ulid.ULID
	every   int
}

func (p *peek) File(q Question) (ulid.ULID, bool) {
	if int(q.Message[15])%p.every == 0 {
		return p.answers[q.Message], true
	}
	return p.SenderOnly.File(q)
}

func TestTheShuffleFindsAModelThatKnowsTheAnswers(t *testing.T) {
	set := mailbox()
	answers := map[ulid.ULID]ulid.ULID{}
	for _, f := range set.Filings {
		answers[f.Message] = f.Area
	}
	s := set.Split(day, Later)
	for _, every := range []int{1, 5} {
		c, err := Controls(s, func() Model { return &peek{answers: answers, every: every} })
		if err != nil {
			t.Fatal(err)
		}
		if c.OK() || c.Shuffled.Verdict != Failed {
			t.Errorf("one answer in %d known: controls = %+v, want the shuffle to fail", every, c)
		}
	}
}

func TestControlsSayWhenThereIsTooLittleMail(t *testing.T) {
	s := NewSet([]Filing{filed(1, "a@x.example", bills, -5), filed(3, "a@x.example", bills, 1)}).Split(day, Later)
	c, err := Controls(s, func() Model { return &SenderOnly{} })
	if err != nil || c.Shuffled.Verdict != TooFew || c.NoSplit.Verdict != TooFew {
		t.Errorf("controls = %+v, %v", c, err)
	}
	empty, err := Evaluate(NewSet(nil).Split(day, Later), &SenderOnly{})
	if err != nil || empty.Answered != 0 || !math.IsNaN(empty.Rate()) {
		t.Errorf("empty = %+v, %v", empty, err)
	}
}

func TestResidualsByHand(t *testing.T) {
	s := NewSet([]Filing{
		// mixed: two in bills, one in news. steady: bills only.
		filed(1, "mixed@x.example", bills, -9), filed(2, "mixed@x.example", news, -8), filed(3, "mixed@x.example", bills, -7),
		filed(4, "steady@y.example", bills, -6), filed(5, "pal@gmail.com", family, -6),
		filed(10, "mixed@x.example", bills, 1),     // explained
		filed(11, "mixed@x.example", news, 2),      // mixed
		filed(12, "steady@y.example", news, 3),     // changed
		filed(13, "other@y.example", bills, 4),     // new, and its domain says bills
		filed(14, "third@y.example", news, 5),      // new, and its domain is wrong
		filed(15, "stranger@gmail.com", family, 6), // new; a free mail domain says nothing
	})
	areas, all := Residuals(s.Split(day, Later))
	if want := (Residual{Explained: 1, Mixed: 1, Changed: 1, NewSender: 3, NewSameDomain: 1}); all != want {
		t.Errorf("all = %+v, want %+v", all, want)
	}
	if want := (Residual{Mixed: 1, Changed: 1, NewSender: 1}); areas[news] != want {
		t.Errorf("news = %+v, want %+v", areas[news], want)
	}
	if areas[bills].Filed() != 2 || areas[bills].Left() != 1 || areas[family].Left() != 1 {
		t.Errorf("bills %+v, family %+v", areas[bills], areas[family])
	}
}

func TestUsualTakesTheNewestOnATie(t *testing.T) {
	if got := usual([]Filing{filed(2, "a", news, 2), filed(1, "a", bills, 1)}); got != news {
		t.Errorf("usual = %v, want the newest", got)
	}
}

func TestTopicsByHand(t *testing.T) {
	var fs []Filing
	n := 0
	add := func(sender string, areas ...ulid.ULID) {
		for _, a := range areas {
			n++
			fs = append(fs, filed(n, sender, a, n))
		}
	}
	add("one@x.example", bills, bills)
	add("moved@x.example", bills, bills, news)
	add("both@x.example", bills, news, bills, bills, news)
	want := Topics{Senders: 3, Filings: 10, OneArea: 1, Moved: 1, Alternating: 1, AlternatingFilings: 5, OutsideUsual: 2}
	if got := MeasureTopics(NewSet(fs)); got != want {
		t.Errorf("topics = %+v, want %+v", got, want)
	}
}
