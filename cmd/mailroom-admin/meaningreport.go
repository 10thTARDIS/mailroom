// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/config"
	"mailroom/internal/crypto"
	"mailroom/internal/embed"
	"mailroom/internal/mime"
	"mailroom/internal/pgpmail"
	"mailroom/internal/search"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin meaning-report [--user-id <id>] [--workers N]` says what search by
// meaning (ADR-067, #351) costs and reaches, for an operator who is about to turn it
// on, and how far it is when it is on. READ-ONLY, and there is no --apply:
// MAILROOM_SEARCH_BY_MEANING is what turns it on.
//
// It reads every message, so it takes minutes for a large mailbox. It prints counts
// only: no addresses, subjects, ids or text.
func runMeaningReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("meaning-report", flag.ContinueOnError)
	userFlag := fs.String("user-id", "", "one user id (default: every active user)")
	workers := fs.Int("workers", min(4, runtime.NumCPU()), "how many messages to read at the same time")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *workers < 1 {
		return fmt.Errorf("meaning-report: --workers must be at least 1")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("meaning-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, err := parseUserID(*userFlag)
		if err != nil {
			return err
		}
		users = []ulid.ULID{u}
	}
	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return err
	}
	content := search.NewBlobContent(blobs, func(ctx context.Context, userID ulid.ULID) ([]byte, error) {
		master, err := d.keys.MasterKey(ctx)
		if err != nil {
			return nil, err
		}
		defer crypto.Zero(master)
		return crypto.DeriveKey(master, userID[:], syncrunner.MailBlobInfoV1)
	})

	// Not a reason to stop: everything but the time can be said without it.
	var model embed.Embedder
	loaded, modelErr := embed.Load(d.cfg.SearchModelDir)
	if modelErr == nil {
		model = loaded
	}
	printMeaningSetup(os.Stdout, d.cfg, modelErr)
	if len(users) == 0 {
		fmt.Println("\nThere are no active users, so there is nothing to report.")
	}
	src := search.NewStoreSource(d.store)
	for i, u := range users {
		r, err := search.ReportMeaning(ctx, src, content, model, textIsEncrypted, u, *workers)
		if err != nil {
			return fmt.Errorf("meaning-report: %w", err)
		}
		have, err := search.ReadMeaningIndex(d.cfg.SearchRoot, u)
		if err != nil {
			return fmt.Errorf("meaning-report: %w", err)
		}
		head, err := src.EmailState(ctx, u)
		if err != nil {
			return fmt.Errorf("meaning-report: %w", err)
		}
		fmt.Printf("\nUser %d of %d\n", i+1, len(users))
		printMeaningReport(os.Stdout, r, have, head-have.Cursor, model)
	}
	return nil
}

// textIsEncrypted reports whether a message's text is inside encryption.
func textIsEncrypted(raw []byte) bool {
	msg, err := mime.ParseBytes(raw)
	if err != nil || msg == nil {
		return false
	}
	s := pgpmail.Detect(msg)
	return s.PGPMIMEEncrypted || s.PGPInlineMessage || s.SMIMEEncrypted
}

func printMeaningSetup(w io.Writer, cfg *config.Config, modelErr error) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	on := "off"
	if cfg.SearchByMeaning {
		on = "on"
	}
	p("Search by meaning\n")
	p("  setting (%s): %s\n", config.EnvSearchByMeaning, on)
	if modelErr != nil {
		p("  model: NOT USABLE, so it can't be on: %v\n", modelErr)
	} else {
		p("  model: loads, and is the expected one\n")
	}
	if cfg.SearchDisabled {
		p("  ⚠ search itself is off (%s), so this is too\n", config.EnvSearchDisabled)
	}
	p("  It understands English. This report can't tell which mail is in another language.\n")
}

// printMeaningReport is one user's part. Apart from the command, so that a test can
// read the text without a database.
func printMeaningReport(w io.Writer, r search.MeaningReport, have search.MeaningIndex, behind int64, model embed.Embedder) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	p("  messages read                          %d\n", r.Messages)

	p("\n  Less to go on, by reason\n")
	p("    encrypted: only the subject          %d\n", r.Encrypted)
	p("    no text: only the subject            %d\n", r.NoBody)
	p("    file unreadable: subject and preview %d\n", r.Unreadable)
	p("    no subject or text: never found      %d\n", r.Empty)
	p("  Attachments are never used for this. Ordinary search still finds their words.\n")

	p("\n  By pieces of about 500 characters\n")
	for n, count := range r.ByPieces {
		if n > 0 {
			p("    %d                                    %d\n", n, count)
		}
	}
	p("    longer than that: the rest is unused %d\n", r.Longer)

	p("\n  Cost\n")
	p("    disk, in the search volume           %s\n", humanBytes(r.Bytes))
	if model == nil {
		p("    time to make the vectors             unknown without the model\n")
	} else {
		p("    time to make the vectors             %s on one thread\n", r.Took.Round(100*time.Millisecond))
	}
	p("    The search index is made again as well, which takes longer than that. The old\n")
	p("    one is used until the new one is ready, so for a while there are two.\n")

	p("\n  In the index now\n")
	switch {
	case !have.Exists:
		p("    there is no search index for this user yet\n")
	case !have.Rebuilt:
		p("    a new index is being made\n")
	}
	if have.Model == "" {
		p("    nothing for search by meaning\n")
		return
	}
	p("    made with                            %s\n", have.Model)
	if model != nil && search.MeaningModel(model) != have.Model {
		p("    this version makes them in another way: they will be made again\n")
	}
	p("    messages found by meaning            %d of %d\n", have.Messages, r.Messages-r.Empty)
	p("    changes not in the index yet         %d\n", behind)
}
