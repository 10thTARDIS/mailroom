// SPDX-License-Identifier: AGPL-3.0-only

// Package filingeval is the one harness behind every report that asks "could this
// have filed the user's mail?" (#375). It is pure: no database, no clock of its own.
//
// WHAT IT HOLDS, for every model it is given:
//
//   - ONLY THE USER TEACHES AND ONLY THE USER SCORES. NewSet drops every filing made
//     by the desk, a rule, learned sorting or an assistant, and counts what it dropped.
//     A model scored against its own output can only agree with itself.
//   - TIME. A model learns from filings made before a day D and is scored on mail that
//     arrived on or after D (the rule of internal/placement/measure.go).
//   - NEW SENDERS, when the question is about content. Then no sender and no
//     conversation is on both sides, and Evaluate refuses a split that breaks this:
//     a model that recognizes the sender looks like one that understands the text.
//   - THE HARM, NOT THE RANKING. The result is, for each area, how much of the mail put
//     there belonged there, with the lower bound the correction gate uses.
//
// AND IT TESTS ITSELF. Controls runs the same model where the right answer is known in
// advance: taught shuffled answers it must score at chance, and taught the answers it is
// scored on it must not score worse. Every report prints them.
//
// ONE LIMIT NO SPLIT REMOVES: only mail the user filed has a known answer. Mail that was
// already in the right place and was left there is not here, so a precision from this
// package is about filed mail, not about all mail.
package filingeval

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/placement"
)

// ByUser is the only origin of a filing that counts (app.message_labels.applied_by).
const ByUser = "user"

// Filing is one message with an area's own label.
type Filing struct {
	Message ulid.ULID
	// Thread is zero when the conversation is not known.
	Thread ulid.ULID
	// Sender is the From address, lowercased.
	Sender string
	Area   ulid.ULID
	// By is who put the label there.
	By      string
	At      time.Time
	Arrived time.Time
	// Content is nil when a report does not look at it, or may not.
	Content *Content
}

// Set is the user's own filings, one for each message, oldest first.
type Set struct {
	Filings []Filing
	// NotUser counts the filings that were left out, by who made them.
	NotUser map[string]int
	// NoSender counts the user's filings of mail without a usable From address.
	NoSender int
	// Refiled counts earlier filings of a message that is in Filings with a later one.
	Refiled int
}

// NewSet keeps the user's filings, and the newest one of each message.
func NewSet(raw []Filing) Set {
	s := Set{NotUser: map[string]int{}}
	newest := map[ulid.ULID]Filing{}
	for _, f := range raw {
		switch {
		case f.By != ByUser:
			s.NotUser[f.By]++
			continue
		case f.Sender == "":
			s.NoSender++
			continue
		}
		if had, ok := newest[f.Message]; ok {
			s.Refiled++
			if order(had, f) > 0 {
				continue
			}
		}
		newest[f.Message] = f
	}
	for _, f := range newest {
		s.Filings = append(s.Filings, f)
	}
	slices.SortFunc(s.Filings, order)
	return s
}

func order(a, b Filing) int {
	return cmp.Or(a.At.Compare(b.At), a.Message.Compare(b.Message), a.Area.Compare(b.Area))
}

// Kind is which mail a model is scored on.
type Kind string

const (
	// Later is all mail that arrived on or after D.
	Later Kind = "later mail"
	// NewSenders is later mail from senders, and in conversations, that taught nothing.
	NewSenders Kind = "later mail from new senders"
)

// Split is what teaches and what scores.
type Split struct {
	Day time.Time
	// Until ends the mail that scores, when it is not zero.
	Until       time.Time
	Kind        Kind
	Train, Test []Filing
	// FiledLate counts mail that arrived before D and was filed after: it can neither
	// teach nor score.
	FiledLate int
	// Known counts the later mail NewSenders leaves out, because its sender or its
	// conversation taught.
	Known int
}

// Split divides the set at day D.
func (s Set) Split(day time.Time, kind Kind) Split {
	out := Split{Day: day, Kind: kind}
	senders, threads := map[string]bool{}, map[ulid.ULID]bool{}
	for _, f := range s.Filings {
		if f.At.Before(day) {
			out.Train = append(out.Train, f)
			senders[f.Sender] = true
			if f.Thread != (ulid.ULID{}) {
				threads[f.Thread] = true
			}
		}
	}
	for _, f := range s.Filings {
		switch {
		case f.At.Before(day):
		case f.Arrived.Before(day):
			out.FiledLate++
		case kind == NewSenders && (senders[f.Sender] || threads[f.Thread]):
			out.Known++
		default:
			out.Test = append(out.Test, f)
		}
	}
	return out
}

