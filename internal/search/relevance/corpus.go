// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

// Class is the kind of question a query asks.
type Class string

const (
	// ClassAbout asks by meaning: no word of the query is in any message that
	// answers it.
	ClassAbout Class = "about"
	// ClassExact asks by a word, a sender or a subject that is in the answer.
	ClassExact Class = "exact"
	// ClassMixed has one word that is in the answers and others that are not.
	ClassMixed Class = "mixed"
)

// Classes lists the classes in report order.
var Classes = []Class{ClassAbout, ClassExact, ClassMixed}

// Message is one message of the corpus: real RFC 5322 bytes, so that it goes
// through the same parsing and indexing as delivered mail.
type Message struct {
	ID   ulid.ULID
	Date time.Time
	Raw  []byte

	// ref names the message for the judgements ("car/0", "car/reply",
	// "family/2", "statement/bluefin-card/3"); empty for one nothing refers to.
	ref string
}

// Query is one judged query.
type Query struct {
	Class Class
	// Cluster groups queries that share their answers. Two questions about one
	// subject are not two independent observations, so the confidence intervals
	// resample clusters and not queries.
	Cluster string
	Text    string
	// Judged grades the messages that answer it: 2 is about the subject, 1
	// mentions it. Every message not listed is not relevant.
	Judged map[ulid.ULID]int
}

// Corpus is the messages and the judged queries over them.
type Corpus struct {
	Messages []Message
	Queries  []Query
}

// corpusSeed fixes everything that is drawn at random. Changing it, or
// anything that is generated, changes Digest, and every recorded baseline has
// to be measured again.
var corpusSeed = [32]byte([]byte("mailroom search relevance corpus"))

var corpusStart = time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)

const (
	owner       = "Sam Rivers <sam@rivers.example>"
	corpusHours = 365 * 24
	// familyTopics is how many subjects one family letter mentions.
	familyTopics = 4
)

