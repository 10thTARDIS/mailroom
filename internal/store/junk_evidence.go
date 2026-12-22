// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"fmt"

	"github.com/oklog/ulid/v2"
)

// The user's own junk decisions, kept as evidence (ADR-064 sections 2 and 8).
//
// WHAT IS RECORDED. One app.junk_evidence row when the USER moves a message into
// the Junk-role mailbox of an account (direction 'junk') or out of it to
// anywhere but Trash (direction 'notJunk'). Nothing reads the rows yet; they are
// recorded from now so that junk learning, when it is built, starts with history.
//
// WHO IS NEVER EVIDENCE (ADR-064 section 2, ADR-042 section 3a). Recording is
// OPT-IN: only a caller that sets EmailUpdate.RecordJunkEvidence records
// anything, and the only such caller is Email/set on a browser session or a
// signed-in app device. Every other path reaches applyEmailUpdate with the
// field false: an API key or agent, a rule, ingest, a block (MoveBlockedArrival
// uses the ordinary move with a zero LabelSource, which is exactly why this is a
// separate opt-in rather than inferred from the label source), Mailroom's own
// placements, the day-one and drawer sweeps, and the admin tools. A label source
// that names an automation is refused here too, as a second guard.
//
// NOT JMAP-VISIBLE, SO NO change_log ROW. The load-bearing invariant covers
// mutations of JMAP-visible objects (messages, mailboxes, labels, threads,
// identities, contacts, submissions). This table is private bookkeeping that no
// client can query or sync, so inserting here deliberately appends no change
// row; the Email change row the move itself owes is appended as before.
//
// ATOMICITY. The insert runs inside the same transaction as the move, and an
// error from it is returned, not swallowed: the move and its evidence commit or
// roll back together. A move that fails (and so rolls back the Email/set
// transaction) therefore leaves no evidence.

// Junk evidence directions and sources, the CHECK values of migration 00114.
const (
	JunkEvidenceJunk    = "junk"
	JunkEvidenceNotJunk = "notJunk"

	JunkSourceMarkJunk = "markJunk" // reserved for the Mark as junk action
	JunkSourceNotJunk  = "notJunk"  // a Not junk action (the $junk keyword removed)
	JunkSourceMove     = "move"     // a plain move into or out of Junk
)

// mailboxRoleRef is a mailbox's account and role.
type mailboxRoleRef struct {
	account string
	role    string
}

// mailboxRoleRefs resolves mailbox ids to account and role.
func (tx *UserTx) mailboxRoleRefs(ctx context.Context, ids []string) ([]mailboxRoleRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT account_id, imap_name, COALESCE(special_use, '')
		  FROM app.mailboxes
		 WHERE user_id = $1 AND id = ANY($2)`,
		tx.userID.String(), ids)
	if err != nil {
		return nil, fmt.Errorf("store: junk evidence (mailbox roles): %w", err)
	}
	defer rows.Close()
	var out []mailboxRoleRef
	for rows.Next() {
		var acct, name, su string
		if err := rows.Scan(&acct, &name, &su); err != nil {
			return nil, fmt.Errorf("store: junk evidence (scan mailbox): %w", err)
		}
		out = append(out, mailboxRoleRef{account: acct, role: roleForMailbox(name, su)})
	}
	return out, rows.Err()
}

// recordJunkMoveEvidence is called by applyEmailUpdate for a real canonical move
// (the destination differs from where the message already is), BEFORE the
// canonical placement is overwritten, so the "before" side is still readable. It
// compares the Junk ROLE of the message's mailbox before and after, per account.
// Already-in-Junk to Junk, and Junk to Junk, record nothing; a move to Trash is a
// dismissal, not a verdict, and records nothing.
//
// It returns the decisions it recorded evidence for, one per account. That list
// is exactly "the user's own Mark as junk or Not junk" and is what the learning
// folder copy (junk_learning_folders.go) is driven by, so a copy can never
// happen for a move that was not also counted as the user's evidence.
func (tx *UserTx) recordJunkMoveEvidence(ctx context.Context, msgID ulid.ULID, movedMailbox string, dest ulid.ULID, notJunkAction bool) ([]JunkDecision, error) {
	after, err := tx.mailboxRoleRefs(ctx, []string{dest.String()})
	if err != nil {
		return nil, err
	}
	if len(after) != 1 {
		return nil, nil
	}
	dst := after[0]

	// Where the message is now: the canonical placement when there is one,
	// otherwise its live provenance (the same precedence GetEmails reads).
	var beforeIDs []string
	if movedMailbox != "" {
		beforeIDs = []string{movedMailbox}
	} else {
		rows, err := tx.tx.Query(ctx, `
			SELECT DISTINCT mailbox_id FROM app.message_provenance
			 WHERE user_id = $1 AND message_id = $2 AND state = 'live'`,
			tx.userID.String(), msgID.String())
		if err != nil {
			return nil, fmt.Errorf("store: junk evidence (provenance): %w", err)
		}
		for rows.Next() {
			var m string
			if err := rows.Scan(&m); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: junk evidence (scan provenance): %w", err)
			}
			beforeIDs = append(beforeIDs, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	before, err := tx.mailboxRoleRefs(ctx, beforeIDs)
	if err != nil {
		return nil, err
	}
	wasJunk := map[string]bool{}
	for _, b := range before {
		if b.role == "junk" {
			wasJunk[b.account] = true
		}
	}

	switch dst.role {
	case "junk":
		if wasJunk[dst.account] {
			return nil, nil // already in this account's Junk: a no-op
		}
		if err := tx.insertJunkEvidence(ctx, msgID, dst.account, JunkEvidenceJunk, JunkSourceMove); err != nil {
			return nil, err
		}
		return []JunkDecision{{AccountID: dst.account, Direction: JunkEvidenceJunk}}, nil
	case "trash":
		return nil, nil
	}
	source := JunkSourceMove
	if notJunkAction {
		source = JunkSourceNotJunk
	}
	var decisions []JunkDecision
	for acct := range wasJunk {
		if err := tx.insertJunkEvidence(ctx, msgID, acct, JunkEvidenceNotJunk, source); err != nil {
			return nil, err
		}
		decisions = append(decisions, JunkDecision{AccountID: acct, Direction: JunkEvidenceNotJunk})
	}
	return decisions, nil
}

func (tx *UserTx) insertJunkEvidence(ctx context.Context, msgID ulid.ULID, accountID, direction, source string) error {
	if _, err := tx.tx.Exec(ctx, `
		INSERT INTO app.junk_evidence (id, user_id, account_id, message_id, sender, direction, source)
		SELECT $1::app.ulid, $2::app.ulid, $3::app.ulid, m.id, lower(btrim(COALESCE(m.from_address::text, ''))), $5::text, $6::text
		  FROM app.messages m
		 WHERE m.user_id = $2::app.ulid AND m.id = $4::app.ulid`,
		NewULID().String(), tx.userID.String(), accountID, msgID.String(), direction, source); err != nil {
		return fmt.Errorf("store: record junk evidence: %w", err)
	}
	return nil
}