// ErrLeak is a split in which what scores has also taught.
var ErrLeak = errors.New("filingeval: the split leaks")

// Check reports what is on both sides of the split and must not be.
func (s Split) Check() error {
	messages, senders, threads := map[ulid.ULID]bool{}, map[string]bool{}, map[ulid.ULID]bool{}
	for _, f := range s.Train {
		if f.By != ByUser {
			return fmt.Errorf("%w: a filing by %q teaches", ErrLeak, f.By)
		}
		if !f.At.Before(s.Day) {
			return fmt.Errorf("%w: a filing made after the split day teaches", ErrLeak)
		}
		messages[f.Message], senders[f.Sender] = true, true
		if f.Thread != (ulid.ULID{}) {
			threads[f.Thread] = true
		}
	}
	for _, f := range s.Test {
		switch {
		case f.By != ByUser:
			return fmt.Errorf("%w: a filing by %q scores", ErrLeak, f.By)
		case f.Arrived.Before(s.Day):
			return fmt.Errorf("%w: mail from before the split day scores", ErrLeak)
		case !s.Until.IsZero() && !f.Arrived.Before(s.Until):
			return fmt.Errorf("%w: mail from after the end of the split scores", ErrLeak)
		case messages[f.Message]:
			return fmt.Errorf("%w: a message is on both sides", ErrLeak)
		case s.Kind == NewSenders && senders[f.Sender]:
			return fmt.Errorf("%w: a sender is on both sides", ErrLeak)
		case s.Kind == NewSenders && threads[f.Thread]:
			return fmt.Errorf("%w: a conversation is on both sides", ErrLeak)
		}
	}
	return nil
}

// Question is what a model may know of a message it is asked about. The answer and who
// gave it are not here.
type Question struct {
	Message ulid.ULID
	Sender  string
	Content *Content
}

// Model files mail. Learn is called once.
type Model interface {
	Learn([]Filing)
	// File names an area, or false to leave the message alone.
	File(Question) (ulid.ULID, bool)
}

// AreaResult is one area. Precision is about what the model put there (Right of
// Right+Wrong), and Filed is how much later mail the user put there.
type AreaResult struct {
	Filed, Right, Wrong int
	Gate                placement.GateStatus
}

// Result is how a model did on a split.
type Result struct {
	Train, Test, Answered, Right int
	Areas                        map[ulid.ULID]AreaResult
	// Chance is how often an answer would be right if it had nothing to do with the
	// message: the model's own mix of answers against the user's.
	Chance float64
}

// Rate is the share of answers that were right, NaN without any.
func (r Result) Rate() float64 {
	if r.Answered == 0 {
		return math.NaN()
	}
	return float64(r.Right) / float64(r.Answered)
}

// Evaluate teaches the model and scores it. It refuses a split that leaks.
func Evaluate(s Split, m Model) (Result, error) {
	return EvaluateAll([]Split{s}, func() Model { return m })
}

// EvaluateAll does so for several splits, each with a model of its own, and adds up the
// answers. Train is what the last of them learned from.
func EvaluateAll(splits []Split, newModel func() Model) (Result, error) {
	t := newTally()
	for _, s := range splits {
		if err := s.Check(); err != nil {
			return Result{}, err
		}
		t.score(s.Train, s.Test, newModel())
	}
	return t.result(), nil
}

// tally adds up answers.
type tally struct {
	r            Result
	said, actual map[ulid.ULID]int
}

func newTally() *tally {
	return &tally{Result{Areas: map[ulid.ULID]AreaResult{}, Chance: math.NaN()}, map[ulid.ULID]int{}, map[ulid.ULID]int{}}
}

func (t *tally) score(train, test []Filing, m Model) {
	r := &t.r
	r.Train = len(train)
	r.Test += len(test)
	if len(test) == 0 {
		return
	}
	m.Learn(slices.Clone(train))
	for _, f := range test {
		a := r.Areas[f.Area]
		a.Filed++
		r.Areas[f.Area] = a
		area, ok := m.File(Question{Message: f.Message, Sender: f.Sender, Content: f.Content})
		if !ok {
			continue
		}
		r.Answered++
		t.said[area]++
		t.actual[f.Area]++
		b := r.Areas[area]
		if area == f.Area {
			r.Right++
			b.Right++
		} else {
			b.Wrong++
		}
		r.Areas[area] = b
	}
}

