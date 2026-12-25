// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package ingest

import (
	"context"
	"testing"
)

// A message that says it is from the user is one they wrote only with evidence.
// Otherwise a forger could make any address one the user has written to: a saved
// contact, a domain Mailroom knows, somebody who gets the out-of-office reply.
func TestWrittenToNeedsEvidence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const trusted = "mx.provider.example"
	ing := New(f.st, f.ing.blobs, WithTrustedAuthservIDs([]string{trusted}))
	const received = "Received: from mail.example.net by mx.provider.example; Mon, 12 Jul 2026 10:00:00 +0000"
	f.lpAddIdentity(t, "me@own.example")
	drafts, sent := f.draftsFixture(t)
	uid := int64(9000)
	for _, tc := range []struct {
		name    string
		headers []string
		how     func(*Provenance)
		archive bool
		want    bool
	}{
		{name: "forged", headers: []string{received}},
		{name: "forged-unsigned-gmail", headers: []string{received}, how: func(p *Provenance) { p.Gmail = &GmailReading{MsgID: 1, ThrID: 1, Labels: []string{`\Inbox`}} }},
		{name: "forged-verdict", headers: []string{received, "Authentication-Results: evil.example; dmarc=pass header.from=own.example"}},
		{name: "forged-failed", headers: []string{received, "Authentication-Results: " + trusted + "; dmarc=fail header.from=own.example"}},
		{name: "forged-archive", headers: []string{received, "Authentication-Results: " + trusted + "; dmarc=fail header.from=own.example"}, archive: true},
		{name: "draft", how: func(p *Provenance) { p.MailboxID = drafts; p.RemoteFlags = []string{`\Draft`} }},
		{name: "in-sent", headers: []string{received}, how: func(p *Provenance) { p.MailboxID = sent }, want: true},
		{name: "gmail-sent", headers: []string{received}, how: func(p *Provenance) { p.Gmail = &GmailReading{MsgID: 2, ThrID: 2, Labels: []string{`\Sent`}} }, want: true},
		{name: "vouched-for", headers: []string{received, "Authentication-Results: " + trusted + "; dmarc=pass header.from=own.example"}, want: true},
		{name: "filed-elsewhere", want: true},
		{name: "archive", headers: []string{received}, archive: true, want: true},
	} {
		to := tc.name + "@peer.example"
		raw := rawFrom("Me <me@own.example>", tc.name, tc.name+"@own.example", append([]string{"Cc: " + to}, tc.headers...)...)
		uid++
		var err error
		if tc.archive {
			_, err = ing.IngestArchive(ctx, f.userID, f.dek, f.dekID, raw, Archive{MailboxID: f.mailboxB})
		} else {
			p := f.prov(f.mailboxA, uid, nil)
			if tc.how != nil {
				tc.how(&p)
			}
			_, err = ing.Ingest(ctx, f.userID, f.dek, f.dekID, raw, p)
		}
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var written, saved bool
		if err := f.super.QueryRow(ctx, `
			SELECT a.outbound_count > 0, c.saved_at IS NOT NULL FROM app.contact_addresses a JOIN app.contacts c ON c.id = a.contact_id
			 WHERE a.user_id = $1 AND a.address = $2`, f.userID.String(), to).Scan(&written, &saved); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if written != tc.want || saved != tc.want {
			t.Errorf("%s: written to %t, saved %t, want %t", tc.name, written, saved, tc.want)
		}
	}
}
