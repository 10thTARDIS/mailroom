// SPDX-License-Identifier: AGPL-3.0-only

package gmaillabel

// GMAIL'S "SHOW IN IMAP" SETTING (ADR-047 §8).
//
// Gmail lets a person hide each system label from IMAP, and on a fresh
// consumer account the settings arrive OFF for All Mail, Sent, Drafts, Spam
// and Trash (LIST showed only INBOX and Important). Mailroom reads All Mail,
// so with it hidden a sync would see almost nothing, and reading the label
// folders instead is the multiplied download ADR-047 exists to prevent.
//
// So every Gmail pass checks, after authentication and before it fetches
// anything, which system mailboxes the server lists. The result is a small
// set of stable codes; one of them blocks the sync and the others warn.
// The codes are recorded per account (app.account_sync_status.gmail_setup),
// rewritten on every pass, so a code clears itself on the first pass that
// finds the label visible.

// The setup codes.
const (
	// SetupAllMailHidden BLOCKS the sync: no \All mailbox is listed.
	SetupAllMailHidden = "gmail_all_mail_hidden"
	// SetupTrashHidden warns: no \Trash mailbox is listed. The sync runs;
	// a message trashed in Gmail leaves All Mail and Mailroom cannot see
	// where it went, so it is treated as deleted (and returns if restored).
	SetupTrashHidden = "gmail_trash_hidden"
	// SetupSpamHidden warns: no \Junk mailbox is listed, so Spam is not
	// imported and a message Gmail files as spam is treated as deleted.
	SetupSpamHidden = "gmail_spam_hidden"
)

// SetupFix is the exact instruction, shared by every message below.
const SetupFix = "In Gmail on the web: Settings → See all settings → Labels → System labels → " +
	"tick Show in IMAP for All Mail, Sent, Drafts, Spam and Trash."

// SetupBlocks reports whether a code stops the account from syncing.
func SetupBlocks(code string) bool { return code == SetupAllMailHidden }

// SetupMessage is the plain-English text for a code, or "" for an unknown one.
func SetupMessage(code string) string {
	switch code {
	case SetupAllMailHidden:
		return "Mailroom cannot see this Gmail account's All Mail, so it has not imported anything. " + SetupFix +
			" Syncing starts by itself within a few minutes of All Mail becoming visible."
	case SetupTrashHidden:
		return "Gmail is not showing Trash to Mailroom, so a message you delete in Gmail will show in Mailroom as deleted instead of in Trash. " +
			SetupFix
	case SetupSpamHidden:
		return "Gmail is not showing Spam to Mailroom, so spam is not imported. " + SetupFix
	}
	return ""
}

// SetupCodes lists the codes the given mailbox roles leave unmet, blocking
// ones first: haveAll, haveTrash and haveJunk say which system mailboxes the
// server listed (and let the client select).
func SetupCodes(haveAll, haveTrash, haveJunk bool) []string {
	var out []string
	if !haveAll {
		out = append(out, SetupAllMailHidden)
	}
	if !haveTrash {
		out = append(out, SetupTrashHidden)
	}
	if !haveJunk {
		out = append(out, SetupSpamHidden)
	}
	return out
}

// HasBlocking reports whether any code in codes blocks the sync.
func HasBlocking(codes []string) bool {
	for _, c := range codes {
		if SetupBlocks(c) {
			return true
		}
	}
	return false
}
