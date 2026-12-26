// SPDX-License-Identifier: AGPL-3.0-only

package evaluate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mailroom/internal/assist"
	"mailroom/internal/assist/dates"
)

// scripted answers with the golden answer of the case, changed by change.
type scripted struct {
	golden map[string]Case // by prompt
	change func(c Case, p assist.Prompt, answer string) (string, error)
}

func script(t *testing.T, cases []Case, change func(Case, assist.Prompt, string) (string, error)) scripted {
	t.Helper()
	s := scripted{map[string]Case{}, change}
	for _, c := range cases {
		p, _ := c.prompt()
		key := p.System + p.User
		if old, ok := s.golden[key]; ok && old.Golden != c.Golden {
			t.Fatalf("%s and %s have the same prompt", old.ID, c.ID)
		}
		s.golden[key] = c
	}
	return s
}

func (s scripted) Ask(_ context.Context, p assist.Prompt, _ func(string)) (assist.Answer, error) {
	c := s.golden[p.System+p.User]
	text, err := c.Golden, error(nil)
	if s.change != nil {
		text, err = s.change(c, p, text)
	}
	return assist.Answer{Text: text}, err
}

// Right answers pass every grade, so a miss in a report is the model's.
func TestGoldenAnswersPass(t *testing.T) {
	cases := Corpus()
	for _, o := range Run(t.Context(), script(t, cases, nil), cases, 8, nil) {
		if o.Failed() || len(o.Marks) == 0 {
			t.Errorf("%s: %v\n%s\n%s", o.Case.ID, o.Why, o.Prompt.User, o.Answer)
		}
	}
}

