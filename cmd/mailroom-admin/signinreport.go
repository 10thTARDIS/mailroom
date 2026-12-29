// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/kind"
	"mailroom/internal/store"
)

// signInRow is one recognized message.
type signInRow struct {
	from, subject string
	bulk          bool
	verdict       store.SignInVerdict
}

// `mailroom-admin signin-report` (#628): which mail is recognized as a sign-in code or
// link, and how much of it would be important on arrival. READ-ONLY. Counts only, unless
// the owner of the mailbox asks for samples.
func runSignInReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("signin-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	days := fs.Int("days", 365, "mail that arrived in the last N days (0: all mail)")
	samples := fs.Int("samples", 0, "also print the senders and subjects of the newest N")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	if *days < 0 || *samples < 0 {
		return errors.New("signin-report: --days and --samples can't be negative")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	var after ulid.ULID
	if *days > 0 {
		// A message's id holds when Mailroom made it, which is when it arrived here.
		if err := after.SetTime(ulid.Timestamp(time.Now().AddDate(0, 0, -*days))); err != nil {
			return fmt.Errorf("signin-report: %w", err)
		}
	}
	scanned := 0
	var found []signInRow
	if err := d.store.UserReadTx(ctx, userID, func(tx *store.UserTx) error {
		for {
			page, e := tx.MessageTabFactsAfter(ctx, after, 2000)
			if e != nil || len(page) == 0 {
				return e
			}
			for _, m := range page {
				scanned++
				if !kind.SignIn(m.Facts) {
					continue
				}
				v, e := tx.SignInVerdict(ctx, m.ID)
				if e != nil {
					return e
				}
				found = append(found, signInRow{from: m.Facts.FromAddress, subject: m.Facts.Subject,
					bulk: m.Facts.ListID != "" || m.Facts.ListUnsubscribe != "", verdict: v})
			}
			after = page[len(page)-1].ID
		}
	}); err != nil {
		return fmt.Errorf("signin-report: %w", err)
	}
	printSignInReport(os.Stdout, scanned, found, *samples)
	return nil
}

func printSignInReport(w io.Writer, scanned int, found []signInRow, samples int) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	senders := map[string]bool{}
	bulk, unverified, warned, stranger, declined, raised := 0, 0, 0, 0, 0, 0
	for _, r := range found {
		senders[strings.ToLower(r.from)] = true
		if r.bulk {
			bulk++
		}
		v := r.verdict
		v.Recent = true // the question is what happens on the day it arrives
		switch {
		case !v.Verified:
			unverified++
		case v.Warned:
			warned++
		case v.Stranger:
			stranger++
		case v.Declined:
			declined++
		case v.Important():
			raised++
		}
	}
	p("=== signin-report (#628): sign-in codes, sign-in links and password resets ===\n")
	p("  %d message(s) read, %d recognized, from %d sender(s)\n", scanned, len(found), len(senders))
	p("  %d of them came with a newsletter's headers\n\n", bulk)
	p("ON THE DAY THEY ARRIVE\n")
	p("  important                                   %6d\n", raised)
	p("  not: the sender was not confirmed           %6d\n", unverified)
	p("  not: a sender warning                       %6d\n", warned)
	p("  not: a link, and the address never wrote    %6d\n", stranger)
	p("  not: you ranked this sender's codes lower   %6d\n", declined)
	if samples == 0 {
		p("\nCounts only. --samples N prints senders and subjects, to judge whether these are codes.\n")
		return
	}
	p("\nTHE NEWEST %d (private: don't paste them anywhere public)\n", min(samples, len(found)))
	for i := len(found) - 1; i >= 0 && i >= len(found)-samples; i-- {
		p("  %q  %q\n", found[i].from, found[i].subject)
	}
}
