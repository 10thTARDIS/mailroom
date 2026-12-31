// SPDX-License-Identifier: AGPL-3.0-only

// Package contactfile reads a file of contacts that another program exported
// (#641, ADR-086): vCards, or CSV as Google, Outlook and Thunderbird write it. It
// only reads. What is done with the people in it is internal/addressbook's.
package contactfile

import (
	"bytes"
	"errors"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"unicode/utf8"

	"mailroom/internal/vcard"
)

const (
	// MaxBytes is the largest file that is read. Photos are most of a large one.
	MaxBytes = 50 << 20
	// MaxEntries is as many as an address book may have (ADR-066 section 6).
	MaxEntries = 10_000
	// maxGroups is how many groups an entry gets from group cards. It is one more than
	// a contact's card can have, so that the reader sees that there were too many.
	maxGroups = 101
	// maxGroupName is in bytes, and far over what a group can be called. Every member
	// has the name, so a long one would count many times.
	maxGroupName = 4000
	// maxNotUsed and maxColumnName bound what is said about columns.
	maxNotUsed    = 50
	maxColumnName = 100
)

var (
	ErrTooLarge = errors.New("contactfile: the file is too large")
	ErrTooMany  = errors.New("contactfile: too many contacts in one file")
	// ErrNotContacts: neither cards nor a table with contacts.
	ErrNotContacts = errors.New("contactfile: no contacts in the file")
	// ErrColumns: a table, with no column that names a person.
	ErrColumns = errors.New("contactfile: no column of the table is known")
)

// Entry is one entry of the file.
type Entry struct {
	Person vcard.Person
	// Groups are the groups it says it is in.
	Groups []string
	// Card is set for a vCard that could be read.
	Card *vcard.Card
	// Unreadable says why an entry could not be read; "" when it could.
	Unreadable string
}

// File is what a file holds.
type File struct {
	// Format is "vcard" or "csv".
	Format  string
	Entries []Entry
	// NotUsed are the columns of a table that hold something Mailroom has no place
	// for, or that it does not know. They are named as the file has them, the first 50,
	// and a long name is cut.
	NotUsed []string
	// UnclearBirthdays counts those that were left out: they could be two dates, such
	// as 3/4/1990 in a file where nothing tells which, or are no date that is known.
	UnclearBirthdays int
}

// Read reads a file. Its contents decide what it is, never its name.
func Read(raw []byte) (*File, error) {
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	switch {
	case bytes.HasPrefix(raw, []byte{0xff, 0xfe}), bytes.HasPrefix(raw, []byte{0xfe, 0xff}):
		dec, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(raw)
		if err != nil {
			return nil, ErrNotContacts
		}
		raw = dec
	default:
		raw = bytes.TrimPrefix(raw, []byte("\ufeff"))
	}
	if head := bytes.TrimSpace(raw[:min(len(raw), 4096)]); len(head) >= 11 && bytes.EqualFold(head[:11], []byte("BEGIN:VCARD")) {
		return readCards(raw)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, ErrNotContacts // a spreadsheet, a picture
	}
	if !utf8.Valid(raw) {
		// Windows programs write their own character set. Each byte means something
		// in it, so this can't fail.
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(raw); err == nil {
			raw = dec
		}
	}
	return readTable(raw)
}

func readCards(raw []byte) (*File, error) {
	f := &File{Format: "vcard"}
	_, err := vcard.Split(raw, func(b []byte) error {
		if len(f.Entries) == MaxEntries {
			return ErrTooMany
		}
		c, err := vcard.Parse(b)
		if err != nil {
			f.Entries = append(f.Entries, Entry{Unreadable: err.Error()})
			return nil
		}
		f.Entries = append(f.Entries, Entry{Person: c.Person(), Groups: c.Categories(), Card: c})
		return nil
	})
	if err != nil {
		return nil, err
	}
	f.membersToGroups()
	return f, nil
}

// membersToGroups gives the members of group cards the group's name, and takes the
// group cards out: they are no people. Of two cards with one UID the first is meant.
func (f *File) membersToGroups() {
	at := map[string]int{}
	people := make([]Entry, 0, len(f.Entries))
	for _, e := range f.Entries {
		if e.Person.IsGroup {
			continue
		}
		if key := vcard.MemberKey(e.Person.UID); key != "" {
			if _, there := at[key]; !there {
				at[key] = len(people)
			}
		}
		people = append(people, e)
	}
	for _, g := range f.Entries {
		if g.Card == nil || !g.Person.IsGroup {
			continue
		}
		name := g.Person.Name[:min(len(g.Person.Name), maxGroupName)]
		for _, uid := range g.Card.Members() {
			if i, ok := at[uid]; ok && len(people[i].Groups) < maxGroups {
				people[i].Groups = append(people[i].Groups, name)
			}
		}
	}
	f.Entries = people
}
