// SPDX-License-Identifier: AGPL-3.0-only

package gmailprobe

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// State is how far a question got.
type State string

// The states a finding can end in.
const (
	StateAnswered   State = "ANSWERED"
	StatePartial    State = "PARTIAL"
	StateNeedsWrite State = "NEEDS --write"
	StateNotMeasure State = "NOT MEASURED"
	StateFailed     State = "FAILED"
	StateNotReached State = "NOT REACHED"
)

// Finding is one question's section: the answer, the evidence that justifies
// it, and the bound on what it proves.
type Finding struct {
	Q        int
	Title    string
	State    State
	Answer   []string
	Evidence []string
	Bound    []string
}

func (f *Finding) answer(format string, a ...any) {
	f.Answer = append(f.Answer, fmt.Sprintf(format, a...))
}
func (f *Finding) evidence(format string, a ...any) {
	f.Evidence = append(f.Evidence, fmt.Sprintf(format, a...))
}
func (f *Finding) bound(format string, a ...any) {
	f.Bound = append(f.Bound, fmt.Sprintf(format, a...))
}

// KV is one line of the machine-readable summary.
type KV struct{ Key, Value string }

// Report is everything the probe found.
type Report struct {
	Address string
	// WriteMode is whether the write path was asked for.
	WriteMode bool
	ProbeID   string

	Findings []*Finding

	// Cleaned and LeftBehind are what the probe removed and what it could not
	// (or, by design, did not) remove.
	Cleaned    []string
	LeftBehind []string

	// Aborted is why the write path stopped early, "" when it ran to the end
	// (or was never asked to run).
	Aborted string

	// BytesRead is what the probe's connection downloaded, -1 when it was not
	// counted.
	BytesRead int64

	Summary []KV
}

// finding returns question q's section, creating it on first use. The titles
// are fixed so a question that is never reached still prints.
func (r *Report) finding(q int) *Finding {
	for _, f := range r.Findings {
		if f.Q == q {
			return f
		}
	}
	f := &Finding{Q: q, Title: titles[q], State: StateNotReached}
	r.Findings = append(r.Findings, f)
	sort.Slice(r.Findings, func(i, j int) bool { return r.Findings[i].Q < r.Findings[j].Q })
	return f
}

func (r *Report) sum(key, value string) {
	for i := range r.Summary {
		if r.Summary[i].Key == key {
			r.Summary[i].Value = value
			return
		}
	}
	r.Summary = append(r.Summary, KV{key, value})
}

// Summary returns the value recorded under key ("" if none).
func (r *Report) SummaryValue(key string) string {
	for _, kv := range r.Summary {
		if kv.Key == key {
			return kv.Value
		}
	}
	return ""
}

var titles = map[int]string{
	1: "CONDSTORE / QRESYNC after authentication, and All Mail's HIGHESTMODSEQ",
	2: "Does a label change bump the message's MODSEQ and the mailbox's HIGHESTMODSEQ",
	3: "Does STORE +X-GM-LABELS create a label; how is it listed; does Gmail normalise names",
	4: "CREATE, RENAME and DELETE of a label: replies, and what happens to the message",
	5: "System labels LIST shows, with SPECIAL-USE attributes; the count of user labels",
	6: "MOVE to and from Trash; Sent and Drafts in All Mail; system/user name collisions",
	7: "SMTP: does Gmail rewrite a From that is not a configured send-as alias",
	8: "The consumer download limit, and what the probe itself downloaded",
	9: "One STORE for many messages: how long a label add, read-back and remove take for 10 to 1000 messages",
}

// Write renders the report: a header, one section per question, the cleanup
// record and the machine-readable summary.
func (r *Report) Write(w io.Writer) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	mode := "READ-ONLY (no --write: nothing was created, changed or sent)"
	if r.WriteMode {
		mode = "WRITE (only objects the probe created: one message, its labels)"
	}
	p("Mailroom Gmail probe")
	p("account: %s", r.Address)
	p("mode:    %s", mode)
	if r.ProbeID != "" {
		p("probe:   %s", r.ProbeID)
	}
	p("")
	for q := 1; q <= len(titles); q++ {
		f := r.finding(q)
		p("== Q%d. %s ==", f.Q, f.Title)
		p("STATE: %s", f.State)
		section := func(name string, lines []string) {
			if len(lines) == 0 {
				return
			}
			p("%s:", name)
			for _, l := range lines {
				p("  %s", l)
			}
		}
		section("ANSWER", f.Answer)
		section("EVIDENCE", f.Evidence)
		section("BOUND", f.Bound)
		p("")
	}
	p("== CLEANUP ==")
	if !r.WriteMode {
		p("  nothing to clean: read-only run")
	} else {
		for _, l := range r.Cleaned {
			p("  cleaned: %s", l)
		}
		if len(r.Cleaned) == 0 {
			p("  cleaned: nothing")
		}
		for _, l := range r.LeftBehind {
			p("  LEFT BEHIND: %s", l)
		}
		if len(r.LeftBehind) == 0 {
			p("  left behind: nothing")
		}
	}
	if r.Aborted != "" {
		p("  the write path stopped early: %s", r.Aborted)
	}
	p("")
	p("== SUMMARY (machine-readable; paste into ADR-047) ==")
	p("gmail_probe.version=1")
	p("gmail_probe.mode=%s", map[bool]string{true: "write", false: "read-only"}[r.WriteMode])
	for _, kv := range r.Summary {
		p("gmail_probe.%s=%s", kv.Key, strings.ReplaceAll(kv.Value, "\n", " "))
	}
}
