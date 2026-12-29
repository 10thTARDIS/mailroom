// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"fmt"
	"html"
	"math/rand/v2"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mime"
)

// notice is what a company puts under all of its mail.
const notice = "This message and any attachments are confidential and intended only for the person or entity to which they are addressed. " +
	"If you received it in error, please notify the sender and delete it from your system. Views expressed are those of the author " +
	"and do not necessarily represent those of the company. No liability is accepted for damage caused by viruses transmitted by " +
	"this email. Please consider the environment before printing. Registered office and company number are available on request."

// Everyday is the corpus with around each message what real mail has and the corpus
// leaves out (#608): earlier messages quoted below, other business before the point,
// notices, the long addresses of links, and the text a second time as HTML. The
// questions and their answers stay the same. What is put around a message comes only
// from messages that answer no question, or it would make more answers.
func Everyday(c Corpus, seed uint64) (Corpus, error) {
	answers := map[ulid.ULID]bool{}
	for _, q := range c.Queries {
		for id := range q.Judged {
			answers[id] = true
		}
	}
	parsed := make([]*mime.Message, len(c.Messages))
	var others []string
	for i, m := range c.Messages {
		p, err := mime.ParseBytes(m.Raw)
		if err != nil {
			return Corpus{}, fmt.Errorf("relevance: parse %s: %w", m.ID, err)
		}
		if parsed[i] = p; !answers[m.ID] {
			others = append(others, strings.TrimSpace(p.Text))
		}
	}

	r := rand.New(rand.NewPCG(seed, 608)) //nolint:gosec // the same corpus each time
	other := func() string { return others[r.IntN(len(others))] }
	out := Corpus{Queries: c.Queries, Messages: make([]Message, len(c.Messages))}
	for i, m := range c.Messages {
		text := strings.TrimSpace(parsed[i].Text)
		switch r.IntN(4) {
		case 0:
			for range 6 + r.IntN(8) {
				text += "\n\nOn Mon, 3 Mar 2025 at 10:12, Robin Reed wrote:\n" + quote(other())
			}
		case 1:
			var before strings.Builder
			for range 3 + r.IntN(9) {
				before.WriteString(other() + "\n\n")
			}
			text = before.String() + text
		case 2:
			text += strings.Repeat("\n\n"+notice, 3)
		}
		if r.IntN(2) == 0 {
			var b strings.Builder
			for line := range strings.SplitSeq(text, "\n") {
				b.WriteString(line + "\n")
				if line != "" {
					fmt.Fprintf(&b, "https://links.example/click?upn=%s\n", token(r, 120))
				}
			}
			text = b.String()
		}
		h := parsed[i].Header
		x := mail{from: h.Get("From"), to: h.Get("To"), subject: h.Subject(), text: text}
		for _, name := range []string{"List-Id", "List-Unsubscribe"} {
			if v := h.Get(name); v != "" {
				x.headers = append(x.headers, name+": "+v)
			}
		}
		if r.IntN(3) > 0 {
			x.html = "<html><body><p>" + strings.ReplaceAll(html.EscapeString(text), "\n", "<br>\n") + "</p></body></html>"
		}
		out.Messages[i] = m
		out.Messages[i].Raw = x.render(m.Date, i)
	}
	return out, nil
}

// token is a string like those in the addresses that count clicks.
func token(r *rand.Rand, n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.IntN(len(letters))]
	}
	return string(b)
}
