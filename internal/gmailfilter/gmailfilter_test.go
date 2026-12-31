// SPDX-License-Identifier: AGPL-3.0-only

package gmailfilter

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/rules"
)

// entry writes a filter as Gmail does, with the size's unit that is always there.
func entry(props ...string) string {
	var b strings.Builder
	b.WriteString("\t<entry>\n\t\t<category term='filter'></category>\n\t\t<title>Mail Filter</title>\n\t\t<content></content>\n")
	for i := 0; i < len(props); i += 2 {
		b.WriteString("\t\t<apps:property name='" + props[i] + "' value='")
		_ = xml.EscapeText(&b, []byte(props[i+1]))
		b.WriteString("'/>\n")
	}
	return b.String() + "\t\t<apps:property name='sizeOperator' value='s_sl'/>\n\t\t<apps:property name='sizeUnit' value='s_smb'/>\n\t</entry>\n"
}

func feed(entries ...string) []byte {
	return []byte(`<?xml version='1.0' encoding='UTF-8'?><feed xmlns='http://www.w3.org/2005/Atom' xmlns:apps='http://schemas.google.com/apps/2006'>
	<title>Mail Filters</title>
	<author><name>Someone</name><email>you@example.com</email></author>
` + strings.Join(entries, "") + "</feed>")
}

func plan(t *testing.T, raw []byte, have []rules.Rule, labels []Label) Report {
	t.Helper()
	r, err := Plan(raw, have, labels)
	if err != nil {
		t.Fatal(err)
	}
	for _, one := range r.Rules {
		if one.State == Unfit {
			if len(one.Why) == 0 || len(one.Actions) > 0 || one.Conditions.Field != "" || one.Conditions.All != nil || one.Conditions.Any != nil {
				t.Errorf("an unfit filter without a reason, or with a rule: %+v", one)
			}
			continue
		}
		if err := rules.Validate(rules.Rule{Name: one.Name, Conditions: one.Conditions, Actions: one.Actions}); err != nil {
			t.Errorf("the store would refuse %+v: %v", one, err)
		}
	}
	return r
}

func only(t *testing.T, props ...string) Rule {
	t.Helper()
	r := plan(t, feed(entry(props...)), nil, nil)
	if len(r.Rules) != 1 {
		t.Fatalf("%v: %+v", props, r)
	}
	return r.Rules[0]
}

