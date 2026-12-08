// SPDX-License-Identifier: AGPL-3.0-only

package oauthmail

// THE GMAIL SYNC HOLD (#52, ADR-047; coordinator decision 2026-10-27) — LIFTED
// in v1.108 (#3).
//
// Without Mailroom's Gmail sync model (All Mail once plus X-GM-LABELS, a
// daily download budget, newest-first import), syncing a Gmail account would
// walk every label folder with no byte budget — exactly the
// pattern that can trip Google's daily IMAP download limit and suspend the
// person's IMAP everywhere, their phone included. So a connected Gmail OAuth
// account was created with sync OFF, carrying a stable reason, and every door
// that could switch it on refused while the hold stood:
//
//   - the connect callback creates (and a reconnect re-attaches) it with
//     sync_enabled = !held (connect.go);
//   - Account/set syncEnabled:true is refused while held (internal/api/account.go);
//   - mailroom-admin enable-account is refused while held (cmd/mailroom-admin);
//   - Account/getHealth reports the reason as syncHold (computed, not stored);
//   - and, behind all of them, the sync resolver refuses to prepare a held
//     account at all (syncrunner.ErrSyncHeld), so an account enabled by any
//     other route is still never dialled for sync.
//
// Increment 5a built the model (internal/mailsync/gmail.go) and the read-only
// census; v1.107's gmail-probe settled the points ADR-047 had marked
// UNVERIFIED against a real account (§8: a label change DOES bump MODSEQ;
// CONDSTORE is advertised after authentication; Trash strips the labels and
// All Mail membership and restores them). v1.108 therefore flips
// GmailSyncReady to true, the ONE line that lifts the hold. Everything that
// branches on SyncHold stays in place and keeps working: it answers "not held"
// for every account, and a test (and any future need) can inject a hold with
// syncrunner.WithSyncHold. Microsoft accounts were never held.
//
// What replaced the hold as the safety is the model itself: the daily download
// budget, the census-first first pass (the size is read and shown before the
// first body is downloaded), and the refusal to sync an account whose Gmail
// hides All Mail from IMAP (gmaillabel.SetupAllMailHidden). Writeback is a
// separate switch and stays held, below.

// GmailSyncReady says whether Gmail accounts may sync. True since v1.108.
const GmailSyncReady = true

// THE GMAIL WRITEBACK SWITCH (#52, ADR-047 §3 and §9, ADR-028). Increment 5a
// brought the Gmail READ path; increment 5b BUILT Mailroom's Gmail writeback
// (internal/writeback/gmail.go: STORE ±X-GM-LABELS, MOVE to and from Trash
// and Spam, no EXPUNGE outside them) and held it behind this switch until a
// live test settled what Gmail does with a STORE naming a label that does not
// exist, a MOVE into All Mail and an EXPUNGE in Drafts. That test ran (§8) and
// the switch is TRUE since v1.108: a Gmail OAuth account follows its own
// writeback_enabled column like any other account. The connect callback still
// creates it with writeback off, so a person chooses when Mailroom writes to
// their Gmail.
//
// The hold's machinery stays behind the one switch, so lowering it again is a
// one-line change: while it is false Account/set refuses writebackEnabled for
// a Gmail OAuth account (internal/api/account.go), the store suppresses every
// intent for it (store.EnqueueIntent; store.gmailWritebackHeldSQL), and the
// runner refuses to dial it (writeback.Runner.DrainAccount;
// store.GmailWritebackHeld).
//
// Rows born 'suppressed' while the hold stood are NOT replayed by lifting it
// (ADR-047 §9): nothing promotes them, because weeks-old stars, reads and
// labels would overwrite what the person has done in Gmail since.
//
// It is a SIBLING of GmailSyncReady, not the same switch, deliberately.

// GmailWritebackReady says whether Mailroom may write to Gmail OAuth
// accounts. True since v1.108. Flip it together with store.GmailWritebackReady
// (a test checks they agree).
const GmailWritebackReady = true

// The writeback hold's stable reason.
const (
	WritebackHoldGmailPending        = "gmail_writeback_pending"
	WritebackHoldGmailPendingMessage = "Changes you make in Mailroom are not sent back to Gmail yet; that arrives in a later update."
)

// WritebackHold reports whether an account's writeback must stay off, and
// why. Pure, like SyncHold.
func WritebackHold(authKind, providerProfile string) (code, message string, held bool) {
	if !GmailWritebackReady && authKind == "oauth2" && providerProfile == "gmail" {
		return WritebackHoldGmailPending, WritebackHoldGmailPendingMessage, true
	}
	return "", "", false
}

// The sync hold's stable reason, reported only while GmailSyncReady is false
// (or by a test that injects the hold): a machine code the UI can key on and
// the text it can show.
const (
	SyncHoldGmailPending        = "gmail_sync_pending"
	SyncHoldGmailPendingMessage = "Gmail sync is not switched on in this version of Mailroom; your account is connected and ready."
)

// ProviderForProfile maps an OAuth account's provider profile back to its
// provider, for an account whose grant is gone (disconnected): "gmail" is
// Google, "microsoft" is Microsoft, anything else is unknown ("").
func ProviderForProfile(profile string) string {
	switch profile {
	case "gmail":
		return ProviderGoogle
	case "microsoft":
		return ProviderMicrosoft
	}
	return ""
}

// SyncHold reports whether an account's sync must stay off, and why. It is a
// pure function of the account's kind and profile and the switch above, so
// there is nothing to store and nothing to migrate when the switch flips.
func SyncHold(authKind, providerProfile string) (code, message string, held bool) {
	if !GmailSyncReady && authKind == "oauth2" && providerProfile == "gmail" {
		return SyncHoldGmailPending, SyncHoldGmailPendingMessage, true
	}
	return "", "", false
}
