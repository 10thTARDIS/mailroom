// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/tabs"
)

// TestValidateAreaFeed pins the Go-side half of area_feeds_exactly_one
// (migration 00046) — a database round trip should never be the first place a
// malformed feed is noticed.
func TestValidateAreaFeed(t *testing.T) {
	id := ulid.ULID{}
	cases := []struct {
		name    string
		feed    AreaFeed
		wantErr bool
	}{
		{"tab only", AreaFeed{Tab: tabs.Social}, false},
		{"label only", AreaFeed{LabelID: &id}, false},
		{"neither", AreaFeed{}, true},
		{"both", AreaFeed{Tab: tabs.Social, LabelID: &id}, true},
		{"unknown tab", AreaFeed{Tab: tabs.Tab("bogus")}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateAreaFeed(c.feed)
			if c.wantErr && !errors.Is(err, ErrAreaFeedInvalid) {
				t.Errorf("validateAreaFeed(%+v) = %v, want ErrAreaFeedInvalid", c.feed, err)
			}
			if !c.wantErr && err != nil {
				t.Errorf("validateAreaFeed(%+v) = %v, want nil", c.feed, err)
			}
		})
	}
}

// TestFeedKeyDistinguishesTabsFromLabels: a tab and a label must never collide
// in the map replaceAreaFeeds diffs against, even by coincidence of string
// value.
func TestFeedKeyDistinguishesTabsFromLabels(t *testing.T) {
	id := ulid.ULID{}
	tabKey := feedKey(AreaFeed{Tab: tabs.Social})
	labelKey := feedKey(AreaFeed{LabelID: &id})
	if tabKey == labelKey {
		t.Errorf("feedKey collided: tab key %q == label key %q", tabKey, labelKey)
	}
}

// TestNormalizeAreaMember pins the member rules without a database: a key is
// stored in one canonical form, and what cannot be a key is refused.
func TestNormalizeAreaMember(t *testing.T) {
	ok := []struct {
		in, want AreaMember
	}{
		{AreaMember{AreaMemberAddress, "  News@Example.COM "}, AreaMember{AreaMemberAddress, "news@example.com"}},
		{AreaMember{AreaMemberList, "<News.Example.com>"}, AreaMember{AreaMemberList, "news.example.com"}},
		{AreaMember{AreaMemberList, "Weekly <Announce@Lists.Example.org>"}, AreaMember{AreaMemberList, "announce.lists.example.org"}},
		{AreaMember{AreaMemberList, "*.lists.example.com"}, AreaMember{AreaMemberList, "lists.example.com"}},
	}
	for _, c := range ok {
		got, err := NormalizeAreaMember(c.in)
		if err != nil || got != c.want {
			t.Errorf("NormalizeAreaMember(%+v) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	bad := []AreaMember{
		{"", "a@example.com"},
		{"domain", "example.com"},
		{AreaMemberAddress, ""},
		{AreaMemberAddress, "no-at-sign"},
		{AreaMemberAddress, "@example.com"},
		{AreaMemberAddress, "a@"},
		{AreaMemberAddress, "a@b@example.com"},
		{AreaMemberAddress, "a b@example.com"},
		{AreaMemberList, "<>"},
		{AreaMemberList, "  "},
		{AreaMemberList, "two words"},
		{AreaMemberAddress, strings.Repeat("a", 320) + "@example.com"},
	}
	for _, m := range bad {
		if got, err := NormalizeAreaMember(m); !errors.Is(err, ErrAreaMemberInvalid) {
			t.Errorf("NormalizeAreaMember(%+v) = %+v, %v; want ErrAreaMemberInvalid", m, got, err)
		}
	}
	// Dedupe after normalization, and a bound on the set.
	got, err := normalizeAreaMembers([]AreaMember{
		{AreaMemberAddress, "A@example.com"}, {AreaMemberAddress, "a@example.com"}})
	if err != nil || len(got) != 1 {
		t.Errorf("normalizeAreaMembers did not dedupe: %v, %v", got, err)
	}
	many := make([]AreaMember, areaMaxMembers+1)
	for i := range many {
		many[i] = AreaMember{AreaMemberAddress, fmt.Sprintf("u%d@example.com", i)}
	}
	if _, err := normalizeAreaMembers(many); !errors.Is(err, ErrAreaMemberInvalid) {
		t.Errorf("an oversized member set was accepted: %v", err)
	}
	if err := validateAreaPresentation("grid"); !errors.Is(err, ErrAreaPresentationInvalid) {
		t.Errorf("validateAreaPresentation(grid) = %v", err)
	}
}

// TestMemberChangesRideTheAreaChangeRow is a source guard for the load-bearing
// invariant, runnable with no database (the behavioral tests in
// area_members_integration_test.go are CI-only). A member change is part of the
// owning Area, so UpdateArea must append its ONE change row when members
// changed, and nothing in area_members.go may append a row of its own (which
// would make two rows for one change).
func TestMemberChangesRideTheAreaChangeRow(t *testing.T) {
	areasSrc, err := os.ReadFile("areas.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(areasSrc), "if scalarChanged || feedsChanged || membersChanged {\n\t\tif _, err := tx.AppendChange(ctx, ObjectArea, id, OpUpdated)") {
		t.Errorf("UpdateArea no longer appends the Area change row when only members changed")
	}
	membersSrc, err := os.ReadFile("area_members.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(membersSrc), "AppendChange(") {
		t.Errorf("area_members.go appends a change row itself; a member change must fold into the owning Area's single row")
	}
}
