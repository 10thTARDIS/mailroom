// SPDX-License-Identifier: AGPL-3.0-only

package provider

import (
	"sort"
	"strings"
	"time"
)

// PROVIDER PRESETS (spec §16, #46). One table, one row per provider profile,
// that every provider-specific decision in the code reads. Before it, the same
// knowledge lived in five places (the poll floor in imap.go, folder names and
// the send cap in profile.go, the ManageSieve exclusion in sieve.go, the
// held-send vendor name in the store). A preset is a DEFAULT: anything the
// server advertises wins (SPECIAL-USE over the folder names here, PERMANENTFLAGS
// over the keyword stance).
//
// RULE FOR EVERY VALUE: it either rests on the provider's public documentation
// or is the value the code already used before this table existed, and its
// comment says which. A field with no sourced value is left at its zero value,
// which always means "no preset opinion". Nothing here is a guess.

// Profile names, as stored in app.accounts.provider_profile.
const (
	ProfileGeneric = "generic"
	ProfileGmail   = "gmail"
	// ProfileMicrosoft is declared in profile.go (Outlook.com / Microsoft 365).
	ProfileFastmail = "fastmail"
	ProfileMigadu   = "migadu"
)

// SendAsModel says how a provider treats a From address other than the
// mailbox's own.
type SendAsModel int

const (
	// SendAsUnspecified: the preset makes no claim (generic hosts differ).
	SendAsUnspecified SendAsModel = iota
	// SendAsProviderPermission: an alias works only once it has been set up or
	// permitted on the provider's side (verified alias, "send as" permission);
	// otherwise the provider rewrites or refuses the sender.
	SendAsProviderPermission
	// SendAsAnyDomainAddress: any address on the mailbox's domain may be used
	// once the provider is configured for it (catch-all / wildcard send-as).
	SendAsAnyDomainAddress
)

func (m SendAsModel) String() string {
	switch m {
	case SendAsProviderPermission:
		return "provider-permission"
	case SendAsAnyDomainAddress:
		return "any-domain-address"
	}
	return "unspecified"
}

// KeywordStance is what a preset assumes about user-defined IMAP keywords
// before the server has been asked.
type KeywordStance int

const (
	// KeywordsAskServer: no preset opinion; the server's PERMANENTFLAGS (`\*`)
	// decides, as it always has.
	KeywordsAskServer KeywordStance = iota
)

func (k KeywordStance) String() string { return "ask-server" }

// FolderNames is a profile's fallback folder names (lower-case, top-level)
// for each special use, used ONLY for a folder the server lists without a
// SPECIAL-USE attribute. Several alternatives per use are allowed.
type FolderNames struct {
	Sent, Drafts, Trash, Junk, Archive []string
}

// LearnFolderNames are the folder names a provider's own documentation uses for
// its junk learning folders (#414), lower-case; compared without regard to case
// against the account's existing folders. They only PRE-FILL the choice in
// Settings: nothing is created and nothing is chosen for the user.
type LearnFolderNames struct {
	AsJunk, AsNotJunk []string
}

// Preset is everything Mailroom knows about one provider profile.
type Preset struct {
	Profile     string
	DisplayName string

	// IMAPHosts and SMTPHosts are the provider's public endpoints, for
	// detection at connect (DetectProfile). Lower-case, no port.
	IMAPHosts, SMTPHosts []string

	// OAuthVendor names the company that signs an OAuth account in
	// ("Google"); "" for a profile with no OAuth sign-in here.
	OAuthVendor string

	// PollFloor is the minimum re-sync interval; 0 means none.
	PollFloor time.Duration
	// DailySendLimit is the default daily send cap given to a newly connected
	// account (app.accounts.outbound_daily_quota); 0 means "the schema
	// default" (100).
	DailySendLimit int
	// SendRatePerMinute is a conservative sustained send rate; 0 means no
	// preset rate. (No sender-side rate limiter exists yet, so no profile sets
	// one: a number nobody can source would be a guess.)
	SendRatePerMinute int

	Folders       FolderNames
	LearnFolders  LearnFolderNames // the provider's junk learning folders, if it has them
	NonMail       []string         // top-level folders that hold no mail (lower-case)
	SendAs        SendAsModel
	Keywords      KeywordStance
	NoManageSieve string // non-empty: the provider has no ManageSieve; this is why
	IMAPAccessMsg string // shown when a fresh OAuth token is refused by IMAP
}

