// SPDX-License-Identifier: AGPL-3.0-only

package provider

import (
	"strings"
	"testing"
	"time"
)

// THE PRESET TABLE (#46). These are table tests: every row of every field is
// asserted, so changing a value in presets.go is a deliberate act that turns
// this red. Where a value is the one the code used before presets, the row is
// the regression guard that moving it into the table changed nothing.
func TestPresetTable(t *testing.T) {
	type want struct {
		floor   time.Duration
		limit   int
		sendAs  SendAsModel
		vendor  string
		noSv    bool
		folder  string // one fallback name that must map, "name=>attr"
		nonMail bool
	}
	cases := map[string]want{
		ProfileGeneric:   {floor: 0, limit: 100, sendAs: SendAsUnspecified},
		ProfileGmail:     {floor: 5 * time.Minute, limit: 100, sendAs: SendAsProviderPermission, vendor: "Google", noSv: true},
		ProfileMicrosoft: {floor: 0, limit: 100, sendAs: SendAsProviderPermission, vendor: "Microsoft", folder: `sent items=>\Sent`, nonMail: true},
		ProfileFastmail:  {floor: 0, limit: 100, sendAs: SendAsProviderPermission},
		ProfileMigadu:    {floor: 0, limit: 100, sendAs: SendAsAnyDomainAddress},
	}
	if got := len(Presets()); got != len(cases) {
		t.Fatalf("%d presets, test covers %d: add the new one here", got, len(cases))
	}
	for profile, w := range cases {
		p, known := Lookup(profile)
		if !known || p.Profile != profile {
			t.Fatalf("%s: Lookup = %+v known=%v", profile, p, known)
		}
		if p.PollFloor != w.floor || IMAPMinSyncInterval(profile) != w.floor {
			t.Errorf("%s: poll floor %v / %v, want %v", profile, p.PollFloor, IMAPMinSyncInterval(profile), w.floor)
		}
		if p.DailySendLimit != w.limit || OutboundDailyQuota(profile) != w.limit {
			t.Errorf("%s: daily send limit %d, want %d", profile, p.DailySendLimit, w.limit)
		}
		if p.SendAs != w.sendAs {
			t.Errorf("%s: send-as %v, want %v", profile, p.SendAs, w.sendAs)
		}
		if p.OAuthVendor != w.vendor || OAuthVendor(profile) != w.vendor {
			t.Errorf("%s: vendor %q, want %q", profile, p.OAuthVendor, w.vendor)
		}
		if (p.NoManageSieve != "") != w.noSv {
			t.Errorf("%s: no-ManageSieve = %q, want %v", profile, p.NoManageSieve, w.noSv)
		}
		if _, _, why := ManageSieveEndpoint(profile, "imap.example.com"); w.noSv == (why == "") {
			t.Errorf("%s: ManageSieveEndpoint does not read the preset (reason %q)", profile, why)
		}
		if w.folder != "" {
			name, attr, _ := strings.Cut(w.folder, "=>")
			if got := FolderSpecialUse(profile, name, '/'); got != attr {
				t.Errorf("%s: FolderSpecialUse(%q) = %q, want %q", profile, name, got, attr)
			}
		}
		if got := NonMailFolder(profile, "Calendar", '/'); got != w.nonMail {
			t.Errorf("%s: NonMailFolder(Calendar) = %v, want %v", profile, got, w.nonMail)
		}
		g, _ := Lookup(ProfileGeneric)
		wantHint := p.IMAPAccessMsg
		if wantHint == "" {
			wantHint = g.IMAPAccessMsg // no wording of its own: the generic one
		}
		if wantHint == "" || IMAPAccessHint(profile) != wantHint {
			t.Errorf("%s: IMAP access hint is not the preset's", profile)
		}
		if p.SendRatePerMinute != 0 {
			t.Errorf("%s: a send rate is stated; it needs a source and a limiter that reads it", profile)
		}
	}
	// Unknown and empty profiles get the generic preset, and say they are unknown.
	for _, profile := range []string{"", "no-such-provider"} {
		p, known := Lookup(profile)
		if known || p.Profile != ProfileGeneric {
			t.Errorf("Lookup(%q) = %q known=%v", profile, p.Profile, known)
		}
	}
}

