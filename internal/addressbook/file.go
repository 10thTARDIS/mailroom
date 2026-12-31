// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/contactfile"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// CONTACTS FROM A FILE (#641, ADR-086). A file is read once: nothing keeps in step
// with it, so an entry leaves no card behind. What an entry does follows the rules for
// a card (ADR-066 section 2), with two of its own. An entry that would add nothing is
// passed over, so that reading a file again makes nobody twice. And what a contact
// has already always stays.

// FileCase is what happens to an entry.
type FileCase int

const (
	// FileNew becomes a new contact.
	FileNew FileCase = iota
	// FileAdds gives a contact something it doesn't have.
	FileAdds
	// FileSame: the contact has all of it.
	FileSame
	// FileAsk: its addresses belong to several contacts. It is left out until the user
	// says that they are one person.
	FileAsk
	// FileSelf: every address is the user's own.
	FileSelf
	// FileUnreadable can't be read, or says nothing to tell a person by.
	FileUnreadable
	fileCaseCount
)

// fileEntry is an entry, ready to match.
type fileEntry struct {
	ReadCard
	groups []string
}

// filePlan is what is done with an entry.
type filePlan struct {
	Case FileCase
	store.FileContact
	Ask       []ulid.ULID
	Groups    []string // those it isn't in yet
	Photo     bool     // the entry's becomes the contact's
	KeepsName bool
	Shared    int // addresses that stay with someone else of the file
	Own       int
	LeftOut   int
}

// fileMatcher matches entries in the order of the file. It keeps, from batch to batch,
// which names the entries before had for each contact.
type fileMatcher struct {
	names map[ulid.ULID]map[string]bool
}

// fileHas is what a contact has, the entries before included.
type fileHas struct {
	saved, photo, cards, birthday bool
	name                          string
	details                       map[[2]string]bool
	groups                        map[string]bool
}

func detailKey(d store.ContactDetail) [2]string { return [2]string{d.Kind, d.Value} }

func hasOf(c store.Contact) *fileHas {
	h := &fileHas{saved: c.SavedAt != nil, photo: c.Photo != nil, cards: len(c.Cards) > 0, details: map[[2]string]bool{}, groups: map[string]bool{}}
	if c.UserDisplayName != nil {
		h.name = *c.UserDisplayName
	}
	h.take(c.Details)
	return h
}

func (h *fileHas) take(ds []store.ContactDetail) {
	for _, d := range ds {
		h.details[detailKey(d)] = true
		h.birthday = h.birthday || d.Kind == store.DetailBirthday
	}
}

