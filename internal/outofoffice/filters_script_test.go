// SPDX-License-Identifier: AGPL-3.0-only

package outofoffice

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/serverfilter"
	"mailroom/internal/sieve"
)

func mbid(n byte) ulid.ULID {
	var u ulid.ULID
	u[15] = n
	return u
}

func newsFilter() serverfilter.Rule {
	return serverfilter.Rule{
		Folder: "News",
		Filter: serverfilter.Filter{
			ID: mbid(1), Enabled: true, Match: serverfilter.MatchAll,
			Conditions: []serverfilter.Condition{
				{Field: serverfilter.FieldFrom, Op: serverfilter.OpEndsWith, Value: "@news.example.com"},
				{Field: serverfilter.FieldSubject, Op: serverfilter.OpContains, Value: `50% "off"`},
			},
			Actions: []serverfilter.Action{
				{Kind: serverfilter.ActionStop},
				{Kind: serverfilter.ActionMove, MailboxID: mbid(9), FolderName: "News"},
				{Kind: serverfilter.ActionMarkRead},
				{Kind: serverfilter.ActionFlag},
			},
		},
	}
}

func mustScript(t *testing.T, in ScriptInput, max int) Built {
	t.Helper()
	b, err := BuildScript(in, max)
	if err != nil {
		t.Fatalf("BuildScript: %v", err)
	}
	return b
}

const goldenFilters = `# Filter 1
if allof (
    address :matches "from" "*@news.example.com",
    header :contains "subject" "50% \"off\""
) {
    addflag "\\Seen";
    addflag "\\Flagged";
    fileinto "News";
    stop;
}
`

// TestGoldenFiltersOnly: no reply block, and only the extensions the filter
// uses.
func TestGoldenFiltersOnly(t *testing.T) {
	b := mustScript(t, ScriptInput{Filters: []serverfilter.Rule{newsFilter()}}, 0)
	want := "# Managed by Mailroom: filters.\r\n" +
		"# Mailroom replaces or deletes this script. Change it in Mailroom,\r\n" +
		"# under Settings; edits made here are overwritten.\r\n" +
		"require [\"fileinto\", \"imap4flags\"];\r\n\r\n" +
		strings.ReplaceAll(goldenFilters, "\n", "\r\n")
	if b.Script != want {
		t.Errorf("filters-only script:\n%q\nwant\n%q", b.Script, want)
	}
	if !reflect.DeepEqual(b.Extensions, []string{"fileinto", "imap4flags"}) || b.FiltersRendered != 1 {
		t.Errorf("extensions %v, filters %d", b.Extensions, b.FiltersRendered)
	}
}

// TestGoldenReplyOnlyIsTheOldScript: with no filter the script is the one
// ADR-034 shipped, apart from its header comment (the reply's behaviour and
// guards are unchanged).
func TestGoldenReplyOnlyIsTheOldScript(t *testing.T) {
	b := mustBuild(t, baseSettings(), 0)
	want := "# Managed by Mailroom: out-of-office reply.\r\n" +
		"# Mailroom replaces or deletes this script. Change it in Mailroom,\r\n" +
		"# under Settings; edits made here are overwritten.\r\n" +
		"require [\"vacation\"];\r\n\r\n" +
		"# Out-of-office reply.\r\n" +
		"if allof (\r\n" +
		"    not header :is [\"X-Spam\", \"X-Spam-Flag\"] \"yes\",\r\n" +
		"    not header :matches \"X-Spam-Status\" \"yes*\"\r\n" +
		") {\r\n" +
		"    vacation :days 7 :subject \"Away\" :from \"me@example.com\" :addresses [\"me@example.com\", \"other@example.com\"] text:\r\n" +
		"I am away.\r\nBack on Monday.\r\n.\r\n;\r\n}\r\n"
	if b.Script != want {
		t.Errorf("reply-only script:\n%q\nwant\n%q", b.Script, want)
	}
}

