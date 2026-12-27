// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"testing"

	"github.com/oklog/ulid/v2"
)

var mdnSentTo = []string{"reader@example.net", "other@example.org"}

// THE NEGATIVE CONTROL. A forged receipt: the right Original-Message-ID, the
// real recipient written into Final-Recipient, but sent from an address nobody
// authenticated. It must be recorded as a claim and never as a fact.
func TestForgedMDNIsNeverVerified(t *testing.T) {
	forged := MDNRecord{
		OriginalMessageID: "m1@example.com",
		FinalRecipient:    "reader@example.net", // the attacker names the real recipient
		FromAddress:       "attacker@example.invalid",
		Authenticated:     false,
		Disposition:       "displayed",
	}
	rcpt, verified := mdnVerdict(forged, mdnSentTo)
	if verified {
		t.Fatal("a forged MDN (no authentication, Final-Recipient set to the real recipient) was verified")
	}
	if rcpt == "" {
		t.Error("an unverified claim still has to name who it claims to be from")
	}

	// Even authenticated, an attacker's own address is not a recipient.
	forged.Authenticated = true
	if _, verified := mdnVerdict(forged, mdnSentTo); verified {
		t.Fatal("an authenticated MDN from someone who was not a recipient was verified")
	}

	// And the same From, unauthenticated, even from a real recipient's address.
	spoof := MDNRecord{FromAddress: "reader@example.net", FinalRecipient: "reader@example.net", Authenticated: false}
	if _, verified := mdnVerdict(spoof, mdnSentTo); verified {
		t.Fatal("an unauthenticated From was verified because it matched a recipient")
	}
}

func TestAuthenticatedMDNFromARecipientIsVerified(t *testing.T) {
	rec := MDNRecord{
		FromAddress:       "Reader@Example.net",
		FinalRecipient:    "reader@example.net",
		OriginalRecipient: "reader@example.net",
		Authenticated:     true,
	}
	rcpt, verified := mdnVerdict(rec, mdnSentTo)
	if !verified || rcpt != "reader@example.net" {
		t.Fatalf("verdict = %q verified=%v, want the recipient, verified", rcpt, verified)
	}
	// A report with no recipient fields is judged on the From alone.
	rec.FinalRecipient, rec.OriginalRecipient = "", ""
	if _, verified := mdnVerdict(rec, mdnSentTo); !verified {
		t.Error("an authenticated recipient with no recipient fields was not verified")
	}
}

// A report whose own recipient field disagrees with the authenticated From is
// treated as unverified: the sender of the MDN is contradicting themselves.
func TestMDNRecipientFieldDisagreementIsUnverified(t *testing.T) {
	rec := MDNRecord{FromAddress: "reader@example.net", FinalRecipient: "someone-else@example.net", Authenticated: true}
	if _, verified := mdnVerdict(rec, mdnSentTo); verified {
		t.Error("Final-Recipient disagreeing with the authenticated From was verified")
	}
	rec = MDNRecord{FromAddress: "reader@example.net", OriginalRecipient: "someone-else@example.net", Authenticated: true}
	if _, verified := mdnVerdict(rec, mdnSentTo); verified {
		t.Error("Original-Recipient disagreeing with the authenticated From was verified")
	}
}

// Only a verified receipt with an account leaves the Inbox. Every other row is
// the negative control: an unverified claim, or one with nowhere to be filed, is
// never hidden.
func TestMDNFilesOutOfInboxOnlyWhenVerified(t *testing.T) {
	acct := NewULID()
	for _, tc := range []struct {
		name     string
		verified bool
		account  ulid.ULID
		want     bool
	}{
		{"verified with an account", true, acct, true},
		{"unverified claim stays", false, acct, false},
		{"verified without an account stays", true, ulid.ULID{}, false},
		{"unverified without an account stays", false, ulid.ULID{}, false},
	} {
		if got := mdnFilesOutOfInbox(tc.verified, tc.account); got != tc.want {
			t.Errorf("%s: mdnFilesOutOfInbox = %v, want %v", tc.name, got, tc.want)
		}
	}
}