// Digest identifies the corpus: a hash over every message, query and judgement.
func (c Corpus) Digest() string {
	h := sha256.New()
	for _, m := range c.Messages {
		_, _ = fmt.Fprintf(h, "%s %d\n", m.ID, len(m.Raw))
		h.Write(m.Raw)
	}
	for _, q := range c.Queries {
		_, _ = fmt.Fprintf(h, "%s|%s|%s\n", q.Class, q.Cluster, q.Text)
		ids := make([]ulid.ULID, 0, len(q.Judged))
		for id := range q.Judged {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].Compare(ids[j]) < 0 })
		for _, id := range ids {
			_, _ = fmt.Fprintf(h, "%s=%d\n", id, q.Judged[id])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// builder collects messages before their ids and order are fixed.
type builder struct {
	rng  *rand.Rand
	seed *rand.ChaCha8
	msgs []Message
}

// NewCorpus builds the corpus. It is a pure function: the same bytes every time.
func NewCorpus() Corpus {
	src := rand.NewChaCha8(corpusSeed)
	b := &builder{rng: rand.New(src), seed: src}
	b.judged()
	b.distractors()

	// Order by date, so that neither an id nor an insertion position says which
	// subject a message belongs to.
	sort.SliceStable(b.msgs, func(i, j int) bool { return b.msgs[i].Date.Before(b.msgs[j].Date) })
	byRef := make(map[string]ulid.ULID)
	for i := range b.msgs {
		m := &b.msgs[i]
		m.ID = ulid.MustNew(ulid.Timestamp(m.Date), b.seed)
		if m.ref != "" {
			byRef[m.ref] = m.ID
		}
	}
	return Corpus{Messages: b.msgs, Queries: queries(byRef)}
}

func (b *builder) anyDate() time.Time {
	return corpusStart.Add(time.Duration(b.rng.IntN(corpusHours*60)) * time.Minute)
}

func (b *builder) add(ref string, at time.Time, m mail) {
	b.msgs = append(b.msgs, Message{ref: ref, Date: at, Raw: m.render(at, len(b.msgs))})
}

// judged writes the messages the queries are about: for every subject three
// letters and the owner's reply to the first, and family letters that each
// mention several subjects in passing.
func (b *builder) judged() {
	for _, t := range topics {
		for i, l := range t.letters {
			b.add(fmt.Sprintf("%s/%d", t.key, i), b.anyDate(), mail{
				from: address(l.from, l.addr), to: owner, subject: l.subject, text: l.body + "\n\n" + signature(l.from),
			})
		}
		first := t.letters[0]
		b.add(t.key+"/reply", b.anyDate(), mail{
			from: owner, to: address(first.from, first.addr), subject: "Re: " + first.subject,
			text: "Got it, thank you. That works for me.\n\nSam\n\n" + first.from + " wrote:\n" + quote(first.body),
		})
	}
	for n := 0; n*familyTopics < len(topics); n++ {
		var paras []string
		// Subjects far apart in the list share a letter, never neighbors.
		for i := n; i < len(topics); i += len(topics) / familyTopics {
			paras = append(paras, topics[i].mention)
		}
		b.add(fmt.Sprintf("family/%d", n), b.anyDate(), mail{
			from: "Aunt Philippa <philippa@rivers.example>", to: owner, subject: fmt.Sprintf("All our news, no. %d", n+1),
			text: "Dearest Sam,\n\n" + strings.Join(paras, "\n\n") + "\n\nWrite soon!\n\nPhilippa",
		})
	}
}

// queries resolves the hand-written questions to judged ones.
func queries(byRef map[string]ulid.ULID) []Query {
	id := func(ref string) ulid.ULID {
		v, ok := byRef[ref]
		if !ok {
			panic("relevance: a query is judged against a message that does not exist: " + ref)
		}
		return v
	}
	var out []Query
	for i, t := range topics {
		family := fmt.Sprintf("family/%d", i%(len(topics)/familyTopics))
		all := map[ulid.ULID]int{id(t.key + "/reply"): 1, id(family): 1}
		for n := range t.letters {
			all[id(fmt.Sprintf("%s/%d", t.key, n))] = 2
		}
		for _, q := range t.about {
			out = append(out, Query{ClassAbout, t.key, q, all})
		}
		for _, q := range t.mixed {
			out = append(out, Query{ClassMixed, t.key, q, all})
		}
		for _, l := range t.exact {
			judged := map[ulid.ULID]int{}
			for _, n := range l.letters {
				judged[id(fmt.Sprintf("%s/%d", t.key, n))] = 2
			}
			if l.reply {
				judged[id(t.key+"/reply")] = 1
			}
			if l.mention {
				judged[id(family)] = 1
			}
			out = append(out, Query{ClassExact, t.key, l.q, judged})
		}
	}
	// One particular statement among twelve that differ by a month and an amount.
	for i, s := range statementIssuers {
		for _, month := range []time.Month{time.March, time.October} {
			out = append(out, Query{
				ClassExact, "statement-" + s.slug,
				fmt.Sprintf("from:%s %s", s.addr(), strings.ToLower(month.String())),
				map[ulid.ULID]int{id(statementRef(i, month)): 2},
			})
		}
	}
	return out
}

// mail is a message before it is rendered.
type mail struct {
	from, to, subject string
	text              string
	html              string   // adds a text/html alternative
	headers           []string // extra header lines
}

// render writes RFC 5322 bytes. Every value that a mail program would draw at
// random (the Message-ID, the MIME boundary) is derived from n instead, because
// the corpus has to be the same bytes each time.
func (m mail) render(at time.Time, n int) []byte {
	var b bytes.Buffer
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\r\n", a...) }
	line("From: %s", m.from)
	line("To: %s", m.to)
	line("Subject: %s", m.subject)
	line("Date: %s", at.Format(time.RFC1123Z))
	line("Message-ID: <m%05d@corpus.example>", n)
	line("MIME-Version: 1.0")
	for _, h := range m.headers {
		line("%s", h)
	}
	if m.html == "" {
		line("Content-Type: text/plain; charset=utf-8")
		line("")
		b.WriteString(crlf(wrap(m.text)))
		return b.Bytes()
	}
	boundary := fmt.Sprintf("=_part_%05d", n)
	line(`Content-Type: multipart/alternative; boundary="%s"`, boundary)
	line("")
	line("--%s", boundary)
	line("Content-Type: text/plain; charset=utf-8")
	line("")
	line("%s", crlf(wrap(m.text)))
	line("--%s", boundary)
	line("Content-Type: text/html; charset=utf-8")
	line("")
	line("%s", crlf(m.html))
	line("--%s--", boundary)
	return b.Bytes()
}

func address(name, addr string) string {
	if strings.ContainsAny(name, ".,&") {
		return `"` + name + `" <` + addr + ">"
	}
	return name + " <" + addr + ">"
}

// signature is the RFC 3676 section 4.3 form: "-- " on a line of its own.
func signature(name string) string { return "-- \n" + name }

// quote is the reply form of RFC 3676 section 4.5, wrapped before it is quoted
// as mail programs do.
func quote(s string) string {
	lines := strings.Split(wrap(s), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return strings.Join(lines, "\n")
}

// wrap breaks lines at 72 columns, leaving quoted lines and the signature
// separator as they are.
func wrap(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if len(l) <= 72 || strings.HasPrefix(l, ">") {
			out = append(out, l)
			continue
		}
		cur := ""
		for _, w := range strings.Fields(l) {
			if cur != "" && len(cur)+1+len(w) > 72 {
				out = append(out, cur)
				cur = ""
			}
			if cur != "" {
				cur += " "
			}
			cur += w
		}
		out = append(out, cur)
	}
	return strings.Join(out, "\n")
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }
