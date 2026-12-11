// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/oklog/ulid/v2"
)

// THE GMAIL WRITEBACK'S STORE SURFACE (#52, ADR-047 §3, increment 5b).
//
// The writeback engine applies a Gmail account's intents with Gmail's own
// primitives (labels, not folders; no EXPUNGE outside Trash and Spam). It
// needs three things from here: which mailbox is which on the account
// (GmailWritebackFolders), a way to record a confirmed label write on the
// copy's Gmail baseline (RecordGmailLabelDelta — the echo suppression), and
// whether the account's writeback is held at all (GmailWritebackHeld).

// GmailWritebackHeld reports whether an account's writeback is held off by
// the Gmail writeback switch (GmailWritebackReady, mirrored by
// oauthmail.GmailWritebackReady). It is the Go form of
// gmailWritebackHeldSQL, for the writeback runner's drain gate.
func GmailWritebackHeld(authKind, providerProfile string) bool {
	return !GmailWritebackReady && IsGmailOAuth(authKind, providerProfile)
}

// IsGmailOAuth reports whether an account is a live Gmail OAuth account, the
// only kind ADR-047's label model governs. A Gmail account connected with an
// app password through the generic path is NOT one: it syncs and writes back
// label folders like any IMAP server (ADR-047, Consequences).
func IsGmailOAuth(authKind, providerProfile string) bool {
	return authKind == "oauth2" && providerProfile == "gmail"
}

// GmailFolders are the raw IMAP names of the Gmail mailboxes the writeback
// engine needs, as the account's last LIST reported them. An empty name means
// the account lists no such mailbox.
type GmailFolders struct {
	All    string // \All: [Gmail]/All Mail
	Trash  string // \Trash
	Spam   string // \Junk
	Drafts string // \Drafts
	Inbox  string // INBOX
	// Reserved is every mailbox name on the account that carries a
	// SPECIAL-USE attribute (All Mail, Spam, Trash, Sent, Drafts, Starred,
	// Important, ...). Anything else except INBOX is a user-label view.
	Reserved map[string]bool
}

