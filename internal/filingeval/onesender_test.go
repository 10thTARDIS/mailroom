// SPDX-License-Identifier: AGPL-3.0-only

package filingeval

import (
	"math"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

var day0 = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

// senderMail is a sender whose mail alternates between two subjects, each filed into an
// area of its own a day after it came. told says whether the text tells them apart.
func senderMail(sender string, areas [2]ulid.ULID, n int, told bool, stream func(int) string) []Placed {
	var out []Placed
	for i := range n {
		v := []float32{1, 0}
		if told && i%2 == 1 {
			v = []float32{0, 1}
		}
		at := day0.AddDate(0, 0, 3*i)
		out = append(out, Placed{Stream: stream(i), Filing: Filing{
			Message: ulid.Make(), Sender: sender, Area: areas[i%2], By: ByUser, Arrived: at, At: at.AddDate(0, 0, 1), Content: &Content{Vector: v},
		}})
	}
	return out
}

func TestOneSenderSeveralAreas(t *testing.T) {
	areas := [2]ulid.ULID{ulid.Make(), ulid.Make()}
	same := func(int) string { return "" }
	mail := senderMail("a@x.example", areas, 60, true, same)

	got := BySender{Clear: 0.1}.Replay(mail, day0)
	// The first four have fewer than two filings in each area to go by.
	if got.Arrived != 60 || got.Asked != 56 || got.FiledAnswered != 56 || got.FiledRight != 56 {
		t.Errorf("told apart: %+v", got)
	}
	if got.NowAnswered != 0 {
		t.Errorf("learned sorting answered %d for mail that alternates", got.NowAnswered)
	}
	if math.Abs(got.Chance-0.5) > 0.01 || got.UsualRight == got.Filed {
		t.Errorf("chance %v, the usual area %d of %d", got.Chance, got.UsualRight, got.Filed)
	}
	for _, d := range got.Decisions {
		for _, m := range mail {
			if m.Message == d.Like && (m.Area != d.Area || !m.At.Before(d.Message.Arrived)) {
				t.Fatal("the reason is not a message filed there before")
			}
		}
	}
	if c := (BySender{Clear: 0}).Shuffled(mail, day0); c.Verdict != Passed {
		t.Errorf("shuffled: %+v", c)
	}

	// The same text in both areas: it must not answer.
	if got := (BySender{Clear: 0.1}).Replay(senderMail("a@x.example", areas, 60, false, same), day0); got.Asked != 56 || got.Answered != 0 {
		t.Errorf("the same text: %+v", got)
	}
	// Where the kind of mail tells the areas apart there is nothing to ask.
	kinds := func(i int) string { return []string{"bulk", "event"}[i%2] }
	if got := (BySender{}).Replay(senderMail("a@x.example", areas, 60, true, kinds), day0); got.Asked != 0 || got.OneArea == 0 {
		t.Errorf("the kind tells them apart: %+v", got)
	}
	// Nor from another sender's filings.
	other := append(mail, Placed{Filing: Filing{Message: ulid.Make(), Sender: "b@x.example", Area: areas[0], By: ByUser,
		Arrived: day0.AddDate(1, 0, 0), At: day0.AddDate(1, 0, 1), Content: &Content{Vector: []float32{1, 0}}}})
	if got := (BySender{}).Replay(other, day0.AddDate(0, 11, 0)); got.Arrived != 1 || got.Asked != 0 {
		t.Errorf("another sender: %+v", got)
	}
}

func TestMailLeftWhereItWas(t *testing.T) {
	areas := [2]ulid.ULID{ulid.Make(), ulid.Make()}
	mail := senderMail("a@x.example", areas, 10, true, func(int) string { return "" })
	late := day0.AddDate(0, 6, 0)
	for i, v := range [][]float32{{1, 0}, {0, 1}} { // both in the first area
		mail = append(mail, Placed{Filing: Filing{Message: ulid.Make(), Sender: "a@x.example", Area: areas[0], By: "desk",
			Arrived: late.Add(time.Duration(i) * time.Hour), At: late, Content: &Content{Vector: v}}})
	}
	got := BySender{}.Replay(mail, late)
	if got.Left != 2 || got.LeftAnswered != 2 || got.LeftSame != 1 || got.Filed != 0 {
		t.Errorf("%+v", got)
	}
}

// The control has to be able to fail: a model that looks at where the message is.
func TestTheShuffledControlSeesALeak(t *testing.T) {
	areas := [2]ulid.ULID{ulid.Make(), ulid.Make()}
	mail := senderMail("a@x.example", areas, 60, true, func(int) string { return "" })
	leaky := func(all []Placed) Trial {
		out := BySender{}.Replay(all, day0)
		out.FiledRight = out.FiledAnswered
		return out
	}
	if c := shuffledTrial(mail, leaky); c.Verdict != Failed {
		t.Errorf("a leak passes: %+v", c)
	}
	if c := (BySender{}).Shuffled(mail[:8], day0); c.Verdict != TooFew {
		t.Errorf("too little mail: %+v", c)
	}
}
