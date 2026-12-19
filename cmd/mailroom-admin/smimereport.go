// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"mailroom/internal/sieve"
	"net/mail"
	"sort"
	"strings"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/blob"
	"mailroom/internal/crypto"
	"mailroom/internal/mime"
	"mailroom/internal/store"
	"mailroom/internal/syncrunner"
)

// `mailroom-admin smime-report` — how much S/MIME is there (#323, step 0).
// Read-only: no --apply, nothing is decrypted, nothing is written.
//
// WHY BEFORE ANY S/MIME CODE. Whether S/MIME support is worth building depends
// on whether anyone writes to this mailbox with it. pgp-report folds S/MIME into
// two booleans; this report splits it by form, because "signed" and "encrypted"
// call for different work (verify-only vs key management).
//
// ⚠ ZERO IS AMBIGUOUS, so every user's section opens with how many messages
// were examined and how many could not be read or parsed. "0 S/MIME of 0
// examined" and "0 of 12,000" are different findings.
//
// ⚠ smime-type IS THE SENDER'S LABEL, not a verified fact (see internal/pgpmail/detect.go: an attacker can
// label enveloped-data "signed-data"). This report counts what the headers
// CLAIM, which is the right question for "how much is there"; it must not be
// used to decide what is safe to display.
//
// Only the MIME structure is read (the stored blob, parsed by the shipped
// parser) — never the CMS payload.
func runSMIMEReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("smime-report", flag.ContinueOnError)
	verbose := fs.Bool("verbose", false, "list the distinct S/MIME correspondent addresses (default: counts only)")
	userFlag := fs.String("user", "", "restrict the report to one user id (default: every active user)")
	batch := fs.Int("batch", 200, "message page size for the keyset scan")
	if err := fs.Parse(args); err != nil {
		return err
	}

	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("smime-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, perr := ulid.Parse(*userFlag)
		if perr != nil {
			return fmt.Errorf("smime-report: parse -user: %w", perr)
		}
		users = []ulid.ULID{u}
	}

	blobs, err := openBlobStore(ctx, d)
	if err != nil {
		return err
	}
	for _, uid := range users {
		master, err := d.keys.MasterKey(ctx)
		if err != nil {
			return fmt.Errorf("smime-report: master key: %w", err)
		}
		dek, err := crypto.DeriveKey(master, uid[:], syncrunner.MailBlobInfoV1)
		crypto.Zero(master)
		if err != nil {
			return fmt.Errorf("smime-report: derive mail dek: %w", err)
		}
		agg := newSMIMEAgg()
		err = smimeScanUser(ctx, d, blobs, uid, dek, *batch, agg)
		crypto.Zero(dek)
		if err != nil {
			return err
		}
		agg.print(fmt.Sprintf("user %s", uid), *verbose)
	}
	return nil
}

// smimeForms is what one message's MIME tree shows. A message can carry several
// (e.g. a signed message forwarded inside an enveloped one); each is a bool,
// so a form is counted at most once per message however many parts show it.
type smimeForms struct {
	Enveloped bool // application/pkcs7-mime, smime-type=enveloped-data
	SignedOp  bool // application/pkcs7-mime, smime-type=signed-data (opaque)
	OtherMIME bool // application/pkcs7-mime, any other or absent smime-type
	Detached  bool // multipart/signed; protocol=application/pkcs7-signature
}

func (f smimeForms) any() bool { return f.Enveloped || f.SignedOp || f.OtherMIME || f.Detached }

// classifySMIME walks the tree of one parsed message: its top level and every
// part below it. Embedded message/rfc822 trees are NOT followed, so a forwarded
// S/MIME message does not make the forwarder look like an S/MIME correspondent.
func classifySMIME(msg *mime.Message) smimeForms {
	var f smimeForms
	if msg == nil || msg.Structure == nil {
		return f
	}
	smimeWalk(msg.Structure, &f)
	return f
}

func smimeWalk(n *mime.Structure, f *smimeForms) {
	if n == nil {
		return
	}
	ct := strings.ToLower(strings.TrimSpace(n.ContentType))
	switch ct {
	case "application/pkcs7-mime", "application/x-pkcs7-mime":
		switch strings.ToLower(strings.TrimSpace(n.Params["smime-type"])) {
		case "enveloped-data":
			f.Enveloped = true
		case "signed-data":
			f.SignedOp = true
		default:
			f.OtherMIME = true
		}
	case "multipart/signed":
		switch strings.ToLower(strings.TrimSpace(n.Params["protocol"])) {
		case "application/pkcs7-signature", "application/x-pkcs7-signature":
			f.Detached = true
		}
	}
	for _, c := range n.SubParts {
		smimeWalk(c, f)
	}
}

