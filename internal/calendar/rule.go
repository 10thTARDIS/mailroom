// SPDX-License-Identifier: AGPL-3.0-only

// Package calendar works out when the events of a calendar happen.
//
// A calendar is input from outside: a server the person connected, or a link somebody gave
// them. A rule in it can ask for any amount of work, so all of it has a ceiling, and what a
// ceiling cuts off is reported and never looks complete. internal/ical reads invitations and
// deliberately expands nothing (ADR-033). That stays so: expansion is only here.
package calendar

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxWork is how many days all rules of one calendar object may look at together, about 540
// years of them. Turning a time into an instant counts, too, and more in a zone that the
// calendar describes itself.
const maxWork = 200_000

var (
	// ErrRule is a rule that can't be read.
	ErrRule = errors.New("calendar: the repeat rule can't be read")
	// ErrUnsupported is a valid rule this package does not follow: repeating within a day, or
	// by the number of a week or of a day in the year.
	ErrUnsupported = errors.New("calendar: the repeat rule is of a kind that is not supported")
)

type weekday struct {
	nth int // 0: every one
	day time.Weekday
}

type rule struct {
	freq     string
	interval int
	count    int // 0: none
	until    string
	months   []int
	days     []int
	weekdays []weekday
	setPos   []int
	wkst     time.Weekday
}

var dayNames = map[string]time.Weekday{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

func parseRule(v string) (*rule, error) {
	if len(v) > 1000 {
		return nil, ErrRule
	}
	r := &rule{interval: 1, wkst: time.Monday}
	seen := map[string]bool{}
	for _, part := range strings.Split(strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(v), ";")), ";") {
		k, val, ok := strings.Cut(part, "=")
		if !ok || seen[k] || val == "" {
			return nil, ErrRule
		}
		seen[k] = true
		var err error
		switch k {
		case "FREQ":
			switch val {
			case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
				r.freq = val
			case "HOURLY", "MINUTELY", "SECONDLY":
				return nil, ErrUnsupported
			default:
				return nil, ErrRule
			}
		case "INTERVAL":
			r.interval, err = number(val, 1, 10_000)
		case "COUNT":
			// More than can be looked at is as good as no end.
			r.count, err = number(val, 1, 1<<31-1)
		case "UNTIL":
			r.until = val
		case "BYMONTH":
			r.months, err = numbers(val, 12, false)
		case "BYMONTHDAY":
			r.days, err = numbers(val, 31, true)
		case "BYSETPOS":
			r.setPos, err = numbers(val, 366, true)
		case "BYDAY":
			for _, s := range strings.Split(val, ",") {
				if len(s) < 2 || len(r.weekdays) >= 64 {
					return nil, ErrRule
				}
				d, ok := dayNames[s[len(s)-2:]]
				if !ok {
					return nil, ErrRule
				}
				w := weekday{day: d}
				if n := s[:len(s)-2]; n != "" {
					if w.nth, err = strconv.Atoi(n); err != nil || w.nth == 0 || w.nth < -53 || w.nth > 53 {
						return nil, ErrRule
					}
				}
				r.weekdays = append(r.weekdays, w)
			}
		case "WKST":
			d, ok := dayNames[val]
			if !ok {
				return nil, ErrRule
			}
			r.wkst = d
		case "BYWEEKNO", "BYYEARDAY", "BYHOUR", "BYMINUTE", "BYSECOND":
			return nil, ErrUnsupported
		default:
			return nil, ErrUnsupported
		}
		if err != nil {
			return nil, ErrRule
		}
	}
	if r.freq == "" || (r.count > 0 && r.until != "") {
		return nil, ErrRule
	}
	if r.freq == "DAILY" || r.freq == "WEEKLY" {
		if slices.ContainsFunc(r.weekdays, func(w weekday) bool { return w.nth != 0 }) || (r.freq == "WEEKLY" && r.days != nil) {
			return nil, ErrRule
		}
	}
	return r, nil
}

func number(s string, low, high int) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < low || n > high {
		return 0, ErrRule
	}
	return n, nil
}

func numbers(s string, high int, negative bool) ([]int, error) {
	var out []int
	for _, p := range strings.Split(s, ",") {
		n, err := strconv.Atoi(p)
		if err != nil || n == 0 || n > high || n < -high || (n < 0 && !negative) || len(out) >= 400 {
			return nil, ErrRule
		}
		out = append(out, n)
	}
	return out, nil
}