// GmailWritebackFolders returns the account's Gmail folders by role. Read
// only.
func (tx *UserTx) GmailWritebackFolders(ctx context.Context, accountID ulid.ULID) (GmailFolders, error) {
	f := GmailFolders{Reserved: map[string]bool{}}
	rows, err := tx.tx.Query(ctx, `
		SELECT imap_name, COALESCE(special_use, '')
		  FROM app.mailboxes
		 WHERE user_id = $1 AND account_id = $2
		   AND (special_use IS NOT NULL OR upper(imap_name) = 'INBOX')
		 ORDER BY imap_name`,
		tx.userID.String(), accountID.String())
	if err != nil {
		return f, fmt.Errorf("store: gmail writeback folders: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, su string
		if err := rows.Scan(&name, &su); err != nil {
			return f, fmt.Errorf("store: gmail writeback folders (scan): %w", err)
		}
		if su != "" {
			f.Reserved[name] = true
		}
		var dupe string
		set := func(dst *string, role string) {
			if *dst != "" && dupe == "" {
				dupe = fmt.Sprintf("%s is both %q and %q", role, *dst, name)
				return
			}
			*dst = name
		}
		switch {
		case strings.EqualFold(name, "INBOX"):
			set(&f.Inbox, "INBOX")
		case su == `\All`:
			set(&f.All, `\All`)
		case su == `\Trash`:
			set(&f.Trash, `\Trash`)
		case su == `\Junk`:
			set(&f.Spam, `\Junk`)
		case su == `\Drafts`:
			set(&f.Drafts, `\Drafts`)
		}
		if dupe != "" {
			// AMBIGUOUS ROLES ARE REFUSED (#911 review F9): which "Trash" a
			// permanent delete expunges in must not be decided by sort order.
			return GmailFolders{}, fmt.Errorf("%w: %s", ErrGmailAmbiguousFolders, dupe)
		}
	}
	return f, rows.Err()
}

// ErrGmailAmbiguousFolders is GmailWritebackFolders' refusal of an account
// that lists two mailboxes for one role: the writeback runner then writes
// nothing to the account until its folders are unambiguous.
var ErrGmailAmbiguousFolders = errors.New("store: a Gmail account lists two mailboxes for one role")

// RecordGmailLabelDelta records, on one live Gmail copy, a label change the
// server just CONFIRMED Mailroom made (#52, ADR-047 §3): add is appended to
// the copy's gm_labels baseline, remove is taken out of it. It reports whether
// a row changed.
//
// # Why: echo suppression
//
// The read path applies Gmail's CHANGES, not Gmail's state: a reading is
// diffed against gm_labels (ApplyGmailObservation). A label Mailroom wrote is
// a change on the server that the baseline does not know about, so without
// this the next reading would report it as a change made in Gmail. That is
// harmless only while nothing else is pending. When the user has since undone
// it in Mailroom and that undo is still queued, the reading re-applies the
// stale state over the user's newer one — the sweep fighting the user. With
// the baseline moved by exactly the delta that was confirmed, the next reading
// of an otherwise unchanged Gmail diffs to nothing.
//
// Only by the DELTA, never by replacing the baseline with what the STORE
// echoed: a label someone added in Gmail's own apps since the last reading is
// in that echo too, and adopting it as the baseline would mean it is never
// imported at all.
//
// A copy with NO baseline yet (gm_labels NULL: never read) is left alone, so
// its first reading still counts as a first reading. Labels are compared
// case-insensitively — Gmail's names are (#911 review F7) — so removing "work"
// takes out a baseline "Work", and an add already present in another case is
// not added twice; the engine passes Gmail's echoed spelling for adds.
// Bookkeeping, not JMAP-visible: no change_log row.
func (tx *UserTx) RecordGmailLabelDelta(ctx context.Context, provenanceID ulid.ULID, add, remove []string) (bool, error) {
	if len(add) == 0 && len(remove) == 0 {
		return false, nil
	}
	if add == nil {
		add = []string{}
	}
	lowRemove := make([]string, 0, len(remove))
	for _, l := range remove {
		lowRemove = append(lowRemove, strings.ToLower(l))
	}
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.message_provenance p
		   SET gm_labels = ARRAY(
		       SELECT x.l FROM (
		           SELECT t.l, t.o,
		                  row_number() OVER (PARTITION BY lower(t.l) ORDER BY t.o) AS rn
		             FROM unnest(p.gm_labels || $3::text[]) WITH ORDINALITY AS t(l, o)
		            WHERE NOT lower(t.l) = ANY($4::text[])) x
		        WHERE x.rn = 1
		        ORDER BY x.o)
		 WHERE p.user_id = $1 AND p.id = $2 AND p.state = 'live'
		   AND p.gm_labels IS NOT NULL`,
		tx.userID.String(), provenanceID.String(), add, lowRemove)
	if err != nil {
		return false, fmt.Errorf("store: record gmail label delta: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// gmailArchiveMailbox is MailboxForRole's Gmail fallback for role "archive":
// a Gmail OAuth account has no \Archive mailbox, and ADR-047 §2 makes All
// Mail its Archive (no folder-like label = archived). found is false for any
// other account, so a generic server's \All (a virtual folder on some
// servers) is never mistaken for a place to move mail to.
func (tx *UserTx) gmailArchiveMailbox(ctx context.Context, accountID ulid.ULID) (MailboxTarget, bool, error) {
	var id, name string
	err := tx.tx.QueryRow(ctx, `
		SELECT mb.id, mb.imap_name
		  FROM app.mailboxes mb
		  JOIN app.accounts a ON a.id = mb.account_id AND a.user_id = mb.user_id
		 WHERE mb.user_id = $1 AND mb.account_id = $2 AND mb.special_use = '\All'
		   AND a.auth_kind = 'oauth2' AND a.provider_profile = 'gmail'
		 ORDER BY mb.imap_name LIMIT 1`,
		tx.userID.String(), accountID.String()).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return MailboxTarget{}, false, nil
	}
	if err != nil {
		return MailboxTarget{}, false, fmt.Errorf("store: gmail archive mailbox: %w", err)
	}
	u, err := ulid.Parse(id)
	if err != nil {
		return MailboxTarget{}, false, fmt.Errorf("store: parse mailbox id %q: %w", id, err)
	}
	return MailboxTarget{ID: u, AccountID: accountID, IMAPName: name}, true, nil
}

// GMAIL LABEL RENAME AND DELETE (#37, ADR-047 sections 3 and 8).
//
// A Mailroom label that is mirrored to Gmail is a Gmail label of the same
// name, so renaming or deleting it in Mailroom is a RENAME or a DELETE of that
// label's mailbox: one command each, whatever the number of messages (Gmail
// updates the messages at once, and DELETE removes the label from them
// without ever deleting one). The intents carry the label NAME, never its id:
// by the time a delete drains, the label row is gone.
//
// WHICH ACCOUNTS. Labels are user-wide, so every Gmail OAuth account of the
// user whose writeback is live gets the intent; an account with no such label
// answers NONEXISTENT and the engine treats that as done. An account whose
// writeback is off gets NOTHING, not a suppressed ledger row: a weeks-old
// rename or delete replayed later would act on a label that has since changed
// meaning, and the ledger exists for per-message deltas. (ReplaySuppressed
// leaves these two ops alone for the same reason.)

// gmailLabelWritebackAccounts returns the user's Gmail OAuth accounts whose
// writeback is live: switched on for the account and not held. The instance
// switch is not consulted here; EnqueueIntent decides pending versus
// suppressed from it, as for every other intent.
func (tx *UserTx) gmailLabelWritebackAccounts(ctx context.Context) ([]ulid.ULID, error) {
	rows, err := tx.tx.Query(ctx, `
		SELECT a.id FROM app.accounts a
		 WHERE a.user_id = $1 AND a.auth_kind = 'oauth2' AND a.provider_profile = 'gmail'
		   AND a.writeback_enabled AND NOT `+gmailWritebackHeldSQL+`
		 ORDER BY a.id`, tx.userID.String())
	if err != nil {
		return nil, fmt.Errorf("store: gmail label writeback accounts: %w", err)
	}
	defer rows.Close()
	var out []ulid.ULID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("store: gmail label writeback accounts (scan): %w", err)
		}
		u, err := ulid.Parse(id)
		if err != nil {
			return nil, fmt.Errorf("store: parse account id %q: %w", id, err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// enqueueGmailLabelRename enqueues a label RENAME for every live Gmail
// account. Each request is a new fact, so its key is unique (a rename A to B
// and a later B to A must both run).
func (tx *UserTx) enqueueGmailLabelRename(ctx context.Context, from, to string) error {
	accounts, err := tx.gmailLabelWritebackAccounts(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"label_from": from, "label_to": to})
	if err != nil {
		return fmt.Errorf("store: marshal label rename intent: %w", err)
	}
	action := NewULID()
	for _, acct := range accounts {
		if _, err := tx.EnqueueIntent(ctx, IntentRow{
			AccountID: acct, Op: IntentRenameLabel, Payload: body,
			IdempotencyKey: "label-rename:" + action.String() + ":" + acct.String(),
			Source:         IntentByUser,
		}); err != nil {
			return err
		}
	}
	return nil
}

// enqueueGmailLabelDeleteFor enqueues a label DELETE for a mirrored label
// about to be deleted, for every live Gmail account, and returns those
// accounts (the set DeleteLabel then spares the per-message removals). A label
// that does not exist or does not mirror enqueues nothing.
func (tx *UserTx) enqueueGmailLabelDeleteFor(ctx context.Context, labelID ulid.ULID) (map[ulid.ULID]bool, error) {
	var name string
	var mirror bool
	err := tx.tx.QueryRow(ctx, `
		SELECT l.name, l.mirror_to_imap
		  FROM app.labels l
		  JOIN app.label_keyword_map k ON k.label_id = l.id AND k.user_id = l.user_id
		 WHERE l.user_id = $1 AND l.id = $2`,
		tx.userID.String(), labelID.String()).Scan(&name, &mirror)
	if err != nil {
		if isNoRows(err) {
			return nil, nil // not found, or never mirrored: no Gmail label
		}
		return nil, fmt.Errorf("store: label delete (mirror check): %w", err)
	}
	if !mirror {
		return nil, nil
	}
	if tx.writebackDisabled {
		// Under the instance switch a label delete would be born suppressed,
		// and the ledger replay deliberately never replays label ops. Spare no
		// account: the per-message removals go to the ledger as before, so
		// lifting the switch still takes the label off every message.
		return nil, nil
	}
	accounts, err := tx.gmailLabelWritebackAccounts(ctx)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]string{"label": name})
	if err != nil {
		return nil, fmt.Errorf("store: marshal label delete intent: %w", err)
	}
	action := NewULID()
	skip := make(map[ulid.ULID]bool, len(accounts))
	for _, acct := range accounts {
		if _, err := tx.EnqueueIntent(ctx, IntentRow{
			AccountID: acct, Op: IntentDeleteLabel, Payload: body,
			IdempotencyKey: "label-delete:" + action.String() + ":" + acct.String(),
			Source:         IntentByUser,
		}); err != nil {
			return nil, err
		}
		skip[acct] = true
	}
	return skip, nil
}

// LabelNameFoldCount counts the user's labels that have a keyword atom and
// whose names equal name ignoring case. It counts the atom, not the mirroring
// switch: a label keeps its atom when mirroring is turned off, and its add or
// remove is still written by name, so an un-mirrored "work" beside a mirrored
// "Work" is still one Gmail label. Gmail's label names are
// case-insensitive (ADR-047 section 8) while Mailroom's are not, so a count
// above one means two Mailroom labels would be ONE Gmail label, and the
// writeback refuses to write either (see the engine's collision rule).
func (tx *UserTx) LabelNameFoldCount(ctx context.Context, name string) (int, error) {
	var n int
	if err := tx.tx.QueryRow(ctx, `
		SELECT count(*) FROM app.labels l
		  JOIN app.label_keyword_map k ON k.label_id = l.id AND k.user_id = l.user_id
		 WHERE l.user_id = $1 AND lower(l.name) = lower($2)`,
		tx.userID.String(), name).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: label name fold count: %w", err)
	}
	return n, nil
}

// RecordGmailLabelRenamed moves the gm_labels baseline of every live copy in
// the account from one label name to another, after Gmail confirmed the
// RENAME. Without it the next reading would see the old name vanish and the
// new one appear on every message, and report a label change made in Gmail
// (ADR-047 section 2a, echo suppression). Bookkeeping: no change_log row.
// It returns how many copies changed.
func (tx *UserTx) RecordGmailLabelRenamed(ctx context.Context, accountID ulid.ULID, from, to string) (int64, error) {
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.message_provenance p
		   SET gm_labels = ARRAY(
		       SELECT CASE WHEN lower(t.l) = lower($3) THEN $4 ELSE t.l END
		         FROM unnest(p.gm_labels) WITH ORDINALITY AS t(l, o) ORDER BY t.o)
		 WHERE p.user_id = $1 AND p.account_id = $2 AND p.state = 'live'
		   AND p.gm_labels IS NOT NULL
		   AND EXISTS (SELECT 1 FROM unnest(p.gm_labels) x(l) WHERE lower(x.l) = lower($3))`,
		tx.userID.String(), accountID.String(), from, to)
	if err != nil {
		return 0, fmt.Errorf("store: record gmail label renamed: %w", err)
	}
	return tag.RowsAffected(), nil
}

