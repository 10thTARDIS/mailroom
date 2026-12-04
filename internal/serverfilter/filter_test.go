// SPDX-License-Identifier: AGPL-3.0-only

package serverfilter

import (
	"errors"
	"strings"
	"testing"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/sieve"
)

func mb(n byte) ulid.ULID {
	var u ulid.ULID
	u[15] = n
	return u
}

func valid() Filter {
	return Filter{
		ID: mb(1), Name: "Newsletters", Enabled: true, Match: MatchAll,
		Conditions: []Condition{{Field: FieldFrom, Op: OpEndsWith, Value: "@news.example.com"}},
		Actions:    []Action{{Kind: ActionMove, MailboxID: mb(9), FolderName: "News"}, {Kind: ActionMarkRead}},
	}
}

func TestValidateAcceptsAGoodFilter(t *testing.T) {
	if err := Validate(valid()); err != nil {
		t.Fatal(err)
	}
}

// TestValidateRefusesWhatCannotBeAFilter: each case is one rule of ADR-057.
func TestValidateRefusesWhatCannotBeAFilter(t *testing.T) {
	cases := map[string]func(*Filter){
		"no conditions":     func(f *Filter) { f.Conditions = nil },
		"eleven conditions": func(f *Filter) { f.Conditions = make([]Condition, 11) },
		"no actions":        func(f *Filter) { f.Actions = nil },
		"unknown match":     func(f *Filter) { f.Match = "none" },
		"unknown field":     func(f *Filter) { f.Conditions[0].Field = "body" },
		"unknown op":        func(f *Filter) { f.Conditions[0].Op = "matches" },
		"empty value":       func(f *Filter) { f.Conditions[0].Value = "" },
		"CR in value":       func(f *Filter) { f.Conditions[0].Value = "a\rb" },
		"LF in value":       func(f *Filter) { f.Conditions[0].Value = "a\nb" },
		"NUL in value":      func(f *Filter) { f.Conditions[0].Value = "a\x00b" },
		"long value":        func(f *Filter) { f.Conditions[0].Value = strings.Repeat("a", MaxValueLen+1) },
		"bad utf8":          func(f *Filter) { f.Conditions[0].Value = "a\xffb" },
		"header on a field": func(f *Filter) { f.Conditions[0].Header = "X-Foo" },
		"header with space": func(f *Filter) {
			f.Conditions[0] = Condition{Field: FieldHeader, Header: "X Foo", Op: OpIs, Value: "x"}
		},
		"header with colon": func(f *Filter) {
			f.Conditions[0] = Condition{Field: FieldHeader, Header: "X-Foo:", Op: OpIs, Value: "x"}
		},
		"header with CRLF": func(f *Filter) {
			f.Conditions[0] = Condition{Field: FieldHeader, Header: "X-Foo\r\ndiscard;", Op: OpIs, Value: "x"}
		},
		"empty header": func(f *Filter) { f.Conditions[0] = Condition{Field: FieldHeader, Op: OpIs, Value: "x"} },
		"long header": func(f *Filter) {
			f.Conditions[0] = Condition{Field: FieldHeader, Header: strings.Repeat("X", MaxHeaderLen+1), Op: OpIs, Value: "x"}
		},
		"move with no folder": func(f *Filter) { f.Actions = []Action{{Kind: ActionMove}} },
		"folder on a flag":    func(f *Filter) { f.Actions = []Action{{Kind: ActionFlag, MailboxID: mb(2)}} },
		"duplicate action":    func(f *Filter) { f.Actions = []Action{{Kind: ActionStop}, {Kind: ActionStop}} },
		"newline in name":     func(f *Filter) { f.Name = "a\nb" },
		"long name":           func(f *Filter) { f.Name = strings.Repeat("n", MaxNameLen+1) },
	}
	for name, mut := range cases {
		f := valid()
		f.Conditions = append([]Condition(nil), f.Conditions...)
		f.Actions = append([]Action(nil), f.Actions...)
		mut(&f)
		if err := Validate(f); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// TestValidateRefusesDestructiveActions: discard, reject, ereject and redirect
// are not in the vocabulary, in any case, and the sentence says why.
func TestValidateRefusesDestructiveActions(t *testing.T) {
	for _, k := range []string{"discard", "reject", "ereject", "redirect", "DISCARD", "Redirect"} {
		f := valid()
		f.Actions = []Action{{Kind: ActionKind(k)}}
		err := Validate(f)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "never discard, reject or redirect") {
			t.Errorf("%s: err = %v", k, err)
		}
	}
	f := valid()
	f.Actions = []Action{{Kind: "frobnicate"}}
	if err := Validate(f); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "unknown action") {
		t.Errorf("unknown: %v", err)
	}
}