// match decides for each entry. first is the number of the first one in the file, and
// join has the contacts the user said are one person, by the entry's number. It writes
// nothing, and the preview and the import both use it.
func (m *fileMatcher) match(entries []fileEntry, first int, known store.FileMatching, join map[int][]ulid.ULID) []filePlan {
	if m.names == nil {
		m.names = map[ulid.ULID]map[string]bool{}
	}
	holder := map[string]ulid.ULID{}
	for a, id := range known.Holder {
		holder[a] = id
	}
	has := map[ulid.ULID]*fileHas{}
	named := fileNames{}
	for id, c := range known.Contacts {
		has[id] = hasOf(c)
		if has[id].saved {
			named.add(id, has[id])
		}
	}
	for key, g := range known.Groups {
		for _, id := range g.Members {
			if h := has[id]; h != nil {
				h.groups[key] = true
			}
		}
	}
	out := make([]filePlan, len(entries))
	for i, e := range entries {
		p := &out[i]
		p.LeftOut = e.LeftOut
		if e.Unreadable != "" {
			p.Case = FileUnreadable
			continue
		}
		var addresses []string
		var found []ulid.ULID
		for _, a := range e.Addresses {
			id, held := holder[a]
			switch {
			case known.Own[a]:
				p.Own++
				continue
			case held && e.Name != "" && len(m.names[id]) > 0 && !m.names[id][vcard.GroupKey(e.Name)]:
				// Someone else in this file has it: two people share an address, and
				// it stays where it is.
				p.Shared++
				continue
			case held && !slices.Contains(found, id):
				found = append(found, id)
			}
			addresses = append(addresses, a)
		}
		if p.Own > 0 && len(addresses) == 0 && p.Shared == 0 {
			p.Case = FileSelf
			continue
		}
		if len(found) > 1 {
			if yes := join[first+i]; len(yes) != len(found) || slices.ContainsFunc(found, func(id ulid.ULID) bool { return !slices.Contains(yes, id) }) {
				p.Case, p.Ask = FileAsk, found
				continue
			}
			p.Join = found[1:]
			into := has[found[0]]
			for _, from := range p.Join {
				into.merge(has[from])
				for a, id := range holder {
					if id == from {
						holder[a] = found[0]
					}
				}
				delete(has, from)
			}
			named.add(found[0], into)
		}
		if len(found) == 0 && len(addresses) == 0 {
			// Nothing to match by. Only a contact that has all of it is the same.
			if id, ok := named.find(e, has); ok {
				found = append(found, id)
			}
		}
		if len(found) > 0 {
			p.Contact, p.Case = found[0], FileSame
		} else {
			p.Contact, p.Case, p.Make = store.NewULID(), FileNew, true
			has[p.Contact] = hasOf(store.Contact{})
		}
		h := has[p.Contact]
		if e.Name != "" {
			if m.names[p.Contact] == nil {
				m.names[p.Contact] = map[string]bool{}
			}
			m.names[p.Contact][vcard.GroupKey(e.Name)] = true
		}
		for _, a := range addresses {
			if _, held := holder[a]; !held {
				p.Addresses = append(p.Addresses, a)
				holder[a] = p.Contact
			}
		}
		if h.name == "" {
			p.Name, h.name = e.Name, e.Name
		} else {
			p.KeepsName = e.Name != "" && h.name != e.Name
		}
		for _, d := range e.Details {
			switch {
			case h.details[detailKey(d)]:
			case d.Kind == store.DetailBirthday && h.birthday, len(h.details) >= store.MaxContactDetails:
				p.LeftOut++
			default:
				p.Details = append(p.Details, d)
				h.take([]store.ContactDetail{d})
			}
		}
		for _, g := range e.groups {
			key := vcard.GroupKey(g)
			if key != "" && !h.groups[key] && len(known.Groups[key].Places) == 0 {
				p.Groups = append(p.Groups, g)
				h.groups[key] = true
			}
		}
		// A photo chosen in Mailroom goes to the contact's cards, and a file is no
		// reason to change those.
		if p.Photo = len(e.photoData) > 0 && !h.photo && !h.cards; p.Photo {
			h.photo = true
		}
		if !p.Make && (len(p.Join) > 0 || !h.saved || p.Name != "" || len(p.Addresses) > 0 || len(p.Details) > 0 || len(p.Groups) > 0 || p.Photo) {
			p.Case = FileAdds
		}
		if h.saved = true; p.Case != FileSame {
			named.add(p.Contact, h)
		}
	}
	return out
}

// fileNames finds the contacts with a name, and with a name and a detail.
type fileNames map[fileName][]ulid.ULID

type fileName struct {
	name   string
	detail [2]string // zero for the name alone
}

func (n fileNames) add(id ulid.ULID, h *fileHas) {
	put := func(k fileName) {
		if l := n[k]; !slices.Contains(l[max(0, len(l)-1):], id) {
			n[k] = append(l, id)
		}
	}
	put(fileName{name: h.name})
	for d := range h.details {
		put(fileName{h.name, d})
	}
}

// maxSameName bounds the contacts that are looked at for one entry. They all have its
// name and one of its details, so only a file made for it has more.
const maxSameName = 100

// find is the contact that has the entry's name and all of its details.
func (n fileNames) find(e fileEntry, has map[ulid.ULID]*fileHas) (ulid.ULID, bool) {
	fewest := n[fileName{name: e.Name}]
	for _, d := range e.Details {
		if l := n[fileName{e.Name, detailKey(d)}]; len(l) < len(fewest) {
			fewest = l
		}
	}
	for _, id := range fewest[:min(len(fewest), maxSameName)] {
		if h := has[id]; h != nil && !slices.ContainsFunc(e.Details, func(d store.ContactDetail) bool { return !h.details[detailKey(d)] }) {
			return id, true
		}
	}
	return ulid.ULID{}, false
}

func (h *fileHas) merge(o *fileHas) {
	h.saved, h.photo, h.cards, h.birthday = h.saved || o.saved, h.photo || o.photo, h.cards || o.cards, h.birthday || o.birthday
	if h.name == "" {
		h.name = o.name
	}
	for k := range o.details {
		h.details[k] = true
	}
	for k := range o.groups {
		h.groups[k] = true
	}
}

// FileQuestion is an entry that waits for the user to say whether its contacts are one
// person.
type FileQuestion struct {
	Entry     int
	Name      string
	Addresses []string
	Contacts  []ulid.ULID
}

// MaxFileQuestions is how many questions a report has. Cases counts them all.
const MaxFileQuestions = 200

