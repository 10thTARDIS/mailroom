// SPDX-License-Identifier: AGPL-3.0-only

// "NOT JUNK" (#528, spec §6): which messages are in Junk, and what rescuing one
// sends.
//
// Spec §6 is unusually firm: "Junk is read-only with one exception: 'Not junk'
// must write back (move to INBOX) so users can rescue false positives." The
// server half has been right since #351 (internal/api/email.go, the
// store.KeywordJunk case of parseEmailPatch's setKeyword). This file is the DOM-free half of the
// client, so both of the things below can be tested without a browser.
//
// ⚠ JUNK IS WHERE A MESSAGE IS, NOT A KEYWORD IT CARRIES — ON THE PROVIDER WE
// ACTUALLY RUN AGAINST. `$junk` on an Email is derived from app.messages.is_junk,
// which ingest sets ONLY from a `Junk`/`$Junk` IMAP keyword (ingest.mapFlags).
// Migadu files spam into the \Junk folder and tags nothing: measured on the test
// instance 2026-09-15, 10 of 10 messages in \Junk had is_junk = false and no
// junk keyword at all. A "Not junk" control gated on the keyword would therefore
// never have rendered for a single real message. So placement is the primary
// signal, and the keyword the second one, for providers that do tag it.

import type { Id, PatchObject } from "./jmap/types";
import { KEYWORD_JUNK } from "./jmap/types";
import type { MailState } from "./store";
import { effectiveEmail } from "./store";

/**
 * Whether a message is in Junk right now, as this client sees it.
 *
 * A pending LOCAL MOVE wins over what the server last said: a message the user
 * has just rescued (or trashed) is not in Junk any more, whatever `mailboxIds`
 * still reads until the write lands. Without that, the pane would keep offering
 * "Not junk" for the message it just moved.
 *
 * ANY copy counts. A message can live in several accounts, and if one copy is
 * in Junk the rescue is meaningful: the server moves every account's copy by
 * ROLE (internal/api/email.go setMailbox).
 */
export function isInJunk(state: MailState, id: Id): boolean {
  const e = effectiveEmail(state, id);
  if (!e) return false;
  if (e.localMove !== null) return false;
  if (e.keywords[KEYWORD_JUNK] === true) return true;
  return Object.keys(e.mailboxIds).some((mb) => state.mailboxes[mb]?.role === "junk");
}

/**
 * The Email/set patch that rescues a message: clear the verdict AND name the
 * destination.
 *
 * ⚠ THE `mailboxIds/` KEY IS NOT REDUNDANT, even though the server alone would
 * supply the inbox move from `keywords/$junk: false`. The offline queue rolls a
 * refused action back BY PATCH KEY (core/actions.ts `revert`: `keywords/*`
 * reverts a keyword, `mailboxIds/*` reverts a move). The rescue shows as an
 * optimistic MOVE, so a patch without a mailbox key would, on refusal, revert a
 * keyword that was never set and leave the move in place — the message gone
 * from Junk, in no list at all, until a reload. Naming the inbox makes the
 * rollback structural rather than a special case.
 *
 * The server resolves the two keys to the same move in either order: setKeyword
 * only supplies MoveToRole "inbox" when no destination has been named, and
 * setMailbox names this one.
 *
 * The `keywords/$junk` removal stays in the patch too: on a provider that DOES tag
 * junk it is what clears is_junk, and a message moved to the inbox but still
 * marked junk would be excluded from the desk.
 */
export function notJunkPatch(inboxId: Id): PatchObject {
  return {
    // `null`, not `false`: a JMAP patch removes a keyword by nulling it (keyword
    // values are only ever `true`), exactly as MailActions' private `keyword`
    // does for every other keyword removal.
    [`keywords/${KEYWORD_JUNK}`]: null,
    [`mailboxIds/${inboxId}`]: true,
  };
}

/**
 * "MARK AS JUNK" (#310, #86): where a message goes back to when the user takes
 * the move back.
 *
 * Mark as junk is an ORDINARY MOVE into the Junk-role mailbox — never a `$junk`
 * keyword, for the reasons in internal/store/junk_verdict.go — so the inverse is
 * a move back to where the message WAS. The server accepts any mailbox the
 * login owns in a `mailboxIds/<id>` patch (it carries the role for the
 * per-account writeback and the named mailbox as the canonical placement), so a
 * message filed in a custom folder comes back to that folder rather than being
 * rounded off to the inbox as an archive undo does.
 */
export interface JunkRestorePoint {
  id: Id;
  /** The mailbox the message was in before it moved. */
  mailboxId: Id;
}

/** Messages in Junk already, which "Mark as junk" leaves alone: there is no
 * move to make, and offering an undo for a no-op would "restore" them out of
 * Junk. */
export function notYetInJunk(state: MailState, ids: Id[]): Id[] {
  return ids.filter((id) => effectiveEmail(state, id) !== null && !isInJunk(state, id));
}

/**
 * Where each message is NOW, in the login the client is signed into.
 *
 * Mailboxes of other accounts (a message can live in several) are not in
 * `state.mailboxes` and are skipped: the server moves every account's copy by
 * ROLE, so naming this login's mailbox is enough to bring the others back too.
 * A message whose only known place is Junk or Trash falls back to the inbox.
 */
export function junkRestorePoints(state: MailState, ids: Id[]): JunkRestorePoint[] {
  const inbox = Object.values(state.mailboxes).find((m) => m.role === "inbox");
  const out: JunkRestorePoint[] = [];
  for (const id of ids) {
    const e = effectiveEmail(state, id);
    if (!e) continue;
    const here = Object.keys(e.mailboxIds).find((mb) => {
      const m = state.mailboxes[mb];
      return m !== undefined && m.role !== "junk" && m.role !== "trash";
    });
    const mailboxId = here ?? inbox?.id;
    if (mailboxId !== undefined) out.push({ id, mailboxId });
  }
  return out;
}

/** The distinct sender addresses of these messages, lower-cased, in the order
 * first met. Messages with no From contribute none. */
export function senderAddresses(state: MailState, ids: Id[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of ids) {
    const addr = effectiveEmail(state, id)?.from?.[0]?.email?.trim().toLowerCase();
    if (addr && !seen.has(addr)) {
      seen.add(addr);
      out.push(addr);
    }
  }
  return out;
}
