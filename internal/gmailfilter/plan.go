// SPDX-License-Identifier: AGPL-3.0-only

package gmailfilter

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/rules"
	"mailroom/internal/textcheck"
)

const (
	maxShown = 200 // of what a filter says, in a report
	maxName  = 100 // of a rule's name, in characters
	// maxAllLeaves is for the whole file: each rule is tested on each new message.
	maxAllLeaves = 20000
)

// What becomes of a filter.
const (
	New   = "new"   // it becomes a rule
	Same  = "same"  // a rule already does this
	Taken = "taken" // a rule has its name and does something else: the user changed it
	Unfit = "unfit" // it can't be a rule
)

// Label is one there is.
type Label struct {
	ID   ulid.ULID
	Name string
	Atom string // its IMAP keyword, which a rule can name it by
}

// Box is one thing a filter asks for or does, as the file has it.
type Box struct{ Name, Value string }

// Rule is what became of one filter, or of several with the same conditions.
type Rule struct {
	State   string
	Name    string
	Filters int   // how many filters it stands for
	Asks    []Box // the filter's conditions, in Gmail's words
	// The rest is empty for an Unfit one.
	Conditions rules.Condition
	Actions    []rules.Action // an addLabel names its label by name
	LeftOut    []string       // what the filter does and a rule can't: the file's names
	Why        []Reason       // only for an Unfit one
}

// Report is what a file does.
type Report struct {
	Filters   int
	Rules     []Rule
	NewLabels []string // the labels that the new rules need
}

// The order is the one they are shown in.
var asks = []struct{ name, field string }{
	{"from", rules.FieldFrom}, {"to", rules.FieldTo}, {"subject", rules.FieldSubject}, {"hasTheWord", fieldText},
}

var does = map[string]string{
	"shouldArchive": rules.ActionSkipInbox, "shouldStar": rules.ActionFlag, "shouldAlwaysMarkAsImportant": rules.ActionMarkPriority,
}

// What a filter can do and a rule can't.
var cannot = []string{
	"shouldTrash", "shouldMarkAsRead", "forwardTo", "shouldNeverSpam", "shouldNeverMarkAsImportant", "smartLabelToApply", "cannedResponse",
}

// Properties that say nothing: Gmail writes the unit of a size into every filter, and
// Mailroom has no chats.
var nothing = []string{"sizeOperator", "sizeUnit", "excludeChats"}

// Plan reads a file and says what each filter becomes, beside the rules and labels
// there are. It changes nothing.
func Plan(raw []byte, have []rules.Rule, labels []Label) (Report, error) {
	filters, err := read(raw)
	if err != nil {
		return Report{}, err
	}
	r := Report{Filters: len(filters)}
	byConditions := map[string]int{}
	leaves := 0
	for _, f := range filters {
		one, n := convert(f)
		if leaves += n; leaves > maxAllLeaves {
			return Report{}, ErrTooMany
		}
		if one.State == Unfit {
			r.Rules = append(r.Rules, one)
			continue
		}
		// Gmail gives a filter one label. For two there are two filters.
		k := key(one.Conditions)
		if i, ok := byConditions[k]; ok {
			had := &r.Rules[i]
			had.Filters++
			had.Actions = union(had.Actions, one.Actions)
			had.LeftOut = union(had.LeftOut, one.LeftOut)
			continue
		}
		byConditions[k] = len(r.Rules)
		r.Rules = append(r.Rules, one)
	}
	compare(&r, have, labels)
	return r, nil
}

func union[T comparable](a, b []T) []T {
	for _, v := range b {
		if !slices.Contains(a, v) {
			a = append(a, v)
		}
	}
	return a
}