// TestGoldenBothReplyFirst: the reply block precedes every filter, and the
// reply never ends in stop, so a filter cannot silence it.
func TestGoldenBothReplyFirst(t *testing.T) {
	s := baseSettings()
	b := mustScript(t, ScriptInput{Reply: &s, Filters: []serverfilter.Rule{newsFilter()}}, 0)
	i, j := strings.Index(b.Script, "vacation :days"), strings.Index(b.Script, "# Filter 1")
	if i < 0 || j < 0 || i > j {
		t.Fatalf("the reply (at %d) must come before the filters (at %d):\n%s", i, j, b.Script)
	}
	reply := b.Script[:j]
	if strings.Contains(reply, "stop") {
		t.Errorf("the reply block contains stop:\n%s", reply)
	}
	if !strings.Contains(b.Script, `require ["vacation", "fileinto", "imap4flags"];`) {
		t.Errorf("require line:\n%s", b.Script)
	}
	if !strings.HasSuffix(b.Script, strings.ReplaceAll(goldenFilters, "\n", "\r\n")) {
		t.Errorf("the filters block is not the script's tail:\n%s", b.Script)
	}
	sum := sieve.Summarize(b.Script)
	if !sum.Complete || sum.Commands["vacation"] != 1 || sum.Commands["fileinto"] != 1 || sum.Commands["stop"] != 1 {
		t.Errorf("summary %+v", sum)
	}
	if !strings.Contains(b.Script, "# Managed by Mailroom: out-of-office reply and filters.") {
		t.Errorf("header:\n%s", b.Script)
	}
}

func TestNothingToBuildIsRefused(t *testing.T) {
	if _, err := BuildScript(ScriptInput{}, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
	off := newsFilter()
	off.Filter.Enabled = false
	if _, err := BuildScript(ScriptInput{Filters: []serverfilter.Rule{off}}, 0); !errors.Is(err, ErrInvalid) {
		t.Errorf("only a disabled filter: %v", err)
	}
}

func manyFilters(n int) []serverfilter.Rule {
	var rs []serverfilter.Rule
	for i := 0; i < n; i++ {
		r := newsFilter()
		r.Filter.Conditions[0].Value = fmt.Sprintf("@host%03d.example.com", i)
		rs = append(rs, r)
	}
	return rs
}

// TestFiltersTooLargeRefusesWithByteCounts: filters alone over the server's
// limit are never cut; the refusal states both numbers.
func TestFiltersTooLargeRefusesWithByteCounts(t *testing.T) {
	rs := manyFilters(40)
	whole := mustScript(t, ScriptInput{Filters: rs}, 0)
	limit := len(whole.Script) - 10
	_, err := BuildScript(ScriptInput{Filters: rs}, limit)
	if !errors.Is(err, ErrFiltersTooLarge) {
		t.Fatalf("err = %v, want ErrFiltersTooLarge", err)
	}
	if want := fmt.Sprintf("%d bytes and the server allows %d", len(whole.Script), limit); !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal does not state the sizes (%q): %v", want, err)
	}
	// Exactly at the limit it fits, and every filter is there.
	b := mustScript(t, ScriptInput{Filters: rs}, len(whole.Script))
	if b.FiltersRendered != 40 {
		t.Errorf("rendered %d of 40", b.FiltersRendered)
	}
	// With a contacts-only reply the filters are STILL not what gets cut.
	s := baseSettings()
	s.ContactsOnly, s.Contacts = true, contacts(50)
	if _, err := BuildScript(ScriptInput{Reply: &s, Filters: rs}, limit); !errors.Is(err, ErrFiltersTooLarge) {
		t.Errorf("contacts-only + oversize filters: %v", err)
	}
}

// TestContactsCutToFitAroundFilters: the reply's contacts list still gives way
// first, and the cut is reported; all the filters stay.
func TestContactsCutToFitAroundFilters(t *testing.T) {
	rs := manyFilters(10)
	s := baseSettings()
	s.ContactsOnly, s.Contacts = true, contacts(200)
	full := mustScript(t, ScriptInput{Reply: &s, Filters: rs}, 0)
	limit := len(full.Script) - 1500
	b := mustScript(t, ScriptInput{Reply: &s, Filters: rs}, limit)
	if len(b.Script) > limit || b.ContactsIncluded >= b.ContactsTotal || b.ContactsIncluded == 0 {
		t.Errorf("included %d of %d, %d bytes (limit %d)", b.ContactsIncluded, b.ContactsTotal, len(b.Script), limit)
	}
	if b.FiltersRendered != 10 {
		t.Errorf("filters rendered %d, want all 10", b.FiltersRendered)
	}
}

func TestCheckExtensions(t *testing.T) {
	caps := sieve.Capabilities{Sieve: []string{"fileinto", "vacation"}}
	if err := CheckExtensions([]string{"vacation", "fileinto"}, caps); err != nil {
		t.Fatal(err)
	}
	err := CheckExtensions([]string{"fileinto", "imap4flags", "date"}, caps)
	if !errors.Is(err, ErrUnsupportedExtension) || !strings.Contains(err.Error(), "imap4flags, date") ||
		strings.Contains(err.Error(), "fileinto") {
		t.Errorf("err = %v", err)
	}
}
