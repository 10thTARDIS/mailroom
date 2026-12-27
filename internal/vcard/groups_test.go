// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func groupCard(t *testing.T, version string, lines ...string) *Card {
	t.Helper()
	c, err := Parse([]byte("BEGIN:VCARD\r\nVERSION:" + version + "\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func linesOf(raw []byte) string {
	s := strings.TrimSuffix(string(raw), "\r\nEND:VCARD\r\n")
	_, s, _ = strings.Cut(s, "\r\nVERSION:")
	_, s, _ = strings.Cut(s, "\r\n")
	return strings.ReplaceAll(s, "\r\n", "|")
}

func TestCategories(t *testing.T) {
	c := groupCard(t, "3.0", "FN:A", `CATEGORIES:Family, Team ,,Salt\, Pepper`, "item1.CATEGORIES;CHARSET=UTF-8:family,Chess")
	if got := strings.Join(c.Categories(), "|"); got != "Family|Team|Salt, Pepper|Chess" {
		t.Errorf("read: %s", got)
	}
	for what, tc := range map[string]struct {
		lines       []string
		add, remove []string
		want        string
	}{
		"the first":               {[]string{"FN:A", "X-ODD:b"}, []string{"Salt, Pepper", "B"}, nil, `FN:A|X-ODD:b|CATEGORIES:Salt\, Pepper,B`},
		"next to others":          {[]string{`categories;X-A="b,c":Salt\, Pepper`, "FN:A"}, []string{"Family"}, nil, `categories;X-A="b,c":Salt\, Pepper,Family|FN:A`},
		"there already":           {[]string{"FN:A", "CATEGORIES:FAMILY ,x"}, []string{" family"}, nil, "FN:A|CATEGORIES:FAMILY ,x"},
		"one of several":          {[]string{"FN:A", `CATEGORIES:Family,Salt\, Pepper,Team`}, nil, []string{"family"}, `FN:A|CATEGORIES:Salt\, Pepper,Team`},
		"the last":                {[]string{"FN:A", "CATEGORIES:Family", "X-ODD:b"}, nil, []string{"Family"}, "FN:A|X-ODD:b"},
		"on two lines":            {[]string{"FN:A", "CATEGORIES:Family,Team", "CATEGORIES:FAMILY"}, nil, []string{"Family"}, "FN:A|CATEGORIES:Team"},
		"not there":               {[]string{"FN:A", "CATEGORIES:Team ,"}, nil, []string{"Family"}, "FN:A|CATEGORIES:Team ,"},
		"a new name":              {[]string{"FN:A", "CATEGORIES:Family,Team"}, []string{"Kin"}, []string{"Family"}, "FN:A|CATEGORIES:Team,Kin"},
		"a new name for the only": {[]string{"FN:A", "CATEGORIES:Family"}, []string{"Kin"}, []string{"Family"}, "FN:A|CATEGORIES:Kin"},
		"another line untouched":  {[]string{"FN:A", "CATEGORIES:Family ,,a;b", "CATEGORIES:Chess"}, []string{"Kin"}, nil, "FN:A|CATEGORIES:Family ,,a;b|CATEGORIES:Chess,Kin"},
		"quoted-printable":        {[]string{"FN:A", "CATEGORIES;ENCODING=QUOTED-PRINTABLE;CHARSET=UTF-8:Caf=C3=A9"}, []string{"B"}, nil, "FN:A|CATEGORIES:Café,B"},
		"REV follows":             {[]string{"FN:A", "REV:2020-01-01T00:00:00Z"}, []string{"B"}, nil, "FN:A|REV:2026-12-25T14:30:05Z|CATEGORIES:B"},
	} {
		got, err := groupCard(t, "3.0", tc.lines...).EditCategories(tc.add, tc.remove, editedAt)
		if err != nil || linesOf(got) != tc.want {
			t.Errorf("%s: %s, %v\nwant %s", what, linesOf(got), err, tc.want)
		}
	}
}

func TestMembers(t *testing.T) {
	apple := []string{"FN:Team", "X-ADDRESSBOOKSERVER-KIND:group", "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:AB-1", "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:gone-from-here", "X-ODD:b"}
	c := groupCard(t, "3.0", append(apple, "X-ADDRESSBOOKSERVER-MEMBER:ab-1")...)
	if got := strings.Join(c.Members(), "|"); got != "ab-1|gone-from-here" {
		t.Errorf("read: %s", got)
	}
	four := []string{"KIND:GROUP", "FN:Team", "MEMBER;PREF=1:urn:uuid:ab-1", "MEMBER:mailto:x@example.com"}
	for what, tc := range map[string]struct {
		version     string
		lines       []string
		add, remove []string
		want        string
	}{
		"Apple's way":            {"3.0", apple[:2], []string{"AB-2"}, nil, "FN:Team|X-ADDRESSBOOKSERVER-KIND:group|X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:AB-2"},
		"with an unknown member": {"3.0", apple, []string{"c"}, []string{"ab-1"}, "FN:Team|X-ADDRESSBOOKSERVER-KIND:group|X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:gone-from-here|X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:c|X-ODD:b"},
		"4.0":                    {"4.0", four[:2], []string{"urn:uuid:c"}, nil, "KIND:GROUP|FN:Team|MEMBER:urn:uuid:c"},
		"4.0, others stay":       {"4.0", four, []string{"c"}, []string{"AB-1"}, "KIND:GROUP|FN:Team|MEMBER:mailto:x@example.com|MEMBER:urn:uuid:c"},
		"there already":          {"3.0", apple, []string{"ab-1"}, []string{"nobody"}, strings.Join(apple, "|")},
	} {
		got, err := groupCard(t, tc.version, tc.lines...).EditMembers(tc.add, tc.remove, editedAt)
		if err != nil || linesOf(got) != tc.want {
			t.Errorf("%s: %s, %v\nwant %s", what, linesOf(got), err, tc.want)
		}
	}
	raw, err := NewGroup("g-1", "Salt, Pepper", []string{"a", "b"}, editedAt)
	if err != nil {
		t.Fatal(err)
	}
	made, err := Parse(raw)
	if err != nil || !made.Person().IsGroup || made.Person().Name != "Salt, Pepper" || made.Person().UID != "g-1" || strings.Join(made.Members(), " ") != "a b" {
		t.Errorf("a new group: %v\n%s", err, raw)
	}
}

func TestGroupsRefuse(t *testing.T) {
	person, group := groupCard(t, "3.0", "FN:A", "CATEGORIES:Team"), groupCard(t, "4.0", "KIND:group", "FN:G")
	old := groupCard(t, "2.1", "FN:A")
	for what, f := range map[string]func() ([]byte, error){
		"members of a person": func() ([]byte, error) { return person.EditMembers([]string{"a"}, nil, editedAt) },
		"an empty group name": func() ([]byte, error) { return person.EditCategories([]string{" "}, nil, editedAt) },
		"a line of its own":   func() ([]byte, error) { return group.EditMembers([]string{"a\r\nNOTE:x"}, nil, editedAt) },
		"a name on two lines": func() ([]byte, error) { return person.EditCategories([]string{"a\nb"}, nil, editedAt) },
		"in and out at once":  func() ([]byte, error) { return person.EditCategories([]string{"team"}, []string{"Team"}, editedAt) },
	} {
		if raw, err := f(); raw != nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %q, %v", what, raw, err)
		}
	}
	if _, err := old.EditCategories([]string{"a"}, nil, editedAt); !errors.Is(err, ErrReadOnly) {
		t.Errorf("a card not understood: %v", err)
	}
}

