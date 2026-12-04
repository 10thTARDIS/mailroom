// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"

	"mailroom/internal/config"
	"mailroom/internal/provider"
)

// The report's whole job is to make an upgrade's behaviour change visible
// first. The four profiles that existed before presets must report NO change;
// a profile that is new (or whose preset was edited away from the frozen
// "before") must say exactly what changes.
func TestPresetDiffsExistingProfilesUnchanged(t *testing.T) {
	for _, profile := range []string{"generic", "gmail", "microsoft", "migadu", "no-such-profile", ""} {
		if d := presetDiffs(profile); len(d) != 0 {
			t.Errorf("%q: presets change behaviour for an existing profile: %v", profile, d)
		}
	}
}

func TestPresetDiffsFastmailListsFolderFallbacks(t *testing.T) {
	d := presetDiffs("fastmail")
	if len(d) != 1 || !strings.Contains(d[0], "special-folder fallback names") ||
		!strings.Contains(d[0], `\Junk=spam`) || !strings.Contains(d[0], "none ->") {
		t.Errorf("fastmail diffs = %v; want the one new folder-fallback line", d)
	}
}

func TestReportProviders(t *testing.T) {
	var out bytes.Buffer
	reportProviders(&out, []providerTarget{
		{Profile: "gmail", Detected: "gmail", StoredQuota: 100, OAuth: true, SyncEnabled: true},
		{Profile: "generic", Detected: "fastmail", StoredQuota: 100, SyncEnabled: true},
		{Profile: "fastmail", Detected: "fastmail", StoredQuota: 250, SyncEnabled: false},
		{Profile: "legacy-thing", Detected: "generic", StoredQuota: 100, SyncEnabled: true},
	})
	got := out.String()
	for _, want := range []string{
		"4 account(s)",
		"account 1: profile=gmail preset=gmail auth=oauth2 sync=on",
		"account 2: profile=generic preset=generic",
		`hosts identify profile "fastmail"`,
		"account 3: profile=fastmail preset=fastmail",
		"upgrade changes: special-folder fallback names",
		"stored daily send cap 250 differs from the preset's 100",
		`"legacy-thing" is not a known profile`,
		"accounts whose behaviour changes on upgrade: 1",
		"accounts whose hosts identify another known profile: 1",
		"accounts whose stored send cap differs from the preset: 1",
		"accounts with an unknown profile: 1",
		"fastmail=1, generic=1, gmail=1, legacy-thing=1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q\n%s", want, got)
		}
	}
	// NEGATIVE CONTROL: the report must observe a difference when there is one.
	// The gmail account above reports "none"; if the report always said "none"
	// the fastmail assertion would have failed instead.
	if !strings.Contains(got, "upgrade changes: none") {
		t.Errorf("an unchanged account does not say so\n%s", got)
	}
}

// The report prints profile names and counts only: no name, host, address.
func TestReportProvidersPrintsNoIdentifiers(t *testing.T) {
	var out bytes.Buffer
	reportProviders(&out, []providerTarget{{Profile: "migadu", Detected: "migadu", StoredQuota: 100}})
	for _, bad := range []string{"@", "imap.", "smtp.", ".com"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("report contains %q:\n%s", bad, out.String())
		}
	}
}

// Detection feeds the drift report: a declared account with no profile named
// reads as the profile its hosts identify, not "generic", or every
// Fastmail-hosted file would show phantom drift.
func TestCompareAccountsDetectedProfileNoPhantomDrift(t *testing.T) {
	d := baseDeclared("work")
	d.IMAPHost, d.SMTPHost = "imap.fastmail.com", "smtp.fastmail.com"
	s := baseStored("work")
	s.IMAPHost, s.SMTPHost = d.IMAPHost, d.SMTPHost
	s.ProviderProfile = provider.ProfileFastmail
	if r := compareAccounts([]config.Account{d}, []storedAccount{s}); r.drift() {
		t.Errorf("phantom drift for a detected profile: %d drift note(s)", r.driftCount())
	}
	s.ProviderProfile = "generic"
	if r := compareAccounts([]config.Account{d}, []storedAccount{s}); !r.drift() {
		t.Error("a stored generic against a Fastmail declaration should drift")
	}
}
