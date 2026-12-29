// SPDX-License-Identifier: AGPL-3.0-only

// SAVED SEARCHES AS BLOCKS ABOVE THE INBOX LIST (ADR-069).
//
// What a block holds, the order of the blocks, and when each one runs again. HOW it
// runs is not here: SyncEngine gives this file the same code a typed search goes
// through (sync.ts askView), so a block cannot match different mail.

import type { Id, SavedSearch } from "./jmap/types";
import type { EffectiveEmail, MailState } from "./store";
import { effectiveEmail, movedSince } from "./store";

/** How many conversations a block shows. */
export const BLOCK_ROWS = 3;

/** How many messages a block asks for. More than it shows, because a search answers
 * with messages and one busy conversation can hold several of the newest. */
export const BLOCK_WINDOW = 20;

/** The shortest time between two runs of one block. */
export const BLOCK_MIN_WAIT_MS = 5_000;

/** A block waits this many times as long as its last run took, so that a costly one
 * uses at most about a tenth of one database connection. */
export const BLOCK_WAIT_FACTOR = 10;

/** The wait after a run that did not reach the server. */
export const BLOCK_RETRY_MS = 30_000;

/** The longest wait of a block or an open search that ran before the index had the
 * newest mail. */
export const BLOCK_BEHIND_MAX_MS = 5 * 60_000;

/** How long to wait before asking an index again that was behind `times` times in a
 * row. */
export function behindWait(times: number): number {
  return Math.min(BLOCK_BEHIND_MAX_MS, BLOCK_MIN_WAIT_MS * 2 ** (times - 1));
}

/** How a run went. "behind": the search index did not have the newest mail yet, so the
 * block must run again although no more mail changes. */
export type BlockRun = "done" | "behind" | "unreached";

/** What a block's search answered. */
export interface SearchBlock {
  /** The text it was run with. A block whose saved text has changed since shows
   * nothing of the old answer. */
  query: string;
  ids: Id[];
  total: number;
  /** Set when the search index stopped at its limit: `total` is then a lower bound. */
  searchCapped: number | null;
  /** Why the search could not be run, or null. */
  error: string | null;
  searchUnavailable: boolean;
  /** The contact group it names and the user does not have, else null (then `error` is
   * set as well). */
  noGroup: string | null;
  /** The store's `moveEpoch` when the search was sent (store.ts settledMoves). */
  epoch: number;
}

/** The saved searches the Inbox shows, in order. */
export function inboxSearches(saved: Record<Id, SavedSearch>): SavedSearch[] {
  return Object.values(saved)
    .filter((s) => s.showInInbox === true)
    .sort(
      (a, b) =>
        (a.inboxPosition ?? 0) - (b.inboxPosition ?? 0) ||
        a.name.localeCompare(b.name) ||
        a.id.localeCompare(b.id),
    );
}

/**
 * The positions to write so that `id` is at `to` in the list: one row, between its
 * new neighbors. When there is no room between them (equal positions, or a gap
 * halved until it is gone) every block is numbered again.
 */
export function positionsFor(list: SavedSearch[], id: Id, to: number): Record<Id, number> {
  const from = list.findIndex((s) => s.id === id);
  const moved = list[from];
  const at = Math.max(0, Math.min(to, list.length - 1));
  if (!moved || at === from) return {};
  const rest = list.filter((s) => s.id !== id);
  const before = rest[at - 1]?.inboxPosition ?? (at > 0 ? 0 : null);
  const after = rest[at]?.inboxPosition ?? (at < rest.length ? 0 : null);
  const want =
    before === null ? (after ?? 0) - 1 : after === null ? before + 1 : (before + after) / 2;
  if ((before === null || want > before) && (after === null || want < after)) return { [id]: want };
  rest.splice(at, 0, moved);
  return Object.fromEntries(rest.map((s, i) => [s.id, i]));
}