// FileReport is what a file does, or did. It is kept for a while, so it holds no part
// of the file but copies.
type FileReport struct {
	Entries int
	Cases   [fileCaseCount]int
	// Questions are the entries of FileAsk, the first MaxFileQuestions.
	Questions []FileQuestion
	// Joined are contacts that were merged because the user said so.
	Joined int
	// KeepsName are contacts that keep the name the user gave them.
	KeepsName int
	Photos    int
	// Groups are those that entries join, and GroupsInBook those of an address book,
	// which are left as they are.
	Groups, GroupsInBook []string
	// OwnAddresses, SharedAddresses, BadAddresses and LeftOut are what is not taken over.
	OwnAddresses, SharedAddresses, BadAddresses, LeftOut int
	// NotUsed and UnclearBirthdays are contactfile.File's.
	NotUsed          []string
	UnclearBirthdays int

	groups map[string]bool // those in Groups and GroupsInBook, by vcard.GroupKey
}

// Count is the number of entries in a case.
func (r FileReport) Count(c FileCase) int { return r.Cases[c] }

func (r *FileReport) count(entries []fileEntry, plans []filePlan, first int, groups map[string]store.ContactGroup) {
	if r.groups == nil {
		r.groups = map[string]bool{}
	}
	add := func(list *[]string, name string) {
		if !r.groups[vcard.GroupKey(name)] {
			name = strings.Clone(name) // before its key, which can be a part of it
			r.groups[vcard.GroupKey(name)] = true
			*list = append(*list, name)
		}
	}
	for i, p := range plans {
		e := entries[i]
		r.Entries++
		r.Cases[p.Case]++
		r.OwnAddresses += p.Own
		r.SharedAddresses += p.Shared
		r.BadAddresses += e.BadAddresses
		r.LeftOut += p.LeftOut
		r.Joined += len(p.Join)
		if p.KeepsName {
			r.KeepsName++
		}
		if p.Photo {
			r.Photos++
		}
		if p.Case == FileAsk && len(r.Questions) < MaxFileQuestions {
			q := FileQuestion{Entry: first + i, Name: strings.Clone(e.Name), Contacts: p.Ask}
			for _, a := range e.Addresses {
				q.Addresses = append(q.Addresses, strings.Clone(a))
			}
			r.Questions = append(r.Questions, q)
		}
		for _, g := range p.Groups {
			add(&r.Groups, g)
		}
		if p.Case <= FileSame {
			for _, g := range e.groups {
				if len(groups[vcard.GroupKey(g)].Places) > 0 {
					add(&r.GroupsInBook, g)
				}
			}
		}
	}
}

// fileEntries makes the entries of a file ready to match. Of all of them together it
// takes as many groups as a user can have.
func fileEntries(f *contactfile.File) []fileEntry {
	out := make([]fileEntry, len(f.Entries))
	groups := map[string]bool{}
	for i, in := range f.Entries {
		e := &out[i]
		if e.Unreadable = in.Unreadable; e.Unreadable != "" {
			continue
		}
		e.Person = in.Person
		e.usePerson()
		for _, g := range in.Groups {
			g, ok := store.CleanGroupName(g)
			key := vcard.GroupKey(g)
			if !ok || len(e.groups) >= store.MaxCardGroups || !groups[key] && len(groups) >= store.MaxContactGroups {
				e.LeftOut++
				continue
			}
			groups[key] = true
			e.groups = append(e.groups, g)
		}
		if in.Card != nil {
			// The address of a picture is never opened.
			e.photoData, _ = in.Card.Photo()
		}
		if e.Name == "" && len(e.Addresses) == 0 && len(e.Details) == 0 {
			e.Unreadable = "nothing in it to tell a person by"
		}
	}
	return out
}

func knownOfFile(ctx context.Context, tx *store.UserTx, entries []fileEntry) (store.FileMatching, error) {
	var addresses, names, values []string
	for _, e := range entries {
		addresses = append(addresses, e.Addresses...)
		if e.Name != "" {
			names = append(names, e.Name)
			continue
		}
		for _, d := range e.Details {
			values = append(values, d.Value)
		}
	}
	return tx.MatchFile(ctx, addresses, names, values)
}

// PreviewFile says what importing a file would do. Nothing is written.
func (c *Connector) PreviewFile(ctx context.Context, st *store.Store, userID ulid.ULID, raw []byte) (FileReport, error) {
	f, err := contactfile.Read(raw)
	if err != nil {
		return FileReport{}, err
	}
	r := FileReport{NotUsed: f.NotUsed, UnclearBirthdays: f.UnclearBirthdays}
	entries := fileEntries(f)
	var known store.FileMatching
	if err := st.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
		known, err = knownOfFile(ctx, tx, entries)
		return err
	}); err != nil {
		return r, err
	}
	r.count(entries, (&fileMatcher{}).match(entries, 0, known, nil), 0, known.Groups)
	return r, nil
}

