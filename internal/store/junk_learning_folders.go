// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"
)

// JUNK FEEDBACK THROUGH LEARNING FOLDERS (#414).
//
// Some providers ignore a move into or out of Junk and the $Junk/$NotJunk
// keywords for training, and learn only from folders the user names ("learn as
// junk" and "learn as not junk"; docs/provider-junk-feedback.md). An account may
// name those two folders (app.accounts.learn_junk_mailbox_id and
// learn_not_junk_mailbox_id). When BOTH are set, the user's own Mark as junk and
// Not junk also COPY the message into the matching folder, beside the ordinary
// move.
//
// WHAT THE COPY IS. A writeback intent with op 'copy' (IntentCopy), enqueued
// BEFORE the move so the engine, which applies an action's intents in enqueue
// order, copies from the folder the message is leaving. It is provider-side
// only: it creates no JMAP-visible object and appends no change_log row (the
// intent queue is private machinery, writeback.go). The account's settings
// change itself appends the Account change row, in UpdateAccount.
//
// WHAT IT IS NOT. It is not a second piece of evidence: junk_evidence is
// written once, by the move, exactly as before. It never moves the message, so
// the message's own place is unchanged. Moves by rules, assistants, blocks and
// the provider never reach it, because it is driven only by the decisions
// recordJunkMoveEvidence returns, which the user's own action alone produces.
//
// THE NEXT SYNC. The copy lands in a folder Mailroom syncs like any other, with
// the same bytes. Ingest identifies a message by its content hash, so the copy
// is recorded as one more provenance row on the SAME message, never as a second
// message (mailsync's duplicate-delivery handling, #206).

// ErrLearningFolder is returned (wrapped in a LearningFolderError) when the
// learning folders of an Account patch are not acceptable.
var ErrLearningFolder = errors.New("store: invalid learning folder")

// LearningFolderError says which property was refused and why. Property is the
// Account property name ("learnAsJunkMailboxId" or "learnAsNotJunkMailboxId").
type LearningFolderError struct {
	Property string
	Reason   string
}

func (e *LearningFolderError) Error() string { return e.Property + ": " + e.Reason }
func (e *LearningFolderError) Unwrap() error { return ErrLearningFolder }

// JunkFeedbackOn reports whether the option is on: both folders are set.
func JunkFeedbackOn(a Account) bool {
	return a.LearnJunkMailboxID != nil && a.LearnNotJunkMailboxID != nil
}

// JunkDecision is one account's recorded Mark as junk or Not junk by the user.
type JunkDecision struct {
	AccountID string // the account's id
	Direction string // JunkEvidenceJunk or JunkEvidenceNotJunk
}

// checkLearningFolders validates the merged learning folders of account id:
// each must be a folder of THIS account that is not Inbox, Junk or Trash, and
// the two must differ.
func (tx *UserTx) checkLearningFolders(ctx context.Context, id ulid.ULID, n Account) error {
	check := func(prop string, mb *ulid.ULID) error {
		if mb == nil {
			return nil
		}
		if n.ProviderProfile == "gmail" {
			// Gmail has no folders a copy could be filed in; the writeback
			// engine would dead-letter every copy (writeback/gmail.go).
			return &LearningFolderError{prop, "Gmail does not use learning folders"}
		}
		var imapName, specialUse, account string
		err := tx.tx.QueryRow(ctx, `
			SELECT imap_name, COALESCE(special_use, ''), account_id FROM app.mailboxes
			 WHERE user_id = $1 AND id = $2`,
			tx.userID.String(), mb.String()).Scan(&imapName, &specialUse, &account)
		if err != nil {
			if isNoRows(err) {
				return &LearningFolderError{prop, "no such folder"}
			}
			return fmt.Errorf("store: check learning folder: %w", err)
		}
		if account != id.String() {
			return &LearningFolderError{prop, "the folder belongs to a different account"}
		}
		switch roleForMailbox(imapName, specialUse) {
		case "inbox", "junk", "trash":
			return &LearningFolderError{prop, "Inbox, Junk and Trash cannot be a learning folder"}
		}
		return nil
	}
	if err := check("learnAsJunkMailboxId", n.LearnJunkMailboxID); err != nil {
		return err
	}
	if err := check("learnAsNotJunkMailboxId", n.LearnNotJunkMailboxID); err != nil {
		return err
	}
	if n.LearnJunkMailboxID != nil && n.LearnNotJunkMailboxID != nil &&
		*n.LearnJunkMailboxID == *n.LearnNotJunkMailboxID {
		return &LearningFolderError{"learnAsNotJunkMailboxId", "the two learning folders must be different"}
	}
	return nil
}

