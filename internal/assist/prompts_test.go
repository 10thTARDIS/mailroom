// SPDX-License-Identifier: AGPL-3.0-only

package assist

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mailroom/internal/assist/dates"
)

var talk = []Message{
	{From: "Ann Reyes", Date: time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC), Subject: "Boiler", Text: "The repair costs 240 euros.\nPlease confirm by Friday at 3pm,\nor call me. See https://a.example.com/S3CRET"},
	{From: "Bo Lind", Date: time.Date(2026, 3, 3, 8, 0, 0, 0, time.UTC), Subject: "Re: Boiler", Text: "Friday is fine. The visit is on Monday, 9 March. Pay by 1 April or 2 April."},
}

func TestSummary(t *testing.T) {
	m := NewMaterial(talk, 5000)
	points, dropped := Summary("Here is a summary:\n```\n- The repair costs 240 euros. [1]\n- Bo agrees to Friday. (2)\n- It costs 250 euros. [1]\n- Somebody is happy.\n- Not one of them. [7]\n<b>x</b> [2]\n```", talk, m)
	want := "[{The repair costs 240 euros. 0} {Bo agrees to Friday. 1} {Somebody is happy. -1} {Not one of them. -1} {<b>x</b> 1}]"
	if got := fmt.Sprint(points); got != want || dropped != 1 {
		t.Errorf("got %s, %d left out\nwant %s", got, dropped, want)
	}
	// A message that was not sent can't be a source.
	only := NewMaterial(talk[1:], 5000)
	if p, dropped := Summary("- It costs 240 euros. [1]", talk[1:], only); len(p) != 0 || dropped != 1 {
		t.Errorf("a number from a message that was not sent: %v", p)
	}
}

func TestTodos(t *testing.T) {
	m := NewMaterial(talk, 5000)
	todos, dropped, err := Todos("Sure:\n```json\n"+`[
		{"message": 1, "quote": "Please confirm by Friday at 3pm, or call me."},
		{"message": 1, "quote": "Please confirm by Friday at 3pm, or call me."},
		{"message": 1, "quote": "Please confirm by Thursday"},
		{"message": 2, "quote": "Please confirm by Friday at 3pm"},
		{"message": 9, "quote": "Friday is fine"},
		{"message": "2", "quote": "The visit is on Monday, 9 March."},
		{"message": 2, "quote": "Pay by 1 April or 2 April."},
		{"message": 1, "quote": "See a.example.com"}
	]`+"\n```", talk, m)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range todos {
		got = append(got, fmt.Sprintf("%d %s %t %t", x.Message, x.Day.Format("2006-01-02T15:04"), x.HasTime, x.Unsure))
	}
	want := "0 2026-03-06T15:00 true false, 1 2026-03-09T00:00 false false, 1 0001-01-01T00:00 false false, 0 0001-01-01T00:00 false false"
	if s := strings.Join(got, ", "); s != want || dropped != 3 {
		t.Errorf("got  %s, %d left out\nwant %s", s, dropped, want)
	}
	for _, bad := range []string{"", "Nothing found.", "[{", `[{"message": 1, "quote": 2}]`} {
		if _, _, err := Todos(bad, talk, m); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if todos, _, err := Todos("[]", talk, m); err != nil || len(todos) != 0 {
		t.Errorf("nothing to do: %v, %v", todos, err)
	}
}

func TestOneDay(t *testing.T) {
	sent := time.Date(2026, 5, 12, 9, 0, 0, 0, time.UTC) // a Tuesday
	for text, want := range map[string]string{
		"Saturday, 30 May at 13:15":    "2026-05-30T13:15",
		"at 13:15 on Saturday, 30 May": "2026-05-30T13:15",
		"Friday, 30 May":               "", // a Saturday
		"Friday or Saturday":           "",
		"tomorrow, Wednesday at noon":  "2026-05-13T12:00",
		"next Friday, 22 May":          "2026-05-22T00:00",
		"today or tomorrow":            "",
		"30 May, that is in 18 days":   "2026-05-30T00:00",
		"no date":                      "",
	} {
		day, _, _ := oneDay(dates.Find(text, sent))
		got := day.Format("2006-01-02T15:04")
		if day.IsZero() {
			got = ""
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestReplies(t *testing.T) {
	got, err := Replies(`Here: ["Yes, that works.", "", "Yes, that works.", "No, sorry.", "When?", "One too many"]`)
	if err != nil || strings.Join(got, "|") != "Yes, that works.|No, sorry.|When?" {
		t.Errorf("%q, %v", got, err)
	}
	if _, err := Replies(`[]`); !errors.Is(err, ErrUnreadable) {
		t.Errorf("none: %v", err)
	}
}

func TestAsked(t *testing.T) {
	today := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	addresses := func(name string) []string {
		return map[string][]string{"Ann": {"ann@example.com", "a.reyes@example.org"}, "Bo Lind": {"bo@example.com"}}[name]
	}
	for answer, want := range map[string]string{
		"```json\n" + `{"words":["invoice"],"from":["Bo Lind"],"first_day":"2026-03-01","last_day":"2026-03-31"}` + "\n```": "invoice from:bo@example.com after:2026-03-01 before:2026-04-01",
		`{"from":"Bo Lind","last_day":"2026-02-28","first_day":"2026-02-28"}`:                                               "from:bo@example.com after:2026-02-28 before:2026-03-01",
		`{"unread":true,"first_day":"2026-09-16","last_day":"2026-09-16","to":["me"]}`:                                      "after:2026-09-16 is:unread",
		`{"from":["Ann"]}`:                             "(from:ann@example.com OR from:a.reyes@example.org)",
		`{"not_from":["Ann"],"unread":true}`:           "-from:ann@example.com -from:a.reyes@example.org is:unread",
		`{"from":["Carla"]}`:                           "Carla",
		`{"from":["shop.example"],"starred":true}`:     "from:shop.example is:starred",
		`{"about":"money for family","words":["OR"]}`:  `about:"money for family" "OR"`,
		`{"words":["is:unread","-x","(a","a\" b"]}`:    `"is:unread" "-x" "(a" "a b"`,
		`{"file_type":"pdf","has_attachment":true}`:    "has:pdf",
		`{"subject":["car repair"],"not_words":["a"]}`: `-a subject:"car repair"`,
	} {
		a, err := ReadAsked(answer, today, true)
		if err != nil {
			t.Errorf("%s: %v", answer, err)
			continue
		}
		if got := a.Query(addresses); got != want {
			t.Errorf("%s\n got %s\nwant %s", answer, got, want)
		}
	}
	if a, err := ReadAsked(`{"about":"money for family"}`, today, false); err != nil || a.Query(addresses) != "money for family" {
		t.Errorf("a server without search by meaning: %+v, %v", a, err)
	}
	for _, bad := range []string{
		"", "invoice from Bo", `{}`, `{"words":[]}`, `{"query":"is:unread"}`, `{"words":{"a":"invoice"}}`, `{"from":""}`, `{"first_day":"last spring"}`,
		`{"first_day":"2026-04-01","last_day":"2026-03-01"}`, `{"file_type":"exe"}`, `{"from":["*x@example.com"]}`,
		`{"about":"` + strings.Repeat("long ", 2000) + `"}`,
	} {
		if a, err := ReadAsked(bad, today, true); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%.60s: read as %+v", bad, a)
		}
	}
}

func TestPlain(t *testing.T) {
	for in, want := range map[string]string{
		"```\nText\n```": "Text", "<text>\nHi\n</text>": "Hi", " a\u202eb ": "ab", "<script>x</script>": "<script>x</script>",
	} {
		if got := Plain(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}
