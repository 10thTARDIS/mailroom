// SPDX-License-Identifier: AGPL-3.0-only

package contactfile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mailroom/internal/vcard"
)

// TABLES. Column names are compared by their letters and digits alone, so that
// "E-mail 1 - Value" and "Email 1 - Value", both of which Google has used, are one.
// Sources of the names: Thunderbird's exportAttributes, Microsoft's sample file, and
// Google's templates (ADR-086).

const maxColumns = 1000

// row is one entry while it is put together.
type row struct {
	name                                      string
	prefix, first, middle, last, suffix       string
	company, unit                             string
	birthYear, birthMonth, birthDay, birthday string
	groups                                    []string
	emails, phones, urls                      slots
	addresses                                 map[string]*place
	order                                     []string
	titles, nicknames, notes                  []string
}

// slots are labeled values in the order of their columns.
type slots struct {
	keys []string
	all  map[string]*vcard.Entry
}

func (s *slots) at(key string) *vcard.Entry {
	if s.all == nil {
		s.all = map[string]*vcard.Entry{}
	}
	if s.all[key] == nil {
		s.all[key] = &vcard.Entry{}
		s.keys = append(s.keys, key)
	}
	return s.all[key]
}

// list is the values. A cell of Google's can hold several.
func (s *slots) list() (out []vcard.Entry) {
	for _, k := range s.keys {
		e := s.all[k]
		for _, v := range strings.Split(e.Value, googleSeparator) {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, vcard.Entry{Label: e.Label, Value: v})
			}
		}
	}
	return out
}

type place struct {
	label, formatted string
	streets          [3]string
	parts            [7]string // as in vcard.PostalAddress; the street is in streets
}

func (r *row) place(key string) *place {
	if r.addresses == nil {
		r.addresses = map[string]*place{}
	}
	if r.addresses[key] == nil {
		r.addresses[key] = &place{}
		r.order = append(r.order, key)
	}
	return r.addresses[key]
}

const googleSeparator = " ::: "

type setter func(r *row, v string)

func appendTo(list func(*row) *[]string) setter {
	return func(r *row, v string) { *list(r) = append(*list(r), v) }
}

func value(list func(*row) *slots, key, label string) setter {
	return func(r *row, v string) {
		e := list(r).at(key)
		if e.Value = v; label != "" {
			e.Label = label
		}
	}
}

func emails(r *row) *slots { return &r.emails }
func phones(r *row) *slots { return &r.phones }
func urls(r *row) *slots   { return &r.urls }

// known are the columns with a fixed name.
var known = map[string]setter{}

func init() {
	text := func(f func(*row) *string, names ...string) {
		for _, n := range names {
			known[n] = func(r *row, v string) {
				if p := f(r); *p == "" {
					*p = v
				}
			}
		}
	}
	text(func(r *row) *string { return &r.name }, "name", "displayname", "fullname")
	text(func(r *row) *string { return &r.prefix }, "nameprefix")
	text(func(r *row) *string { return &r.first }, "firstname", "givenname")
	text(func(r *row) *string { return &r.middle }, "middlename", "additionalname")
	text(func(r *row) *string { return &r.last }, "lastname", "familyname", "surname")
	text(func(r *row) *string { return &r.suffix }, "namesuffix", "suffix")
	text(func(r *row) *string { return &r.company }, "company", "organization", "organisation", "organizationname", "organization1name")
	text(func(r *row) *string { return &r.unit }, "department", "organizationdepartment", "organization1department")
	text(func(r *row) *string { return &r.birthday }, "birthday", "birthdate", "dateofbirth")
	text(func(r *row) *string { return &r.birthYear }, "birthyear")
	text(func(r *row) *string { return &r.birthMonth }, "birthmonth")
	text(func(r *row) *string { return &r.birthDay }, "birthday3") // Thunderbird's "Birth Day": see columnNames

	for _, n := range []string{"jobtitle", "organizationtitle", "organization1title"} {
		known[n] = appendTo(func(r *row) *[]string { return &r.titles })
	}
	known["nickname"] = appendTo(func(r *row) *[]string { return &r.nicknames })
	for _, n := range []string{"notes", "note"} {
		known[n] = appendTo(func(r *row) *[]string { return &r.notes })
	}
	known["categories"] = func(r *row, v string) { r.groups = append(r.groups, strings.Split(v, ";")...) }
	for _, n := range []string{"labels", "groupmembership"} {
		known[n] = func(r *row, v string) {
			for _, g := range strings.Split(v, strings.TrimSpace(googleSeparator)) {
				// "* myContacts" and "* starred" are Google's own.
				if g = strings.TrimSpace(g); !strings.HasPrefix(g, "*") {
					r.groups = append(r.groups, g)
				}
			}
		}
	}
	for _, n := range []string{"email", "emailaddress", "mail", "primaryemail", "secondaryemail", "email2address", "email3address"} {
		known[n] = value(emails, n, "")
	}
	for n, label := range map[string]string{
		"phone": "", "phonenumber": "", "telephone": "", "primaryphone": "main", "otherphone": "other",
		"mobile": "mobile", "mobilephone": "mobile", "mobilenumber": "mobile", "cellphone": "mobile",
		"homephone": "home", "homephone2": "home", "workphone": "work", "businessphone": "work", "businessphone2": "work",
		"companymainphone": "work main", "carphone": "car", "radiophone": "radio",
		"homefax": "home fax", "businessfax": "work fax", "otherfax": "fax", "fax": "fax", "faxnumber": "fax",
		"pager": "pager", "pagernumber": "pager",
	} {
		known[n] = value(phones, n, label)
	}
	for _, n := range []string{"webpage", "webpage1", "webpage2", "website", "url"} {
		known[n] = value(urls, n, "")
	}
	for prefix, label := range map[string]string{"": "", "home": "home", "work": "work", "business": "work", "other": "other"} {
		addressColumns(prefix, label)
	}
}