// ImportFile adds the people of a file to the contacts. join has, by the number of an
// entry of FileAsk, all its contacts, which are then merged. What was written before an
// error stays, and importing the file again goes on from there.
func (c *Connector) ImportFile(ctx context.Context, st *store.Store, userID ulid.ULID, raw []byte, join map[int][]ulid.ULID) (FileReport, error) {
	f, err := contactfile.Read(raw)
	if err != nil {
		return FileReport{}, err
	}
	r := FileReport{NotUsed: f.NotUsed, UnclearBirthdays: f.UnclearBirthdays}
	entries := fileEntries(f)
	m := &fileMatcher{}
	for first := 0; first < len(entries); first += importBatch {
		batch := entries[first:min(first+importBatch, len(entries))]
		var plans []filePlan
		var known store.FileMatching
		for range importTries {
			// What a try that failed learned of names is forgotten.
			try := m.clone()
			err = st.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
				if known, err = knownOfFile(ctx, tx, batch); err != nil {
					return err
				}
				plans = try.match(batch, first, known, join)
				return writeFile(ctx, tx, plans, known)
			})
			if err == nil {
				m = try
			}
			if !errors.Is(err, store.ErrCardMatchStale) {
				break
			}
		}
		if err != nil {
			return r, err
		}
		for i := range plans {
			if plans[i].Photo {
				if plans[i].Photo, err = c.filePhoto(ctx, st, userID, plans[i].Contact, batch[i].photoData); err != nil {
					return r, err
				}
				if !plans[i].Photo {
					plans[i].LeftOut++
				}
			}
			batch[i].photoData = nil
		}
		r.count(batch, plans, first, known.Groups)
	}
	return r, nil
}

func (m *fileMatcher) clone() *fileMatcher {
	out := &fileMatcher{names: make(map[ulid.ULID]map[string]bool, len(m.names))}
	for id, names := range m.names {
		out.names[id] = map[string]bool{}
		for n := range names {
			out.names[id][n] = true
		}
	}
	return out
}

func writeFile(ctx context.Context, tx *store.UserTx, plans []filePlan, known store.FileMatching) error {
	members := map[string][]ulid.ULID{}
	var names []string
	for i := range plans {
		p := &plans[i]
		if p.Case != FileNew && p.Case != FileAdds {
			continue
		}
		if err := tx.AddFileContact(ctx, p.FileContact); errors.Is(err, store.ErrContactNotesTooLong) {
			// The notes of the merged contacts are too long together. They stay apart.
			p.Case, p.Ask = FileAsk, append([]ulid.ULID{p.Contact}, p.Join...)
			p.Join, p.Groups, p.Photo = nil, nil, false
			continue
		} else if err != nil {
			return err
		}
		for _, g := range p.Groups {
			key := vcard.GroupKey(g)
			if members[key] == nil {
				names = append(names, g)
			}
			members[key] = append(members[key], p.Contact)
		}
	}
	for _, name := range names {
		who := members[vcard.GroupKey(name)]
		g, there := known.Groups[vcard.GroupKey(name)]
		var err error
		if there {
			err = tx.UpdateContactGroup(ctx, g.ID, store.ContactGroupPatch{Add: who})
		} else {
			_, err = tx.CreateContactGroup(ctx, name, who)
		}
		if errors.Is(err, store.ErrContactGroupFull) {
			for i := range plans {
				plans[i].Groups = slices.DeleteFunc(plans[i].Groups, func(g string) bool {
					if vcard.GroupKey(g) != vcard.GroupKey(name) {
						return false
					}
					plans[i].LeftOut++
					return true
				})
			}
			err = nil
		}
		if errors.Is(err, store.ErrNoContactGroup) || errors.Is(err, store.ErrContactGroupNameTaken) || errors.Is(err, store.ErrContactNotFound) {
			err = store.ErrCardMatchStale
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// filePhoto makes an entry's picture the contact's, unless it has one by now. used is
// false when it is no picture that can be read.
func (c *Connector) filePhoto(ctx context.Context, st *store.Store, userID, contact ulid.ULID, data []byte) (used bool, err error) {
	p, digest, err := c.PreparePhoto(ctx, userID, data)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if isBadPhoto(err) {
			return false, nil
		}
		return false, err
	}
	err = st.UserTx(ctx, userID, func(tx *store.UserTx) error {
		cs, err := tx.GetContacts(ctx, []ulid.ULID{contact})
		if err != nil || len(cs) == 0 || cs[0].Photo != nil || len(cs[0].Cards) > 0 {
			return err
		}
		used = true
		return tx.SetContactPhoto(ctx, contact, p, digest)
	})
	return used, err
}