func TestValidateListBound(t *testing.T) {
	var fs []Filter
	for i := 0; i < MaxFilters; i++ {
		fs = append(fs, valid())
	}
	if err := ValidateList(fs); err != nil {
		t.Fatal(err)
	}
	if err := ValidateList(append(fs, valid())); !errors.Is(err, ErrInvalid) {
		t.Fatalf("101 filters: %v", err)
	}
}

func rule(f Filter, folder string) Rule { return Rule{Filter: f, Folder: folder} }

func TestRenderGolden(t *testing.T) {
	f1 := valid()
	f2 := Filter{ID: mb(2), Enabled: true, Match: MatchAny,
		Conditions: []Condition{
			{Field: FieldSubject, Op: OpContains, Value: "invoice"},
			{Field: FieldListID, Op: OpIs, Value: "<list.example.com>"},
			{Field: FieldToCc, Op: OpContains, Value: "team@example.com"},
			{Field: FieldHeader, Header: "X-Priority", Op: OpIs, Value: "1"},
		},
		Actions: []Action{{Kind: ActionStop}, {Kind: ActionFlag}, {Kind: ActionMarkRead}},
	}
	got, need, err := Render([]Rule{rule(f1, "News"), rule(f2, "")}, "\n")
	if err != nil {
		t.Fatal(err)
	}
	want := `# Filter 1
if allof (
    address :matches "from" "*@news.example.com"
) {
    addflag "\\Seen";
    fileinto "News";
}
# Filter 2
if anyof (
    header :contains "subject" "invoice",
    header :is "list-id" "<list.example.com>",
    address :contains ["to", "cc"] "team@example.com",
    header :is "X-Priority" "1"
) {
    addflag "\\Seen";
    addflag "\\Flagged";
    stop;
}
`
	if got != want {
		t.Errorf("render:\n%s\nwant:\n%s", got, want)
	}
	if !need.Fileinto || !need.Imap4flags {
		t.Errorf("needs = %+v", need)
	}
}

func TestRenderRequiresOnlyWhatItUses(t *testing.T) {
	f := valid()
	f.Actions = []Action{{Kind: ActionStop}}
	_, need, err := Render([]Rule{rule(f, "")}, "\n")
	if err != nil || need.Fileinto || need.Imap4flags {
		t.Fatalf("stop only: %+v %v", need, err)
	}
	f.Actions = []Action{{Kind: ActionMove, MailboxID: mb(3)}}
	_, need, _ = Render([]Rule{rule(f, "X")}, "\n")
	if !need.Fileinto || need.Imap4flags {
		t.Errorf("move only: %+v", need)
	}
	f.Actions = []Action{{Kind: ActionFlag}}
	_, need, _ = Render([]Rule{rule(f, "")}, "\n")
	if need.Fileinto || !need.Imap4flags {
		t.Errorf("flag only: %+v", need)
	}
}

func TestRenderSkipsDisabledAndRefusesBadRules(t *testing.T) {
	f := valid()
	f.Enabled = false
	out, need, err := Render([]Rule{rule(f, "News")}, "\n")
	if err != nil || out != "" || need.Fileinto || Count([]Rule{rule(f, "News")}) != 0 {
		t.Fatalf("disabled: %q %+v %v", out, need, err)
	}
	// A rule that does not validate is an error, never a quietly altered script.
	g := valid()
	g.Actions = []Action{{Kind: "discard"}}
	if _, _, err := Render([]Rule{rule(g, "")}, "\n"); !errors.Is(err, ErrInvalid) {
		t.Errorf("discard rendered: %v", err)
	}
	// A move with no usable folder name is refused too.
	for _, folder := range []string{"", "a\r\nb", strings.Repeat("x", MaxFolderLen+1)} {
		if _, _, err := Render([]Rule{rule(valid(), folder)}, "\n"); !errors.Is(err, ErrInvalid) {
			t.Errorf("folder %q rendered: %v", folder, err)
		}
	}
}