func addressColumns(prefix, label string) {
	at := func(r *row) *place {
		p := r.place(prefix)
		p.label = label
		return p
	}
	for i, names := range [][]string{{"street", "address", "streetaddress"}, {"street2", "address2"}, {"street3", "address3"}} {
		for _, n := range names {
			known[prefix+n] = func(r *row, v string) { at(r).streets[i] = v }
		}
	}
	for i, names := range map[int][]string{0: {"addresspobox", "pobox"}, 3: {"city"}, 4: {"state", "region"},
		5: {"postalcode", "zipcode", "zip"}, 6: {"countryregion", "country"}} {
		for _, n := range names {
			known[prefix+n] = func(r *row, v string) { at(r).parts[i] = v }
		}
	}
}

// numbered are Google's columns: which, the number, and what of it.
var numbered = regexp.MustCompile(`^(email|phone|address|website)(\d{1,3})(type|label|value|formatted|street|city|pobox|region|postalcode|country|extendedaddress)$`)

func numberedColumn(name string) setter {
	m := numbered.FindStringSubmatch(name)
	if m == nil {
		return nil
	}
	what, n, part := m[1], m[2], m[3]
	if what == "address" {
		key := "#" + n
		switch part {
		case "type", "label":
			return func(r *row, v string) { r.place(key).label = googleLabel(v) }
		case "formatted":
			return func(r *row, v string) { r.place(key).formatted = v }
		case "street":
			return func(r *row, v string) { r.place(key).streets[0] = v }
		}
		if i := slices.Index([]string{"pobox", "extendedaddress", "", "city", "region", "postalcode", "country"}, part); i >= 0 {
			return func(r *row, v string) { r.place(key).parts[i] = v }
		}
		return nil
	}
	list := map[string]func(*row) *slots{"email": emails, "phone": phones, "website": urls}[what]
	switch part {
	case "type", "label":
		return func(r *row, v string) { list(r).at(n).Label = googleLabel(v) }
	case "value":
		return func(r *row, v string) { list(r).at(n).Value = v }
	}
	return nil
}

// googleLabel is the label as Mailroom's cards have it. A star marks the value the
// person prefers.
func googleLabel(v string) string {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "*"))
	switch l := strings.ToLower(v); l {
	case "home", "work", "mobile", "main", "other", "pager":
		return l
	case "home fax", "homefax":
		return "home fax"
	case "work fax", "workfax":
		return "work fax"
	}
	return v
}

func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// columnNames are the keys to look the header's columns up by.
func columnNames(header []string) []string {
	out := make([]string, len(header))
	for i, h := range header {
		out[i] = letters(h)
	}
	for i, n := range out {
		switch {
		case n == "title" && slices.Contains(out, "jobtitle"):
			out[i] = "nameprefix" // Outlook's "Title" is Dr. or Ms.
		case n == "title":
			out[i] = "jobtitle"
		case n == "birthday" && slices.Contains(out, "birthyear"):
			out[i] = "birthday3" // Thunderbird has the date in three columns
		}
	}
	return out
}

func readTable(raw []byte) (*File, error) {
	first, _, _ := bytes.Cut(raw, []byte("\n"))
	r := csv.NewReader(bytes.NewReader(raw))
	r.Comma = delimiter(first)
	r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = -1, true, true
	header, err := r.Read()
	if err != nil || len(header) > maxColumns {
		return nil, ErrNotContacts
	}
	header = slices.Clone(header)
	set := make([]setter, len(header))
	person := false
	for i, n := range columnNames(header) {
		if set[i] = known[n]; set[i] == nil {
			set[i] = numberedColumn(n)
		}
		person = person || set[i] != nil && (strings.Contains(n, "name") || strings.Contains(n, "mail") || strings.Contains(n, "phone"))
	}
	if !person {
		if len(header) < 2 {
			return nil, ErrNotContacts
		}
		return nil, ErrColumns
	}
	f := &File{Format: "csv"}
	notUsed := make([]bool, len(header))
	var rows []*row
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, ErrNotContacts
		}
		out, some := &row{}, false
		for i, v := range rec {
			if v = strings.TrimSpace(v); v == "" || i >= len(header) {
				continue
			}
			if set[i] == nil {
				notUsed[i] = true
				continue
			}
			some = true
			set[i](out, v)
		}
		if !some {
			continue
		}
		if len(rows) == MaxEntries {
			return nil, ErrTooMany
		}
		rows = append(rows, out)
	}
	for i, not := range notUsed {
		h := []rune(strings.TrimSpace(header[i]))
		if name := string(h[:min(len(h), maxColumnName)]); not && name != "" && len(f.NotUsed) < maxNotUsed && !slices.Contains(f.NotUsed, name) {
			f.NotUsed = append(f.NotUsed, name)
		}
	}
	dayFirst, told := dateOrder(rows)
	for _, r := range rows {
		b, unclear := r.birth(dayFirst, told)
		if unclear {
			f.UnclearBirthdays++
		}
		f.Entries = append(f.Entries, r.entry(b))
	}
	return f, nil
}