type smimeAgg struct {
	examined   int
	unreadable int // blob read failed
	unparsable int // MIME parse failed

	smime      int // messages with at least one form
	enveloped  int
	signedOp   int
	otherMIME  int
	detached   int
	byYear     map[string]int
	senders    map[string]bool
	noFromAddr int // S/MIME messages with no From address to count
}

func newSMIMEAgg() *smimeAgg {
	return &smimeAgg{byYear: map[string]int{}, senders: map[string]bool{}}
}

// add tallies one parsed message. year is "" when no date is known.
func (a *smimeAgg) add(f smimeForms, from, year string) {
	if !f.any() {
		return
	}
	a.smime++
	if f.Enveloped {
		a.enveloped++
	}
	if f.SignedOp {
		a.signedOp++
	}
	if f.OtherMIME {
		a.otherMIME++
	}
	if f.Detached {
		a.detached++
	}
	if year == "" {
		year = "unknown"
	}
	a.byYear[year]++
	from = strings.ToLower(strings.TrimSpace(from))
	if from == "" {
		a.noFromAddr++
	} else {
		a.senders[from] = true
	}
}

// smimeMessageYear is the year of the message's Date header, falling back to
// the stored received time, then "".
func smimeMessageYear(msg *mime.Message, ref store.MessageAuthRef) string {
	if msg != nil {
		if t, err := mail.ParseDate(msg.Header.Get("Date")); err == nil {
			return fmt.Sprintf("%04d", t.UTC().Year())
		}
	}
	if !ref.ReceivedAt.IsZero() {
		return fmt.Sprintf("%04d", ref.ReceivedAt.UTC().Year())
	}
	return ""
}

// smimeScanUser walks one user's messages through UserTx (RLS-scoped) and
// tallies them into agg.
func smimeScanUser(ctx context.Context, d *deps, blobs blob.BlobStore, userID ulid.ULID, dek []byte, batch int, agg *smimeAgg) error {
	if batch <= 0 {
		batch = 200
	}
	var after ulid.ULID
	for {
		var page []store.MessageAuthRef
		if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
			var e error
			page, e = tx.MessageAuthRefsAfter(ctx, after, batch)
			return e
		}); err != nil {
			return fmt.Errorf("smime-report: walk messages: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		for _, ref := range page {
			after = ref.ID
			agg.examined++
			raw, err := readMailBlob(ctx, blobs, userID, dek, ref.ContentHash)
			if err != nil {
				agg.unreadable++
				d.log.Warn("smime-report: read blob failed", "message", ref.ID, "err", err)
				continue
			}
			msg, err := mime.ParseBytes(raw)
			if err != nil || msg == nil {
				agg.unparsable++
				continue
			}
			agg.add(classifySMIME(msg), ref.FromAddress, smimeMessageYear(msg, ref))
		}
	}
}

func (a *smimeAgg) print(label string, verbose bool) {
	rp("\n=== %s: S/MIME ===\n", label)
	rp("  messages examined                    %d\n", a.examined)
	rp("  could not be read or parsed          %d  (blob: %d, MIME: %d) — NOT examined\n",
		a.unreadable+a.unparsable, a.unreadable, a.unparsable)
	if a.examined == 0 {
		rp("  — no messages for this user; every count below is vacuous (0 of 0).\n")
	}
	if a.unreadable+a.unparsable > 0 {
		rp("  ⚠ every count below is a LOWER BOUND over what could be read.\n")
	}
	rp("  messages with any S/MIME form        %d\n", a.smime)
	rp("    pkcs7-mime enveloped-data (encrypted)   %d\n", a.enveloped)
	rp("    pkcs7-mime signed-data (opaque signed)  %d\n", a.signedOp)
	rp("    pkcs7-mime other / no smime-type        %d\n", a.otherMIME)
	rp("    multipart/signed pkcs7-signature        %d\n", a.detached)
	rp("  (a message with several forms counts once under each; forms are the sender's labels)\n")
	rp("  distinct S/MIME correspondents       %d\n", len(a.senders))
	if a.noFromAddr > 0 {
		rp("  S/MIME messages with no From address %d\n", a.noFromAddr)
	}
	if len(a.byYear) > 0 {
		rp("  by year of the message date:\n")
		years := make([]string, 0, len(a.byYear))
		for y := range a.byYear {
			years = append(years, y)
		}
		sort.Strings(years)
		for _, y := range years {
			rp("    %-8s %d\n", y, a.byYear[y])
		}
	}
	if verbose && len(a.senders) > 0 {
		rp("  correspondents (--verbose):\n")
		list := make([]string, 0, len(a.senders))
		for s := range a.senders {
			list = append(list, s)
		}
		sort.Strings(list)
		for _, s := range list {
			rp("    %s\n", sieve.Printable(s)) // sender-controlled: no terminal escapes
		}
	}
}
