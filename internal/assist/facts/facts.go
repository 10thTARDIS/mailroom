// SPDX-License-Identifier: AGPL-3.0-only

// Package facts compares what a language model wrote with the mail it was given: which
// dates, times, numbers and names are in the answer and not in the mail.
//
// Mailroom uses it to leave a false statement out of an answer, and the evaluation of
// AI help (internal/assist/evaluate) uses it to count them. It finds what is not in the
// mail at all. A number from the mail in the wrong place looks right to it.
package facts

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"mailroom/internal/assist/dates"
)

// Source is one message an answer is based on.
type Source struct {
	Text string // with the sender's name and the subject
	Sent time.Time
}

// Kind is what an Invention is.
type Kind string

// The kinds.
const (
	Date   Kind = "date"
	Time   Kind = "time"
	Number Kind = "number"
	Name   Kind = "name"
)

// Invention is something in an answer that is in none of its sources.
type Invention struct {
	Kind Kind
	Text string
}

// Figures returns the dates, times and numbers in answer that no source has.
func Figures(answer string, sources []Source) []Invention {
	have := read(sources)
	var out []Invention

	// What is read as a date or a time is taken out before the numbers are.
	rest := []byte(answer)
	sent := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	if len(sources) > 0 {
		sent = sources[len(sources)-1].Sent
	}
	for _, f := range dates.Find(answer, sent) {
		blank(rest, f.Start, f.End)
		if !have.date(answer[f.Start:f.End], f, sources) {
			out = append(out, Invention{Date, answer[f.Start:f.End]})
		}
	}
	for _, c := range dates.Clocks(answer) {
		blank(rest, c.Start, c.End)
		if !have.times[c.Hour*60+c.Minute] {
			out = append(out, Invention{Time, answer[c.Start:c.End]})
		}
	}
	// "The 22nd" is a day, when the mail has 22 October.
	for _, m := range ordinal.FindAllSubmatchIndex(rest, -1) {
		if have.dayOfMonth(string(rest[m[2]:m[3]])) {
			blank(rest, m[0], m[1])
		}
	}
	for _, n := range numbers(string(rest)) {
		if !have.numbers[n.value] {
			out = append(out, Invention{Number, n.text})
		}
	}
	return out
}

func blank(b []byte, start, end int) {
	for i := start; i < end; i++ {
		b[i] = ' '
	}
}