// schemaDailySendLimit is app.accounts.outbound_daily_quota's schema default
// (db/schema.sql). Every preset states it explicitly so a provider's value is a
// decision of its own and does not move if the schema default ever does.
const schemaDailySendLimit = 100

// presets is the table. Presets() and Lookup read it; nothing else may.
var presets = map[string]Preset{
	ProfileGeneric: {
		Profile:     ProfileGeneric,
		DisplayName: "Generic IMAP/SMTP",
		// Poll floor: none (previously the explicit "generic": 0 row).
		// Send limit: schema default; an unknown host has no stated limit.
		DailySendLimit: schemaDailySendLimit,
		SendAs:         SendAsUnspecified,
		IMAPAccessMsg: "the mail server refused IMAP access although the provider issued a fresh sign-in; " +
			"IMAP may be switched off for this mailbox",
	},
	ProfileGmail: {
		Profile:     ProfileGmail,
		DisplayName: "Gmail / Google Workspace",
		// Public Gmail IMAP/SMTP endpoints (Google's IMAP/SMTP settings page);
		// the same hosts the OAuth registry uses.
		IMAPHosts:   []string{"imap.gmail.com"},
		SMTPHosts:   []string{"smtp.gmail.com"},
		OAuthVendor: "Google",
		// Poll floor: previously imap.go's "gmail": 5 * time.Minute (Gmail's
		// IMAP throttles clients that reconnect or poll too aggressively).
		PollFloor: 5 * time.Minute,
		// Send limit: previously the schema default. Google documents its own
		// per-day sending limits, which differ by account type; this value is a
		// conservative app-side cap below them, kept unchanged.
		DailySendLimit: schemaDailySendLimit,
		// Folder names: none. Gmail's folders are nested under "[Gmail]/" and
		// localised, and Gmail always advertises SPECIAL-USE; the Gmail sync
		// model has its own label handling (ADR-047).
		// Send-as: Google requires an alias to be added and verified under
		// "Send mail as" (Google's Gmail help).
		SendAs: SendAsProviderPermission,
		// ManageSieve: previously sieve.go's noManageSieve["gmail"].
		NoManageSieve: "Gmail offers no ManageSieve service",
		// Previously profile.go's IMAPAccessHint "gmail" case.
		IMAPAccessMsg: "Gmail refused IMAP access for this account although Google issued a fresh " +
			"sign-in; a Google Workspace administrator may have turned IMAP off",
	},
	ProfileMicrosoft: {
		Profile:     ProfileMicrosoft,
		DisplayName: "Outlook.com / Microsoft 365",
		// Hosts: the OAuth registry's endpoints plus the consumer Outlook.com
		// IMAP/SMTP names from Microsoft's published settings page.
		IMAPHosts:   []string{"outlook.office365.com", "imap-mail.outlook.com"},
		SMTPHosts:   []string{"smtp.office365.com", "smtp-mail.outlook.com"},
		OAuthVendor: "Microsoft",
		// Poll floor: none (previously no row).
		// Send limit: previously profile.go's outboundDailyQuota[microsoft] =
		// 100. Microsoft's real limits differ by account type and are not
		// verified here; 100 is conservative against every figure in circulation
		// (exceeding Microsoft's locks sending for a day or more, everywhere).
		DailySendLimit: schemaDailySendLimit,
		// Folder names: previously profile.go's folderSpecialUse[microsoft].
		// Exchange Online and Outlook.com name them Sent Items, Drafts, Deleted
		// Items, Junk Email (older tenants: Junk E-mail) and Archive. English
		// names only; whether Exchange sends SPECIAL-USE in LIST is unverified.
		Folders: FolderNames{
			Sent:    []string{"sent items"},
			Drafts:  []string{"drafts"},
			Trash:   []string{"deleted items"},
			Junk:    []string{"junk email", "junk e-mail"},
			Archive: []string{"archive"},
		},
		// Non-mail folders: previously profile.go's nonMailFolders[microsoft]
		// (Exchange exposes calendar, contacts, notes and tasks as IMAP folders).
		NonMail: []string{"calendar", "contacts", "journal", "notes", "tasks", "outbox",
			"sync issues", "conversation history", "rss feeds", "rss subscriptions"},
		// Send-as: Exchange needs the Send As (or Send on Behalf) permission
		// granted to the mailbox (Microsoft's Exchange documentation).
		SendAs: SendAsProviderPermission,
		// Previously profile.go's IMAPAccessHint microsoft case.
		IMAPAccessMsg: "IMAP access is off for this mailbox. On Outlook.com, turn it on in Outlook " +
			"settings (Mail, Forwarding and IMAP); on a work or school account, ask your " +
			"administrator to enable IMAP for your mailbox. You do not need to reconnect the account",
	},
	ProfileFastmail: {
		Profile:     ProfileFastmail,
		DisplayName: "Fastmail",
		// Hosts: Fastmail's published IMAP/SMTP server names.
		IMAPHosts: []string{"imap.fastmail.com"},
		SMTPHosts: []string{"smtp.fastmail.com"},
		// Poll floor: none. Fastmail documents no polling penalty and offers
		// IDLE; a floor would be a guess.
		// Send limit: schema default; Fastmail's published limits are not
		// verified here, so no provider-specific number is stated.
		DailySendLimit: schemaDailySendLimit,
		// Folder names: none. Fastmail documents no IMAP folder names; it is
		// expected to advertise SPECIAL-USE, and unverified names are not guessed.
		// Send-as: Fastmail sends only from addresses set up under the
		// account's identities / aliases.
		SendAs: SendAsProviderPermission,
		// Learning folders (#414, docs/provider-junk-feedback.md): Fastmail
		// trains its personal filter from a folder the user sets to "learn as
		// spam" and one set to "learn as not spam". The folder names are the
		// user's own; these are the names its help uses, so a folder called
		// that is offered as the starting choice.
		LearnFolders: LearnFolderNames{
			AsJunk:    []string{"learn as spam"},
			AsNotJunk: []string{"learn as not spam"},
		},
	},
	ProfileMigadu: {
		Profile:     ProfileMigadu,
		DisplayName: "Migadu",
		IMAPHosts:   []string{"imap.migadu.com"},
		SMTPHosts:   []string{"smtp.migadu.com"},
		// Poll floor: none (previously the explicit "migadu": 0 row).
		// Send limit: schema default; Migadu's per-plan limits are not verified
		// here, so no provider-specific number is stated.
		DailySendLimit: schemaDailySendLimit,
		// Folder names: none stated; Migadu advertises SPECIAL-USE and no
		// documented fallback names have been verified.
		// Send-as: wildcard send-as is configured at Migadu (spec §3, confirmed
		// by the operator's own use of it).
		SendAs: SendAsAnyDomainAddress,
	},
}