// Every special-use fallback maps to the right attribute and only top-level.
func TestFolderFallbackNames(t *testing.T) {
	for _, c := range []struct{ profile, name, want string }{
		// Fastmail documents no folder names, so nothing is guessed.
		{ProfileFastmail, "Sent", ""}, {ProfileFastmail, "Drafts", ""}, {ProfileFastmail, "Trash", ""},
		{ProfileFastmail, "Spam", ""}, {ProfileFastmail, "Archive", ""}, {ProfileFastmail, "Sent Items", ""},
		{ProfileMicrosoft, "Sent Items", `\Sent`}, {ProfileMicrosoft, "Deleted Items", `\Trash`},
		{ProfileMicrosoft, "Sent", ""}, // and the reverse
		{ProfileMigadu, "Sent", ""}, {ProfileGeneric, "Sent", ""}, {ProfileGmail, "Sent", ""},
	} {
		if got := FolderSpecialUse(c.profile, c.name, '/'); got != c.want {
			t.Errorf("FolderSpecialUse(%s, %q) = %q, want %q", c.profile, c.name, got, c.want)
		}
	}
}

// DETECTION AT CONNECT: each provider's published hosts pick its preset; a
// lookalike or an unknown host never does.
func TestDetectProfile(t *testing.T) {
	for _, c := range []struct{ imap, smtp, want string }{
		{"imap.gmail.com", "smtp.gmail.com", ProfileGmail},
		{"outlook.office365.com", "smtp.office365.com", ProfileMicrosoft},
		{"imap-mail.outlook.com", "smtp-mail.outlook.com", ProfileMicrosoft},
		{"imap.fastmail.com", "smtp.fastmail.com", ProfileFastmail},
		{"imap.migadu.com", "smtp.migadu.com", ProfileMigadu},
		{"IMAP.FastMail.com.", "", ProfileFastmail},                // case and trailing dot
		{" imap.gmail.com ", "", ProfileGmail},                     // whitespace
		{"mail.example.com", "smtp.fastmail.com", ProfileFastmail}, // SMTP alone identifies
		{"imap.gmail.com", "smtp.fastmail.com", ProfileGmail},      // IMAP wins
		{"mail.example.com", "smtp.example.com", ProfileGeneric},
		{"imap.gmail.com.evil.example", "", ProfileGeneric}, // lookalike
		{"evilimap.fastmail.com", "", ProfileGeneric},
		{"", "", ProfileGeneric},
	} {
		if got := DetectProfile(c.imap, c.smtp); got != c.want {
			t.Errorf("DetectProfile(%q, %q) = %q, want %q", c.imap, c.smtp, got, c.want)
		}
	}
}

// A host belongs to one preset only, or detection would depend on map order.
func TestPresetHostsAreUnique(t *testing.T) {
	seen := map[string]string{}
	for _, p := range Presets() {
		for _, h := range append(append([]string{}, p.IMAPHosts...), p.SMTPHosts...) {
			if h != strings.ToLower(h) {
				t.Errorf("%s: host %q is not lower-case", p.Profile, h)
			}
			if other, dup := seen[h]; dup {
				t.Errorf("host %q is in both %s and %s", h, other, p.Profile)
			}
			seen[h] = p.Profile
		}
	}
}

// Learning folders (#414): only Fastmail names them, and the names are
// lower-case so a client can compare them without regard to case.
func TestLearnFolderNames(t *testing.T) {
	fm, _ := Lookup(ProfileFastmail)
	if len(fm.LearnFolders.AsJunk) == 0 || len(fm.LearnFolders.AsNotJunk) == 0 {
		t.Fatalf("fastmail learning folders = %+v, want both named", fm.LearnFolders)
	}
	for _, p := range Presets() {
		for _, n := range append(append([]string{}, p.LearnFolders.AsJunk...), p.LearnFolders.AsNotJunk...) {
			if n != strings.ToLower(n) {
				t.Errorf("%s: learning folder name %q is not lower-case", p.Profile, n)
			}
		}
		if p.Profile != ProfileFastmail && (len(p.LearnFolders.AsJunk) > 0 || len(p.LearnFolders.AsNotJunk) > 0) {
			t.Errorf("%s names learning folders without a documented source", p.Profile)
		}
	}
}
