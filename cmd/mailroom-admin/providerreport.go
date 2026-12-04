// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"mailroom/internal/provider"
	"mailroom/internal/store"
)

// `mailroom-admin provider-report` — what the provider presets change for each
// of a user's accounts BEFORE anyone relies on them (#46, report first).
//
// For every account it prints the stored profile, the preset that profile maps
// to, and every field where that preset differs from what the code did before
// presets existed (legacyBehaviour below, frozen on purpose: it is the
// "before" the report compares against, and must never be edited to follow the
// table). It also says when the account's hosts identify a different known
// provider than its stored profile, and when the account's stored daily send
// cap differs from the preset's. It writes nothing, and prints profile names
// and counts only: no account names, hosts, addresses or credentials.

func runProviderReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("provider-report", flag.ContinueOnError)
	userIDStr := fs.String("user-id", "", "operator user id (ULID)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	userID, err := parseUserID(*userIDStr)
	if err != nil {
		return err
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()

	var accounts []store.Account
	if err := d.store.UserTx(ctx, userID, func(tx *store.UserTx) error {
		var e error
		accounts, e = tx.ListAccounts(ctx)
		return e
	}); err != nil {
		return fmt.Errorf("provider-report: %w", err)
	}
	targets := make([]providerTarget, 0, len(accounts))
	for _, a := range accounts {
		targets = append(targets, providerTarget{
			Profile:     a.ProviderProfile,
			Detected:    provider.DetectProfile(a.IMAPHost, a.SMTPHost),
			StoredQuota: a.OutboundDailyQuota,
			OAuth:       a.AuthKind == "oauth2",
			SyncEnabled: a.SyncEnabled,
		})
	}
	reportProviders(os.Stdout, targets)
	return nil
}

// providerTarget is the part of an account the report needs. It deliberately
// holds no name, host, address or credential.
type providerTarget struct {
	Profile     string
	Detected    string // the profile the account's hosts identify
	StoredQuota int
	OAuth       bool
	SyncEnabled bool
}

// legacy is the provider-specific behaviour as the code had it before the
// preset table. FROZEN: do not edit to follow presets.go.
type legacy struct {
	PollFloor      time.Duration
	DailySendLimit int // what a new account of the profile was given
	Folders        string
	NonMail        string
	NoManageSieve  bool
}

func legacyBehaviour(profile string) legacy {
	l := legacy{DailySendLimit: 100}
	switch profile {
	case "gmail":
		l.PollFloor = 5 * time.Minute
		l.NoManageSieve = true
	case "microsoft":
		l.Folders = `\Archive=archive;\Drafts=drafts;\Junk=junk e-mail,junk email;\Sent=sent items;\Trash=deleted items`
		l.NonMail = "calendar,contacts,conversation history,journal,notes,outbox,rss feeds,rss subscriptions,sync issues,tasks"
	}
	return l
}

// presetFolders renders a preset's fallback names canonically, for comparison
// with legacy.Folders.
func presetFolders(p provider.Preset) string {
	parts := []string{}
	add := func(attr string, names []string) {
		if len(names) == 0 {
			return
		}
		n := append([]string(nil), names...)
		sort.Strings(n)
		parts = append(parts, attr+"="+strings.Join(n, ","))
	}
	add(`\Archive`, p.Folders.Archive)
	add(`\Drafts`, p.Folders.Drafts)
	add(`\Junk`, p.Folders.Junk)
	add(`\Sent`, p.Folders.Sent)
	add(`\Trash`, p.Folders.Trash)
	return strings.Join(parts, ";")
}

func presetNonMail(p provider.Preset) string {
	n := append([]string(nil), p.NonMail...)
	sort.Strings(n)
	return strings.Join(n, ",")
}

// presetDiffs lists every behaviour field where the preset for profile differs
// from the pre-preset code. Empty means "an upgrade changes nothing".
func presetDiffs(profile string) []string {
	p, _ := provider.Lookup(profile)
	l := legacyBehaviour(profile)
	var out []string
	if p.PollFloor != l.PollFloor {
		out = append(out, fmt.Sprintf("poll floor: %s -> %s", l.PollFloor, p.PollFloor))
	}
	if p.DailySendLimit != l.DailySendLimit {
		out = append(out, fmt.Sprintf("daily send limit for a new account: %d -> %d", l.DailySendLimit, p.DailySendLimit))
	}
	if got := presetFolders(p); got != l.Folders {
		out = append(out, fmt.Sprintf("special-folder fallback names (used only when the server sends no SPECIAL-USE): %s -> %s", noneIfEmpty(l.Folders), noneIfEmpty(got)))
	}
	if got := presetNonMail(p); got != l.NonMail {
		out = append(out, fmt.Sprintf("non-mail folders: %s -> %s", noneIfEmpty(l.NonMail), noneIfEmpty(got)))
	}
	if (p.NoManageSieve != "") != l.NoManageSieve {
		out = append(out, fmt.Sprintf("ManageSieve available: %t -> %t", !l.NoManageSieve, p.NoManageSieve == ""))
	}
	return out
}

func noneIfEmpty(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// reportProviders prints the report for every target.
func reportProviders(w io.Writer, targets []providerTarget) {
	_, _ = fmt.Fprintf(w, "provider-report: %d account(s). Read-only; profile names and counts only.\n\n", len(targets))
	perProfile := map[string]int{}
	changed, hostMismatch, quotaDiffers, unknown := 0, 0, 0, 0
	for i, t := range targets {
		p, known := provider.Lookup(t.Profile)
		perProfile[t.Profile]++
		_, _ = fmt.Fprintf(w, "account %d: profile=%s preset=%s auth=%s sync=%s\n",
			i+1, t.Profile, p.Profile, authWord(t.OAuth), onOff(t.SyncEnabled))
		if !known {
			unknown++
			_, _ = fmt.Fprintf(w, "  note: %q is not a known profile; it gets the generic preset (as before)\n", t.Profile)
		}
		diffs := presetDiffs(t.Profile)
		if len(diffs) == 0 {
			_, _ = fmt.Fprintln(w, "  upgrade changes: none")
		} else {
			changed++
			for _, d := range diffs {
				_, _ = fmt.Fprintf(w, "  upgrade changes: %s\n", d)
			}
		}
		if t.Detected != t.Profile && t.Detected != provider.ProfileGeneric {
			hostMismatch++
			_, _ = fmt.Fprintf(w, "  note: its hosts identify profile %q; the stored profile is kept (only a new connect with no profile named detects one)\n", t.Detected)
		}
		if want := p.DailySendLimit; want > 0 && t.StoredQuota != want {
			quotaDiffers++
			_, _ = fmt.Fprintf(w, "  note: stored daily send cap %d differs from the preset's %d; existing accounts keep their stored cap\n", t.StoredQuota, want)
		}
		_, _ = fmt.Fprintf(w, "  info: send-as=%s keywords=%s poll floor=%s\n", p.SendAs, p.Keywords, p.PollFloor)
	}
	names := make([]string, 0, len(perProfile))
	for n := range perProfile {
		names = append(names, n)
	}
	sort.Strings(names)
	_, _ = fmt.Fprintf(w, "\nsummary: %d account(s)", len(targets))
	for _, n := range names {
		_, _ = fmt.Fprintf(w, ", %s=%d", n, perProfile[n])
	}
	_, _ = fmt.Fprintf(w, "\n  accounts whose behaviour changes on upgrade: %d\n", changed)
	_, _ = fmt.Fprintf(w, "  accounts whose hosts identify another known profile: %d\n", hostMismatch)
	_, _ = fmt.Fprintf(w, "  accounts whose stored send cap differs from the preset: %d\n", quotaDiffers)
	_, _ = fmt.Fprintf(w, "  accounts with an unknown profile: %d\n", unknown)
}

func authWord(oauth bool) string {
	if oauth {
		return "oauth2"
	}
	return "password"
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
