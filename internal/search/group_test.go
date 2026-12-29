// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/oklog/ulid/v2"
)

func TestAGroupIsParsedWhereAnAddressIs(t *testing.T) {
	for q, want := range map[string]Node{
		`from:group:Family`:              GroupTerm{FieldFrom, "Family"},
		`from:group:"Book club"`:         GroupTerm{FieldFrom, "Book club"},
		`from:"group:Book club"`:         GroupTerm{FieldFrom, "Book club"},
		`FROM:Group:family`:              GroupTerm{FieldFrom, "family"},
		`to:group:Family`:                GroupTerm{FieldTo, "Family"},
		`cc:group:Family`:                GroupTerm{FieldTo, "Family"},
		`recipient:group:Family`:         GroupTerm{FieldTo, "Family"},
		`-from:group:Family`:             Not{GroupTerm{FieldFrom, "Family"}},
		`from:group:`:                    None{},
		`from:group:""`:                  None{},
		`from:group.example`:             ExactTerm(FieldFromDomain, "group.example"),
		`from:group@example.com`:         ExactTerm(FieldFrom, "group@example.com"),
		`alias:group:Family`:             ExactTerm(FieldDeliveredTo, "group:family"),
		`from:group:a OR from:b@ex.test`: Or{[]Node{GroupTerm{FieldFrom, "a"}, ExactTerm(FieldFrom, "b@ex.test")}},
	} {
		got := Parse(q, ParseOptions{}).Root
		if and, ok := got.(And); ok && len(and.Nodes) == 1 {
			got = and.Nodes[0]
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v, want %#v", q, got, want)
		}
		if NamesGroup(got) != NamesGroup(want) {
			t.Errorf("%s: NamesGroup is %v", q, NamesGroup(got))
		}
	}
	for q, want := range map[string]bool{`x (y OR -(from:group:a z))`: true, `group:a`: false, `subject:group:a`: false} {
		if got := NamesGroup(Parse(q, ParseOptions{}).Root); got != want {
			t.Errorf("NamesGroup(%s) = %v", q, got)
		}
	}
}

type rawMail map[string]string

func (r rawMail) Raw(_ context.Context, _ ulid.ULID, hash []byte) ([]byte, error) {
	return []byte(r[string(hash)]), nil
}

func TestAGroupIsItsMembersWhenTheSearchRuns(t *testing.T) {
	ctx := context.Background()
	user := testUser(t)
	fs, content := newFakeStore(), rawMail{}
	ids := map[ulid.ULID]string{}
	put := func(n int64, name, from, to string) {
		m := msg(t, n, "Hello", "text")
		m.ContentHash = []byte{byte(n)}
		content[string(m.ContentHash)] = "From: " + from + "\r\nTo: " + to + "\r\nSubject: Hello\r\n\r\ntext\r\n"
		ids[m.ID] = name
		fs.put(user, m, "created")
	}
	put(1, "ann", "ann@example.com", "me@example.com")
	put(2, "bob", "bob@example.com", "me@example.com")
	put(3, "cy", "cy@example.com", "me@example.com")
	put(4, "to bob", "me@example.com", "bob@example.com")
	ix, _ := newTestIndexer(t, fs, content)
	if _, err := ix.Sync(ctx, user); err != nil {
		t.Fatal(err)
	}
	r := &fakeResolver{groups: map[string][]string{"family": {"ann@example.com", "bob@example.com"}, "nobody": nil}}
	svc := NewService(ix, r)
	find := func(q string) []string {
		t.Helper()
		res, err := svc.Search(ctx, user, q, SearchOptions{})
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		got := []string{}
		for id := range hitSet(res) {
			got = append(got, ids[id])
		}
		slices.Sort(got)
		return got
	}
	for q, want := range map[string][]string{
		"from:group:Family":                       {"ann", "bob"},
		"-from:group:Family":                      {"cy", "to bob"},
		"to:group:Family":                         {"to bob"},
		"from:group:Family OR to:group:family":    {"ann", "bob", "to bob"},
		"from:group:Family -from:ann@example.com": {"bob"},
		"from:group:nobody":                       {},
	} {
		if got := find(q); !slices.Equal(got, want) {
			t.Errorf("%s found %v, want %v", q, got, want)
		}
	}
	// It is the group as it is now.
	r.groups["family"] = []string{"cy@example.com"}
	if got := find("from:group:Family"); !slices.Equal(got, []string{"cy"}) {
		t.Errorf("after the group changed: %v", got)
	}

	// A group there is none of must not leave its clause out, or turn round to everything.
	for _, q := range []string{"from:group:Famly", "-from:group:Famly", "hello OR from:group:Famly"} {
		_, err := svc.Search(ctx, user, q, SearchOptions{})
		var gone *NoGroupError
		if !errors.As(err, &gone) || gone.Name != "Famly" {
			t.Errorf("%s: %v, want no group Famly", q, err)
		}
	}

	big := map[string]bool{}
	for i := range MaxGroupAddresses {
		big[fmt.Sprintf("p%d@example.net", i)] = true
	}
	r.groups["big"] = append(slices.Collect(maps.Keys(big))[1:], "ann@example.com")
	if got := find("from:group:big"); !slices.Equal(got, []string{"ann"}) {
		t.Errorf("a group of the largest size: %v", got)
	}
	r.groups["big"] = append(r.groups["big"], "one-more@example.net")
	_, err := svc.Search(ctx, user, "from:group:big", SearchOptions{})
	var wrong *SyntaxError
	if !errors.As(err, &wrong) {
		t.Errorf("a group that is too large: %v, want a SyntaxError", err)
	}
}