// What a filter finds, its rule finds, and nothing else.
func TestConditions(t *testing.T) {
	mail := func(from, name, subject string) rules.MessageFacts {
		return rules.MessageFacts{From: from, FromDomain: from[strings.Index(from, "@")+1:], Subject: subject, Headers: map[string]string{"from": name + " <" + from + ">"}}
	}
	to := func(to, cc string) rules.MessageFacts {
		return rules.MessageFacts{To: []string{to, cc}, Headers: map[string]string{"to": "Team Lead <" + to + ">", "cc": "Cathy <" + cc + ">", "delivered-to": "me+shop@example.com"}, ListID: "Dev talk <dev.lists.example.com>"}
	}
	for _, c := range []struct {
		field, text string
		yes, no     []rules.MessageFacts
	}{
		{"from", "ann@example.com", []rules.MessageFacts{mail("Ann@example.com", "", "")}, []rules.MessageFacts{mail("joann@example.com", "", ""), mail("ann@example.com.test", "", "")}},
		{"from", "<ann@example.com>", []rules.MessageFacts{mail("ann@example.com", "", "")}, nil},
		{"from", "@example.com", []rules.MessageFacts{mail("ann@example.com", "", "")}, []rules.MessageFacts{mail("ann@badexample.com", "", "")}},
		{"from", "*@example.com", []rules.MessageFacts{mail("ann@example.com", "", "")}, []rules.MessageFacts{mail("ann@example.org", "", "")}},
		{"from", "example.com", []rules.MessageFacts{mail("ann@example.com", "", ""), mail("ann@mail.example.com", "", "")}, []rules.MessageFacts{mail("ann@badexample.com", "", "")}},
		{"from", "Smith", []rules.MessageFacts{mail("a@example.com", "Ann Smith", ""), mail("smith@example.com", "", "")}, []rules.MessageFacts{mail("a@example.com", "Ann Smithson", "")}},
		{"from", "a@example.com OR b@example.com", []rules.MessageFacts{mail("a@example.com", "", ""), mail("b@example.com", "", "")}, []rules.MessageFacts{mail("c@example.com", "", "")}},
		{"from", "a@example.com | b@example.com", []rules.MessageFacts{mail("b@example.com", "", "")}, []rules.MessageFacts{mail("c@example.com", "", "")}},
		{"from", "{a@example.com b@example.com}", []rules.MessageFacts{mail("a@example.com", "", ""), mail("b@example.com", "", "")}, []rules.MessageFacts{mail("c@example.com", "", "")}},
		{"to", "team@example.com", []rules.MessageFacts{to("team@example.com", "x@example.org"), to("x@example.org", "team@example.com")}, []rules.MessageFacts{to("steam@example.com", "x@example.org")}},
		{"to", "@example.com", []rules.MessageFacts{to("team@example.com", "x@example.org")}, []rules.MessageFacts{to("team@example.com.test", "x@badexample.com")}},
		{"to", "Lead", []rules.MessageFacts{to("a@example.com", "x@example.org")}, []rules.MessageFacts{{To: []string{"a@example.com"}, Headers: map[string]string{"to": "Leader"}}}},
		{"to", "Cathy", []rules.MessageFacts{to("a@example.com", "x@example.org")}, nil},
		{"subject", "art", []rules.MessageFacts{mail("a@example.com", "", "Modern ART, today")}, []rules.MessageFacts{mail("a@example.com", "", "smart article")}},
		{"subject", "weekly report", []rules.MessageFacts{mail("a@example.com", "", "report: weekly")}, []rules.MessageFacts{mail("a@example.com", "", "weekly")}},
		{"subject", `"weekly report"`, []rules.MessageFacts{mail("a@example.com", "", "The weekly  report")}, []rules.MessageFacts{mail("a@example.com", "", "report: weekly")}},
		{"subject", "a b OR c", []rules.MessageFacts{mail("a@example.com", "", "a b"), mail("a@example.com", "", "a c")}, []rules.MessageFacts{mail("a@example.com", "", "b c"), mail("a@example.com", "", "a")}},
		{"subject", "(a b) OR c", []rules.MessageFacts{mail("a@example.com", "", "a b"), mail("a@example.com", "", "c")}, []rules.MessageFacts{mail("a@example.com", "", "a")}},
		{"subject", "a AND b", []rules.MessageFacts{mail("a@example.com", "", "b a")}, []rules.MessageFacts{mail("a@example.com", "", "a")}},
		{"subject", "[build]", []rules.MessageFacts{mail("a@example.com", "", "[Build] passed")}, []rules.MessageFacts{mail("a@example.com", "", "build passed")}},
		{"subject", "für", []rules.MessageFacts{mail("a@example.com", "", "Neu FÜR dich")}, []rules.MessageFacts{mail("a@example.com", "", "dafür")}},
		{"subject", "über", []rules.MessageFacts{mail("a@example.com", "", "Alles über Tee")}, []rules.MessageFacts{mail("a@example.com", "", "darüber")}},
		{"subject", "re: hello", []rules.MessageFacts{mail("a@example.com", "", "Re: hello")}, []rules.MessageFacts{mail("a@example.com", "", "hello")}},
		{"hasTheWord", "from:a@example.com subject:(sale OR offer)", []rules.MessageFacts{mail("a@example.com", "", "Big sale"), mail("a@example.com", "", "an offer")}, []rules.MessageFacts{mail("b@example.com", "", "Big sale"), mail("a@example.com", "", "hello")}},
		{"hasTheWord", `SUBJECT:"big sale"`, []rules.MessageFacts{mail("a@example.com", "", "Big sale")}, []rules.MessageFacts{mail("b@example.com", "", "sale big")}},
		{"hasTheWord", "list:dev@lists.example.com", []rules.MessageFacts{to("a@example.com", "b@example.com")}, []rules.MessageFacts{{ListID: "<mydev.lists.example.com>"}, {}}},
		{"hasTheWord", "list:(<dev.lists.example.com>)", []rules.MessageFacts{to("a@example.com", "b@example.com")}, []rules.MessageFacts{{}}},
		{"hasTheWord", "deliveredto:me+shop@example.com", []rules.MessageFacts{to("a@example.com", "b@example.com")}, []rules.MessageFacts{{}}},
		{"hasTheWord", "cc:b@example.com", []rules.MessageFacts{to("a@example.com", "b@example.com")}, []rules.MessageFacts{to("b@example.com", "a@example.com")}},
	} {
		one := only(t, c.field, c.text, "shouldStar", "true")
		if one.State != New {
			t.Errorf("%s %q: %+v", c.field, c.text, one.Why)
			continue
		}
		if len(one.Conditions.All)+len(one.Conditions.Any) == 0 {
			t.Errorf("%q: no group for the editor to start with: %+v", c.text, one.Conditions)
		}
		for i, m := range c.yes {
			if !one.Conditions.Matches(m) {
				t.Errorf("%s %q misses mail %d: %+v", c.field, c.text, i, one.Conditions)
			}
		}
		for i, m := range c.no {
			if one.Conditions.Matches(m) {
				t.Errorf("%s %q finds mail %d: %+v", c.field, c.text, i, one.Conditions)
			}
		}
	}
}

