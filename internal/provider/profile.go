// SPDX-License-Identifier: AGPL-3.0-only

package provider

import "strings"

// PROVIDER PROFILES BEYOND THE POLL FLOOR (spec §16, #52 increment 6,
// ADR-046 §12). Each table here is a STATED mapping, not a guess: a row exists
// because the provider documents (or a probe showed) the behaviour, and every
// row that rests on something unverified says so. A profile with no row gets
// the generic behaviour.

// ProfileMicrosoft is the provider_profile of an Outlook.com / Microsoft 365
// account connected through OAuth (oauthmail's registry).
const ProfileMicrosoft = "microsoft"

// FolderSpecialUse returns the SPECIAL-USE attribute a top-level folder name
// stands for under profile (its preset's fallback names), or "" when the
// preset states none for it. SPECIAL-USE from the server always wins; this is
// only the fallback. Only top-level names match (a "Sent Items" nested under
// another folder is just a folder); the comparison is case-insensitive.
func FolderSpecialUse(profile, name string, delim rune) string {
	p, _ := Lookup(profile)
	if isNested(name, delim) {
		return ""
	}
	return p.folderIndex()[strings.ToLower(name)]
}

// NonMailFolder reports whether name (or the top-level folder it is nested
// under) is one of the profile preset's non-mail folders: stores Exchange
// exposes as IMAP folders. Mailroom marks them NOT SYNCED the first time it
// sees them.
func NonMailFolder(profile, name string, delim rune) bool {
	p, _ := Lookup(profile)
	if len(p.NonMail) == 0 {
		return false
	}
	top := name
	if delim != 0 {
		if i := strings.IndexRune(name, delim); i >= 0 {
			top = name[:i]
		}
	}
	top = strings.ToLower(top)
	for _, n := range p.NonMail {
		if n == top {
			return true
		}
	}
	return false
}

func isNested(name string, delim rune) bool {
	return delim != 0 && strings.ContainsRune(name, delim)
}

// OutboundDailyQuota returns the profile preset's default daily send cap for a
// newly connected account, or 0 for "the schema default".
func OutboundDailyQuota(profile string) int {
	p, _ := Lookup(profile)
	return p.DailySendLimit
}

// OAuthVendor names the company behind an OAuth profile ("Google",
// "Microsoft"), or "" for a profile with no OAuth sign-in.
func OAuthVendor(profile string) string {
	p, _ := Lookup(profile)
	return p.OAuthVendor
}

// IMAPAccessHint is the explanation to give when a provider issues a fresh
// OAuth token and its IMAP server still refuses it (sync.ErrIMAPAccessRefused):
// the grant is fine, so the person does not need to reconnect: IMAP itself is
// switched off for the mailbox.
func IMAPAccessHint(profile string) string {
	if p, _ := Lookup(profile); p.IMAPAccessMsg != "" {
		return p.IMAPAccessMsg
	}
	g, _ := Lookup(ProfileGeneric)
	return g.IMAPAccessMsg // a profile with no wording of its own
}
