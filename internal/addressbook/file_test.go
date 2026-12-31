// SPDX-License-Identifier: AGPL-3.0-only

package addressbook

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/contactfile"
	"mailroom/internal/store"
	"mailroom/internal/vcard"
)

// person writes one card: "Name|address,address|phone,phone|group,group".
func person(spec string) string {
	f := append(strings.Split(spec, "|"), "", "", "")
	out := "BEGIN:VCARD\r\nVERSION:3.0\r\nFN:" + f[0] + "\r\n"
	for i, p := range []string{"EMAIL", "TEL"} {
		for _, v := range strings.Split(f[i+1], ",") {
			if v != "" {
				out += p + ":" + v + "\r\n"
			}
		}
	}
	if f[3] != "" {
		out += "CATEGORIES:" + f[3] + "\r\n"
	}
	return out + "END:VCARD\r\n"
}

func entriesOf(t *testing.T, specs ...string) []fileEntry {
	t.Helper()
	var b strings.Builder
	for _, s := range specs {
		b.WriteString(person(s))
	}
	f, err := contactfile.Read([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return fileEntries(f)
}

// world is what is stored. apply does to it what the store does.
type world struct {
	contacts map[ulid.ULID]*store.Contact
	groups   map[string]*store.ContactGroup
	own      map[string]bool
}

func newWorld() *world {
	return &world{contacts: map[ulid.ULID]*store.Contact{}, groups: map[string]*store.ContactGroup{}, own: map[string]bool{"me@example.com": true}}
}

// has puts a contact there; "" for a name the user did not choose.
func (w *world) has(name string, saved bool, addresses ...string) ulid.ULID {
	c := &store.Contact{ID: store.NewULID()}
	if name != "" {
		c.UserDisplayName = &name
	}
	if now := time.Now(); saved {
		c.SavedAt = &now
	}
	for _, a := range addresses {
		c.Addresses = append(c.Addresses, store.ContactAddress{Address: a})
	}
	w.contacts[c.ID] = c
	return c.ID
}

func (w *world) known() store.FileMatching {
	k := store.FileMatching{Holder: map[string]ulid.ULID{}, Own: w.own, Contacts: map[ulid.ULID]store.Contact{}, Groups: map[string]store.ContactGroup{}}
	for id, c := range w.contacts {
		k.Contacts[id] = *c
		for _, a := range c.Addresses {
			k.Holder[a.Address] = id
		}
	}
	for key, g := range w.groups {
		k.Groups[key] = *g
	}
	return k
}

func (w *world) apply(plans []filePlan) {
	for _, p := range plans {
		if p.Case != FileNew && p.Case != FileAdds {
			continue
		}
		if p.Make {
			w.contacts[p.Contact] = &store.Contact{ID: p.Contact}
		}
		c := w.contacts[p.Contact]
		now := time.Now()
		c.SavedAt = &now
		for _, from := range p.Join {
			c.Addresses = append(c.Addresses, w.contacts[from].Addresses...)
			c.Details = append(c.Details, w.contacts[from].Details...)
			delete(w.contacts, from)
		}
		if p.Name != "" {
			c.UserDisplayName = &p.Name
		}
		for _, a := range p.Addresses {
			c.Addresses = append(c.Addresses, store.ContactAddress{Address: a})
		}
		c.Details = append(c.Details, p.Details...)
		for _, g := range p.Groups {
			key := vcard.GroupKey(g)
			if w.groups[key] == nil {
				w.groups[key] = &store.ContactGroup{Name: g}
			}
			w.groups[key].Members = append(w.groups[key].Members, p.Contact)
		}
	}
}

func cases(plans []filePlan) (out []FileCase) {
	for _, p := range plans {
		out = append(out, p.Case)
	}
	return out
}

func TestMatchFile(t *testing.T) {
	const same, adds, isNew, ask, self, bad = FileSame, FileAdds, FileNew, FileAsk, FileSelf, FileUnreadable
	for name, tc := range map[string]struct {
		setup func(w *world)
		file  []string
		want  []FileCase
		// people is how many contacts there are after it.
		people int
		// again is what a second import does, if not the same for all that were taken.
		again []FileCase
	}{
		"new people":                   {nil, []string{"Ann|ann@example.com|1", "Bob|bob@example.com"}, []FileCase{isNew, isNew}, 2, nil},
		"no address":                   {nil, []string{"Ann||1", "Bob"}, []FileCase{isNew, isNew}, 2, nil},
		"no name":                      {nil, []string{"|ann@example.com", "||1"}, []FileCase{isNew, isNew}, 2, nil},
		"nothing at all":               {nil, []string{""}, []FileCase{bad}, 0, nil},
		"the same entry twice":         {nil, []string{"Ann|ann@example.com|1", "Ann|ann@example.com|1", "Bob||2", "Bob||2"}, []FileCase{isNew, same, isNew, same}, 2, nil},
		"one person in two entries":    {nil, []string{"Ann|ann@example.com|1", "ANN|ann@example.com,a@example.com|2"}, []FileCase{isNew, adds}, 1, nil},
		"a shared address":             {nil, []string{"Ann|home@example.com|1", "Bob|home@example.com|1"}, []FileCase{isNew, isNew}, 2, nil},
		"a shared address and his own": {nil, []string{"Ann|home@example.com", "Bob|home@example.com,bob@example.com"}, []FileCase{isNew, isNew}, 2, nil},
		"only a shared name":           {func(w *world) { w.has("Ann", true, "ann@example.com") }, []string{"Ann|other@example.com"}, []FileCase{isNew}, 2, nil},
		"same name, another phone":     {func(w *world) { w.has("Ann", true, "ann@example.com") }, []string{"Ann||1"}, []FileCase{isNew}, 2, nil},
		"only a name that is there":    {func(w *world) { w.has("Ann", true, "ann@example.com") }, []string{"Ann"}, []FileCase{same}, 1, nil},
		"only a name, not saved":       {func(w *world) { w.has("Ann", false, "ann@example.com") }, []string{"Ann"}, []FileCase{isNew}, 2, nil},
		"known from mail":              {func(w *world) { w.has("", false, "ann@example.com") }, []string{"Ann|ann@example.com"}, []FileCase{adds}, 1, nil},
		"known and saved":              {func(w *world) { w.has("Annie", true, "ann@example.com") }, []string{"Ann|ann@example.com"}, []FileCase{same}, 1, nil},
		"the user's own card":          {nil, []string{"Me|me@example.com|1"}, []FileCase{self}, 0, nil},
		"the user's own and another":   {nil, []string{"Ann|me@example.com,ann@example.com"}, []FileCase{isNew}, 1, nil},
		"several contacts": {func(w *world) { w.has("", false, "ann@example.com"); w.has("", false, "a@example.com") },
			[]string{"Ann|ann@example.com,a@example.com|1"}, []FileCase{ask}, 2, []FileCase{ask}},
		"two contacts, one of them shared": {func(w *world) { w.has("", false, "home@example.com"); w.has("", false, "bob@example.com") },
			[]string{"Ann|home@example.com", "Bob|home@example.com,bob@example.com"}, []FileCase{adds, adds}, 2, nil},
		"groups": {nil, []string{"Ann|ann@example.com||Family,Team", "Bob|bob@example.com||family"}, []FileCase{isNew, isNew}, 2, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			if tc.setup != nil {
				tc.setup(w)
			}
			plans := (&fileMatcher{}).match(entriesOf(t, tc.file...), 0, w.known(), nil)
			if got := cases(plans); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			w.apply(plans)
			if len(w.contacts) != tc.people {
				t.Errorf("%d contacts, want %d", len(w.contacts), tc.people)
			}
			again := tc.again
			if again == nil {
				for _, c := range tc.want {
					if c < same {
						c = same
					}
					again = append(again, c)
				}
			}
			if got := cases((&fileMatcher{}).match(entriesOf(t, tc.file...), 0, w.known(), nil)); !slices.Equal(got, again) {
				t.Errorf("a second import: got %v, want %v", got, again)
			}
		})
	}
}

// Whatever the size of the batches, the same comes of a file.
func TestMatchFileInBatches(t *testing.T) {
	file := entriesOf(t, "Ann|home@example.com|1", "Bob|home@example.com|2", "Bob|bob@example.com|3", "Ann|home@example.com|4", "Cy||5", "Cy||5")
	want := []FileCase{FileNew, FileNew, FileNew, FileAdds, FileNew, FileSame}
	for size := 1; size <= len(file); size++ {
		w, m, got := newWorld(), &fileMatcher{}, []FileCase(nil)
		for i := 0; i < len(file); i += size {
			plans := m.match(file[i:min(i+size, len(file))], i, w.known(), nil)
			w.apply(plans)
			got = append(got, cases(plans)...)
		}
		if !slices.Equal(got, want) || len(w.contacts) != 4 {
			t.Errorf("batches of %d: %v and %d contacts", size, got, len(w.contacts))
		}
	}
}

func TestMatchFileKeepsWhatIsThere(t *testing.T) {
	w := newWorld()
	id := w.has("Annie", true, "ann@example.com")
	w.contacts[id].Details = []store.ContactDetail{{Kind: store.DetailPhone, Value: "1"}, {Kind: store.DetailBirthday, Value: "1990-01-01"}}
	w.groups["book"] = &store.ContactGroup{Name: "Book", Places: []store.GroupPlace{{}}}
	f, err := contactfile.Read([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ann\r\nEMAIL:ann@example.com\r\nTEL;TYPE=home:1\r\nTEL:2\r\nBDAY:1991-01-01\r\nCATEGORIES:Book,New\r\nPHOTO;ENCODING=b:QUJD\r\nEND:VCARD\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	e := fileEntries(f)
	p := (&fileMatcher{}).match(e, 0, w.known(), nil)[0]
	if p.Case != FileAdds || p.Contact != id || p.Name != "" || !p.KeepsName || len(p.Details) != 1 || p.Details[0].Value != "2" ||
		p.LeftOut != 1 || !reflect.DeepEqual(p.Groups, []string{"New"}) || !p.Photo {
		t.Errorf("%+v", p)
	}
	var r FileReport
	r.count(e, []filePlan{p}, 0, w.known().Groups)
	if !reflect.DeepEqual(r.GroupsInBook, []string{"Book"}) || !reflect.DeepEqual(r.Groups, []string{"New"}) {
		t.Errorf("groups: %+v", r)
	}
	// Setting a photo sends it to the contact's cards.
	w.contacts[id].Cards = []store.ContactCard{{}}
	if p := (&fileMatcher{}).match(e, 0, w.known(), nil)[0]; p.Photo {
		t.Error("a contact with a card would get the file's photo")
	}
}

func TestMatchFileJoin(t *testing.T) {
	w := newWorld()
	a, b, c := w.has("", false, "a@example.com"), w.has("Ann", true, "b@example.com"), w.has("", false, "c@example.com")
	file := entriesOf(t, "Annie|a@example.com,b@example.com|1", "Bob|b@example.com,bob@example.com", "Ann")
	for name, join := range map[string][]ulid.ULID{"nobody": nil, "one of them": {a}, "someone else": {a, c}, "one too many": {a, b, c}} {
		if p := (&fileMatcher{}).match(file, 7, w.known(), map[int][]ulid.ULID{7: join})[0]; p.Case != FileAsk || !slices.Equal(p.Ask, []ulid.ULID{a, b}) {
			t.Errorf("%s: %+v", name, p)
		}
	}
	plans := (&fileMatcher{}).match(file, 7, w.known(), map[int][]ulid.ULID{7: {b, a}})
	p := plans[0]
	if p.Case != FileAdds || p.Contact != a || !slices.Equal(p.Join, []ulid.ULID{b}) || p.Name != "" || !p.KeepsName {
		t.Errorf("%+v", p)
	}
	// b's address is a's by now, and Bob is not Annie.
	if p := plans[2]; p.Case != FileSame || p.Contact != a {
		t.Errorf("the name went with the contact: %+v", p)
	}
	if p := plans[1]; p.Case != FileNew || p.Shared != 1 || !slices.Equal(p.Addresses, []string{"bob@example.com"}) {
		t.Errorf("%+v", p)
	}
}

func TestMatchFileDetailLimit(t *testing.T) {
	w := newWorld()
	id := w.has("Ann", true, "ann@example.com")
	for i := range store.MaxContactDetails - 1 {
		w.contacts[id].Details = append(w.contacts[id].Details, store.ContactDetail{Kind: store.DetailPhone, Value: fmt.Sprint("x", i)})
	}
	if p := (&fileMatcher{}).match(entriesOf(t, "Ann|ann@example.com|1,2,3"), 0, w.known(), nil)[0]; len(p.Details) != 1 || p.LeftOut != 2 {
		t.Errorf("%+v", p)
	}
}

// A file made to be slow has the same person thousands of times, a little different.
func TestMatchFileManyWithOneName(t *testing.T) {
	const n = 10_000
	specs := make([]string, 0, n)
	for i := range n {
		specs = append(specs, fmt.Sprintf("Ann||1,2,3,x%d", i))
	}
	file := entriesOf(t, specs...)
	w := newWorld()
	start := time.Now()
	w.apply((&fileMatcher{}).match(file, 0, w.known(), nil))
	if len(w.contacts) != n {
		t.Errorf("%d contacts", len(w.contacts))
	}
	// Each is still found again, by the one detail that is its own.
	for i, p := range (&fileMatcher{}).match(file, 0, w.known(), nil) {
		if p.Case != FileSame {
			t.Fatalf("entry %d: %+v", i, p)
		}
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("it took %v", d)
	}
}

func TestFileReportIsBounded(t *testing.T) {
	f := &contactfile.File{}
	for i := range store.MaxContactGroups + 10 {
		f.Entries = append(f.Entries, contactfile.Entry{Person: vcard.Person{Name: "Ann"}, Groups: []string{fmt.Sprint("g", i), "G0"}})
	}
	e := fileEntries(f)
	var r FileReport
	r.count(e, (&fileMatcher{}).match(e, 0, newWorld().known(), nil), 0, nil)
	if len(r.Groups) != store.MaxContactGroups || r.LeftOut != 10 {
		t.Errorf("%d groups, %d left out", len(r.Groups), r.LeftOut)
	}

	plans := make([]filePlan, MaxFileQuestions+10)
	for i := range plans {
		plans[i].Case = FileAsk
	}
	r = FileReport{}
	r.count(make([]fileEntry, len(plans)), plans, 0, nil)
	if len(r.Questions) != MaxFileQuestions || r.Count(FileAsk) != len(plans) {
		t.Errorf("%d questions of %d", len(r.Questions), r.Count(FileAsk))
	}
}

// A report is kept after the file is let go, so none of its text may be the file's.
func TestFileReportHoldsNoPartOfTheFile(t *testing.T) {
	file := strings.Repeat("x", 100) + "team" + "ann" + "ann@example.com"
	in := func(s string) bool {
		at, from := uintptr(unsafe.Pointer(unsafe.StringData(s))), uintptr(unsafe.Pointer(unsafe.StringData(file)))
		return at >= from && at < from+uintptr(len(file))
	}
	e := []fileEntry{{ReadCard: ReadCard{Name: file[104:107], Addresses: []string{file[107:]}}, groups: []string{file[100:104]}}}
	if !in(e[0].Name) || !in(e[0].groups[0]) {
		t.Fatal("control: the entry is no part of the file")
	}
	var r FileReport
	r.count(e, []filePlan{{Case: FileAsk, Groups: e[0].groups}}, 0, nil)
	held := []string{r.Groups[0], r.Questions[0].Name, r.Questions[0].Addresses[0]}
	for key := range r.groups {
		held = append(held, key)
	}
	for _, s := range held {
		if in(s) {
			t.Errorf("%q is a part of the file", s)
		}
	}
}
