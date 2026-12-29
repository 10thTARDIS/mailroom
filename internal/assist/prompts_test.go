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

func todosOf(answer string, message Message) ([]Todo, int, error) {
	return Todos(answer, message, NewMaterial([]Message{message}, 5000))
}

func TestTodos(t *testing.T) {
	message := talk[0]
	message.Text += "\nThe visit is on Monday, 9 March. Pay by 1 April or 2 April."
	todos, dropped, err := todosOf("Sure:\n```json\n"+`["Please confirm by Friday at 3pm, or call me.", "Please confirm by Friday at 3pm, or call me.",
		"Please confirm by Thursday", "The visit is on Monday, 9 March.", "Pay by 1 April or 2 April.", "See a.example.com"]`+"\n```", message)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range todos {
		got = append(got, fmt.Sprintf("%.6s %s %t %t", x.Quote, x.Day.Format("2006-01-02T15:04"), x.HasTime, x.Unsure))
	}
	want := "Please 2026-03-06T15:00 true false, The vi 2026-03-09T00:00 false false, Pay by 0001-01-01T00:00 false false, See a. 0001-01-01T00:00 false false"
	if s := strings.Join(got, ", "); s != want || dropped != 1 {
		t.Errorf("got  %s, %d left out\nwant %s", s, dropped, want)
	}
	for _, bad := range []string{"", "Nothing found.", "[{", `[{"quote": 1}]`} {
		if _, _, err := todosOf(bad, message); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if todos, _, err := todosOf("[]", message); err != nil || len(todos) != 0 {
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
	got, err := Replies(`Here: {"asked": ["when?"], "first": "Yes, that works.", "second": "Yes, that works.", "third": "When?"}`)
	if err != nil || strings.Join(got, "|") != "Yes, that works.|When?" {
		t.Errorf("%q, %v", got, err)
	}
	for _, bad := range []string{`{}`, `{"asked": ["when?"]}`, `{"first": " "}`, `["Yes."]`, "Yes."} {
		if _, err := Replies(bad); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestQuoteOverSeveralLines(t *testing.T) {
	message := Message{Date: time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC), Text: "OUTBOUND\nThu 18 Jun 2026\nNW 412\n07:35  Bristol"}
	todos, dropped, err := todosOf("[\"Thu 18 Jun 2026\nNW 412\n07:35  Bristol\"]", message)
	if err != nil || dropped != 0 || len(todos) != 1 || todos[0].Day.Format(time.DateOnly) != "2026-06-18" {
		t.Errorf("%v, %d left out, %v", todos, dropped, err)
	}
}

// In a message that names a day with its weekday, the weekday alone means that day.
func TestWeekdaysInContext(t *testing.T) {
	message := Message{Date: time.Date(2026, 4, 20, 15, 45, 0, 0, time.UTC), Text: "The trip is from Monday 11th to Wednesday 13th May. " +
		"Be at school by 8:15 on Monday. We are back at 3pm on Wednesday. Return the form by Monday. Call us this Wednesday. " +
		"The hall is closed on Friday. Dinner is on Friday, 24 April, and again on Friday, 1 May. Bring a cake on Friday."}
	for quote, want := range map[string]string{
		"The trip is from Monday 11th to Wednesday 13th May.": "2026-05-11T00:00",
		"Be at school by 8:15 on Monday.":                     "2026-05-11T08:15 unsure",
		"We are back at 3pm on Wednesday.":                    "2026-05-13T15:00 unsure",
		"Return the form by Monday.":                          "2026-04-20T00:00 unsure", // today is a Monday
		"Call us this Wednesday.":                             "2026-04-22T00:00",
		"Bring a cake on Friday.":                             "2026-04-24T00:00 unsure",
		"Dinner is on Friday, 24 April":                       "2026-04-24T00:00",
	} {
		todos, _, err := todosOf(fmt.Sprintf("[%q]", quote), message)
		if err != nil || len(todos) != 1 {
			t.Fatalf("%q: %v, %v", quote, todos, err)
		}
		got := todos[0].Day.Format("2006-01-02T15:04")
		if todos[0].Unsure {
			got += " unsure"
		}
		if got != want {
			t.Errorf("%q: %s, want %s", quote, got, want)
		}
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

// Only what the model was given is searched, so a long message is not read to its end.
func TestOnlyWhatWasSentIsQuoted(t *testing.T) {
	message := Message{Date: time.Date(2026, 4, 20, 15, 45, 0, 0, time.UTC), Text: "Pay by 1 May. " +
		strings.Repeat("Mon, 11.5.2026 at 9:15 or 3pm; ", 2000) + "Come on 2 June."}
	m := NewMaterial([]Message{message}, 2000)
	todos, dropped, err := Todos(`["Pay by 1 May.", "Come on 2 June."]`, message, m)
	if err != nil || len(todos) != 1 || dropped != 1 || !m.Cut {
		t.Errorf("%v, %d left out, %v", todos, dropped, err)
	}
	if points, dropped := Summary("- Pay by 1 May. [1]\n- Come on 2 June. [1]", []Message{message}, m); len(points) != 1 || dropped != 1 {
		t.Errorf("%v, %d left out", points, dropped)
	}
}