// Lookup returns the preset for a profile. An unknown or empty profile gets
// the generic preset, exactly as an unknown profile always got generic
// behavior; known is false for it so a report can say so.
func Lookup(profile string) (p Preset, known bool) {
	if p, ok := presets[profile]; ok {
		return p, true
	}
	return presets[ProfileGeneric], false
}

// Presets lists every preset, sorted by profile name.
func Presets() []Preset {
	out := make([]Preset, 0, len(presets))
	for _, p := range presets {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Profile < out[j].Profile })
	return out
}

// DetectProfile picks the profile for an account from its IMAP and SMTP hosts,
// for a connect that did not name one. A host matches only when it IS one of a
// preset's published hosts (case-insensitive, trailing dot and port ignored);
// a lookalike never does. IMAP wins over SMTP when they disagree. No match is
// "generic".
func DetectProfile(imapHost, smtpHost string) string {
	if p := detectHost(imapHost, func(p Preset) []string { return p.IMAPHosts }); p != "" {
		return p
	}
	if p := detectHost(smtpHost, func(p Preset) []string { return p.SMTPHosts }); p != "" {
		return p
	}
	return ProfileGeneric
}

func detectHost(host string, hosts func(Preset) []string) string {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" {
		return ""
	}
	for _, p := range Presets() {
		for _, c := range hosts(p) {
			if h == c {
				return p.Profile
			}
		}
	}
	return ""
}

// folderIndex returns lower-case name -> SPECIAL-USE attribute for a preset.
func (p Preset) folderIndex() map[string]string {
	m := map[string]string{}
	for attr, names := range map[string][]string{
		`\Sent`: p.Folders.Sent, `\Drafts`: p.Folders.Drafts, `\Trash`: p.Folders.Trash,
		`\Junk`: p.Folders.Junk, `\Archive`: p.Folders.Archive,
	} {
		for _, n := range names {
			m[n] = attr
		}
	}
	return m
}