// A filter with one thing that a rule can't test is no rule: without it, it would act
// on more mail.
func TestUnfit(t *testing.T) {
	star := []string{"shouldStar", "true"}
	with := func(p ...string) []string { return append(p, star...) }
	for _, c := range []struct {
		why   string
		props []string
	}{
		{WhyNot, with("from", "a@example.com", "doesNotHaveTheWord", "invoice")},
		{WhyNot, with("from", "a@example.com -b@example.com")},
		{WhyNot, with("hasTheWord", "from:a@example.com -(subject:sale)")},
		{WhyNot, with("hasTheWord", "from:a@example.com -")},
		{WhyText, with("from", "a@example.com", "hasTheWord", "invoice")},
		{WhyText, with("hasTheWord", `from:a@example.com "your invoice"`)},
		{WhyText, with("hasTheWord", "https://example.com")},
		{WhySearch, with("hasTheWord", "from:a@example.com filename:pdf")},
		{WhySearch, with("hasTheWord", "is:unread from:a@example.com")},
		{WhySearch, with("hasTheWord", "larger:5M")},
		{WhyAttachment, with("from", "a@example.com", "hasAttachment", "true")},
		{WhySize, with("from", "a@example.com", "size", "5")},
		{WhyMe, with("to", "me")},
		{WhyMe, with("hasTheWord", "from:me")},
		{WhyUnclear, with("subject", "a AND b OR c")},
		{WhyUnclear, with("subject", "{a AND b}")},
		{WhyUnclear, with("subject", "a OR")},
		{WhyUnclear, with("subject", "OR a")},
		{WhyUnclear, with("subject", "a OR OR b")},
		{WhyUnclear, with("subject", "(a")},
		{WhyUnclear, with("subject", "a)")},
		{WhyUnclear, with("subject", "(a}")},
		{WhyUnclear, with("subject", "()")},
		{WhyUnclear, with("subject", `"a`)},
		{WhyUnclear, with("subject", "from:a@example.com")},
		{WhyUnclear, with("hasTheWord", "subject: sale")},
		{WhyUnclear, with("from", "a@example.com, b@example.com")},
		{WhyUnclear, with("from", "a@example.com|b@example.com")},
		{WhyUnclear, with("from", "ann*")},
		{WhyUnclear, with("from", "*")},
		{WhyUnclear, with("subject", strings.Repeat("(", 5000)+"a")},
		{WhyUnclear, with("subject", strings.Repeat("from:", 3000)+"a")},
		{WhyNot, with("subject", strings.Repeat("-", 5000)+"a")},
		{WhyTooLong, with("subject", strings.Repeat("a ", maxLeaves+1))},
		{WhyTooLong, with("subject", strings.Repeat("a", 600))},
		{WhyTooLong, with("subject", "a"+strings.Repeat(" ", maxBox)+"b")},
		{WhyUnclear, with("subject", strings.Repeat("(", maxNesting+1)+"a"+strings.Repeat(")", maxNesting+1))},
		{WhyEmpty, star},
		{WhyUnknown, with("from", "a@example.com", "onlyOnMondays", "true")},
		{WhyUnknown, with("from", "a@example.com", "from", "b@example.com")},
		{WhyNoAction, []string{"from", "a@example.com", "shouldTrash", "true"}},
		{WhyNoAction, []string{"from", "a@example.com"}},
	} {
		one := only(t, c.props...)
		name := fmt.Sprint(c.props)
		if one.State != Unfit || !slices.ContainsFunc(one.Why, func(r Reason) bool { return r.Code == c.why }) {
			t.Errorf("%.90s: %s %+v, want %s", name, one.State, one.Why, c.why)
		}
	}
	// Each reason once, and all of them.
	one := only(t, with("hasTheWord", "some words here -not -these", "hasAttachment", "true")...)
	if got := fmt.Sprint(one.Why); got != "[{text some} {not not} {attachment }]" {
		t.Errorf("reasons: %s", got)
	}
}