var ordinal = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th)\b`)

func (k known) dayOfMonth(n string) bool {
	for d := range k.days {
		if strings.TrimLeft(d[len(d)-2:], "0") == strings.TrimLeft(n, "0") {
			return true
		}
	}
	return false
}

type known struct {
	days     map[string]bool // 2006-01-02
	weekdays map[time.Weekday]bool
	times    map[int]bool // minutes from midnight
	numbers  map[string]bool
}

func read(sources []Source) known {
	k := known{map[string]bool{}, map[time.Weekday]bool{}, map[int]bool{}, map[string]bool{}}
	for _, s := range sources {
		addDay := func(t time.Time) { k.days[t.Format(time.DateOnly)], k.weekdays[t.Weekday()] = true, true }
		addDay(s.Sent)
		k.times[s.Sent.Hour()*60+s.Sent.Minute()] = true
		rest := []byte(s.Text)
		for _, f := range dates.Find(s.Text, s.Sent) {
			blank(rest, f.Start, f.End)
			addDay(f.Day)
			if f.Kind == dates.Relative { // "within 14 days" and "the 14 days"
				for _, n := range numbers(s.Text[f.Start:f.End]) {
					k.numbers[n.value] = true
				}
			}
			if f.Unsure { // "next Friday" may be the coming one
				addDay(f.Day.AddDate(0, 0, -7))
				addDay(f.Day.AddDate(0, 0, 7))
			}
		}
		for _, c := range dates.Clocks(s.Text) {
			blank(rest, c.Start, c.End)
			k.times[c.Hour*60+c.Minute] = true
		}
		for _, n := range numbers(string(rest)) {
			k.numbers[n.value] = true
		}
		for _, w := range words.FindAllString(strings.ToLower(s.Text), -1) {
			if n, ok := dates.Numbers[w]; ok {
				k.numbers[itoa(n)] = true
			}
			d, ok := dates.Named(w)
			if !ok {
				d, ok = short[w]
			}
			if ok { // "closed on Sundays" names no date
				k.weekdays[d] = true
			}
		}
	}
	return k
}

// short names of weekdays. In a source they are enough to know that the day is
// mentioned. They are no dates by themselves: "sat" and "sun" are words too.
var short = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "tues": time.Tuesday, "wed": time.Wednesday, "weds": time.Wednesday,
	"thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// date says whether a source has the day. The words "Friday" and "tomorrow" count from
// the day of whichever message the answer repeats them from.
func (k known) date(text string, f dates.Found, sources []Source) bool {
	if f.Kind == dates.Weekday {
		return k.weekdays[f.Day.Weekday()]
	}
	if k.days[f.Day.Format(time.DateOnly)] {
		return true
	}
	return slices.ContainsFunc(sources, func(s Source) bool {
		g := dates.Find(text, s.Sent)
		return len(g) == 1 && k.days[g[0].Day.Format(time.DateOnly)]
	})
}

type figure struct{ text, value string }

var (
	digits = regexp.MustCompile(`\d(?:[\d.,'’\x{00a0}\x{202f}]*\d)?`)
	words  = regexp.MustCompile(`\pL+`)
)

// numbers returns the numbers in s. value is the same for 1,200.50 and 1.200,50.
func numbers(s string) []figure {
	var out []figure
	for _, m := range digits.FindAllString(s, -1) {
		out = append(out, figure{m, plain(m)})
	}
	return out
}

// plain is a number without the marks between its thousands, and with a point.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\'', '’', '\u00a0', '\u202f':
			return -1
		}
		return r
	}, s)
	last := strings.LastIndexAny(s, ".,")
	if last < 0 {
		return trim(s, "")
	}
	mark, after := s[last:last+1], s[last+1:]
	groups := strings.Split(s, mark)
	other := strings.Trim(".,", mark)
	thousands := len(groups) > 1 && groups[0] != "0" && !strings.Contains(s, other)
	for _, g := range groups[1:] {
		thousands = thousands && len(g) == 3
	}
	switch {
	case thousands:
		return trim(strings.ReplaceAll(s, mark, ""), "")
	case strings.Count(s, mark) > 1: // a version or an address, not an amount
		return s
	}
	return trim(strings.ReplaceAll(s[:last], other, ""), after)
}

func trim(whole, part string) string {
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if part = strings.TrimRight(part, "0"); part != "" {
		return whole + "." + part
	}
	return whole
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + itoa(n%10)
}

// properWord is a word with a capital letter.
var properWord = regexp.MustCompile(`\p{Lu}[\pL\pN'’&-]*`)

// notNames have a capital letter in English without being the name of anybody.
var notNames = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`i i'm i'll i've i'd ok pdf am pm email mr mrs ms dr re fwd faq id url
		monday tuesday wednesday thursday friday saturday sunday january february march april may june july
		august september october november december jan feb mar apr jun jul aug sep sept oct nov dec
		english german french spanish`) {
		notNames[w] = true
	}
}

// Names returns the names in an English answer that no source has. The first word of a
// sentence has a capital letter anyway and is not looked at.
func Names(answer string, sources []Source) []Invention {
	var all strings.Builder
	for _, s := range sources {
		all.WriteString(strings.ToLower(s.Text) + "\n")
	}
	have := map[string]bool{}
	for _, w := range nameParts(all.String()) {
		have[w] = true
	}
	var out []Invention
	for _, m := range properWord.FindAllStringIndex(answer, -1) {
		word := answer[m[0]:m[1]]
		if startsSentence(answer[:m[0]]) {
			continue
		}
		for _, w := range nameParts(strings.ToLower(word)) {
			if _, day := dates.Named(w); !day && !notNames[w] && !have[w] {
				out = append(out, Invention{Name, word})
				break
			}
		}
	}
	return out
}

// nameParts are the words of s in lower case, without an 's.
func nameParts(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’'
	}) {
		w = strings.ReplaceAll(w, "’", "'")
		out = append(out, strings.Trim(strings.TrimSuffix(w, "'s"), "'"))
	}
	return out
}

func startsSentence(before string) bool {
	before = strings.TrimRight(before, " \t\"“”'‘([*")
	return before == "" || strings.ContainsAny(before[len(before)-1:], ".!?:\n-") || strings.HasSuffix(before, "•") || strings.HasSuffix(before, "–")
}