// RecordGmailLabelDeleted takes a label out of the gm_labels baseline of every
// live copy in the account, after Gmail confirmed the DELETE (or reported the
// label already gone). Without it a label created again later under the same
// name would be stripped from messages by the next reading, as a removal made
// in Gmail. Bookkeeping: no change_log row.
func (tx *UserTx) RecordGmailLabelDeleted(ctx context.Context, accountID ulid.ULID, name string) (int64, error) {
	tag, err := tx.tx.Exec(ctx, `
		UPDATE app.message_provenance p
		   SET gm_labels = ARRAY(
		       SELECT t.l FROM unnest(p.gm_labels) WITH ORDINALITY AS t(l, o)
		        WHERE lower(t.l) <> lower($3) ORDER BY t.o)
		 WHERE p.user_id = $1 AND p.account_id = $2 AND p.state = 'live'
		   AND p.gm_labels IS NOT NULL
		   AND EXISTS (SELECT 1 FROM unnest(p.gm_labels) x(l) WHERE lower(x.l) = lower($3))`,
		tx.userID.String(), accountID.String(), name)
	if err != nil {
		return 0, fmt.Errorf("store: record gmail label deleted: %w", err)
	}
	return tag.RowsAffected(), nil
}

// GmailLabelNameNow resolves the Gmail name a queued label write (±kw, intent
// after) must use NOW. The intent carries the label's name as it was when the
// user acted; a label rename or delete enqueued AFTER it on the same account
// may already have reached Gmail (a transient failure re-pends a write for a
// later pass, and a dead one can be retried weeks later). Writing the carried
// name then would re-create a label the user renamed or deleted, and echo
// suppression would hide it.
//
// So the carried name is followed through every later label op on this
// account that renamed or deleted it, in order, for as long as each was
// APPLIED: an applied rename moves the name on, an applied delete means the
// label is gone. The walk stops at the first later op not yet applied
// (pending or in flight: it runs after this write and will carry the label
// with it; dead or suppressed: Gmail still has the name). A label whose
// keyword atom no longer maps to any Mailroom label is also gone, whatever
// Gmail holds. gone is true when nothing should be written.
func (tx *UserTx) GmailLabelNameNow(ctx context.Context, accountID, after ulid.ULID, atom, carried string) (name string, gone bool, err error) {
	name, cursor := carried, after
	for hop := 0; hop < 64; hop++ {
		var id, op, state string
		var to *string
		err := tx.tx.QueryRow(ctx, `
			SELECT id, op, state::text, payload->>'label_to'
			  FROM app.writeback_intents
			 WHERE user_id = $1 AND account_id = $2 AND id COLLATE "C" > $3
			   AND op IN ('label-rename', 'label-delete')
			   AND lower(coalesce(payload->>'label_from', payload->>'label')) = lower($4)
			 ORDER BY id COLLATE "C" LIMIT 1`,
			tx.userID.String(), accountID.String(), cursor.String(), name).Scan(&id, &op, &state, &to)
		if err != nil {
			if isNoRows(err) {
				break
			}
			return "", false, fmt.Errorf("store: gmail label name now: %w", err)
		}
		if state != "applied" {
			break
		}
		if op == string(IntentDeleteLabel) {
			return "", true, nil
		}
		if to == nil || *to == "" {
			break
		}
		name = *to
		if cursor, err = ulid.Parse(id); err != nil {
			return "", false, fmt.Errorf("store: parse intent id %q: %w", id, err)
		}
	}
	if atom != "" {
		var exists bool
		if err := tx.tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM app.label_keyword_map k
			                 JOIN app.labels l ON l.id = k.label_id AND l.user_id = k.user_id
			                WHERE k.user_id = $1 AND k.keyword_atom = $2)`,
			tx.userID.String(), atom).Scan(&exists); err != nil {
			return "", false, fmt.Errorf("store: gmail label name now (atom): %w", err)
		}
		if !exists {
			return "", true, nil
		}
	}
	return name, false, nil
}

// GmailLabelRenameSuperseded reports whether a label rename (intent after,
// renaming to `to`) has been overtaken: a later label op on the same account
// that renamed or deleted `to` has already been applied. Replaying the old
// rename then would put back a name the user has since moved on from (a dead
// A to B retried after B to C reached Gmail would leave Gmail at B while
// Mailroom says C).
func (tx *UserTx) GmailLabelRenameSuperseded(ctx context.Context, accountID, after ulid.ULID, to string) (bool, error) {
	var yes bool
	if err := tx.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM app.writeback_intents
		                WHERE user_id = $1 AND account_id = $2 AND id COLLATE "C" > $3
		                  AND op IN ('label-rename', 'label-delete') AND state = 'applied'
		                  AND lower(coalesce(payload->>'label_from', payload->>'label')) = lower($4))`,
		tx.userID.String(), accountID.String(), after.String(), to).Scan(&yes); err != nil {
		return false, fmt.Errorf("store: gmail label rename superseded: %w", err)
	}
	return yes, nil
}