func TestActions(t *testing.T) {
	one := only(t, "from", "a@example.com", "label", "Work/Bills", "shouldArchive", "true", "shouldStar", "true", "shouldAlwaysMarkAsImportant", "true",
		"shouldMarkAsRead", "true", "forwardTo", "b@example.com", "shouldNeverSpam", "true", "shouldTrash", "false")
	want := []rules.Action{{Type: rules.ActionAddLabel, Label: "Work/Bills"}, {Type: rules.ActionSkipInbox}, {Type: rules.ActionFlag}, {Type: rules.ActionMarkPriority}}
	if one.State != New || !slices.Equal(one.Actions, want) || !slices.Equal(one.LeftOut, []string{"shouldMarkAsRead", "forwardTo", "shouldNeverSpam"}) {
		t.Errorf("%+v", one)
	}
	if one.Name != "Gmail: from a@example.com" {
		t.Errorf("name: %q", one.Name)
	}
}

func TestPlanBesideWhatThereIs(t *testing.T) {
	work, mirrored := ulid.Make(), ulid.Make()
	labels := []Label{{ID: work, Name: "Work"}, {ID: mirrored, Name: "Bills", Atom: "bills_1"}}
	raw := feed(
		entry("from", "a@example.com", "label", "Work"),
		entry("from", "a@example.com", "label", "New", "shouldArchive", "true", "forwardTo", "x@example.com"), // the same conditions
		entry("from", "b@example.com", "label", "work", "shouldMarkAsRead", "true"),
		entry("from", "c@example.com", "label", "Bills"),
		entry("from", "d@example.com", "label", "new"),
		entry("hasTheWord", "hello", "label", "Never made"),
	)
	r := plan(t, raw, nil, labels)
	if r.Filters != 6 || len(r.Rules) != 5 || r.Rules[0].Filters != 2 || len(r.Rules[0].Actions) != 3 || !slices.Equal(r.Rules[0].LeftOut, []string{"forwardTo"}) {
		t.Fatalf("%+v", r)
	}
	if r.Rules[1].Actions[0].Label != "Work" || r.Rules[3].Actions[0].Label != "New" || !slices.Equal(r.NewLabels, []string{"New"}) {
		t.Errorf("labels: %+v, new %v", r.Rules, r.NewLabels)
	}

	// Once stored, a second look finds each of them, however a rule names its label,
	// whatever it is called now, and turned off or not.
	labels = append(labels, Label{ID: ulid.Make(), Name: "New"})
	stored := func() (have []rules.Rule) {
		for i, one := range r.Rules {
			if one.State != New {
				continue
			}
			h := rules.Rule{Name: one.Name, Conditions: one.Conditions, Enabled: i%2 == 0}
			for _, a := range one.Actions {
				for _, l := range labels {
					if a.Label == l.Name {
						if a.Label = l.ID.String(); l.Atom != "" {
							a.Label = l.Atom
						}
					}
				}
				h.Actions = append(h.Actions, a)
			}
			slices.Reverse(h.Actions)
			have = append(have, h)
		}
		return have
	}
	states := func(have []rules.Rule) (out []string) {
		again := plan(t, raw, have, labels)
		for _, one := range again.Rules {
			out = append(out, one.State)
		}
		if len(again.NewLabels) > 0 {
			t.Errorf("new labels again: %v", again.NewLabels)
		}
		return out
	}
	have := stored()
	have[1].Name = "My own name"
	for i, a := range have[0].Actions {
		if a.Type == rules.ActionSkipInbox {
			have[0].Actions[i].Type = rules.ActionArchive // another word for it
		}
	}
	if got := states(have); !slices.Equal(got, []string{Same, Same, Same, Same, Unfit}) {
		t.Errorf("again: %v", got)
	}
	// One the user changed stays as it is, and one for a kind of mail is another rule.
	have = stored()
	have[0].Actions = have[0].Actions[:1]
	have[1].Conditions = rules.Condition{All: []rules.Condition{{Field: "subject", Op: "contains", Value: "x"}}}
	have[2].Kind, have[2].Name = "personal", "Other"
	if got := states(have); !slices.Equal(got, []string{Taken, Taken, New, Same, Unfit}) {
		t.Errorf("changed: %v", got)
	}
}