// learningFolder is where a decision's copy goes: the folder's raw IMAP name.
type learningFolder struct{ junk, notJunk string }

// learningFolders returns, for each of the given accounts that has the option
// ON (both folders set and still present), the two folders' IMAP names. An
// account without the option is absent from the map, which is the gate.
func (tx *UserTx) learningFolders(ctx context.Context, accounts []string) (map[string]learningFolder, error) {
	out := map[string]learningFolder{}
	if len(accounts) == 0 {
		return out, nil
	}
	rows, err := tx.tx.Query(ctx, `
		SELECT a.id, mj.imap_name, mn.imap_name
		  FROM app.accounts a
		  JOIN app.mailboxes mj ON mj.user_id = a.user_id AND mj.id = a.learn_junk_mailbox_id
		  JOIN app.mailboxes mn ON mn.user_id = a.user_id AND mn.id = a.learn_not_junk_mailbox_id
		 WHERE a.user_id = $1 AND a.id = ANY($2::text[])`,
		tx.userID.String(), accounts)
	if err != nil {
		return nil, fmt.Errorf("store: learning folders: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, j, n string
		if err := rows.Scan(&id, &j, &n); err != nil {
			return nil, fmt.Errorf("store: scan learning folders: %w", err)
		}
		out[id] = learningFolder{junk: j, notJunk: n}
	}
	return out, rows.Err()
}

// enqueueJunkLearningCopies enqueues the copy intents for the user's own junk
// decisions. It is called once per Email/set, BEFORE the move's intents.
func (tx *UserTx) enqueueJunkLearningCopies(ctx context.Context, action ulid.ULID, source string, messageID ulid.ULID, decisions []JunkDecision) error {
	for _, d := range decisions {
		if err := tx.EnqueueLearningCopy(ctx, action, source, messageID, d); err != nil {
			return err
		}
	}
	return nil
}

// EnqueueLearningCopy is THE HOOK for "a message's junk decision also files a
// copy in the account's learning folder". Today only the user's own Mark as
// junk and Not junk call it (through enqueueJunkLearningCopies). A learned
// placement (ADR-064 section 5) would call it too once that build lands; it is
// deliberately NOT wired, so a learned move teaches the provider nothing until
// that decision is made on purpose.
//
// It enqueues nothing for an account without the option on, so a caller needs
// no check of its own.
func (tx *UserTx) EnqueueLearningCopy(ctx context.Context, action ulid.ULID, source string, messageID ulid.ULID, d JunkDecision) error {
	folders, err := tx.learningFolders(ctx, []string{d.AccountID})
	if err != nil {
		return err
	}
	f, on := folders[d.AccountID]
	if !on {
		return nil
	}
	dest := f.junk
	if d.Direction == JunkEvidenceNotJunk {
		dest = f.notJunk
	}
	acct, err := ulid.Parse(d.AccountID)
	if err != nil {
		return fmt.Errorf("store: parse account id %q: %w", d.AccountID, err)
	}
	body, err := json.Marshal(map[string]string{"mailbox": dest, "learn": d.Direction})
	if err != nil {
		return fmt.Errorf("store: marshal copy intent payload: %w", err)
	}
	mid := messageID
	_, err = tx.EnqueueIntent(ctx, IntentRow{
		MessageID: &mid,
		AccountID: acct,
		Op:        IntentCopy,
		Payload:   body,
		IdempotencyKey: strings.Join([]string{action.String(), string(IntentCopy),
			messageID.String(), d.AccountID, d.Direction}, ":"),
		Source: source,
	})
	return err
}