// GMAIL LABELS CHANGED MESSAGE BY MESSAGE (#37 follow-up, beta 8).
//
// A RENAME or DELETE of a label's mailbox is one command, but Gmail refuses it
// for a label it hides from IMAP ("Show in IMAP" off: the label is on messages
// in X-GM-LABELS and takes a STORE, but is not a mailbox), and it cannot
// resolve two Mailroom labels that differ only in case (one Gmail label). In
// both cases the engine makes Gmail's label match Mailroom's, message by
// message: GmailLabelCopies says, for one Gmail label name, which of the
// account's live copies in All Mail should carry it and which do.

// GmailLabelCopy is one live copy whose Gmail label state may differ from
// what Mailroom wants for a label name.
type GmailLabelCopy struct {
	ProvenanceID ulid.ULID
	Mailbox      string
	UID          int64
	UIDValidity  int64
	// Want: the message carries a mirrored Mailroom label of this name (any
	// capitalisation). Has: the copy's gm_labels baseline carries the Gmail
	// label, spelt GmailName. Unread: the copy has no baseline yet (never
	// read), so Has says nothing and the engine reads Gmail before deciding.
	Want, Has, Unread bool
	GmailName         string
}

// GmailLabelCopies returns the account's live copies in mailboxes (All Mail and
// Spam: a message in Spam is not in All Mail and keeps its labels) whose Gmail
// label state for name (compared ignoring case) differs from Mailroom's, plus
// every copy never read, whose state is not known.
func (tx *UserTx) GmailLabelCopies(ctx context.Context, accountID ulid.ULID, mailboxes []string, name string) ([]GmailLabelCopy, error) {
	rows, err := tx.tx.Query(ctx, `
		WITH copies AS (
		  SELECT p.id, mb.imap_name, p.uid, p.uidvalidity, p.message_id, p.gm_labels
		    FROM app.message_provenance p
		    JOIN app.mailboxes mb ON mb.id = p.mailbox_id AND mb.user_id = p.user_id
		   WHERE p.user_id = $1 AND p.account_id = $2 AND p.state = 'live' AND mb.imap_name = ANY($3::text[])
		), judged AS (
		  SELECT c.id, c.imap_name, c.uid, c.uidvalidity, c.gm_labels IS NULL AS unread,
		         EXISTS (SELECT 1 FROM app.message_labels ml
		                   JOIN app.labels l ON l.id = ml.label_id AND l.user_id = ml.user_id
		                  WHERE ml.user_id = $1 AND ml.message_id = c.message_id
		                    AND l.mirror_to_imap AND lower(l.name) = lower($4)) AS want,
		         (SELECT g FROM unnest(c.gm_labels) g WHERE lower(g) = lower($4) LIMIT 1) AS has_as
		    FROM copies c
		)
		SELECT id, imap_name, uid, uidvalidity, want, has_as IS NOT NULL, unread, COALESCE(has_as, '')
		  FROM judged
		 WHERE unread OR want <> (has_as IS NOT NULL)
		 ORDER BY imap_name, uid`,
		tx.userID.String(), accountID.String(), mailboxes, name)
	if err != nil {
		return nil, fmt.Errorf("store: gmail label copies: %w", err)
	}
	defer rows.Close()
	var out []GmailLabelCopy
	for rows.Next() {
		var (
			id string
			c  GmailLabelCopy
		)
		if err := rows.Scan(&id, &c.Mailbox, &c.UID, &c.UIDValidity, &c.Want, &c.Has, &c.Unread, &c.GmailName); err != nil {
			return nil, fmt.Errorf("store: gmail label copies (scan): %w", err)
		}
		if c.ProvenanceID, err = ulid.Parse(id); err != nil {
			return nil, fmt.Errorf("store: parse provenance id %q: %w", id, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