func convert(f filter) (out Rule, leaves int) {
	out = Rule{State: New, Filters: 1}
	var (
		p     parser
		parts []rules.Condition
		known = map[string]bool{"label": true, "doesNotHaveTheWord": true, "hasAttachment": true, "size": true}
	)
	show := func(name string) { out.Asks = append(out.Asks, Box{name, clip(f[name], maxShown)}) }
	for _, a := range asks {
		known[a.name] = true
		if text := f[a.name]; text != "" {
			show(a.name)
			parts = append(parts, p.parse(text, a.field))
		}
	}
	if text := f["doesNotHaveTheWord"]; text != "" {
		show("doesNotHaveTheWord")
		p.no(WhyNot, text)
	}
	if f["hasAttachment"] != "" {
		show("hasAttachment")
		p.no(WhyAttachment, "")
	}
	if f["size"] != "" && f["size"] != "0" {
		show("size")
		p.no(WhySize, "")
	}

	if name := textcheck.SanitizeName(f["label"]); name != "" {
		out.Actions = append(out.Actions, rules.Action{Type: rules.ActionAddLabel, Label: name})
	}
	for _, name := range []string{"shouldArchive", "shouldStar", "shouldAlwaysMarkAsImportant"} {
		known[name] = true
		if f[name] != "" {
			out.Actions = append(out.Actions, rules.Action{Type: does[name]})
		}
	}
	for _, name := range cannot {
		known[name] = true
		if f[name] != "" {
			out.LeftOut = append(out.LeftOut, name)
		}
	}
	for _, name := range nothing {
		known[name] = true
	}
	// It may be a condition, so the filter can't be said to be understood.
	var unknown []string
	for name := range f {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	for _, name := range unknown {
		p.no(WhyUnknown, name)
	}
	if len(out.Asks) == 0 && len(p.why) == 0 {
		p.no(WhyEmpty, "")
	}
	if len(out.Actions) == 0 {
		p.no(WhyNoAction, "")
	}
	if len(p.why) > 0 {
		out.State, out.Actions = Unfit, nil
		out.Why = p.why
		return out, p.leaves
	}
	out.Conditions = join(parts, false)
	if out.Conditions.Field != "" {
		// The editor starts with a group, as every rule made in it does.
		out.Conditions = rules.Condition{All: []rules.Condition{out.Conditions}}
	}
	out.Name = nameOf(out.Asks)
	return out, p.leaves
}

// nameOf is the same for the same filter each time, so that a rule the user changed is
// known again.
func nameOf(asks []Box) string {
	parts := make([]string, len(asks))
	for i, a := range asks {
		parts[i] = a.Value
		if a.Name != "hasTheWord" {
			parts[i] = a.Name + " " + a.Value
		}
	}
	return "Gmail: " + clip(strings.Join(strings.Fields(textcheck.SanitizeName(strings.Join(parts, ", "))), " "), maxName-len("Gmail: "))
}

// clip never returns a part of the file's own memory: a report outlives the file.
func clip(s string, most int) string {
	if utf8.RuneCountInString(s) <= most {
		return strings.Clone(s)
	}
	return string([]rune(s)[:most-1]) + "…"
}

func key(c rules.Condition) string {
	b, _ := json.Marshal(c) // of strings only
	return string(b)
}

// compare finds the rules that are there already. Names come last: which rule a filter
// is, its content says.
func compare(r *Report, have []rules.Rule, labels []Label) {
	ids := map[string]string{} // what a rule can call a label, to its id
	folded := map[string]string{}
	for _, l := range labels {
		id := l.ID.String()
		folded[strings.ToLower(l.Name)] = l.Name
		for _, s := range []string{id, l.Atom, l.Name} {
			if s != "" {
				ids[s] = id
			}
		}
	}
	whole := func(c rules.Condition, as []rules.Action) string {
		out := make([]string, 0, len(as))
		for _, a := range as {
			kind, label := a.Type, a.Label
			if kind == rules.ActionArchive {
				kind = rules.ActionSkipInbox
			}
			if id := ids[label]; id != "" {
				label = id
			}
			out = append(out, kind+" "+label)
		}
		slices.Sort(out)
		b, _ := json.Marshal(slices.Compact(out))
		return key(c) + string(b)
	}
	same, names := map[string]string{}, map[string]bool{}
	for _, h := range have {
		names[h.Name] = true
		if !h.KindBound() {
			same[whole(h.Conditions, h.Actions)] = h.Name
		}
	}
	given := map[string]bool{}
	for i := range r.Rules {
		one := &r.Rules[i]
		if one.State == Unfit {
			continue
		}
		for j, a := range one.Actions {
			// Gmail has no two labels that differ only in their capitals.
			if name, ok := folded[strings.ToLower(a.Label)]; ok && a.Label != "" && ids[a.Label] == "" {
				one.Actions[j].Label = name
			}
		}
		one.Actions = union(nil, one.Actions)
		if name, ok := same[whole(one.Conditions, one.Actions)]; ok {
			one.State, one.Name = Same, name
			continue
		}
		// Two long filters of one file can have one name.
		base := one.Name
		for n := 2; given[one.Name]; n++ {
			one.Name = fmt.Sprintf("%s (%d)", base, n)
		}
		given[one.Name] = true
		if names[one.Name] {
			one.State = Taken
			continue
		}
		for j, a := range one.Actions {
			if a.Label == "" || ids[a.Label] != "" {
				continue
			}
			// One that comes twice with other capitals is one label.
			if n := slices.IndexFunc(r.NewLabels, func(s string) bool { return strings.EqualFold(s, a.Label) }); n >= 0 {
				one.Actions[j].Label = r.NewLabels[n]
				continue
			}
			r.NewLabels = append(r.NewLabels, a.Label)
		}
	}
}