// each calls yield with the days the rule gives, in order, beginning with start itself, which
// always counts as the first (RFC 5545 section 3.8.5.3). It ends when yield says so, after
// COUNT days, or after to. Days before from may be left out. False: the ceiling ended it.
func (r *rule) each(budget *int, start, from, to time.Time, yield func(time.Time) bool) bool {
	day := midnight(start)
	from, to = midnight(from), midnight(to)
	if day.After(to) {
		return true
	}
	given := 1
	if !yield(day) || r.count == 1 {
		return true
	}
	first := r.period(day, 0)
	n := 0
	if r.count == 0 && from.After(day) {
		// Nothing has to be counted, so it begins close to what is asked for.
		n = max(0, r.periodsBetween(first, from)/r.interval-1)
	}
	for ; ; n++ {
		begin := r.period(first, n*r.interval)
		if begin.After(to) {
			return true
		}
		end := r.next(begin)
		// One more for the step: a rule that skips far ahead each time looks at few days.
		if *budget -= int(end.Sub(begin)/(24*time.Hour)) + 1; *budget < 0 {
			return false
		}
		for _, d := range r.in(begin, end, day) {
			if !d.After(day) {
				continue
			}
			if d.After(to) {
				return true
			}
			given++
			if !yield(d) || given == r.count {
				return true
			}
		}
	}
}

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// period is the first day of the period n periods after the one d is in.
func (r *rule) period(d time.Time, n int) time.Time {
	switch r.freq {
	case "DAILY":
		return d.AddDate(0, 0, n)
	case "WEEKLY":
		return d.AddDate(0, 0, 7*n-(int(d.Weekday())-int(r.wkst)+7)%7)
	case "MONTHLY":
		return time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(d.Year()+n, 1, 1, 0, 0, 0, 0, time.UTC)
	}
}

func (r *rule) next(begin time.Time) time.Time { return r.period(begin, 1) }

func (r *rule) periodsBetween(a, b time.Time) int {
	switch r.freq {
	case "DAILY":
		return int(b.Sub(a) / (24 * time.Hour))
	case "WEEKLY":
		return int(b.Sub(a) / (7 * 24 * time.Hour))
	case "MONTHLY":
		return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
	default:
		return b.Year() - a.Year()
	}
}

// in gives the rule's days of one period.
func (r *rule) in(begin, end, start time.Time) []time.Time {
	var out []time.Time
	for d := begin; d.Before(end); d = d.AddDate(0, 0, 1) {
		if r.takes(d, start) {
			out = append(out, d)
		}
	}
	if r.setPos == nil {
		return out
	}
	var chosen []time.Time
	for i, d := range out {
		if slices.Contains(r.setPos, i+1) || slices.Contains(r.setPos, i-len(out)) {
			chosen = append(chosen, d)
		}
	}
	return chosen
}

func (r *rule) takes(d, start time.Time) bool {
	if r.months != nil && !slices.Contains(r.months, int(d.Month())) {
		return false
	}
	inMonth := time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if r.days != nil && !slices.Contains(r.days, d.Day()) && !slices.Contains(r.days, d.Day()-inMonth-1) {
		return false
	}
	if r.weekdays != nil {
		// Which one it is counts in the month, or in the year for a yearly rule without months.
		at, size := d.Day(), inMonth
		if r.freq == "YEARLY" && r.months == nil {
			at, size = d.YearDay(), time.Date(d.Year(), 12, 31, 0, 0, 0, 0, time.UTC).YearDay()
		}
		if !slices.ContainsFunc(r.weekdays, func(w weekday) bool {
			return w.day == d.Weekday() && (w.nth == 0 || w.nth == (at-1)/7+1 || w.nth == -((size-at)/7+1))
		}) {
			return false
		}
	}
	if r.days != nil || r.weekdays != nil {
		return true
	}
	// Nothing says which day, so it is the one of the first.
	switch r.freq {
	case "WEEKLY":
		return d.Weekday() == start.Weekday()
	case "MONTHLY":
		return d.Day() == start.Day()
	case "YEARLY":
		return d.Day() == start.Day() && (r.months != nil || d.Month() == start.Month())
	}
	return true
}
