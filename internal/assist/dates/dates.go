// SPDX-License-Identifier: AGPL-3.0-only

// Package dates finds the dates and times in a piece of text, in English, German,
// French and Spanish, and works out which day each one means from the day the text was
// written.
//
// AI help uses it so that a date it offers comes from the words of the message and from
// this code, never from a language model. What it is not sure of it says, or leaves out.
package dates

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Kind is how a date was written.
type Kind int

// The kinds of Found.
const (
	Full     Kind = iota // with a month, or as numbers
	Weekday              // "Friday", "next Friday"
	Relative             // "tomorrow", "in two weeks"
)

// Found is one date in a text.
type Found struct {
	Start, End int // byte offsets
	Day        time.Time
	Kind       Kind
	// Unsure: people read these words in more than one way ("next Friday").
	Unsure bool
	// HasTime: a time of day stands beside it, and Day includes it.
	HasTime bool
	// First: the first of several days, as in "from 11 to 13 May". The next Found is
	// the last of them.
	First bool
	// Named: its weekday stands in front of it, as in "Monday, 11 May", and is right.
	Named bool
}

// Clock is one time of day in a text.
type Clock struct{ Start, End, Hour, Minute int }

var months = map[string]time.Month{}

func init() {
	for i, names := range []string{
		"january jan januar jänner janvier janv enero ene",
		"february feb februar février fevrier févr fevr febrero",
		"march mar märz maerz mär mrz mars marzo",
		"april apr avril avr abril abr",
		"may mai mayo",
		"june jun juni juin junio",
		"july jul juli juillet juil julio",
		"august aug août aout agosto ago",
		"september sep sept septembre septiembre setiembre",
		"october oct oktober okt octobre octubre",
		"november nov novembre noviembre",
		"december dec dezember dez décembre decembre déc diciembre dic",
	} {
		for _, n := range strings.Fields(names) {
			months[n] = time.Month(i + 1)
		}
	}
}

var weekdays = map[string]time.Weekday{}

func init() {
	for i, names := range []string{
		"sunday sonntag dimanche domingo",
		"monday montag lundi lunes",
		"tuesday tuesdays dienstag mardi martes",
		"wednesday mittwoch mercredi miércoles miercoles",
		"thursday donnerstag jeudi jueves",
		"friday freitag vendredi viernes",
		"saturday samstag sonnabend samedi sábado sabado",
	} {
		for _, n := range strings.Fields(names) {
			weekdays[n] = time.Weekday(i)
		}
	}
}

// Named is the weekday a word names, one of them or all ("Sundays"), in lower case.
func Named(word string) (time.Weekday, bool) {
	d, ok := weekdays[word]
	if !ok {
		d, ok = weekdays[strings.TrimSuffix(word, "s")]
	}
	return d, ok
}

// Numbers are the small numbers written as words.
var Numbers = map[string]int{}

func init() {
	for i, names := range []string{
		"zero null zéro cero",
		"one ein eine einen einem einer eins un une uno una",
		"two zwei deux dos", "three drei trois tres", "four vier quatre cuatro",
		"five fünf cinq cinco", "six sechs seis", "seven sieben sept siete",
		"eight acht huit ocho", "nine neun neuf nueve", "ten zehn dix diez",
		"eleven elf onze once", "twelve zwölf douze doce",
	} {
		for _, n := range strings.Fields(names) {
			Numbers[n] = i
		}
	}
	for n, v := range map[string]int{
		"fourteen": 14, "vierzehn": 14, "quatorze": 14, "catorce": 14, "fifteen": 15, "fünfzehn": 15,
		"quinze": 15, "quince": 15, "twenty": 20, "zwanzig": 20, "vingt": 20, "veinte": 20,
		"thirty": 30, "dreißig": 30, "trente": 30, "treinta": 30,
	} {
		Numbers[n] = v
	}
}

