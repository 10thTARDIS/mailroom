//go:build integration

// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/oklog/ulid/v2"
)

func (f *gmailFixture) copies(t *testing.T, name string) map[ulid.ULID]GmailLabelCopy {
	t.Helper()
	out := map[ulid.ULID]GmailLabelCopy{}
	if err := f.st.UserTx(context.Background(), f.user, func(tx *UserTx) error {
		cs, err := tx.GmailLabelCopies(context.Background(), f.gmail, "[Gmail]/All Mail", name)
		for _, c := range cs {
			out[c.ProvenanceID] = c
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestGmailLabelCopiesListsOnlyWhatDiffers (#37 follow-up): for one Gmail label
// name, the account's live copies in All Mail where Gmail and Mailroom
// disagree, ignoring case: carried in Gmail but no mirrored Mailroom label
// wants it (remove, with Gmail's spelling), or wanted but not carried (add).
// A copy where they agree, a copy in another mailbox, a never-read copy's
// removal, an unmirrored label and another user's rows are not listed.
func TestGmailLabelCopiesListsOnlyWhatDiffers(t *testing.T) {
	f := newGmailFixture(t)
	ctx := context.Background()

	// gone: Gmail carries "Old"; Mailroom's "Old" label is deleted.
	gone := f.message(t, "gone", "")
	f.prov(t, gone, f.gmail, f.allMail, 10)
	f.observe(t, gone, f.allMail, 10, "Old")
	old := f.labelMessage(t, gone, "Old")
	f.deleteLabel(t, old)
	// wanted: Mailroom has "Kept" (spelt differently from Gmail's), Gmail does not.
	wanted := f.message(t, "wanted", "")
	f.prov(t, wanted, f.gmail, f.allMail, 11)
	f.observe(t, wanted, f.allMail, 11)
	f.labelMessage(t, wanted, "kept")
	// agree: both carry it.
	agree := f.message(t, "agree", "")
	f.prov(t, agree, f.gmail, f.allMail, 12)
	f.observe(t, agree, f.allMail, 12, "KEPT")
	f.labelMessage(t, agree, "kept")
	// unread: never observed (gm_labels NULL), wanted: an add, never a removal.
	unread := f.message(t, "unread", "")
	f.prov(t, unread, f.gmail, f.allMail, 13)
	f.labelMessage(t, unread, "kept")
	// elsewhere: a copy in Spam is not All Mail.
	elsewhere := f.message(t, "elsewhere", "")
	f.prov(t, elsewhere, f.gmail, f.spam, 14)
	f.labelMessage(t, elsewhere, "kept")
	// local: an unmirrored label of the same name wants nothing in Gmail.
	f.exec(t, `UPDATE app.labels SET mirror_to_imap = false WHERE user_id = $1 AND lower(name) = 'kept'`, f.user.String())
	local := f.copies(t, "Kept")
	f.exec(t, `UPDATE app.labels SET mirror_to_imap = true WHERE user_id = $1 AND lower(name) = 'kept'`, f.user.String())

	byMsg := func(cs map[ulid.ULID]GmailLabelCopy, mailbox ulid.ULID) map[ulid.ULID]GmailLabelCopy {
		out := map[ulid.ULID]GmailLabelCopy{}
		for _, m := range []ulid.ULID{gone, wanted, agree, unread} {
			if c, ok := cs[f.provID(t, m, mailbox)]; ok {
				out[m] = c
			}
		}
		return out
	}

	olds := byMsg(f.copies(t, "old"), f.allMail)
	if c, ok := olds[gone]; !ok || !c.Has || c.Want || c.GmailName != "Old" {
		t.Errorf("gone: %+v (listed %v), want a removal spelt Old", c, ok)
	}
	if len(olds) != 1 {
		t.Errorf("old: %d copies listed, want 1: %+v", len(olds), olds)
	}
	kept := byMsg(f.copies(t, "Kept"), f.allMail)
	if c, ok := kept[wanted]; !ok || !c.Want || c.Has || c.UID != 11 || c.UIDValidity == 0 {
		t.Errorf("wanted: %+v (listed %v), want an add", c, ok)
	}
	if c, ok := kept[unread]; !ok || !c.Want || c.Has {
		t.Errorf("unread: %+v (listed %v), want an add", c, ok)
	}
	if _, ok := kept[agree]; ok {
		t.Error("agree: listed although Gmail and Mailroom agree")
	}
	if len(kept) != 2 {
		t.Errorf("kept: %d copies listed, want 2", len(kept))
	}
	// The Spam copy wants the label but is not in All Mail: never listed.
	if _, ok := f.copies(t, "Kept")[f.provID(t, elsewhere, f.spam)]; ok {
		t.Error("elsewhere: a copy outside All Mail was listed")
	}
	// KEPT carried by Gmail with no mirrored label: a removal.
	if c, ok := byMsg(local, f.allMail)[agree]; !ok || !c.Has || c.Want || c.GmailName != "KEPT" {
		t.Errorf("unmirrored: agree = %+v (listed %v), want a removal", c, ok)
	}
	if _, ok := byMsg(local, f.allMail)[unread]; ok {
		t.Error("unmirrored: a never-read copy was listed as a removal")
	}
	// Another user sees nothing of this account.
	if err := f.st.UserTx(ctx, f.other, func(tx *UserTx) error {
		cs, err := tx.GmailLabelCopies(ctx, f.gmail, "[Gmail]/All Mail", "Kept")
		if len(cs) != 0 {
			t.Errorf("another user saw %d copies", len(cs))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