// Whatever the card and the name: every other line keeps its bytes, and the edit
// is there or refused.
func FuzzGroups(f *testing.F) {
	f.Add("CATEGORIES:Family,Team\r\nitem1.TEL:1\r\n", "Kin", "Family")
	f.Add("CATEGORIES;ENCODING=QUOTED-PRINTABLE:a=\r\n b\r\nX-ODD:c\\,\r\n", `a,\;`, "x")
	f.Fuzz(func(t *testing.T, lines, add, remove string) {
		c, err := Parse([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nFN:A\r\n" + lines + "END:VCARD\r\n"))
		if err != nil {
			t.Skip()
		}
		out, err := c.EditCategories([]string{add}, []string{remove}, editedAt)
		if err != nil {
			return
		}
		got, err := Parse(out)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(got.Categories(), func(v string) bool { return GroupKey(v) == GroupKey(add) }) {
			t.Errorf("%q is not in %q", add, out)
		}
		rest := func(c *Card) (out []string) {
			for _, p := range c.props {
				if p.Name != "CATEGORIES" && p.Name != "REV" {
					out = append(out, string(p.raw))
				}
			}
			return out
		}
		companions := slices.ContainsFunc(c.props, func(p Property) bool { return companion(p) })
		if !companions && !slices.Equal(rest(c), rest(got)) {
			t.Errorf("another line changed:\n%q\n%q", rest(c), rest(got))
		}
	})
}