// alt is a pattern for any of the words, longest first so that "sept" does not stop
// at "sep".
func alt[V any](m map[string]V) string {
	words := make([]string, 0, len(m))
	for w := range m {
		words = append(words, regexp.QuoteMeta(w))
	}
	slices.SortFunc(words, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return "(?:" + strings.Join(words, "|") + ")"
}

const (
	// Go's \b knows only ASCII letters, so the ends are matched by hand.
	left  = `(?:^|[^\pL\pN])`
	right = `(?:$|[^\pL\pN])`
	year  = `(\d{4})`
	// joined is what stands between the first day and the last.
	joined = `\s*(?:-|–|—|\b(?:to|until|till|through|and|bis|und|au|et|al|y)\b)\s*`
)

type pattern struct {
	re *regexp.Regexp
	// span is which group of re is the date, less one: 0 for the first.
	span int
	// read returns the day for the groups of a match. sent is midnight of the day the
	// text was written.
	read func(g []string, sent time.Time) (Found, bool)
}

var patterns []pattern

func add(expr string, read func(g []string, sent time.Time) (Found, bool)) {
	patterns = append(patterns, pattern{regexp.MustCompile(`(?i)` + left + `(` + expr + `)` + right), 0, read})
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// number reads digits or a number word.
func number(s string) (int, bool) {
	if n, err := strconv.Atoi(s); err == nil {
		return n, true
	}
	n, ok := Numbers[strings.ToLower(s)]
	return n, ok
}

// day is a date, if there is one: not 31 February.
func day(y int, m time.Month, d int, loc *time.Location) (time.Time, bool) {
	t := time.Date(y, m, d, 0, 0, 0, 0, loc)
	return t, y >= 1900 && y < 2200 && t.Month() == m && t.Day() == d
}

// nearest is the date without a year that is closest to sent.
func nearest(m time.Month, d int, sent time.Time) (time.Time, bool) {
	var best time.Time
	for y := sent.Year() - 1; y <= sent.Year()+1; y++ {
		if t, ok := day(y, m, d, sent.Location()); ok && (best.IsZero() || t.Sub(sent).Abs() < best.Sub(sent).Abs()) {
			best = t
		}
	}
	return best, !best.IsZero()
}

func dated(y string, m time.Month, d int, sent time.Time) (Found, bool) {
	var t time.Time
	var ok bool
	switch {
	case m < 1 || m > 12:
	case y == "":
		t, ok = nearest(m, d, sent)
	case len(y) == 2:
		t, ok = day(2000+atoi(y), m, d, sent.Location())
	default:
		t, ok = day(atoi(y), m, d, sent.Location())
	}
	return Found{Day: t}, ok
}

func init() {
	month := `(` + alt(months) + `)\.?`
	wd := `(` + alt(weekdays) + `)`
	num := `(\d{1,3}|` + alt(Numbers) + `)`
	mon := func(s string) time.Month { return months[strings.ToLower(s)] }
	weekday := func(s string, sent time.Time) int {
		return (int(weekdays[strings.ToLower(s)]) - int(sent.Weekday()) + 7) % 7
	}
	relative := func(days func(time.Time) time.Time, unsure bool) func([]string, time.Time) (Found, bool) {
		return func(_ []string, sent time.Time) (Found, bool) {
			return Found{Day: days(sent), Kind: Relative, Unsure: unsure}, true
		}
	}

	// The first day of several, whose month comes with the last: 11 to 13 May, Monday
	// 11th and Tuesday 12th of May, 11.–13. Mai, del 11 al 13 de mayo.
	patterns = append(patterns, pattern{regexp.MustCompile(`(?i)` + left + `((\d{1,2})(?:st|nd|rd|th|er|\.)?)` +
		joined + `(?:` + alt(weekdays) + `,?\s+)?(\d{1,2})(?:st|nd|rd|th|er|\.)?\s+(?:of\s+|de\s+)?` + month + `(?:,?\s+(?:de\s+|del\s+)?` + year + `)?` + right), 0,
		func(g []string, sent time.Time) (Found, bool) {
			last, ok := dated(g[3], mon(g[2]), atoi(g[1]), sent)
			if !ok {
				return Found{}, false
			}
			y, m := last.Day.Year(), last.Day.Month()
			if atoi(g[0]) >= atoi(g[1]) { // 30 to 2 May
				y, m, _ = time.Date(y, m, 0, 0, 0, 0, 0, sent.Location()).Date()
			}
			t, ok := day(y, m, atoi(g[0]), sent.Location())
			return Found{Day: t, First: true}, ok
		}})
	// The last day of several, whose month comes with the first: May 11 to 13.
	patterns = append(patterns, pattern{regexp.MustCompile(`(?i)` + left + month + `\s+(\d{1,2})(?:st|nd|rd|th)?` + joined + `((\d{1,2})(?:st|nd|rd|th)?)(?:,?\s+` + year + `)?` + right), 2,
		func(g []string, sent time.Time) (Found, bool) {
			if atoi(g[1]) >= atoi(g[3]) {
				return Found{}, false
			}
			return dated(g[4], mon(g[0]), atoi(g[3]), sent)
		}})
	// 2026-03-06
	add(year+`-(\d{2})-(\d{2})`, func(g []string, sent time.Time) (Found, bool) {
		return dated(g[0], time.Month(atoi(g[1])), atoi(g[2]), sent)
	})
	// 6 March 2026, 6th of March, 6. März 2026, 1er mars, 6 de marzo de 2026
	add(`(\d{1,2})(?:st|nd|rd|th|er|\.)?\s+(?:of\s+|de\s+)?`+month+`(?:,?\s+(?:de\s+|del\s+)?`+year+`)?`, func(g []string, sent time.Time) (Found, bool) {
		return dated(g[2], mon(g[1]), atoi(g[0]), sent)
	})
	// March 6, 2026; March 6th
	add(month+`\s+(?:the\s+)?(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+`+year+`)?`, func(g []string, sent time.Time) (Found, bool) {
		return dated(g[2], mon(g[0]), atoi(g[1]), sent)
	})
	// 06.03.2026, 6.3.26, 06.03.
	add(`(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})?`, func(g []string, sent time.Time) (Found, bool) {
		return dated(g[2], time.Month(atoi(g[1])), atoi(g[0]), sent)
	})
	// 13/03/2026. Whether 04/03 is in March or April depends on the country, so that
	// one is left out.
	add(`(\d{1,2})[/-](\d{1,2})[/-](\d{4}|\d{2})`, func(g []string, sent time.Time) (Found, bool) {
		a, b := atoi(g[0]), atoi(g[1])
		switch {
		case a > 12 || a == b:
			return dated(g[2], time.Month(b), a, sent)
		case b > 12:
			return dated(g[2], time.Month(a), b, sent)
		}
		return Found{}, false
	})

	// next Friday, nächsten Freitag, vendredi prochain, el próximo viernes: the one in
	// the week after this, with weeks from Monday. Many people mean the coming one.
	next := func(g []string, sent time.Time) (Found, bool) {
		sinceMonday := (int(sent.Weekday()) + 6) % 7
		inWeek := (int(weekdays[strings.ToLower(g[0])]) + 6) % 7
		return Found{Day: sent.AddDate(0, 0, 7-sinceMonday+inWeek), Kind: Weekday, Unsure: true}, true
	}
	add(`(?:next|nächste[nrs]?|kommende[nrs]?|próximo|proximo)\s+`+wd, next)
	add(wd+`\s+prochain`, next)
	add(`last\s+`+wd, func(g []string, sent time.Time) (Found, bool) {
		back := 7 - weekday(g[0], sent)
		return Found{Day: sent.AddDate(0, 0, -back), Kind: Weekday}, true
	})
	add(`(?:this\s+)?`+wd, func(g []string, sent time.Time) (Found, bool) {
		n := weekday(g[0], sent)
		return Found{Day: sent.AddDate(0, 0, n), Kind: Weekday, Unsure: n == 0}, true
	})

	plus := func(n int) func(time.Time) time.Time {
		return func(t time.Time) time.Time { return t.AddDate(0, 0, n) }
	}
	add(`day after tomorrow|übermorgen|après-demain|pasado mañana`, relative(plus(2), false))
	add(`tomorrow|demain`, relative(plus(1), false))
	add(`today|tonight|this (?:morning|afternoon|evening)|heute|aujourd'hui|aujourd’hui|hoy`, relative(plus(0), false))
	add(`yesterday|gestern|hier|ayer`, relative(plus(-1), false))
	// These two words also mean "morning".
	patterns = append(patterns,
		pattern{regexp.MustCompile(`(?:^|[^\pL\pN]|[Bb]is )(morgen)` + right), 0, relative(plus(1), false)},
		pattern{regexp.MustCompile(`(?:^|[.,;:!?\n]\s*|para |hasta |de )(mañana)` + right), 0, relative(plus(1), false)})
	add(`(?:the\s+)?end of (?:the|this) month|fin du mois|ende des monats|monatsende|fin de mes`, relative(func(t time.Time) time.Time {
		return time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location())
	}, false))
	add(`(?:the\s+)?end of (?:the|this) week`, relative(func(t time.Time) time.Time {
		return t.AddDate(0, 0, (int(time.Friday)-int(t.Weekday())+7)%7)
	}, true))

	// in two weeks, within 14 days, innerhalb von 14 Tagen, dans 3 jours, en 5 días
	add(`(?:in|within|innerhalb von|dans|sous|en|dentro de)\s+(?:the next\s+)?`+num+`\s+(days?|tagen?|jours?|días|dias|día|weeks?|wochen?|semaines?|semanas?|months?|monaten?|mois|mes(?:es)?)`,
		func(g []string, sent time.Time) (Found, bool) {
			n, ok := number(g[0])
			f := Found{Kind: Relative}
			switch unit := strings.ToLower(g[1]); {
			case strings.HasPrefix(unit, "mo") || strings.HasPrefix(unit, "me"):
				f.Day = sent.AddDate(0, n, 0)
			case strings.HasPrefix(unit, "w") || strings.HasPrefix(unit, "se"):
				f.Day = sent.AddDate(0, 0, 7*n)
			default:
				f.Day = sent.AddDate(0, 0, n)
			}
			return f, ok
		})
}

// Find returns the dates in text in the order they stand there. sent is when the text
// was written, in the time zone of the person who reads it.
func Find(text string, sent time.Time) []Found {
	midnight := time.Date(sent.Year(), sent.Month(), sent.Day(), 0, 0, 0, 0, sent.Location())
	var out []Found
	// Which bytes are part of a date, and where a first day ends. Looking through all that
	// was found for each date would take minutes for a long list of dates.
	taken, first := make([]bool, len(text)), map[int]bool{}
	for _, p := range patterns {
		for at := 0; at <= len(text); {
			m := p.re.FindStringSubmatchIndex(text[at:])
			if m == nil {
				break
			}
			start, end := at+m[2+2*p.span], at+m[3+2*p.span]
			var g []string
			groups := 4
			if p.span > 0 { // then the date is one of the groups that are read
				groups = 2
			}
			for i := groups; i < len(m); i += 2 {
				if m[i] < 0 {
					g = append(g, "")
					continue
				}
				g = append(g, text[at+m[i]:at+m[i+1]])
			}
			// An earlier pattern says more about the same words.
			free := !slices.Contains(taken[start:end], true)
			// 13 in "11-13 May" is not the end of a number.
			last := p.span > 0 || first[start-1]
			if f, ok := p.read(g, midnight); ok && free && (last || !partOfNumber(text, start)) {
				f.Start, f.End = start, end
				out = append(out, f)
				for i := start; i < end; i++ {
					taken[i] = true
				}
				first[end] = first[end] || f.First
			}
			at = end
		}
	}
	slices.SortFunc(out, func(a, b Found) int { return a.Start - b.Start })
	out = named(text, out)
	for i := range out[:max(0, len(out)-1)] {
		a, b := &out[i], out[i+1]
		if a.Kind != Full || b.Kind != Full {
			continue
		}
		if monthFirst(text, *a, b) { // the year comes with the last one
			a.Day, a.First = time.Date(b.Day.Year(), b.Day.Month(), a.Day.Day(), 0, 0, 0, 0, a.Day.Location()), true
		} else if a.Day.Before(b.Day) && through.MatchString(text[a.End:b.Start]) {
			a.First = true
		}
	}
	out = withTimes(text, out)
	for i, f := range out { // the end of a sentence, not of the date
		out[i].End = f.Start + len(strings.TrimSuffix(text[f.Start:f.End], "."))
	}
	return out
}

var comma = regexp.MustCompile(`^,?\s+(?:(?:the|den|le|el)\s+)?$`)

// named joins each weekday with the date behind it. When the two do not agree, both
// stay, because somebody made a mistake.
func named(text string, found []Found) []Found {
	var out []Found
	for _, f := range found {
		if n := len(out) - 1; n >= 0 && f.Kind == Full && out[n].Kind == Weekday && out[n].Day.Weekday() == f.Day.Weekday() && comma.MatchString(text[out[n].End:f.Start]) {
			f.Start, f.Named = out[n].Start, true
			out[n] = f
			continue
		}
		out = append(out, f)
	}
	return out
}

// through stands between the first and the last of several days when both have their
// month. "and" does not count here: "by 1 April and 2 May" are two things.
var through = regexp.MustCompile(`(?i)^\s*(?:-|–|—|to|until|till|through|bis|au|al)\s*(?:(?:the|den|le|el|zum|zu)\s+)?$`)

// monthFirst: "May 11 and 12", where the second has no month of its own.
func monthFirst(text string, a, b Found) bool {
	return !strings.ContainsFunc(strings.TrimRight(text[b.Start:b.End], "stndrh"), unicode.IsLetter) && !strings.ContainsAny(text[b.Start:b.End], "./-") &&
		regexp.MustCompile(`(?i)^`+joined+`$`).MatchString(text[a.End:b.Start])
}

// partOfNumber: "4.1." in "version 2.4.1." is no date.
func partOfNumber(text string, at int) bool {
	digit := func(i int) bool { return text[i] >= '0' && text[i] <= '9' }
	return at >= 2 && digit(at) && strings.IndexByte("./-", text[at-1]) >= 0 && digit(at-2)
}

// near is how far a time may stand from its date.
const near = 12

// withTimes gives each date the one time of day that stands beside it.
func withTimes(text string, found []Found) []Found {
	for _, c := range Clocks(text) {
		best, gap := -1, near+1
		// Dates stand in order, so only the last before the time and the next can be nearest.
		next := sort.Search(len(found), func(i int) bool { return found[i].Start >= c.End })
		for i := max(0, next-2); i < min(len(found), next+1); i++ {
			f := found[i]
			g := c.Start - f.End
			if g < 0 {
				g = f.Start - c.End
			}
			if g >= 0 && g < gap && !strings.ContainsAny(between(text, f, c), ".!?\n") {
				best, gap = i, g
			}
		}
		if best >= 0 && !found[best].HasTime {
			f := &found[best]
			f.Day = time.Date(f.Day.Year(), f.Day.Month(), f.Day.Day(), c.Hour, c.Minute, 0, 0, f.Day.Location())
			f.HasTime = true
		}
	}
	return found
}

func between(text string, f Found, c Clock) string {
	if c.Start >= f.End {
		return text[f.End:c.Start]
	}
	return text[c.End:f.Start]
}

var (
	clock12 = regexp.MustCompile(`(?i)(?:^|[^\pL\pN:.,])((\d{1,2})(?:[:.](\d{2}))?\s?([ap])\.?m\b\.?)`)
	clock24 = regexp.MustCompile(`(?i)(?:^|[^\pL\pN:.,])((\d{1,2})(?::(\d{2})(?:\s?(?:uhr|h))?|\s?uhr(?:\s(\d{2}))?|\s?h\s?(\d{2})?))(?:$|[^\pL\pN:])`)
	noon    = regexp.MustCompile(`(?i)\b(noon|midday|midi)\b`)
)

// Clocks returns the times of day in text.
func Clocks(text string) []Clock {
	var out []Clock
	for _, m := range clock12.FindAllStringSubmatchIndex(text, -1) {
		h, minute := atoi(text[m[4]:m[5]]), group(text, m, 3)
		if h < 1 || h > 12 || minute > 59 {
			continue
		}
		h %= 12
		if strings.EqualFold(group0(text, m, 4), "p") {
			h += 12
		}
		out = append(out, Clock{m[2], m[3], h, minute})
	}
	twelve := out // in order, as clock24 finds its own
	for _, m := range clock24.FindAllStringSubmatchIndex(text, -1) {
		for len(twelve) > 0 && twelve[0].End <= m[2] {
			twelve = twelve[1:]
		}
		if len(twelve) > 0 && twelve[0].Start < m[3] {
			continue
		}
		h, minute := atoi(text[m[4]:m[5]]), max(group(text, m, 3), group(text, m, 4), group(text, m, 5))
		if h > 23 || minute > 59 {
			continue
		}
		out = append(out, Clock{m[2], m[3], h, minute})
	}
	for _, m := range noon.FindAllStringSubmatchIndex(text, -1) {
		out = append(out, Clock{m[2], m[3], 12, 0})
	}
	slices.SortFunc(out, func(a, b Clock) int { return a.Start - b.Start })
	return out
}

func group0(text string, m []int, i int) string {
	if 2*i+1 >= len(m) || m[2*i] < 0 {
		return ""
	}
	return text[m[2*i]:m[2*i+1]]
}

func group(text string, m []int, i int) int { return atoi(group0(text, m, i)) }
