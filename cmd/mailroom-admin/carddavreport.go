// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/addressbook"
	"mailroom/internal/carddav"
	"mailroom/internal/sieve"
	"mailroom/internal/store"
)

// `mailroom-admin carddav-report` (#340, ADR-066 section 2): what the first sync
// of each address book would do, measured BEFORE anything may do it. It signs in
// to the user's address book servers and reads every card. Nothing is written,
// here or there, and there is no --apply.
//
// ⚠ PER CASE, AND EVERY CASE IS PRINTED, zeros included: "2 cards would be asked
// about" and "that case was never reached" must not look alike. The counts add up
// to the cards the server listed, or the report fails instead of printing.
//
// It prints counts and the user's own names for their address books, never what
// is in a card.

// carddavCases words each case, in the order of addressbook's constants.
var carddavCases = [...]string{
	addressbook.CaseNew:        "become a new contact",
	addressbook.CaseNoAddress:  "become a new contact with no email address",
	addressbook.CaseLink:       "link to a contact Mailroom has",
	addressbook.CaseSeveral:    "match several contacts: the user is asked",
	addressbook.CaseSecond:     "match a contact that has another card here: the user is asked",
	addressbook.CaseGroup:      "are groups, not people: not imported",
	addressbook.CaseUnreadable: "can't be read: kept as they are",
}

func renderCarddavBook(w io.Writer, name string, r addressbook.Report) {
	p := func(f string, a ...any) { _, _ = fmt.Fprintf(w, f, a...) }
	p("  address book %q: %d cards on the server\n", sieve.Printable(name), r.Listed)
	if r.Listed == 0 {
		p("    the server says it is empty\n")
		return
	}
	line := func(n int, what string) { p("    %6d  %s\n", n, what) }
	for c, what := range carddavCases {
		line(r.Count(addressbook.Case(c)), what)
	}
	line(r.AlreadyHere, "are in Mailroom from an earlier sync")
	line(r.NotFetched, "the server would not give")
	line(r.Gone, "were deleted while this ran")
	p("    of these:\n")
	line(r.Saves, "contacts become saved, and so known senders (new contacts included)")
	line(r.KeepsName, "linked contacts keep the name the user gave them, which the card doesn't have")
	line(r.ReadOnly, "cards would be shown and never changed, because part of them isn't understood")
	line(r.OwnAddresses, "addresses are the user's own and are left out")
	line(r.BadAddresses, "addresses can't be used and are left out")
	line(r.LeftOut, "other values can't be shown on a contact and stay in the card")
}

func runCarddavReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("carddav-report", flag.ContinueOnError)
	userFlag := fs.String("user", "", "restrict the report to one user id (default: every active user)")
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
		return fmt.Errorf("carddav-report: list users: %w", err)
	}
	if *userFlag != "" {
		u, err := ulid.Parse(*userFlag)
		if err != nil {
			return fmt.Errorf("carddav-report: parse -user: %w", err)
		}
		users = []ulid.ULID{u}
	}
	conn := &addressbook.Connector{Keys: d.keys, Transport: carddav.NewTransport(d.cfg.PrivateAddressBookHosts)}
	if d.cfg.GoogleContacts {
		tokens, err := adminOAuthTokens(d)
		if err != nil {
			return err
		}
		conn.GoogleTokens = tokens.TokenSource
	}
	return carddavReport(ctx, os.Stdout, d.store, users, func(ctx context.Context, user ulid.ULID, a store.AddressBookAccount) (addressbook.Book, error) {
		return conn.Open(ctx, user, a)
	})
}

type openBook func(context.Context, ulid.ULID, store.AddressBookAccount) (addressbook.Book, error)

// carddavReport reports every address book of users. One that can't be read is
// said so and the rest still run; the error at the end makes the exit code say it
// too.
func carddavReport(ctx context.Context, w io.Writer, st *store.Store, users []ulid.ULID, open openBook) error {
	p := func(f string, a ...any) { _, _ = fmt.Fprintf(w, f, a...) }
	p("=== carddav-report (#340): what a first sync would do, read-only ===\n")
	total, failed := 0, 0
	for _, user := range users {
		var accounts []store.AddressBookAccount
		var books []store.AddressBook
		if err := st.UserTx(ctx, user, func(tx *store.UserTx) (err error) {
			if accounts, err = tx.ListAddressBookAccounts(ctx); err != nil {
				return err
			}
			books, err = tx.ListAddressBooks(ctx)
			return err
		}); err != nil {
			return fmt.Errorf("carddav-report: user %s: %w", user, err)
		}
		p("\nuser %s\n", user)
		if len(accounts) == 0 {
			p("  no address book account\n")
		}
		for _, a := range accounts {
			server, err := open(ctx, user, a)
			if err != nil {
				if a.ServerURL != carddav.GoogleServer {
					return fmt.Errorf("carddav-report: open an account of user %s: %w", user, err)
				}
				p("  Google contacts: not read: %v\n", err)
				total++
				failed++
				continue
			}
			for _, b := range books {
				if b.AccountID != a.ID {
					continue
				}
				total++
				r, err := addressbook.FirstSync(ctx, st, user, server, b)
				if err != nil {
					failed++
					p("  address book %q: NOT MEASURED: %s\n", sieve.Printable(b.Name), sieve.Printable(err.Error()))
					continue
				}
				renderCarddavBook(w, b.Name, r)
			}
		}
	}
	p("\n%d address books, %d not measured\n", total, failed)
	if failed > 0 {
		return fmt.Errorf("carddav-report: %d of %d address books were not measured", failed, total)
	}
	return nil
}
