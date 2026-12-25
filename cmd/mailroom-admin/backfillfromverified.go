// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/crypto"
	"mailroom/internal/ingest"
	"mailroom/internal/mime"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin backfill-from-verified [--apply] [--user <id>] [--batch N]` fills
// messages.from_verified (migration 00129, #343) for mail from before it, with the
// rule ingest uses. Without it that mail shows no contact photo in the message list.
//
// It reports by default. The report and --apply walk the same loop. A message whose
// bytes can't be read stays unfilled and is counted. A second run changes nothing.

type fromVerifiedAgg struct {
	users, candidates, verified, not, unreadable, written int
}

func runBackfillFromVerified(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("backfill-from-verified", flag.ContinueOnError)
	userFlag := fs.String("user", "", "restrict to one user id (default: every active user)")
	apply := fs.Bool("apply", false, "write the answers (default: report what would be written)")
	batch := fs.Int("batch", backfillRecipientsBatch, "messages per batch (one short transaction each)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *batch < 1 {
		return fmt.Errorf("backfill-from-verified: --batch must be at least 1")
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("backfill-from-verified: list users: %w", err)
	}
	if *userFlag != "" {
		u, err := ulid.Parse(*userFlag)
		if err != nil {
			return fmt.Errorf("backfill-from-verified: parse --user: %w", err)
		}
		users = []ulid.ULID{u}
	}
	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return err
	}
	trusted, err := trustedAuthservEntries()
	if err != nil {
		return err
	}
	master, err := d.keys.MasterKey(ctx)
	if err != nil {
		return fmt.Errorf("backfill-from-verified: master key: %w", err)
	}
	defer crypto.Zero(master)
	total := fromVerifiedAgg{users: len(users)}
	for _, uid := range users {
		dek, err := crypto.DeriveKey(master, uid[:], syncrunner.MailBlobInfoV1)
		if err != nil {
			return fmt.Errorf("backfill-from-verified: derive mail dek: %w", err)
		}
		read := func(ctx context.Context, hash []byte) ([]byte, error) {
			return readMailBlob(ctx, blobs, uid, dek, hash)
		}
		err = backfillFromVerified(ctx, d.store, uid, read, trusted, *apply, *batch, &total)
		crypto.Zero(dek)
		if err != nil {
			return err
		}
	}
	printFromVerified(os.Stdout, total, *apply)
	return nil
}

func backfillFromVerified(ctx context.Context, st *store.Store, userID ulid.ULID, read rawReader, trusted []string, apply bool, batch int, agg *fromVerifiedAgg) error {
	var after ulid.ULID
	for {
		var cands []store.FromVerifiedCandidate
		var local map[ulid.ULID]store.LocalDKIM
		if err := st.UserTx(ctx, userID, func(tx *store.UserTx) (err error) {
			if cands, err = tx.MessagesMissingFromVerified(ctx, after, batch); err != nil {
				return err
			}
			ids := make([]ulid.ULID, len(cands))
			for i, c := range cands {
				ids[i] = c.ID
			}
			local, err = tx.LocalDKIMFor(ctx, ids)
			return err
		}); err != nil {
			return fmt.Errorf("backfill-from-verified: %w", err)
		}
		var yes, no []ulid.ULID
		for _, c := range cands {
			after = c.ID
			agg.candidates++
			raw, err := read(ctx, c.ContentHash)
			if err != nil {
				agg.unreadable++
				continue
			}
			parsed, err := mime.ParseBytes(raw)
			if err != nil || parsed == nil {
				agg.unreadable++
				continue
			}
			var mine *store.LocalDKIM
			if v, ok := local[c.ID]; ok {
				mine = &v
			}
			if ingest.FromVerified(c.FromAddress, parsed, trusted, c.TrustTime, mine) {
				yes = append(yes, c.ID)
			} else {
				no = append(no, c.ID)
			}
		}
		agg.verified += len(yes)
		agg.not += len(no)
		if apply {
			wrote := 0
			if err := st.UserTx(ctx, userID, func(tx *store.UserTx) error {
				a, err := tx.FillFromVerified(ctx, yes, true)
				if err != nil {
					return err
				}
				b, err := tx.FillFromVerified(ctx, no, false)
				wrote = a + b
				return err
			}); err != nil {
				return fmt.Errorf("backfill-from-verified: write batch: %w", err)
			}
			agg.written += wrote
		}
		if len(cands) < batch {
			return nil
		}
	}
}

func printFromVerified(w io.Writer, a fromVerifiedAgg, apply bool) {
	say := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format, args...) }
	say("\n=== backfill-from-verified ===\n")
	say("  users examined                       %d\n", a.users)
	say("  messages without an answer           %d\n", a.candidates)
	say("    the sender was vouched for         %d\n", a.verified)
	say("    was not, or nobody knows           %d\n", a.not)
	say("    unreadable (left as they are)      %d\n", a.unreadable)
	switch {
	case a.candidates == 0:
		say("  Nothing to do: every message has an answer.\n")
	case !apply:
		say("  REPORT ONLY. Nothing was written. Run again with --apply.\n")
	default:
		say("  written                              %d\n", a.written)
	}
	if a.verified == 0 && a.candidates > a.unreadable {
		say("  No sender was vouched for. Is MAILROOM_AUTHSERV_IDS set?\n")
	}
}
