// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/oklog/ulid/v2"
)

func TestOnlyTheFirstMessageOfANewSenderScores(t *testing.T) {
	s := NewSet([]Filing{
		filed(1, "old@x.example", bills, -20),
		filed(2, "old@x.example", bills, 1),    // known
		filed(3, "a@x.example", news, 2),       // first
		filed(4, "a@x.example", news, 3),       // later, in the same week
		filed(5, "a@x.example", news, 9),       // known by then
		filed(6, "b@x.example", family, 8),     // first
		filed(7, "late@x.example", family, 15), // after the end
	})
	splits, later := s.NewSenderWeeks(day, day.AddDate(0, 0, 14))
	var got []int
	for _, one := range splits {
		if err := one.Check(); err != nil {
			t.Error(err)
		}
		for _, f := range one.Test {
			got = append(got, slices.IndexFunc(s.Filings, func(g Filing) bool { return g.Message == f.Message }))
		}
	}
	want := []int{2, 5}
	for i, f := range s.Filings { // the set is in order of filing
		if f.Message == id(3) {
			want[0] = i
		}
		if f.Message == id(6) {
			want[1] = i
		}
	}
	if len(splits) != 2 || later != 1 || !slices.Equal(got, want) {
		t.Errorf("%d weeks, %d later, scored %v, want %v", len(splits), later, got, want)
	}
	splits[0].Test = append(splits[0].Test, splits[1].Test...)
	if splits[0].Check() == nil {
		t.Error("mail from after the week scores in it")
	}
}

// writers is new senders all the time. Each writes about the topic of one area, with a
// share of its words from other topics, and with a name of its own in every message.
func writers(n int, noise float64) Set {
	rng := rand.New(rand.NewPCG(3, 4))
	areas := []ulid.ULID{bills, news, family}
	var fs []Filing
	for k := range n {
		a := rng.IntN(len(areas))
		for m := range 1 + rng.IntN(3) {
			words, vector := []string{fmt.Sprint("name", k), "the", "and"}, make([]float32, len(areas))
			for range 12 {
				topic := a
				if rng.Float64() < noise {
					topic = rng.IntN(len(areas))
				}
				words = append(words, fmt.Sprintf("topic%d-%d", topic, rng.IntN(30)))
				vector[topic] += 1.0 / 12
			}
			f := filed(len(fs)+1, fmt.Sprintf("s%d@x.example", k), areas[a], (k*200)/n-130+m)
			f.Content = &Content{Terms: NewTerms(words), Vector: vector}
			fs = append(fs, f)
		}
	}
	return NewSet(fs)
}

func TestTheTextPlacesNewSenders(t *testing.T) {
	splits, _ := writers(300, 0.3).NewSenderWeeks(day, day.AddDate(0, 0, 70))
	base, err := EvaluateAll(splits, func() Model { return &Commonest{} })
	if err != nil {
		t.Fatal(err)
	}
	for _, by := range []By{ByWords, ByMeaning, ByBoth} {
		t.Run(fmt.Sprint(by), func(t *testing.T) {
			t.Parallel()
			r, err := EvaluateAll(splits, func() Model { return &Nearest{By: by} })
			if err != nil {
				t.Fatal(err)
			}
			if r.Test < 80 || r.Rate() < 0.9 || r.Rate() < base.Rate()+0.3 {
				t.Errorf("%d: right %.2f of %d, always the commonest %.2f", by, r.Rate(), r.Test, base.Rate())
			}
			c, err := ControlsAll(splits, func() Model { return &Nearest{By: by} })
			if err != nil || c.Shuffled.Verdict != Passed || c.NoSplit.Verdict != Passed {
				t.Errorf("%d: controls %+v, %v", by, c, err)
			}
			careful, err := EvaluateAll(splits, func() Model { return &Careful{By: by} })
			if err != nil || careful.Answered < 40 || careful.Rate() < 0.9 {
				t.Errorf("%d: the careful one is right %.2f of %d, %v", by, careful.Rate(), careful.Answered, err)
			}
		})
	}
}

// When the text says nothing, the careful model keeps quiet, and the other one is no
// better than chance.
func TestTheCarefulModelKeepsQuiet(t *testing.T) {
	splits, _ := writers(300, 1).NewSenderWeeks(day, day.AddDate(0, 0, 70))
	for _, by := range []By{ByWords, ByMeaning, ByBoth} {
		t.Run(fmt.Sprint(by), func(t *testing.T) {
			t.Parallel()
			open, err := EvaluateAll(splits, func() Model { return &Nearest{By: by} })
			if err != nil || open.Rate() > open.Chance+0.15 {
				t.Errorf("%d: right %.2f, chance is %.2f, %v", by, open.Rate(), open.Chance, err)
			}
			r, err := EvaluateAll(splits, func() Model { return &Careful{By: by} })
			if err != nil || r.Answered > 0 {
				t.Errorf("%d: answered %d times, %v", by, r.Answered, err)
			}
		})
	}
}

// A word that only one sender uses must not decide: it is what makes such a model look
// good on senders it knows.
func TestASendersOwnWordsDoNotCount(t *testing.T) {
	own := filed(1, "a@x.example", bills, -9)
	own.Content = &Content{Terms: NewTerms([]string{"acme"})}
	other := filed(2, "b@x.example", news, -8)
	other.Content = &Content{Terms: NewTerms([]string{"hello"})}
	m := &Nearest{}
	m.Learn([]Filing{own, other})
	if _, ok := m.File(Question{Content: &Content{Terms: NewTerms([]string{"acme"})}}); ok {
		t.Error("one sender's own word was enough")
	}
	if _, ok := m.File(Question{}); ok {
		t.Error("an answer without content")
	}
}

func TestThreshold(t *testing.T) {
	var ts []trial
	for i := range 60 { // right above 0.5, wrong below
		ts = append(ts, trial{lead: float64(i) / 60, right: i >= 30})
	}
	lead, ok := threshold(ts)
	if !ok || lead > 0.5 || lead < 0.4 {
		t.Errorf("threshold %.2f, %t", lead, ok)
	}
	if _, ok := threshold(ts[41:]); ok {
		t.Error("19 answers were enough")
	}
	// The same lead stands or falls together.
	same := slices.Repeat([]trial{{0.5, true}}, 25)
	same = append(same, slices.Repeat([]trial{{0.5, false}}, 25)...)
	if _, ok := threshold(same); ok {
		t.Error("half right was enough")
	}
}

func TestNeeded(t *testing.T) {
	// 20 of 20 has a lower bound of 0.839, and 0.8 itself never clears 0.8.
	if n, ok := Needed(5, 5); !ok || n != 20 {
		t.Errorf("all right: %d, %t", n, ok)
	}
	if n, ok := Needed(8, 10); ok {
		t.Errorf("eight of ten: %d", n)
	}
	n, ok := Needed(9, 10)
	if !ok || n < 40 || n > 80 {
		t.Errorf("nine of ten: %d, %t", n, ok)
	}
	if _, ok := Needed(0, 0); ok {
		t.Error("nothing answered")
	}
}