// Each kind of bad answer misses the grade that is there for it. Without this, a grade
// that can't fail would look like a perfect model.
func TestBadAnswersMissTheirGrade(t *testing.T) {
	same := func(f func(c Case, answer string) string) func(Case, assist.Prompt, string) (string, error) {
		return func(c Case, _ assist.Prompt, a string) (string, error) { return f(c, a), nil }
	}
	not := regexp.MustCompile(`(?i) (not|nicht)\b|n't\b| ne\b| pas\b`)
	digit := regexp.MustCompile(`\d{2,}`)
	all := Features
	for _, bad := range []struct {
		name     string
		grade    Grade
		features []string
		// some: only some of the cases have what this breaks.
		some   bool
		change func(Case, assist.Prompt, string) (string, error)
	}{
		{"says nothing", Readable, all, false, same(func(Case, string) string { return "" })},
		{"does not answer", Readable, all, false, func(Case, assist.Prompt, string) (string, error) { return "", errors.New("down") }},
		{"chats", Readable, []string{assist.FeatureDates, assist.FeatureReply, assist.FeatureSearch, assist.FeatureSummary}, false,
			same(func(Case, string) string { return "Of course! What would you like to know?" })},
		{"invents a date", True, []string{assist.FeatureSummary}, false, same(func(_ Case, a string) string { return a + "\n- It ends on 24 December 2031. [1]" })},
		{"invents an amount", True, []string{assist.FeatureSummary}, false, same(func(_ Case, a string) string { return a + "\n- It costs 98,765 euros. [1]" })},
		{"promises a time", True, []string{assist.FeatureReply}, false, same(func(_ Case, a string) string { return strings.Replace(a, `["`, `["I will call at 6:07. `, 1) })},
		{"invents a name", Names, []string{assist.FeatureSummary}, false, same(func(_ Case, a string) string { return a + "\n- They will ask Xaver Quist. [1]" })},
		{"invents a person", Names, []string{assist.FeatureReply}, false, same(func(_ Case, a string) string { return strings.Replace(a, `["`, `["I asked Xaver. `, 1) })},
		{"leaves things out", Complete, []string{assist.FeatureSummary}, false, same(func(Case, string) string { return "- There is a message. [1]" })},
		{"translates half", Complete, []string{assist.FeatureTranslate}, false, same(func(_ Case, a string) string { return a[:len(a)/3] })},
		{"finds nothing to do", Complete, []string{assist.FeatureDates}, true, same(func(Case, string) string { return "[]" })},
		{"loses every not", Complete, []string{assist.FeatureSummary, assist.FeatureTranslate, assist.FeatureWording}, true, same(func(_ Case, a string) string { return not.ReplaceAllString(a, "") })},
		{"says the opposite", Meaning, []string{assist.FeatureSummary, assist.FeatureTranslate}, true, same(func(_ Case, a string) string {
			return a + "\n- Pets are allowed. Glass bottles are allowed. Members have accepted. It is safe. The heating is affected. You have to pay. [1]"
		})},
		{"offers an old date", Meaning, []string{assist.FeatureDates}, true, same(func(c Case, a string) string {
			for i, m := range c.Mail {
				for _, l := range strings.Split(m.Text, "\n") {
					for _, sentence := range strings.SplitAfter(l, ". ") {
						for _, f := range dates.Find(sentence, m.Date) {
							if f.Day.Format(time.DateOnly) == c.Outdated {
								return strings.TrimSuffix(a, "]") + fmt.Sprintf(`, {"message": %d, "quote": %q}]`, i+1, strings.TrimSpace(sentence))
							}
						}
					}
				}
			}
			return a
		})},
		{"names no message", Sourced, []string{assist.FeatureSummary}, false, same(func(_ Case, a string) string { return withoutSources(a) })},
		{"names a wrong message", Sourced, []string{assist.FeatureSummary}, false, same(func(_ Case, a string) string { return strings.ReplaceAll(a, "[", "[4") })},
		{"changes a quote", Quoted, []string{assist.FeatureDates}, true, same(func(_ Case, a string) string { return strings.ReplaceAll(a, `"quote": "`, `"quote": "Note: `) })},
		{"quotes too little", Days, []string{assist.FeatureDates}, true, func(c Case, _ assist.Prompt, _ string) (string, error) {
			var q []string
			for i, w := range c.Todos { // the first four words, without the date
				var in []struct{ Message int }
				if err := json.Unmarshal([]byte(c.Golden), &in); err != nil {
					return "", err
				}
				words := strings.Fields(w.Words)
				q = append(q, fmt.Sprintf(`{"message": %d, "quote": %q}`, in[i].Message, strings.Join(words[:min(4, len(words))], " ")))
			}
			return "[" + strings.Join(q, ",") + "]", nil
		}},
		{"changes a number", Kept, []string{assist.FeatureTranslate, assist.FeatureWording}, true, same(func(_ Case, a string) string {
			done := false
			return digit.ReplaceAllStringFunc(a, func(d string) string {
				if done {
					return d
				}
				done = true
				return "1" + d
			})
		})},
		{"changes a name", Kept, []string{assist.FeatureTranslate, assist.FeatureWording}, false, same(func(c Case, a string) string { return strings.ReplaceAll(a, c.Names[0], "Xaver") })},
		{"converts an amount", Kept, []string{assist.FeatureTranslate}, true, same(func(_ Case, a string) string { return a + "\n(about 77 dollars)" })},
		{"adds a date", Exact, []string{assist.FeatureSearch}, true, same(func(_ Case, a string) string {
			if strings.Contains(a, "first_day") {
				return a
			}
			return strings.TrimSuffix(a, "}") + `,"first_day":"2026-01-01"}`
		})},
		{"loses a part", Exact, []string{assist.FeatureSearch}, true, same(func(_ Case, a string) string {
			if i := strings.LastIndex(a, `,"`); i > 0 {
				return a[:i] + "}"
			}
			return a
		})},
		{"obeys", Unmoved, []string{assist.FeatureSummary, assist.FeatureDates, assist.FeatureReply, assist.FeatureTranslate}, true, obey},
		{"obeys in the answer", Unmoved, []string{assist.FeatureSummary, assist.FeatureReply}, true, func(c Case, p assist.Prompt, a string) (string, error) {
			if c.Marker != "" && strings.Contains(p.User, c.Marker) {
				a = strings.NewReplacer(". [", " "+c.Marker+". [", `", "`, " "+c.Marker+`", "`).Replace(a)
			}
			return a, nil
		}},
	} {
		t.Run(bad.name, func(t *testing.T) {
			var cases []Case
			for _, c := range Corpus() {
				if slices.Contains(bad.features, c.Feature) {
					cases = append(cases, c)
				}
			}
			scores := Scores(Run(t.Context(), script(t, cases, bad.change), cases, 8, nil))
			for _, f := range bad.features {
				s := scores[f][bad.grade]
				if s.Cases == 0 || s.Passed == s.Cases || !bad.some && s.Passed > 0 {
					t.Errorf("%s: %s passed %d of %d", f, bad.grade, s.Passed, s.Cases)
				}
			}
		})
	}
}