/** One row of a block: the newest message of a conversation the search found. */
export function searchBlockRows(state: MailState, id: Id): EffectiveEmail[] {
  const block = state.searchBlocks[id];
  if (!block) return [];
  const threads = new Set<Id>();
  const out: EffectiveEmail[] = [];
  for (const emailId of block.ids) {
    // Moved since the search ran: gone from here at once, as from the search page.
    if (movedSince(state, emailId, block.epoch)) continue;
    const email = effectiveEmail(state, emailId);
    if (!email || threads.has(email.threadId)) continue;
    threads.add(email.threadId);
    out.push(email);
    if (out.length === BLOCK_ROWS) break;
  }
  return out;
}

/** A block that is on screen and open. */
export interface WantedBlock {
  id: Id;
  query: string;
}

/**
 * Runs the blocks on screen: one at a time, only when mail has changed since the
 * search index last answered it in full, and never sooner than its wait (ADR-069 section 4).
 */
export class SearchBlockRunner {
  private wanted: readonly WantedBlock[] = [];
  private readonly runs = new Map<Id, { query: string; mail: number; notBefore: number; behind: number }>();
  /** Counts the changes to mail. A block that ran at an earlier count is out of date. */
  private mail = 0;
  private running = false;
  private timer: unknown = null;

  constructor(
    private readonly opts: {
      /** Runs one search and stores what it answered. */
      run: (block: WantedBlock) => Promise<BlockRun>;
      /** What the Inbox itself is loading, or null. A block waits for it. */
      inbox: () => Promise<unknown> | null;
      setTimer: (fn: () => void, ms: number) => unknown;
      clearTimer: (handle: unknown) => void;
      now?: () => number;
    },
  ) {}

  /** The blocks on screen and open, in order. An empty list stops everything. */
  show(blocks: readonly WantedBlock[]): void {
    this.wanted = blocks;
    this.next();
  }

  /** Mail changed: every block is out of date. */
  mailChanged(): void {
    this.mail++;
  }

  private now(): number {
    return this.opts.now ? this.opts.now() : Date.now();
  }

  /** Runs the first block that is due, or sets a timer for when one will be. */
  next(): void {
    if (this.timer !== null) this.opts.clearTimer(this.timer);
    this.timer = null;
    if (this.running) return;
    const now = this.now();
    let wait = Infinity;
    for (const block of this.wanted) {
      const last = this.runs.get(block.id);
      const same = last !== undefined && last.query === block.query;
      if (same && last.mail === this.mail) continue;
      const left = same ? last.notBefore - now : 0;
      if (left <= 0) {
        this.running = true;
        void this.run(block).finally(() => {
          this.running = false;
          this.next();
        });
        return;
      }
      wait = Math.min(wait, left);
    }
    if (wait < Infinity) this.timer = this.opts.setTimer(() => this.next(), wait);
  }

  private async run(block: WantedBlock): Promise<void> {
    for (let busy = this.opts.inbox(); busy; busy = this.opts.inbox()) await busy.catch(() => undefined);
    // It may have been folded, removed or edited meanwhile.
    if (!this.wanted.some((w) => w.id === block.id && w.query === block.query)) return;
    const mail = this.mail;
    const started = this.now();
    const how = await this.opts.run(block).catch((): BlockRun => "unreached");
    const ended = this.now();
    const last = this.runs.get(block.id);
    // How many times in a row the index was behind. More mail does not start the count
    // again: a busy mailbox must not keep asking an index that has stopped.
    const behind = how === "behind" ? (last?.query === block.query ? last.behind : 0) + 1 : 0;
    const wait = Math.max(BLOCK_MIN_WAIT_MS, BLOCK_WAIT_FACTOR * (ended - started));
    this.runs.set(block.id, {
      query: block.query,
      mail: how === "done" ? mail : -1,
      behind,
      notBefore:
        ended +
        (how === "unreached"
          ? BLOCK_RETRY_MS
          : behind > 0
            ? Math.max(wait, behindWait(behind))
            : wait),
    });
  }
}