// delimiter is what the header has most of. Some countries' programs write
// semicolons, and Thunderbird can write tabs.
func delimiter(header []byte) rune {
	best, most := ',', bytes.Count(header, []byte(","))
	for _, c := range ";\t" {
		if n := bytes.Count(header, []byte(string(c))); n > most {
			best, most = c, n
		}
	}
	return best
}

func (r *row) entry(birthday string) Entry {
	p := vcard.Person{Name: r.name, Emails: r.emails.list(), Phones: r.phones.list(), URLs: r.urls.list(),
		Titles: r.titles, Nicknames: r.nicknames, Notes: r.notes, Birthday: birthday}
	if p.Name == "" {
		p.Name = join(" ", r.prefix, r.first, r.middle, r.last, r.suffix)
	}
	if org := join(", ", r.company, r.unit); org != "" {
		p.Organizations = []string{org}
	}
	for _, k := range r.order {
		a := r.addresses[k]
		parts := a.parts
		if parts[2] = join("\n", a.streets[:]...); parts == ([7]string{}) {
			parts[2] = a.formatted // all there is of it
		}
		if parts != ([7]string{}) {
			p.Addresses = append(p.Addresses, vcard.PostalAddress{Label: a.label, Parts: parts})
		}
	}
	var groups []string
	for _, g := range r.groups {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	return Entry{Person: p, Groups: groups}
}

func join(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(slices.Clone(parts), func(s string) bool { return s == "" }), sep)
}

// BIRTHDAYS. Outlook writes a date the way its computer does: 3/4/1990 is in March
// or in April. One date of the file that can only be read one way settles it for all.
// Without one they are left out and counted, as is a date in any other form: a wrong
// birthday looks just like a right one.

var (
	isoDate   = regexp.MustCompile(`^(\d{4}|-)-(\d{1,2})-(\d{1,2})$`)
	localDate = regexp.MustCompile(`^(\d{1,2})([/.-])(\d{1,2})[/.-](\d{4})$`)
)

func number(s string) int { n, _ := strconv.Atoi(s); return n }

// orderOf is how one date can only be read, if there is one way.
func orderOf(m []string) (dayFirst, told bool) {
	a, b := number(m[1]), number(m[3])
	return a > 12 || m[2] == ".", a > 12 || b > 12 || m[2] == "." || a == b
}

func dateOrder(rows []*row) (dayFirst, told bool) {
	day, month := false, false
	for _, r := range rows {
		m := localDate.FindStringSubmatch(r.birthday)
		if m == nil || m[1] == m[3] {
			continue
		}
		if d, told := orderOf(m); told {
			day, month = day || d, month || !d
		}
	}
	return day, day != month
}

// birth is the birthday, or "". unclear says that there is one that can't be told.
func (r *row) birth(dayFirst, told bool) (date string, unclear bool) {
	if r.birthDay != "" || r.birthMonth != "" {
		date = date3(number(r.birthYear), number(r.birthMonth), number(r.birthDay))
		return date, date == ""
	}
	if r.birthday == "" || r.birthday == "0/0/00" { // Outlook's way to say none
		return "", false
	}
	if m := isoDate.FindStringSubmatch(r.birthday); m != nil {
		date = date3(number(strings.Trim(m[1], "-")), number(m[2]), number(m[3]))
	} else if m := localDate.FindStringSubmatch(r.birthday); m != nil {
		if d, sure := orderOf(m); sure {
			dayFirst, told = d, true
		}
		month, day := number(m[1]), number(m[3])
		if dayFirst {
			month, day = day, month
		}
		if told {
			date = date3(number(m[4]), month, day)
		}
	}
	return date, date == ""
}

// date3 is the date as a contact has it, or "" for none. Year 0 is not known.
func date3(year, month, day int) string {
	check := year
	if year == 0 {
		check = 2000 // a leap year: February 29 is a birthday
	}
	t := time.Date(check, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if month < 1 || month > 12 || t.Day() != day || t.Month() != time.Month(month) || check < 1000 {
		return ""
	}
	if year == 0 {
		return t.Format("--01-02")
	}
	return t.Format(time.DateOnly)
}