func (t *tally) result() Result {
	r := t.r
	for id, a := range r.Areas {
		a.Gate = placement.Gate(placement.GateCounts{Kept: a.Right, Corrected: a.Wrong})
		r.Areas[id] = a
	}
	if r.Answered > 0 {
		r.Chance = 0
		n := float64(r.Answered)
		for id, k := range t.said {
			r.Chance += float64(k) / n * float64(t.actual[id]) / n
		}
	}
	return r
}

// Verdict is what a control says.
type Verdict string

const (
	Passed Verdict = "passed"
	Failed Verdict = "FAILED"
	// TooFew: with this little mail the control could not have failed.
	TooFew Verdict = "too few answers to tell"
)

// Control is one self-test.
type Control struct {
	Verdict Verdict
	// Got and Want are the rates compared.
	Got, Want float64
}

// ControlResult is the self-tests of one evaluation.
type ControlResult struct {
	// Shuffled: taught the user's areas in random order, the model must score at
	// chance (Want). A model that scores above it knows the answers from elsewhere.
	Shuffled Control
	// NoSplit: taught the very mail it is scored on, the model must score at least as
	// well as it did on the split (Want). The difference is what the time split keeps
	// out of the result.
	NoSplit Control
}

// OK is false when a control failed: the numbers beside it mean nothing.
func (c ControlResult) OK() bool {
	return c.Shuffled.Verdict != Failed && c.NoSplit.Verdict != Failed
}

const (
	shuffles = 40
	// shuffleSlack is how far above chance the shuffled runs may be on average, beyond
	// three standard errors of that average.
	shuffleSlack = 0.02
	// minAnswers is the floor under both controls, the same as the correction gate's.
	minAnswers = placement.GateMinResolved
)

// Controls runs the self-tests of a model on a split. newModel makes an untaught one.
func Controls(s Split, newModel func() Model) (ControlResult, error) {
	return ControlsAll([]Split{s}, newModel)
}

// ControlsAll runs them on several splits together. The model has to answer always, or
// about as often whatever it is taught: one that answers more after it has seen the
// answers can be right less often, and that says nothing.
func ControlsAll(splits []Split, newModel func() Model) (ControlResult, error) {
	onSplit, err := EvaluateAll(splits, newModel)
	if err != nil {
		return ControlResult{}, err
	}
	out := ControlResult{Shuffled: Control{Verdict: TooFew, Got: math.NaN(), Want: math.NaN()}, NoSplit: Control{Verdict: TooFew, Got: math.NaN(), Want: onSplit.Rate()}}

	// A fixed seed: the same mail prints the same report.
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a shuffle, not a secret
	var over []float64
	var got, want float64
	answered := 0
	for range shuffles {
		t := newTally()
		for _, s := range splits {
			train := slices.Clone(s.Train)
			rng.Shuffle(len(train), func(i, j int) { train[i].Area, train[j].Area = train[j].Area, train[i].Area })
			t.score(train, s.Test, newModel())
		}
		r := t.result()
		if r.Answered == 0 {
			continue
		}
		answered += r.Answered
		got += r.Rate()
		want += r.Chance
		over = append(over, r.Rate()-r.Chance)
	}
	if n := float64(len(over)); n > 1 {
		out.Shuffled.Got, out.Shuffled.Want = got/n, want/n
		mean, sum := (got-want)/n, 0.0
		for _, x := range over {
			sum += (x - mean) * (x - mean)
		}
		switch {
		case mean > shuffleSlack+3*math.Sqrt(sum/(n-1)/n):
			out.Shuffled.Verdict = Failed
		case answered >= minAnswers*len(over):
			out.Shuffled.Verdict = Passed
		}
	}

	t := newTally()
	for _, s := range splits {
		t.score(append(slices.Clone(s.Train), s.Test...), s.Test, newModel())
	}
	cheat := t.result()
	out.NoSplit.Got = cheat.Rate()
	if onSplit.Answered >= minAnswers {
		out.NoSplit.Verdict = Passed
		if cheat.Rate() < onSplit.Rate() {
			out.NoSplit.Verdict = Failed
		}
	}
	return out, nil
}