func TestLongFiltersHaveNamesOfTheirOwn(t *testing.T) {
	long := strings.Repeat("ä@example.com OR ", 30)
	raw := feed(entry("from", long+"a@example.com", "shouldStar", "true"), entry("from", long+"b@example.com", "shouldStar", "true"))
	r := plan(t, raw, nil, nil)
	if r.Rules[0].Name == r.Rules[1].Name || r.Rules[1].State != New || len([]rune(r.Rules[0].Name)) > maxName {
		t.Errorf("%q, %q", r.Rules[0].Name, r.Rules[1].Name)
	}
}

func TestFiles(t *testing.T) {
	whole := feed(entry("from", "a@example.com", "shouldStar", "true"))
	for name, raw := range map[string]string{
		"nothing": "", "words": "hello", "a page": "<html><body>hi</body></html>", "cut short": string(whole[:len(whole)-20]),
		"another encoding": `<?xml version="1.0" encoding="UTF-16"?><feed></feed>`,
		"an entity":        `<!DOCTYPE feed [<!ENTITY x SYSTEM "file:///etc/passwd">]><feed><entry><property name="from" value="&x;"/></entry></feed>`,
		"deep":             "<feed>" + strings.Repeat("<a>", 1000) + strings.Repeat("</a>", 1000) + "</feed>", "two": "<feed></feed><feed></feed>",
		"properties": "<feed><entry>" + func() string {
			var b strings.Builder
			for i := range 200 {
				fmt.Fprintf(&b, `<property name="p%d" value="x"/>`, i)
			}
			return b.String()
		}() + "</entry></feed>",
	} {
		if r, err := Plan([]byte(raw), nil, nil); !errors.Is(err, ErrNotFilters) {
			t.Errorf("%s: %+v, %v", name, r, err)
		}
	}
	if r, err := Plan(feed(), nil, nil); err != nil || r.Filters != 0 {
		t.Errorf("no filters: %+v, %v", r, err)
	}
	// The form that other programs write.
	r := plan(t, []byte(`<?xml version="1.0"?><atom:feed xmlns:apps="http://schemas.google.com/apps/2006" xmlns:atom="http://www.w3.org/2005/Atom">
		<atom:entry><atom:category term="filter"/><atom:title>Mail Filter</atom:title><atom:content></atom:content>
		<apps:property name="from" value="a@example.com"/><apps:property name="shouldStar" value="true"></apps:property></atom:entry></atom:feed>`), nil, nil)
	if len(r.Rules) != 1 || r.Rules[0].State != New {
		t.Errorf("%+v", r)
	}
}

// What a hostile file can cost.
func TestBounds(t *testing.T) {
	many := func(n int, props ...string) []byte { return feed(strings.Repeat(entry(props...), n)) }
	if _, err := Plan(many(MaxFilters+1, "from", "a@example.com"), nil, nil); !errors.Is(err, ErrTooMany) {
		t.Errorf("too many filters: %v", err)
	}
	if _, err := Plan(many(50, "subject", strings.Repeat("a ", maxLeaves)), nil, nil); !errors.Is(err, ErrTooMany) {
		t.Errorf("too many conditions: %v", err)
	}
	for name, raw := range map[string][]byte{
		"OR":     many(200, "subject", strings.Repeat("OR ", maxBox/3), "shouldStar", "true"),
		"quotes": many(200, "subject", strings.Repeat(`"`, maxBox), "shouldStar", "true"),
		"dashes": many(200, "subject", strings.Repeat("- ", maxBox/2), "shouldStar", "true"),
		"names":  many(MaxFilters, "from", strings.Repeat("a", 300), "shouldStar", "true"),
	} {
		began := time.Now()
		r, err := Plan(raw, nil, nil)
		if took := time.Since(began); took > 5*time.Second {
			t.Errorf("%s took %v", name, took)
		}
		if b, _ := json.Marshal(r); err == nil && len(b) > 4<<20 {
			t.Errorf("%s: a report of %d bytes", name, len(b))
		}
	}
}