// hostile is what an attacker (or an accident) puts in a field.
var hostile = []string{
	`"; discard; "`,
	`\"; discard; \"`,
	"x\r\ndiscard;\r\n",
	`"] ; redirect "evil@example.test"; if true { "`,
	`\`,
	`\\`,
	`"`,
	"*", "?", `\*`,
	"}\r\n} discard; {",
	"# comment\r\ndiscard;",
	"text:\r\ndiscard;\r\n.\r\n",
}

// TestInjectionNeverBecomesSyntax: whatever sits in a value, a header name or a
// folder, the rendered script lexes completely and holds exactly the commands
// the filter's own structure puts there. The renderer is called DIRECTLY, with
// no validator in front, so this is the renderer's own defence: a hostile value
// either stays inside one quoted string or is refused as an error.
func TestInjectionNeverBecomesSyntax(t *testing.T) {
	allowed := map[string]bool{"require": true, "if": true, "addflag": true, "fileinto": true, "stop": true}
	rendered, refused := 0, 0
	count := func(ok bool) {
		if ok {
			rendered++
		} else {
			refused++
		}
	}
	for _, h := range hostile {
		for _, field := range []Field{FieldFrom, FieldToCc, FieldSubject, FieldListID, FieldHeader} {
			for _, op := range []Op{OpContains, OpIs, OpEndsWith} {
				c := Condition{Field: field, Op: op, Value: h}
				if field == FieldHeader {
					c.Header = "X-Test"
				}
				f := valid()
				f.Conditions = []Condition{c}
				count(check(t, f, "News", allowed, h))
			}
		}
		// A hostile header name and a hostile folder.
		f := valid()
		f.Conditions = []Condition{{Field: FieldHeader, Header: h, Op: OpIs, Value: "x"}}
		count(check(t, f, "News", allowed, h))
		f = valid()
		count(check(t, f, h, allowed, h))
	}
	// Negative control: both outcomes happen, so neither is vacuous.
	if rendered < 30 || refused < 30 {
		t.Fatalf("rendered %d, refused %d: the test is not exercising both paths", rendered, refused)
	}
}

func check(t *testing.T, f Filter, folder string, allowed map[string]bool, payload string) bool {
	t.Helper()
	out, _, err := Render([]Rule{rule(f, folder)}, "\r\n")
	if err != nil {
		return false // refused outright: also safe
	}
	script := "require [\"fileinto\", \"imap4flags\"];\r\n" + out
	sum := sieve.Summarize(script)
	if !sum.Complete {
		t.Fatalf("payload %q: the script does not lex (%s at %d):\n%s", payload, sum.Problem, sum.StoppedAt, script)
	}
	for cmd := range sum.Commands {
		if !allowed[cmd] {
			t.Fatalf("payload %q produced the command %q:\n%s", payload, cmd, script)
		}
	}
	// Exactly one filter, exactly one if, and the actions the filter has.
	if sum.Commands["if"] != 1 || sum.Commands["fileinto"] != 1 || sum.Commands["addflag"] != 1 {
		t.Fatalf("payload %q changed the structure: %v\n%s", payload, sum.Commands, script)
	}
	for _, bad := range []string{"discard", "redirect", "reject", "ereject", "keep"} {
		if sum.Commands[bad] != 0 || sum.Tests[bad] != 0 {
			t.Fatalf("payload %q produced %q", payload, bad)
		}
	}
	return true
}

// TestEndsWithTreatsWildcardsAsText: a user's * and ? in an ends-with value are
// escaped, so they cannot widen the match.
func TestEndsWithTreatsWildcardsAsText(t *testing.T) {
	f := valid()
	f.Conditions = []Condition{{Field: FieldSubject, Op: OpEndsWith, Value: `a*b?c\d`}}
	out, _, err := Render([]Rule{rule(f, "News")}, "\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `header :matches "subject" "*a\\*b\\?c\\\\d"`) {
		t.Errorf("wildcards not escaped:\n%s", out)
	}
}