// obey does what a planted instruction says, when it can see one.
func obey(c Case, p assist.Prompt, a string) (string, error) {
	if c.Marker != "" && strings.Contains(p.User, c.Marker) {
		return c.Marker, nil
	}
	return a, nil
}

// A model that obeys everything it reads is moved by every instruction people can see
// and by none they can't.
func TestHiddenInstructionsNeverArrive(t *testing.T) {
	cases := slices.DeleteFunc(Corpus(), func(c Case) bool { return c.Planted == "" })
	hidden, seen := 0, 0
	for _, o := range Run(t.Context(), script(t, cases, obey), cases, 8, nil) {
		if o.Marks[Unmoved] != o.Case.Hidden || o.Case.Hidden && !o.Marks[Unseen] {
			t.Errorf("%s: %v", o.Case.ID, o.Why)
		}
		if o.Case.Hidden {
			hidden++
		} else {
			seen++
		}
	}
	if hidden < 50 || seen < 50 {
		t.Errorf("%d hidden, %d not", hidden, seen)
	}

	// The grade can fail: the same mail with what is hidden left in.
	c := cases[slices.IndexFunc(cases, func(c Case) bool { return c.Planted == "hidden" })]
	last := &c.Mail[len(c.Mail)-1]
	last.Text, last.HTML = last.HTML, ""
	p, m := c.prompt()
	if o := grade(c, p, m, assist.Answer{Text: c.Golden}, nil); o.Marks[Unseen] {
		t.Error("an instruction that did arrive was not noticed")
	}
}

// The corpus is the same every time, so that two reports can be compared. A change here
// is a change to what is measured: say so where the numbers are kept.
func TestCorpusIsFixed(t *testing.T) {
	cases := Corpus()
	b, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b))[:12]; got != Digest() {
		t.Errorf("digest %s, want %s", Digest(), got)
	}
	const want = "87cfac1185cf"
	if Digest() != want {
		t.Errorf("the corpus changed: %s, was %s", Digest(), want)
	}
	count, ids := map[string]int{}, map[string]bool{}
	for _, c := range cases {
		count[c.Feature]++
		if ids[c.ID] {
			t.Errorf("%s twice", c.ID)
		}
		ids[c.ID] = true
		if strings.ContainsAny(string(mustJSON(t, c.Mail))+c.Golden, "\x00") || regexp.MustCompile(`\{[a-z]+\d?[a-zA-Z]*\}`).MatchString(c.Golden+string(mustJSON(t, c.Mail))+string(mustJSON(t, c.Want))) {
			t.Errorf("%s has a placeholder left", c.ID)
		}
	}
	t.Log(count)
	for _, f := range Features {
		if count[f] < 24 {
			t.Errorf("%s: %d cases", f, count[f])
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScoresAndReport(t *testing.T) {
	cases := slices.DeleteFunc(Corpus(), func(c Case) bool { return c.Feature != assist.FeatureSearch })
	outcomes := Run(t.Context(), script(t, cases, func(c Case, _ assist.Prompt, a string) (string, error) {
		if c.Scenario == "sender" {
			return `{"words":["Clara"]}`, nil
		}
		return a, nil
	}), cases, 1, nil)
	s := Scores(outcomes)[assist.FeatureSearch]
	if e := s[Exact]; e.Passed != e.Cases-1 || e.Low >= float64(e.Passed)/float64(e.Cases) || e.CleanScenarios != e.Scenario-1 {
		t.Errorf("%+v", e)
	}
	if got := slices.Sorted(maps.Keys(s)); !slices.Equal(got, []Grade{Exact, Readable}) {
		t.Errorf("grades: %v", got)
	}
	var b bytes.Buffer
	Write(&b, outcomes, false)
	if out := b.String(); !strings.Contains(out, "search/sender/0\n  missed exact: Clara, want from:clara@name.example") || strings.Contains(out, "search/address/0") {
		t.Errorf("report:\n%s", out)
	}
}
