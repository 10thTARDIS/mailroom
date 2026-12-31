// SPDX-License-Identifier: AGPL-3.0-only

package contactfile

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

	"mailroom/internal/vcard"
)

// The header rows are those the programs have, not ones made up here.
const (
	// Thunderbird: exportAttributes in AddrBookUtils.sys.mjs, with its English names.
	thunderbird = "First Name,Last Name,Display Name,Nickname,Primary Email,Secondary Email,Screen Name,Work Phone,Home Phone,Fax Number,Pager Number,Mobile Number,Home Address,Home Address 2,Home City,Home State,Home ZipCode,Home Country,Work Address,Work Address 2,Work City,Work State,Work ZipCode,Work Country,Job Title,Department,Organization,Web Page 1,Web Page 2,Birth Year,Birth Month,Birth Day,Custom 1,Custom 2,Custom 3,Custom 4,Notes"
	// Outlook: Microsoft's sample file for importing contacts.
	outlook = "Title,First Name,Middle Name,Last Name,Suffix,Company,Department,Job Title,Business Street,Business Street 2,Business Street 3,Business City,Business State,Business Postal Code,Business Country/Region,Home Street,Home Street 2,Home Street 3,Home City,Home State,Home Postal Code,Home Country/Region,Other Street,Other Street 2,Other Street 3,Other City,Other State,Other Postal Code,Other Country/Region,Assistant's Phone,Business Fax,Business Phone,Business Phone 2,Callback,Car Phone,Company Main Phone,Home Fax,Home Phone,Home Phone 2,ISDN,Mobile Phone,Other Fax,Other Phone,Pager,Primary Phone,Radio Phone,TTY/TDD Phone,Telex,Account,Anniversary,Assistant's Name,Billing Information,Birthday,Business Address PO Box,Categories,Children,Directory Server,E-mail Address,E-mail Type,E-mail Display Name,E-mail 2 Address,E-mail 2 Type,E-mail 2 Display Name,E-mail 3 Address,E-mail 3 Type,E-mail 3 Display Name,Gender,Government ID Number,Hobby,Home Address PO Box,Initials,Internet Free Busy,Keywords,Language,Location,Manager's Name,Mileage,Notes,Office Location,Organizational ID Number,Other Address PO Box,Priority,Private,Profession,Referred By,Sensitivity,Spouse,User 1,User 2,User 3,User 4,Web Page"
	// Google's older format, from a template Google Sheets users copy.
	googleOld = "Name,Given Name,Additional Name,Family Name,Yomi Name,Given Name Yomi,Additional Name Yomi,Family Name Yomi,Name Prefix,Name Suffix,Initials,Nickname,Short Name,Maiden Name,Birthday,Gender,Location,Billing Information,Directory Server,Mileage,Occupation,Hobby,Sensitivity,Priority,Subject,Notes,Group Membership,E-mail 1 - Type,E-mail 1 - Value,E-mail 2 - Type,E-mail 2 - Value,Phone 1 - Type,Phone 1 - Value,Phone 2 - Type,Phone 2 - Value,Address 1 - Type,Address 1 - Formatted,Address 1 - Street,Address 1 - City,Address 1 - PO Box,Address 1 - Region,Address 1 - Postal Code,Address 1 - Country,Address 1 - Extended Address,Organization 1 - Type,Organization 1 - Name,Organization 1 - Yomi Name,Organization 1 - Title,Organization 1 - Department,Website 1 - Type,Website 1 - Value"
	// Google's current names, as its help page for importing gives them. Whether an
	// export has "Email 1" or "E-mail 1" makes no difference here.
	googleNew = "First Name,Middle Name,Last Name,Phonetic First Name,Name Prefix,Name Suffix,Nickname,Organization Name,Organization Title,Organization Department,Birthday,Notes,Labels,Email 1 - Label,Email 1 - Value,Phone 1 - Label,Phone 1 - Value,Address 1 - Label,Address 1 - Street,Address 1 - City,Address 1 - Postal Code,Address 1 - Country,Website 1 - Label,Website 1 - Value"
)

