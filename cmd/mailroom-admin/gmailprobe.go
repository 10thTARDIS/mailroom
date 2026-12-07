// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"mailroom/internal/crypto"
	"mailroom/internal/gmailprobe"
	"mailroom/internal/onboarding"
	"mailroom/internal/provider"
	"mailroom/internal/store"
	"mailroom/internal/sync"
	"mailroom/internal/syncrunner"
)

// runGmailProbe answers, against a REAL throwaway Gmail account connected by
// OAuth, the questions ADR-047 leaves unverified and that hold Gmail sync (#3)
// and Gmail label rename/delete (#37) off: whether a label change bumps MODSEQ,
// what STORE of an unknown label does, what CREATE/RENAME/DELETE of a label
// answer, what MOVE to Trash keeps, and what SMTP does with a From that is not
// an alias. internal/gmailprobe has the questions and the safety design; this
// is the command around it.
//
// READ-ONLY BY DEFAULT. Without --write it lists, examines and fetches ids; it
// says which answers need --write. --write needs a second flag, so the
// destructive-sounding thing cannot be typed by accident against someone's
// real mailbox, and then touches only objects the probe creates itself.
//
// It is a direct IMAP/SMTP session, not the sync engine, so it runs while the
// Gmail sync and writeback holds stand (it dials with the hold lifted exactly as
// gmail-census does, and it ingests nothing). It changes no database state
// except the OAuth token refresh any dial of the account causes.
func runGmailProbe(ctx context.Context, args []string) error {
	pa, err := parseGmailProbeArgs(args)
	if err != nil {
		return err
	}
	userID, err := parseUserID(pa.userID)
	if err != nil {
		return err
	}
	accountID, err := parseULIDFlag("account-id", pa.accountID)
	if err != nil {
		return err
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	var acct store.Account
	if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		acct, e = tx.GetAccount(ctx, accountID)
		return e
	}); err != nil {
		return fmt.Errorf("gmail-probe: %w", err)
	}
	if acct.ProviderProfile != "gmail" || acct.AuthKind != "oauth2" {
		return fmt.Errorf("gmail-probe: account %s is %q/%q, not a Gmail OAuth account", acct.ID, acct.ProviderProfile, acct.AuthKind)
	}

	opts := syncResolverOptions(d)
	// As gmail-census: dial an account whose sync is held. Nothing here syncs.
	opts = append(opts, syncrunner.WithSyncHold(syncrunner.NoSyncHold))
	tokens, err := adminOAuthTokens(d)
	if err != nil {
		return err
	}
	opts = append(opts, syncrunner.WithAccessTokens(tokens))
	req, err := syncrunner.NewCredentialResolver(d.keys, opts...).Prepare(ctx, userID, acct)
	if err != nil {
		return fmt.Errorf("gmail-probe: %w", err)
	}
	crypto.Zero(req.DEK) // the probe reads no mail and has no use for the mail key

	// The account's own address and its provider, from the sealed credentials.
	master, err := d.keys.MasterKey(ctx)
	if err != nil {
		return fmt.Errorf("gmail-probe: master key: %w", err)
	}
	creds, err := onboarding.OpenCredentials(master, userID, acct.CredentialsCT)
	crypto.Zero(master)
	if err != nil {
		return fmt.Errorf("gmail-probe: open credentials: %w", err)
	}
	if creds.OAuth == nil || creds.IMAPUsername == "" {
		return fmt.Errorf("gmail-probe: account %s has no OAuth grant (disconnected or needs reconnecting)", acct.ID)
	}
	address := creds.IMAPUsername
	hosts, ok := tokens.HostsFor(creds.OAuth.Provider)
	if !ok {
		return fmt.Errorf("gmail-probe: provider %q is not configured here", creds.OAuth.Provider)
	}

	wire := &sync.WireCounter{}
	cfg := req.Config.WithWireCounter(wire)
	o := gmailprobe.Options{
		Address:          address,
		Alias:            pa.alias,
		Write:            pa.write,
		ConfirmThrowaway: pa.confirm,
		SkipSMTP:         pa.skipSMTP,
		WireBytes:        wire.Bytes,
		Dial: func(c context.Context) (sync.ProbeSession, error) {
			dctx, cancel := context.WithTimeout(c, 60*time.Second)
			defer cancel()
			return sync.DialProbe(dctx, cfg)
		},
	}
	if pa.write && !pa.skipSMTP {
		sender := provider.SMTPSender{AllowPrivateHosts: d.allowPrivateAccountHosts}
		src := tokens.TokenSource(userID, acct.ID)
		o.Send = func(c context.Context, from, to string, msg []byte) error {
			_, err := sender.Send(c, provider.SendRequest{
				Host: hosts.SMTPHost, Port: hosts.SMTPPort, ImplicitTLS: hosts.SMTPImplicitTLS,
				Auth:     provider.XOAuth2Auth(address, src),
				MailFrom: from, RcptTo: []string{to}, Data: msg,
			})
			return err
		}
	}
	return gmailProbe(ctx, os.Stdout, o)
}

// gmailProbeArgs are the parsed flags.
type gmailProbeArgs struct {
	userID, accountID string
	write, confirm    bool
	alias             string
	skipSMTP          bool
}

// parseGmailProbeArgs parses the flags and applies the refusal that comes
// BEFORE anything else (before configuration is loaded, before any connection):
// --write without --i-own-this-throwaway-account.
func parseGmailProbeArgs(args []string) (gmailProbeArgs, error) {
	var pa gmailProbeArgs
	fs := flag.NewFlagSet("gmail-probe", flag.ContinueOnError)
	fs.StringVar(&pa.userID, "user-id", "", "user id (ULID)")
	fs.StringVar(&pa.accountID, "account-id", "", "the Gmail account (ULID); use a THROWAWAY account")
	fs.BoolVar(&pa.write, "write", false, "run the questions that create things: one probe message, probe labels, one email to the account's own address. Needs --i-own-this-throwaway-account")
	fs.BoolVar(&pa.confirm, "i-own-this-throwaway-account", false, "confirms the account is a throwaway you own; required by --write")
	fs.StringVar(&pa.alias, "alias", "", "From address for the SMTP question (default: the account's address with a +probe tag, which Gmail delivers to the same mailbox)")
	fs.BoolVar(&pa.skipSMTP, "skip-smtp", false, "with --write, do not send the SMTP test message (leaves the From-rewrite question unanswered)")
	if err := fs.Parse(args); err != nil {
		return pa, err
	}
	if pa.write && !pa.confirm {
		return pa, gmailprobe.ErrNeedsConfirmation
	}
	return pa, nil
}

// gmailProbe runs the probe and prints its report; the seam the test drives.
// A run whose write path stopped early prints its report and then errors, so
// the exit status says the questions were not all answered.
func gmailProbe(ctx context.Context, w io.Writer, o gmailprobe.Options) error {
	rep, err := gmailprobe.Run(ctx, o)
	if err != nil {
		return fmt.Errorf("gmail-probe: %w", err)
	}
	rep.Write(w)
	if rep.Aborted != "" {
		return errors.New("gmail-probe: the write path stopped early: " + rep.Aborted)
	}
	if len(rep.LeftBehind) > 0 && o.Write {
		_, _ = fmt.Fprintln(w, "\nsome probe objects remain (see LEFT BEHIND above); delete them by hand.")
	}
	return nil
}
