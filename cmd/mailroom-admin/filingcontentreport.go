// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/embed"
	"mailroom/internal/filingeval"
	"mailroom/internal/kind"
	"mailroom/internal/placement"
	"mailroom/internal/search"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin filing-content-report` (#377): would the TEXT of a message say where the
// user files it, when the sender is new and says nothing? READ-ONLY. It reads the mail
// the user filed and keeps nothing of it. Counts and area names only.
func runFilingContentReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("filing-content-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	weeks := fs.Int("weeks", 13, "how many weeks to replay: in each, what was filed before it teaches, and the first message of each new sender scores")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	if *weeks < 1 || *weeks > 104 {
		return errors.New("filing-content-report: --weeks must be from 1 to 104")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	var set filingeval.Set
	var names map[ulid.ULID]string
	if err := d.store.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		set, names, e = tx.FilingSet(ctx)
		return e
	}); err != nil {
		return fmt.Errorf("filing-content-report: %w", err)
	}
	content, err := mailContent(ctx, d)
	if err != nil {
		return err
	}
	var model embed.Embedder
	loaded, modelErr := embed.Load(d.cfg.SearchModelDir)
	if modelErr == nil {
		model = loaded
	}
	read, err := addContent(ctx, d.store, content, model, userID, set.Filings)
	if err != nil {
		return fmt.Errorf("filing-content-report: %w", err)
	}
	end := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
	return printFilingContentReport(os.Stdout, set, names, read, model != nil, end.AddDate(0, 0, -7**weeks), end)
}

// mailContent reads stored mail for a report.
func mailContent(ctx context.Context, d *deps) (search.Content, error) {
	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return nil, err
	}
	return search.NewBlobContent(blobs, func(ctx context.Context, userID ulid.ULID) ([]byte, error) {
		master, err := d.keys.MasterKey(ctx)
		if err != nil {
			return nil, err
		}
		defer crypto.Zero(master)
		return crypto.DeriveKey(master, userID[:], syncrunner.MailBlobInfoV1)
	}), nil
}

// contentRead counts what could be read.
type contentRead struct{ messages, encrypted, unreadable, attachmentsLeftOut int }

// addContent fills in what the models may know of each message.
func addContent(ctx context.Context, st *store.Store, content search.Content, model embed.Embedder, userID ulid.ULID, filings []filingeval.Filing) (contentRead, error) {
	const page = 200
	var out contentRead
	at := map[ulid.ULID]int{}
	ids := make([]ulid.ULID, len(filings))
	for i, f := range filings {
		at[f.Message], ids[i] = i, f.Message
	}
	src := search.NewStoreSource(st)
	for ids := range slices.Chunk(ids, page) {
		messages, err := src.Messages(ctx, userID, ids)
		if err != nil {
			return out, err
		}
		var clean map[ulid.ULID][]string
		if err := st.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
			var e error
			clean, e = tx.CleanAttachmentTypes(ctx, ids)
			return e
		}); err != nil {
			return out, err
		}
		for _, m := range messages {
			raw, err := content.Raw(ctx, userID, m.ContentHash)
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if err != nil {
				out.unreadable++
				raw = nil
			}
			out.messages++
			out.attachmentsLeftOut += len(m.Attachments) - len(clean[m.ID])
			c, encrypted, err := contentOf(ctx, m, raw, clean[m.ID], model)
			if err != nil {
				return out, err
			}
			if encrypted {
				out.encrypted++
			}
			filings[at[m.ID]].Content = c
		}
	}
	return out, nil
}

// contentOf is the one place that decides what of a message the models see. Of an
// encrypted message that is the subject, which was never encrypted. Of attachments it is
// the type, when a scan found them clean.
func contentOf(ctx context.Context, m search.Message, raw []byte, cleanTypes []string, model embed.Embedder) (c *filingeval.Content, encrypted bool, err error) {
	if textIsEncrypted(raw) || bytes.Contains(raw, []byte("-----BEGIN PGP MESSAGE-----")) {
		raw, m.Snippet, encrypted = nil, "", true
	}
	texts := search.Text(m, raw)
	var words []string
	for i, t := range texts {
		if i > 0 { // each piece starts with the subject
			t = strings.TrimPrefix(t, strings.TrimSpace(m.Subject))
		}
		for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) }) {
			if n := len([]rune(w)); n > 2 && n < 30 {
				words = append(words, w)
			}
		}
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(m.Subject), func(r rune) bool { return !unicode.IsLetter(r) }) {
		words = append(words, "subject:"+w)
	}
	for _, s := range kind.SubjectClasses(m.Subject) {
		words = append(words, "class:"+string(s))
	}
	for _, t := range cleanTypes {
		words = append(words, "attachment:"+t)
	}
	if m.ListID != "" || m.ListUnsubscribe != "" {
		words = append(words, "form:list")
	}
	c = &filingeval.Content{Terms: filingeval.NewTerms(words)}
	if model == nil || len(texts) == 0 {
		return c, encrypted, nil
	}
	vectors, err := model.Embed(ctx, texts)
	if err != nil {
		return nil, encrypted, err
	}
	sum := make([]float32, model.Dims())
	var length float64
	for _, v := range vectors {
		for i, x := range v {
			sum[i] += x
		}
	}
	for _, x := range sum {
		length += float64(x) * float64(x)
	}
	if length > 0 {
		for i := range sum {
			sum[i] /= float32(math.Sqrt(length))
		}
		c.Vector = sum
	}
	return c, encrypted, nil
}

func printFilingContentReport(w io.Writer, set filingeval.Set, names map[ulid.ULID]string, read contentRead, meaning bool, from, until time.Time) error {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	splits, later := set.NewSenderWeeks(from, until)
	p("=== filing-content-report (#377): would the text say where you file mail from a new sender? ===\n")
	p("counts and your area names only (no addresses, senders, subjects or words). Area names are yours: review them before pasting the output anywhere public.\n\n")

	asked, known := 0, 0
	for _, s := range splits {
		asked += len(s.Test)
	}
	if len(splits) > 0 {
		known = splits[0].Known
	}
	p("THE MAIL\n")
	p("  %d message(s) you filed into an area yourself\n", len(set.Filings))
	p("  read: %d · only the subject, because the text is encrypted: %d · only subject and preview, because the file can't be read: %d\n",
		read.messages, read.encrypted, read.unreadable)
	p("  attachments left out, because no scan found them clean: %d\n", read.attachmentsLeftOut)
	p("  replayed: %d week(s) from %s. In each, what you had filed by then teaches: %d filing(s) in the first week, %d in the last\n",
		len(splits), from.Format("2006-01-02"), len(splits[0].Train), len(splits[len(splits)-1].Train))
	p("  asked about: the first message of each new sender, %d in all\n", asked)
	p("  not asked about: %d later message(s) of those senders, and %d from senders and in conversations known in the first week\n", later, known)
	p("  LIMIT: only mail you filed has a known answer. Mail that was in the right place already is not here,\n" +
		"  so on all your new mail a model would look better than here, and so would doing nothing.\n\n")
	if asked == 0 {
		p("Nothing to score: 0 first messages of new senders, from %d filed in all. Try more --weeks.\n\nREPORT ONLY: nothing was written.\n", len(set.Filings))
		return nil
	}

	kinds := []struct {
		name string
		by   filingeval.By
	}{{"by its words", filingeval.ByWords}, {"by its meaning", filingeval.ByMeaning}, {"by both", filingeval.ByBoth}}
	if !meaning {
		kinds = kinds[:1]
		p("The model for search by meaning can't be loaded, so only words are compared.\n\n")
	}

	p("DOES THE MEASUREMENT WORK? (the same measurement where the answer is known)\n")
	ok := true
	for _, k := range kinds {
		c, err := filingeval.ControlsAll(splits, func() filingeval.Model { return &filingeval.Nearest{By: k.by} })
		if err != nil {
			return fmt.Errorf("filing-content-report: %w", err)
		}
		ok = ok && c.OK()
		p("  %-16s taught shuffled areas: %s (right %s, chance is %s) · taught the answers: %s (right %s, else %s)\n", k.name,
			c.Shuffled.Verdict, placementRatio(c.Shuffled.Got), placementRatio(c.Shuffled.Want),
			c.NoSplit.Verdict, placementRatio(c.NoSplit.Got), placementRatio(c.NoSplit.Want))
	}
	if !ok {
		p("\n  A CONTROL FAILED. Do not use the numbers below.\n")
	}

	run := func(m func() filingeval.Model) (filingeval.Result, error) {
		r, err := filingeval.EvaluateAll(splits, m)
		if err != nil {
			err = fmt.Errorf("filing-content-report: %w", err)
		}
		return r, err
	}
	table := func(title string, r filingeval.Result) {
		p("\n%s: right %d of %d answered, of %d asked\n", title, r.Right, r.Answered, r.Test)
		p("  %-20s %6s %8s %6s %6s %10s %6s  %s\n", "AREA", "FILED", "ANSWERS", "RIGHT", "WRONG", "PRECISION", "LCB95", "")
		for _, id := range byName(names, r.Areas) {
			a := r.Areas[id]
			word := "good enough to act on"
			switch {
			case a.Gate.Resolved == 0:
				word = "never named"
			case !a.Gate.Judged:
				word = fmt.Sprintf("too few to judge (%d needed)", placement.GateMinResolved)
			case a.Gate.Stopped:
				word = "not good enough to act on"
				if n, ok := filingeval.Needed(a.Right, a.Gate.Resolved); ok {
					word += fmt.Sprintf("; at this rate %d answers would be", n)
				}
			}
			p("  %-20s %6d %8d %6d %6d %10s %6s  %s\n", areaName(names, id), a.Filed, a.Gate.Resolved, a.Right, a.Wrong,
				placementRatio(a.Gate.Precision), placementRatio(a.Gate.LCB), word)
		}
	}
	p("\nIF IT ALWAYS ANSWERED\n")
	r, err := run(func() filingeval.Model { return &filingeval.Commonest{} })
	if err != nil {
		return err
	}
	p("  to compare: always the area you file the most senders into is right %d of %d\n", r.Right, r.Test)
	for _, k := range kinds {
		if r, err = run(func() filingeval.Model { return &filingeval.Nearest{By: k.by} }); err != nil {
			return err
		}
		table("  "+k.name, r)
	}
	p("\nIF IT ANSWERED ONLY WHERE ITS OWN PRACTICE SAYS IT IS RIGHT OFTEN ENOUGH\n")
	p("  (the same bar as learned sorting: at least %d answers, and a lower bound of %.2f)\n", placement.GateMinResolved, placement.GateMinLCB)
	for _, k := range kinds {
		if r, err = run(func() filingeval.Model { return &filingeval.Careful{By: k.by} }); err != nil {
			return err
		}
		if r.Answered == 0 {
			p("\n  %s: no answer. In no area and no week did its practice clear the bar (zero, from %d asked).\n", k.name, r.Test)
			continue
		}
		table("  "+k.name, r)
	}
	p("\nThree ways to compare are three chances to look good by luck. Trust one that clears the bar only when the others are near it.\n")
	p("\nREPORT ONLY: nothing was written.\n")
	return nil
}