// table writes a file with these columns, and a row for each map.
func table(t *testing.T, header string, comma rune, rows ...map[string]string) []byte {
	t.Helper()
	cols := strings.Split(header, ",")
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Comma = comma
	_ = w.Write(cols)
	for _, r := range rows {
		rec, used := make([]string, len(cols)), 0
		for i, c := range cols {
			if v, ok := r[c]; ok {
				rec[i] = v
				used++
			}
		}
		if used != len(r) {
			t.Fatalf("a value for a column that is not there: %v", r)
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return b.Bytes()
}

func read(t *testing.T, raw []byte) *File {
	t.Helper()
	f, err := Read(raw)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func same(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestTables(t *testing.T) {
	for name, tc := range map[string]struct {
		raw     []byte
		want    Entry
		notUsed []string
	}{
		"Thunderbird": {table(t, thunderbird, ',', map[string]string{
			"First Name": "Ann", "Last Name": "Example", "Display Name": "Annie Example", "Nickname": "Ann",
			"Primary Email": "ann@example.com", "Secondary Email": "ann@example.org", "Work Phone": "1", "Home Phone": "2",
			"Fax Number": "3", "Pager Number": "4", "Mobile Number": "5",
			"Home Address": "1 Main St", "Home Address 2": "Flat 2", "Home City": "Town", "Home State": "ST", "Home ZipCode": "123", "Home Country": "Land",
			"Work City": "City", "Job Title": "Baker", "Department": "Bread", "Organization": "Example Ltd",
			"Web Page 1": "https://example.com", "Web Page 2": "https://example.org",
			"Birth Year": "1990", "Birth Month": "3", "Birth Day": "4", "Custom 1": "x", "Notes": "line 1\nline 2, more"}),
			Entry{Person: vcard.Person{Name: "Annie Example",
				Emails: []vcard.Entry{{Value: "ann@example.com"}, {Value: "ann@example.org"}},
				Phones: []vcard.Entry{{Label: "work", Value: "1"}, {Label: "home", Value: "2"}, {Label: "fax", Value: "3"}, {Label: "pager", Value: "4"}, {Label: "mobile", Value: "5"}},
				Addresses: []vcard.PostalAddress{{Label: "home", Parts: [7]string{2: "1 Main St\nFlat 2", 3: "Town", 4: "ST", 5: "123", 6: "Land"}},
					{Label: "work", Parts: [7]string{3: "City"}}},
				URLs:          []vcard.Entry{{Value: "https://example.com"}, {Value: "https://example.org"}},
				Organizations: []string{"Example Ltd, Bread"}, Titles: []string{"Baker"}, Nicknames: []string{"Ann"},
				Notes: []string{"line 1\nline 2, more"}, Birthday: "1990-03-04"}},
			[]string{"Custom 1"}},
		"Outlook": {table(t, outlook, ',', map[string]string{
			"Title": "Dr.", "First Name": "Ann", "Middle Name": "B.", "Last Name": "Example", "Suffix": "Jr.", "Company": "Example Ltd", "Job Title": "Baker",
			"Business Street": "1 Main St", "Business Street 2": "Floor 2", "Business Country/Region": "Land", "Business Address PO Box": "77",
			"Business Fax": "1", "Business Phone": "2", "Business Phone 2": "3", "Mobile Phone": "4", "Primary Phone": "5", "Assistant's Phone": "6",
			"Birthday": "3/14/1990", "Categories": "Family; Team", "E-mail Address": "ann@example.com", "E-mail Type": "SMTP",
			"E-mail 2 Address": "ann@example.org", "Web Page": "https://example.com", "Priority": "Normal"}),
			Entry{Person: vcard.Person{Name: "Dr. Ann B. Example Jr.",
				Emails:    []vcard.Entry{{Value: "ann@example.com"}, {Value: "ann@example.org"}},
				Phones:    []vcard.Entry{{Label: "work fax", Value: "1"}, {Label: "work", Value: "2"}, {Label: "work", Value: "3"}, {Label: "mobile", Value: "4"}, {Label: "main", Value: "5"}},
				Addresses: []vcard.PostalAddress{{Label: "work", Parts: [7]string{0: "77", 2: "1 Main St\nFloor 2", 6: "Land"}}},
				URLs:      []vcard.Entry{{Value: "https://example.com"}}, Organizations: []string{"Example Ltd"}, Titles: []string{"Baker"},
				Birthday: "1990-03-14"}, Groups: []string{"Family", "Team"}},
			[]string{"Assistant's Phone", "E-mail Type", "Priority"}},
		"Google, older": {table(t, googleOld, ',', map[string]string{
			"Name": "Ann Example", "Given Name": "Ann", "Family Name": "Example", "Birthday": " --03-04", "Notes": "n",
			"Group Membership": "* myContacts ::: Family ::: * starred", "E-mail 1 - Type": "* Home", "E-mail 1 - Value": "ann@example.com ::: ann@example.org",
			"E-mail 2 - Type": "Obsolete", "E-mail 2 - Value": "a@example.com", "Phone 1 - Type": "Mobile", "Phone 1 - Value": "1",
			"Phone 2 - Type": "Work Fax", "Phone 2 - Value": "2", "Address 1 - Type": "Home", "Address 1 - Formatted": "1 Main St\nTown", "Address 1 - Street": "1 Main St", "Address 1 - City": "Town",
			"Organization 1 - Name": "Example Ltd", "Organization 1 - Title": "Baker", "Website 1 - Type": "Blog", "Website 1 - Value": "https://example.com", "Occupation": "baking"}),
			Entry{Person: vcard.Person{Name: "Ann Example",
				Emails:    []vcard.Entry{{Label: "home", Value: "ann@example.com"}, {Label: "home", Value: "ann@example.org"}, {Label: "Obsolete", Value: "a@example.com"}},
				Phones:    []vcard.Entry{{Label: "mobile", Value: "1"}, {Label: "work fax", Value: "2"}},
				Addresses: []vcard.PostalAddress{{Label: "home", Parts: [7]string{2: "1 Main St", 3: "Town"}}},
				URLs:      []vcard.Entry{{Label: "Blog", Value: "https://example.com"}}, Organizations: []string{"Example Ltd"}, Titles: []string{"Baker"},
				Notes: []string{"n"}, Birthday: "--03-04"}, Groups: []string{"Family"}},
			[]string{"Occupation"}},
		"Google": {table(t, googleNew, ',', map[string]string{
			"First Name": "Ann", "Last Name": "Example", "Organization Name": "Example Ltd", "Organization Department": "Bread", "Organization Title": "Baker",
			"Birthday": "1990-03-04", "Labels": "Work Friends ::: Family", "Email 1 - Label": "Work", "Email 1 - Value": "ann@example.com", "Phonetic First Name": "an"}),
			Entry{Person: vcard.Person{Name: "Ann Example", Emails: []vcard.Entry{{Label: "work", Value: "ann@example.com"}},
				Organizations: []string{"Example Ltd, Bread"}, Titles: []string{"Baker"}, Birthday: "1990-03-04"}, Groups: []string{"Work Friends", "Family"}},
			[]string{"Phonetic First Name"}},
		"plain, with semicolons": {table(t, "Name,Email,Phone,Title,City", ';', map[string]string{"Name": "Ann", "Email": "ann@example.com", "Phone": "1", "Title": "Baker", "City": "Town"}),
			Entry{Person: vcard.Person{Name: "Ann", Emails: []vcard.Entry{{Value: "ann@example.com"}}, Phones: []vcard.Entry{{Value: "1"}},
				Titles: []string{"Baker"}, Addresses: []vcard.PostalAddress{{Parts: [7]string{3: "Town"}}}}}, nil},
		"only a written-out address": {table(t, googleOld, ',', map[string]string{"Name": "Ann", "Address 1 - Formatted": "1 Main St\nTown"}),
			Entry{Person: vcard.Person{Name: "Ann", Addresses: []vcard.PostalAddress{{Parts: [7]string{2: "1 Main St\nTown"}}}}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := read(t, tc.raw)
			if f.Format != "csv" || len(f.Entries) != 1 {
				t.Fatalf("%+v", f)
			}
			got := f.Entries[0]
			// None and empty are the same here.
			for _, l := range []*[]vcard.Entry{&got.Person.Emails, &got.Person.Phones, &got.Person.URLs} {
				if len(*l) == 0 {
					*l = nil
				}
			}
			same(t, got, tc.want)
			same(t, f.NotUsed, tc.notUsed)
			same(t, f.UnclearBirthdays, 0)
		})
	}
}

func TestBirthdays(t *testing.T) {
	for name, tc := range map[string]struct {
		in, want []string
		unclear  int
	}{
		"nothing tells":       {[]string{"3/4/1990", "5/6/1991"}, []string{"", ""}, 2},
		"month first, by one": {[]string{"3/4/1990", "5/26/1991"}, []string{"1990-03-04", "1991-05-26"}, 0},
		"day first, by one":   {[]string{"3/4/1990", "26/5/1991"}, []string{"1990-04-03", "1991-05-26"}, 0},
		"the same both ways":  {[]string{"4/4/1990", "5/6/1991"}, []string{"1990-04-04", ""}, 1},
		"both in one file":    {[]string{"26/5/1991", "5/26/1991", "3/4/1990"}, []string{"1991-05-26", "1991-05-26", ""}, 1},
		"dots are day first":  {[]string{"3.4.1990"}, []string{"1990-04-03"}, 0},
		"ISO tells nothing":   {[]string{"1990-03-04", "3/4/1990"}, []string{"1990-03-04", ""}, 1},
		"Outlook's none":      {[]string{"0/0/00"}, []string{""}, 0},
		"words":               {[]string{"March 4"}, []string{""}, 1},
		"no such day":         {[]string{"31.2.1990", "1990-02-30"}, []string{"", ""}, 2},
		"leap day, no year":   {[]string{"--02-29"}, []string{"--02-29"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			var rows []map[string]string
			for _, b := range tc.in {
				rows = append(rows, map[string]string{"First Name": "Ann", "Birthday": b})
			}
			f := read(t, table(t, outlook, ',', rows...))
			var got []string
			for _, e := range f.Entries {
				got = append(got, e.Person.Birthday)
			}
			same(t, got, tc.want)
			same(t, f.UnclearBirthdays, tc.unclear)
		})
	}
}

func TestEncodings(t *testing.T) {
	plain := []byte("Name,Email\r\nZoë Müller,zoe@example.com\r\n")
	latin, err := charmap.Windows1252.NewEncoder().Bytes(plain)
	if err != nil {
		t.Fatal(err)
	}
	utf16, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes(plain)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{"UTF-8": plain, "with a mark": append([]byte("\ufeff"), plain...), "Windows": latin, "UTF-16": utf16} {
		if f := read(t, raw); len(f.Entries) != 1 || f.Entries[0].Person.Name != "Zoë Müller" {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestCards(t *testing.T) {
	f := read(t, []byte("BEGIN:VCARD\r\nVERSION:3.0\r\nUID:a\r\nFN:Ann\r\nCATEGORIES:Family\r\nEND:VCARD\r\n"+
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:broken\r\n"+
		"BEGIN:VCARD\r\nVERSION:3.0\r\nUID:g\r\nFN:Team\r\nX-ADDRESSBOOKSERVER-KIND:group\r\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:a\r\nEND:VCARD\r\n"+
		"BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Bob\r\nEND:VCARD\r\n"))
	if f.Format != "vcard" || len(f.Entries) != 3 {
		t.Fatalf("%+v", f)
	}
	same(t, f.Entries[0].Groups, []string{"Family", "Team"})
	if f.Entries[1].Unreadable == "" || f.Entries[1].Card != nil {
		t.Errorf("the broken card: %+v", f.Entries[1])
	}
	// No UID is not the UID "".
	same(t, len(f.Entries[2].Groups), 0)
}

func TestRefusals(t *testing.T) {
	many := []byte("Name\n" + strings.Repeat("Ann\n", MaxEntries+1))
	for name, tc := range map[string]struct {
		raw  []byte
		want error
	}{
		"empty":            {nil, ErrNotContacts},
		"text":             {[]byte("hello there\nhow are you"), ErrNotContacts},
		"a spreadsheet":    {[]byte("PK\x03\x04\x00\x00Name,Email"), ErrNotContacts},
		"another table":    {[]byte("Date,Amount\n2026-01-01,5\n"), ErrColumns},
		"another language": {[]byte("Vorname,Nachname\nAnn,Example\n"), ErrColumns},
		"too many rows":    {many, ErrTooMany},
		"too many cards":   {[]byte(strings.Repeat("BEGIN:VCARD\nEND:VCARD\n", MaxEntries+1)), ErrTooMany},
		"too large":        {make([]byte, MaxBytes+1), ErrTooLarge},
	} {
		if f, err := Read(tc.raw); !errors.Is(err, tc.want) {
			t.Errorf("%s: %+v, %v; want %v", name, f, err, tc.want)
		}
	}
	if f := read(t, many[:len(many)-4]); len(f.Entries) != MaxEntries {
		t.Errorf("%d entries at the limit", len(f.Entries))
	}
}

// One group card can name thousands of people, so what each gets is bounded.
func TestGroupCardsAreBounded(t *testing.T) {
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\nVERSION:3.0\nUID:a\nFN:Ann\nEND:VCARD\nBEGIN:VCARD\nVERSION:3.0\nUID:a\nFN:Another\nEND:VCARD\n")
	for range maxGroups + 50 {
		b.WriteString("BEGIN:VCARD\nVERSION:3.0\nFN:" + strings.Repeat("x", 2*maxGroupName) + "\nX-ADDRESSBOOKSERVER-KIND:group\nX-ADDRESSBOOKSERVER-MEMBER:a\nEND:VCARD\n")
	}
	f := read(t, []byte(b.String()))
	if len(f.Entries) != 2 || len(f.Entries[0].Groups) != maxGroups || len(f.Entries[0].Groups[0]) != maxGroupName {
		t.Errorf("%d entries, %d groups", len(f.Entries), len(f.Entries[0].Groups))
	}
	same(t, len(f.Entries[1].Groups), 0) // a UID means one card
}

func TestColumnsNotUsedAreBounded(t *testing.T) {
	header, row := "Name", "Ann"
	for i := range maxNotUsed + 50 {
		header += "," + strings.Repeat("é", 2*maxColumnName) + strings.Repeat("z", i)
		header += fmt.Sprint(",", i, strings.Repeat("é", 2*maxColumnName))
		row += ",x,x"
	}
	f := read(t, []byte(header+"\n"+row+"\n"))
	if len(f.NotUsed) != maxNotUsed || len([]rune(f.NotUsed[0])) != maxColumnName {
		t.Errorf("%d columns", len(f.NotUsed))
	}
}
