// SPDX-License-Identifier: AGPL-3.0-only

// OFFLINE READING (ADR-059, #44): what is kept on this device, when it is
// written, when it is cleared, and how it is kept honest.
//
// The storage layer (core/offlineCache.ts) is a bounded box. THIS file decides
// what goes in it, and it is where every safety rule lives:
//
//   * DECRYPTED PGP CONTENT IS NEVER STORED (ADR-037). `forCache` is the one
//     gate every body passes through. An encrypted message is stored as a STUB —
//     list properties, no preview, no body, a marker the reading pane turns
//     into "open it online". Whether a message is encrypted is asked BEFORE any
//     body is fetched for the cache (`encrypted` alone reads the blob and
//     decrypts nothing: internal/api/body.go), so prefetching never causes the
//     server to decrypt a message that nobody opened.
//   * TWO BUDGETS: mail the user OPENED (recency) and mail that ARRIVED and was
//     prefetched (rank, then recency). Neither can evict the other.
//   * CLEARED, immediately and before anything else, on sign-out, on a
//     rejected session (the revocation path: any 401/403 sets conn
//     "unauthenticated"), and when the switch is turned off.
//   * RECONCILED with `Email/changes` from a cursor the cache keeps itself, so
//     mail destroyed or re-filed while this device was away does not linger.
//   * FAILS OPEN: no method here rejects; a storage failure means "no cache".
//
// DOM-free. Everything environmental (clock, timers, connection, visibility)
// arrives through MirrorEnv so the tests drive it deterministically.

import type { JmapClient } from "./jmap/client";
import { JmapAuthError } from "./jmap/client";
import type { Email, Id, Label, Mailbox, Thread } from "./jmap/types";
import {
  EMAIL_BODY_PROPERTIES,
  EMAIL_LIST_PROPERTIES,
  KEYWORD_DRAFT,
  KEYWORD_FLAGGED,
  KEYWORD_SEEN,
  MAX_BODY_VALUE_BYTES,
} from "./jmap/types";
import type { JmapSession } from "./session";
import type { KeyValueStorage } from "./storage";
import type { CacheEntry, CacheStats } from "./offlineCache";
import { OfflineCache } from "./offlineCache";
import type { MailState, MailStore, RestoredMail, SectionState } from "./store";

/** localStorage: the per-device switch. Absent means ON (Q107). */
export const OFFLINE_ENABLED_KEY = "mailroom.offlineReading.v1";
/** localStorage: whose cache an offline reload should open. */
export const OFFLINE_USER_KEY = "mailroom.offlineReading.user";

/** localStorage: set BEFORE a wipe starts and removed only once the wipe is
 * known to have finished. If it is still there at the next start, the wipe is
 * finished before anything is restored or rendered from the cache. */
export const OFFLINE_WIPE_KEY = "mailroom.offlineReading.wipe";

/** Marks a wipe as pending and forgets whose cache an offline reload should
 * open. Synchronous and storage-only, so it can run on any path first. */
export function beginWipe(storage: KeyValueStorage): void {
  for (const fn of [
    () => storage.removeItem(OFFLINE_USER_KEY),
    () => storage.setItem(OFFLINE_WIPE_KEY, "1"),
  ]) {
    try {
      fn();
    } catch {
      /* storage refused: the wipe below still runs */
    }
  }
}

/** The desk snapshot's key, and the change-cursor record's. */
const SNAP_KEY = "desk";
const STATE_KEY = "state";

export interface MirrorEnv {
  now(): number;
  /** navigator.onLine, or true where there is no such thing. */
  online(): boolean;
  /** navigator.connection.saveData, or false where the browser has none. */
  saveData(): boolean;
  /** How long the tab has been hidden, 0 while visible. */
  hiddenForMs(): number;
  setTimer(fn: () => void, ms: number): unknown;
  clearTimer(handle: unknown): void;
}

export const DEFAULT_ENV: MirrorEnv = {
  now: () => Date.now(),
  online: () => true,
  saveData: () => false,
  hiddenForMs: () => 0,
  setTimer: (fn, ms) => setTimeout(fn, ms),
  clearTimer: (h) => clearTimeout(h as ReturnType<typeof setTimeout>),
};

export interface MirrorOptions {
  cache: OfflineCache;
  store: MailStore;
  storage: KeyValueStorage;
  env?: Partial<MirrorEnv>;
  /** Overrides the VIP source (tests). By default the mirror reads the user's VIP contacts itself. */
  vip?: () => ReadonlySet<string>;
  /** Prefetch pacing. */
  startDelayMs?: number;
  gapMs?: number;
  batchSize?: number;
  /** Pause prefetching once the tab has been hidden this long. */
  hiddenPauseMs?: number;
  /** Debounce for snapshot writes. */
  snapshotDelayMs?: number;
}

// ---------------------------------------------------------------------------
// What may be stored
// ---------------------------------------------------------------------------

/** The body-bearing keys of an Email. Never in a stub, never in a desk row. */
const BODY_KEYS = [
  "bodyValues",
  "textBody",
  "htmlBody",
  "attachments",
  "bodyStructure",
  "preview",
] as const;

/** A list row: the list properties and nothing else. A WHITELIST, because the
 * store merges a message's body into the same object as its row, and a
 * blacklist would leak whatever property a future server adds. */
export function listRow(email: Email): Email {
  const out: Record<string, unknown> = {};
  const src = email as unknown as Record<string, unknown>;
  for (const k of EMAIL_LIST_PROPERTIES) if (k in src) out[k] = src[k];
  // `encrypted` is not a list property but must survive: it is what makes this
  // row a stub rather than a message.
  if (email.encrypted === true) {
    out["encrypted"] = true;
    out["preview"] = "";
  }
  return out as unknown as Email;
}

/**
 * The one gate between a message and the disk.
 *
 * An encrypted message becomes a STUB: its list properties, an empty preview,
 * `encrypted: true`, `offlineStub: true`, and NO body, no attachments list and
 * no decryption flags. Everything else is stored as the server sent it.
 */
export function forCache(email: Email): Email {
  if (email.encrypted === true) {
    const row = listRow(email) as unknown as Record<string, unknown>;
    for (const k of BODY_KEYS) delete row[k];
    row["preview"] = "";
    row["encrypted"] = true;
    row["offlineStub"] = true;
    return row as unknown as Email;
  }
  return email;
}

/** The bulk category tabs: mail the user did not ask for, by kind. */
const BULK_TABS = new Set(["promotions", "updates", "forums", "social"]);

export interface RankContext {
  vip: ReadonlySet<string>;
  /** Messages on a desk surface: above the line, "needs you". */
  surface: ReadonlySet<Id>;
  /** Messages in a drawer: below the line. */
  drawer: ReadonlySet<Id>;
  labels: Readonly<Record<Id, Label>>;
}

/**
 * How much a NEW message matters, 0 (most) to 5 (least). Only signals the
 * client already holds; no classifier and no call (ADR-059 §3).
 *
 *   0  a VIP sender, or marked important
 *   1  in the tray (starred)
 *   2  above the line in an area: the desk's "needs you"
 *   3  Primary kind
 *   4  anything else
 *   5  promotions, updates, forums, social, or below the line
 *
 * ⚠ FOLLOW-UPS DUE are not a signal here: the client holds reminders in a
 * separate list (ui/FollowUp), not on the Email. A message that is both
 * follow-up and unremarkable is therefore ranked as the latter.
 */
export function newMailRank(email: Email, ctx: RankContext): number {
  const from = (email.from ?? []).map((a) => a.email.toLowerCase());
  if (email.isImportant === true || from.some((a) => ctx.vip.has(a))) return 0;
  if (email.keywords[KEYWORD_FLAGGED] === true) return 1;
  if (ctx.surface.has(email.id)) return 2;
  const tabs = Object.keys(email.labelIds ?? {})
    .map((id) => ctx.labels[id]?.tab ?? null)
    .filter((t): t is NonNullable<typeof t> => t !== null);
  if (tabs.some((t) => BULK_TABS.has(t)) || ctx.drawer.has(email.id)) return 5;
  if (tabs.includes("primary")) return 3;
  return 4;
}

function receivedMs(email: Email): number {
  const t = Date.parse(email.receivedAt);
  return Number.isFinite(t) ? t : 0;
}

/** The messages and conversations among what the cache keeps. */
function heldIn(entries: readonly CacheEntry[]): { emails: Email[]; threads: Thread[] } {
  const emails = new Map<Id, Email>();
  // Desk rows first, then fresh and opened over them: the fullest copy wins.
  for (const kind of ["desk", "new", "msg"] as const) {
    for (const e of entries) if (e.kind === kind) emails.set(e.key, e.value as Email);
  }
  const byThread = new Map<Id, Email[]>();
  for (const e of emails.values()) {
    const list = byThread.get(e.threadId) ?? [];
    list.push(e);
    byThread.set(e.threadId, list);
  }
  // A thread lists only the messages this device holds; one with none is dropped.
  const threads: Thread[] = [];
  for (const [tid, list] of byThread) {
    const real = entries.find((e) => e.kind === "thread" && e.key === tid)?.value as Thread | undefined;
    const held = new Set(list.map((e) => e.id));
    const ids = real
      ? real.emailIds.filter((id) => held.has(id))
      : list.sort((a, b) => receivedMs(a) - receivedMs(b)).map((e) => e.id);
    if (ids.length > 0) threads.push({ ...(real ?? { id: tid }), id: tid, emailIds: ids });
  }
  return { emails: [...emails.values()], threads };
}

// ---------------------------------------------------------------------------
// The mirror
// ---------------------------------------------------------------------------

interface Fresh {
  at: number;
  rank: number;
}

interface Candidate {
  id: Id;
  at: number;
  rank: number;
  unread: boolean;
  email: Email;
}

export interface MirrorStats extends CacheStats {
  enabled: boolean;
  /** Whether storage could be used at all. */
  available: boolean;
}

export class OfflineMirror {
  private readonly cache: OfflineCache;
  private readonly store: MailStore;
  private readonly storage: KeyValueStorage;
  private readonly env: MirrorEnv;
  private readonly vip: () => ReadonlySet<string>;
  /** Lower-cased addresses of the user's VIP contacts (Contact/query isVip). */
  private vipAddresses: ReadonlySet<string> = new Set();
  private vipAt = 0;
  private vipLoading = false;
  private readonly startDelayMs: number;
  private readonly gapMs: number;
  private readonly batchSize: number;
  private readonly hiddenPauseMs: number;
  private readonly snapshotDelayMs: number;

  private enabled: boolean;
  private user: string | null = null;
  /** Who the current session belongs to, kept across a clear so that switching
   * the setting back on knows whose cache to start. */
  private sessionUser: string | null = null;
  private client: JmapClient | null = null;
  private accountId = "";
  /** The Email change cursor the cache is consistent with; null = none, and
   * then NOTHING is written (a cache with no cursor cannot be reconciled). */
  private baseline: string | null = null;
  private opened = new Map<Id, number>();
  private fresh = new Map<Id, Fresh>();
  /** The store object last mirrored for each cached id (write-through, and the
   * way a removal from the store is noticed). */
  private written = new Map<Id, Email>();
  private epoch = 0;
  private chain: Promise<void> = Promise.resolve();
  private revoked = false;
  /** TERMINAL until a new session starts or the switch is turned on: set
   * synchronously by clearAll, checked by every write path. */
  private closed = false;
  private lastEmails: MailState["emails"] | null = null;
  private lastDeskKey: unknown[] = [];
  private snapshotTimer: unknown = null;
  private prefetchTimer: unknown = null;
  private queue = new Map<Id, Candidate>();
  private skipped = new Set<Id>();
  private prefetching = false;
  private unsubscribe: () => void;

  constructor(opts: MirrorOptions) {
    this.cache = opts.cache;
    this.store = opts.store;
    this.storage = opts.storage;
    this.env = { ...DEFAULT_ENV, ...opts.env };
    // The real source is the user's VIP contacts (refreshVip); `opts.vip` only
    // overrides it, for a test that wants a fixed set.
    this.vip = opts.vip ?? ((): ReadonlySet<string> => this.vipAddresses);
    this.startDelayMs = opts.startDelayMs ?? 3000;
    this.gapMs = opts.gapMs ?? 2000;
    this.batchSize = opts.batchSize ?? 10;
    this.hiddenPauseMs = opts.hiddenPauseMs ?? 5 * 60 * 1000;
    this.snapshotDelayMs = opts.snapshotDelayMs ?? 800;
    this.enabled = this.readEnabled();
    this.unsubscribe = this.store.subscribe(this.onStore);
  }

  dispose(): void {
    this.unsubscribe();
    if (this.snapshotTimer !== null) this.env.clearTimer(this.snapshotTimer);
    if (this.prefetchTimer !== null) this.env.clearTimer(this.prefetchTimer);
  }

  // -- the switch ------------------------------------------------------------

  private readEnabled(): boolean {
    try {
      return this.storage.getItem(OFFLINE_ENABLED_KEY) !== "0";
    } catch {
      return true;
    }
  }

  isEnabled(): boolean {
    return this.enabled;
  }

  private readonly enabledListeners = new Set<() => void>();

  /** For a UI that shows the switch. Arrow-bound so it can be passed straight to
   * useSyncExternalStore. */
  subscribeEnabled = (fn: () => void): (() => void) => {
    this.enabledListeners.add(fn);
    return () => this.enabledListeners.delete(fn);
  };

  /** Off clears everything NOW and stops all writes; on starts again from a
   * fresh cursor. */
  async setEnabled(on: boolean): Promise<void> {
    this.enabled = on;
    try {
      this.storage.setItem(OFFLINE_ENABLED_KEY, on ? "1" : "0");
    } catch {
      /* the choice then lasts until reload; the cache is cleared either way */
    }
    for (const l of this.enabledListeners) l();
    if (!on) {
      await this.clearAll();
      return;
    }
    // Switching on starts from this account's own cursor, in this session.
    if (this.user === null) this.user = this.sessionUser;
    this.revoked = false;
    await this.settlePendingWipe();
    this.closed = false;
    await this.ensureBaseline();
    this.lastEmails = null;
    this.lastDeskKey = [];
    this.onStore();
  }

  // -- clearing --------------------------------------------------------------

  /**
   * Everything, for everyone, now.
   *
   * ORDER MATTERS. (1) the pending-wipe marker and the forgotten user, on disk,
   * synchronously; (2) the mirror goes TERMINAL (`closed`) and its in-memory
   * state is dropped, so no write path can act after this line; (3) only then
   * the IndexedDB clear, OUTSIDE the work chain so queued writes cannot delay
   * it (they no-op: they check `closed` and the epoch, and the cache itself
   * refuses a write that began before a wipe). The marker is removed only when
   * the clear is known to have committed.
   */
  async clearAll(): Promise<void> {
    beginWipe(this.storage);
    this.closed = true;
    this.epoch += 1;
    this.opened.clear();
    this.fresh.clear();
    this.written.clear();
    this.queue.clear();
    this.vipAddresses = new Set();
    this.vipAt = 0;
    this.baseline = null;
    this.user = null;
    if (this.snapshotTimer !== null) this.env.clearTimer(this.snapshotTimer);
    this.snapshotTimer = null;
    if (this.prefetchTimer !== null) this.env.clearTimer(this.prefetchTimer);
    this.prefetchTimer = null;
    const ok = await this.cache.clearAll();
    if (ok) this.endWipe();
  }

  private endWipe(): void {
    try {
      this.storage.removeItem(OFFLINE_WIPE_KEY);
    } catch {
      /* the next start wipes once more, harmlessly */
    }
  }

  /** The slow-path wipe for a page that is about to leave: delete the database
   * outright. Returns whether it is gone. */
  async forceDelete(): Promise<boolean> {
    beginWipe(this.storage);
    this.closed = true;
    this.epoch += 1;
    const gone = await this.cache.deleteDatabase();
    if (gone) this.endWipe();
    return gone;
  }

  /** If an earlier wipe never finished, finish it now, BEFORE the cache is read
   * or written. A wipe that cannot be finished leaves the marker and the cache
   * unused this session. */
  private async settlePendingWipe(): Promise<boolean> {
    let pending = false;
    try {
      pending = this.storage.getItem(OFFLINE_WIPE_KEY) !== null;
    } catch {
      pending = false;
    }
    if (!pending) return true;
    let ok = await this.cache.clearAll();
    if (!ok) ok = await this.cache.deleteDatabase();
    if (ok) this.endWipe();
    return ok;
  }

  private run(fn: () => Promise<void>): Promise<void> {
    const next = this.chain.then(fn, fn);
    this.chain = next.catch(() => undefined);
    return this.chain;
  }

  // -- the store -------------------------------------------------------------

  private active(): boolean {
    return this.enabled && this.user !== null && !this.revoked && !this.closed;
  }

  private onStore = (): void => {
    const st = this.store.getState();
    if (st.conn === "unauthenticated") {
      // THE REVOCATION PATH. Every 401/403 anywhere in the client ends here
      // (core/sync.ts handleFatal, core/actions.ts), so the cache is cleared
      // the moment the client learns the session is dead.
      if (!this.revoked) {
        this.revoked = true;
        void this.clearAll();
      }
      return;
    }
    if (!this.active() || st.servedFromCache) return;
    if (st.emails !== this.lastEmails) {
      this.lastEmails = st.emails;
      this.writeThrough(st);
    }
    if (st.conn !== "online") return;
    const deskKey = [st.sections, st.deskSummary, st.areas, st.mailboxes, st.labels, st.deskPreferences];
    if (deskKey.some((v, i) => v !== this.lastDeskKey[i])) {
      this.lastDeskKey = deskKey;
      this.scheduleSnapshot();
    }
    this.refreshCandidates(st);
  };

  /** Keeps cached copies current with what the store learns from `/changes`
   * and removes the ones the store has dropped (destroyed on the server). */
  private writeThrough(st: MailState): void {
    const user = this.user as string;
    const gone: Id[] = [];
    for (const id of [...this.opened.keys(), ...this.fresh.keys()]) {
      const e = st.emails[id];
      if (!e) {
        if (this.written.has(id)) gone.push(id);
        continue;
      }
      if (this.written.get(id) === e) continue;
      this.written.set(id, e);
      const row = listRow(e) as unknown as Record<string, unknown>;
      const epoch = this.epoch;
      for (const kind of ["msg", "new"] as const) {
        if (kind === "msg" ? !this.opened.has(id) : !this.fresh.has(id)) continue;
        void this.run(async () => {
          if (epoch !== this.epoch || !this.active()) return;
          await this.cache.update(user, kind, id, (cur) => {
            const c = cur as Record<string, unknown>;
            // A stub, or an encrypted message, never takes a preview from the
            // store: it may have been merged with a decrypted fetch.
            const patch = { ...row };
            if (c["encrypted"] === true || e.encrypted === true) delete patch["preview"];
            return { ...c, ...patch };
          });
        });
      }
    }
    if (gone.length > 0) this.forget(gone);
  }

  private forget(ids: Id[]): void {
    const user = this.user as string;
    for (const id of ids) {
      this.opened.delete(id);
      this.fresh.delete(id);
      this.written.delete(id);
      this.queue.delete(id);
    }
    const epoch = this.epoch;
    void this.run(async () => {
      if (epoch !== this.epoch) return;
      await this.cache.remove(user, "msg", ids);
      await this.cache.remove(user, "new", ids);
      await this.cache.remove(user, "desk", ids);
    });
  }

  // -- a session starting ------------------------------------------------------

  /**
   * Called by the engine once a session exists. Opens (or creates) this user's
   * cache, removes anyone else's, and reconciles it with the server.
   */
  async sessionStarted(
    session: JmapSession,
    client: JmapClient,
    accountId: string,
  ): Promise<{ updated: Email[]; destroyed: Id[] } | null> {
    this.client = client;
    this.accountId = accountId;
    this.revoked = false;
    this.sessionUser = session.username;
    if (!(await this.settlePendingWipe())) return null;
    this.closed = false;
    if (!this.enabled) return null;
    const user = session.username;
    this.user = user;
    this.sessionUser = user;
    try {
      this.storage.setItem(OFFLINE_USER_KEY, user);
    } catch {
      /* an offline reload then has nothing to open: it works without */
    }
    const epoch = this.epoch;
    await this.cache.clearOthers(user);
    const rows = await this.cache.list(user);
    if (epoch !== this.epoch) return null;
    this.opened.clear();
    this.fresh.clear();
    for (const m of rows) {
      if (m.kind === "msg") this.opened.set(m.key, m.at);
      if (m.kind === "new") this.fresh.set(m.key, { at: m.at, rank: m.rank });
    }
    const st = await this.cache.readOne(user, "snap", STATE_KEY);
    this.baseline = typeof (st as { emailState?: unknown } | null)?.emailState === "string"
      ? (st as { emailState: string }).emailState
      : null;
    // When a VIP marker changes on the Contacts page the ranking follows.
    (client as { onContactsChanged?: (fn: () => void) => void }).onContactsChanged?.(this.onContacts);
    const reconciled = await this.reconcile();
    await this.refreshVip(true);
    this.lastEmails = null;
    this.lastDeskKey = [];
    this.onStore();
    return reconciled;
  }

  /**
   * Reads the user's VIP contacts so VIP mail ranks first (ADR-059 §3). Matched
   * by sender address, case-insensitively. FAILS OPEN: a server without contacts,
   * a refusal or no network leaves the previous set (empty at first), and the
   * ranking carries on without VIPs. At most 100 VIPs (the server pages there).
   * Re-read at most every 5 minutes unless `force`.
   */
  private readonly onContacts = (): void => {
    void this.refreshVip(true);
  };

  async refreshVip(force = false): Promise<void> {
    if (!this.client || this.vipLoading) return;
    if (!force && this.env.now() - this.vipAt < 5 * 60 * 1000) return;
    const client = this.client as unknown as {
      contactsMarked?: (f: { isVip: boolean }) => Promise<{ list: { addresses?: { address: string }[] }[] }>;
    };
    if (typeof client.contactsMarked !== "function") return;
    this.vipLoading = true;
    const epoch = this.epoch;
    try {
      const { list } = await client.contactsMarked({ isVip: true });
      if (epoch !== this.epoch) return;
      const set = new Set<string>();
      for (const c of list) for (const a of c.addresses ?? []) if (a.address) set.add(a.address.trim().toLowerCase());
      this.vipAddresses = set;
      this.vipAt = this.env.now();
      // Mail already seen may now rank higher.
      this.lastEmails = null;
      this.onStore();
    } catch {
      /* fail open: keep what we had */
    } finally {
      this.vipLoading = false;
    }
  }

  /** Takes a change cursor if the cache has none. Done BEFORE any message is
   * fetched for the cache, so a change between the fetch and the cursor can
   * never be missed. */
  async ensureBaseline(): Promise<void> {
    if (!this.active() || !this.client || this.baseline !== null) return;
    const user = this.user as string;
    const epoch = this.epoch;
    try {
      const res = await this.client.emailGet({ accountId: this.accountId, ids: [], properties: ["id"] });
      if (epoch !== this.epoch || typeof res.state !== "string") return;
      this.baseline = res.state;
      await this.cache.put(user, [{ kind: "snap", key: STATE_KEY, value: { emailState: res.state }, at: this.env.now() }]);
    } catch (err) {
      if (err instanceof JmapAuthError) return;
      /* offline: no cursor, so nothing is written this time */
    }
  }

  // -- reconciliation with /changes --------------------------------------------

  /**
   * Replays `Email/changes` from the cache's own cursor: destroyed mail leaves
   * the cache, and changed mail (keywords, folders, labels) is re-read and
   * merged over the stored copy. A cursor the server can no longer calculate
   * from empties the mail (it is advisory; reading rebuilds it).
   *
   * Returns what the caller should apply to the store, for the case where the
   * store was restored from the cache.
   */
  async reconcile(): Promise<{ updated: Email[]; destroyed: Id[] } | null> {
    const out = { updated: [] as Email[], destroyed: [] as Id[] };
    if (!this.active() || !this.client) return null;
    if (this.baseline === null) {
      // Mail with no cursor cannot be verified: drop it rather than show it.
      const had = [...this.opened.keys(), ...this.fresh.keys()];
      if (had.length > 0) {
        out.destroyed.push(...had);
        this.forget(had);
      }
      await this.ensureBaseline();
      return out;
    }
    const user = this.user as string;
    const epoch = this.epoch;
    let since = this.baseline;
    try {
      for (let guard = 0; guard < 50; guard++) {
        if (!this.active()) return out;
        const ch = await this.client.emailChanges({ accountId: this.accountId, sinceState: since, maxChanges: 500 });
        if (epoch !== this.epoch) return out;
        const cached = new Set([...this.opened.keys(), ...this.fresh.keys()]);
        const dead = ch.destroyed.filter((id) => cached.has(id));
        if (dead.length > 0) {
          out.destroyed.push(...dead);
          this.forget(dead);
        }
        const moved = [...ch.created, ...ch.updated].filter((id) => cached.has(id) && !dead.includes(id));
        if (moved.length > 0) {
          const res = await this.client.emailGet({
            accountId: this.accountId,
            ids: moved,
            properties: EMAIL_LIST_PROPERTIES,
          });
          for (const e of res.list ?? []) {
            out.updated.push(e);
            const row = listRow(e) as unknown as Record<string, unknown>;
            for (const kind of ["msg", "new"] as const) {
              await this.cache.update(user, kind, e.id, (cur) => {
                const c = cur as Record<string, unknown>;
                const patch = { ...row };
                if (c["encrypted"] === true) delete patch["preview"];
                return { ...c, ...patch };
              });
            }
          }
          for (const id of res.notFound ?? []) {
            out.destroyed.push(id);
            this.forget([id]);
          }
        }
        since = ch.newState;
        if (!ch.hasMoreChanges) break;
      }
      this.baseline = since;
      await this.cache.put(user, [{ kind: "snap", key: STATE_KEY, value: { emailState: since }, at: this.env.now() }]);
    } catch (err) {
      if (err instanceof JmapAuthError) return null;
      const type = (err as { type?: string } | null)?.type;
      if (type === "cannotCalculateChanges") {
        const had = [...this.opened.keys(), ...this.fresh.keys()];
        out.destroyed.push(...had);
        this.forget(had);
        this.baseline = null;
        await this.run(() => this.cache.removeKindExcept(user, "snap", new Set([SNAP_KEY])));
        await this.ensureBaseline();
        return out;
      }
      return null; // offline: try again at the next session or reconnect
    }
    return out;
  }

  // -- opened mail -------------------------------------------------------------

  /** A message (and its thread) the user opened: it enters the "recently
   * opened" budget, and leaves the "new" one (it is the same message). */
  noteOpened(emails: readonly Email[], threads: readonly Thread[]): void {
    if (!this.active() || this.baseline === null) return;
    const user = this.user as string;
    const at = this.env.now();
    const entries: CacheEntry[] = [];
    const inStore = this.store.getState().emails;
    for (const e of emails) {
      if (e.keywords[KEYWORD_DRAFT] === true) continue; // a draft is not mail to read
      this.opened.set(e.id, at);
      const held = inStore[e.id];
      if (held) this.written.set(e.id, held);
      entries.push({ kind: "msg", key: e.id, value: forCache(e), at, ref: e.threadId });
    }
    for (const t of threads) {
      entries.push({ kind: "thread", key: t.id, value: t, at });
    }
    const epoch = this.epoch;
    const ids = emails.map((e) => e.id);
    for (const id of ids) {
      this.fresh.delete(id);
      this.queue.delete(id);
    }
    void this.run(async () => {
      if (epoch !== this.epoch || !this.active()) return;
      await this.cache.put(user, entries);
      await this.cache.remove(user, "new", ids);
    });
  }

  // -- the desk's first screen ---------------------------------------------------

  private scheduleSnapshot(): void {
    if (this.snapshotTimer !== null) return;
    this.snapshotTimer = this.env.setTimer(() => {
      this.snapshotTimer = null;
      void this.writeSnapshot();
    }, this.snapshotDelayMs);
  }

  /** Writes the desk's first screen: the sections as loaded, the rows they name
   * (list properties only, at most `maxDeskRows`), and the reference data the
   * shell draws. */
  async writeSnapshot(): Promise<void> {
    const st = this.store.getState();
    if (!this.active() || this.baseline === null) return;
    if (st.conn !== "online" || st.servedFromCache || !st.session) return;
    const loaded = Object.values(st.sections).filter((s) => s.loadedAt !== null);
    if (loaded.length === 0) return;
    const user = this.user as string;
    const max = this.cache.limits.maxDeskRows;
    const rows: CacheEntry[] = [];
    const seen = new Set<Id>();
    const sections: SectionState[] = [];
    const threadIds = new Set<Id>();
    const at = this.env.now();
    for (const s of loaded) {
      const ids: Id[] = [];
      for (const id of s.ids) {
        const e = st.emails[id];
        if (!e) continue;
        if (!seen.has(id)) {
          if (seen.size >= max) break;
          seen.add(id);
          rows.push({ kind: "desk", key: id, value: listRow(e), at, ref: e.threadId });
          threadIds.add(e.threadId);
        }
        ids.push(id);
      }
      sections.push({ ...s, ids, loading: false, error: null });
    }
    for (const tid of threadIds) {
      const t = st.threads[tid];
      if (t) rows.push({ kind: "thread", key: tid, value: t, at });
    }
    const snap = {
      v: 1,
      savedAt: at,
      session: st.session,
      accountId: st.accountId,
      mailboxes: Object.values(st.mailboxes),
      labels: Object.values(st.labels),
      identities: Object.values(st.identities),
      areas: Object.values(st.areas),
      deskPreferences: st.deskPreferences,
      deskSummary: st.deskSummary,
      sections,
    };
    rows.push({ kind: "snap", key: SNAP_KEY, value: snap, at });
    const epoch = this.epoch;
    await this.run(async () => {
      if (epoch !== this.epoch || !this.active()) return;
      await this.cache.put(user, rows);
      await this.cache.removeKindExcept(user, "desk", seen);
    });
  }

  // -- restoring after a reload with no network -----------------------------------

  /**
   * Fills the store from this device's cache. False when there is nothing.
   *
   * `adopt` is called with the saved session BEFORE the store is filled: the
   * moment the store holds an account id, the UI's effects start asking the client
   * about it, and a client with no session throws "not connected" from inside an
   * effect, which unmounts the whole app.
   */
  async restore(adopt?: (session: JmapSession) => void): Promise<boolean> {
    // An unfinished wipe comes first: nothing is read from a cache that was
    // being deleted.
    if (!(await this.settlePendingWipe())) return false;
    if (!this.enabled) return false;
    let user: string | null = null;
    try {
      user = this.storage.getItem(OFFLINE_USER_KEY);
    } catch {
      return false;
    }
    if (!user) return false;
    const entries = await this.cache.readAll(user);
    const snapEntry = entries.find((e) => e.kind === "snap" && e.key === SNAP_KEY);
    if (!snapEntry) return false;
    const snap = snapEntry.value as {
      savedAt: number;
      session: JmapSession;
      accountId: string;
      mailboxes: Mailbox[];
      labels: Label[];
      identities: RestoredMail["identities"];
      areas: RestoredMail["areas"];
      deskPreferences: RestoredMail["deskPreferences"];
      deskSummary: RestoredMail["deskSummary"];
      sections: SectionState[];
    };
    const { emails, threads } = heldIn(entries);
    this.user = user;
    adopt?.(snap.session);
    this.store.hydrateFromCache({
      session: snap.session,
      accountId: snap.accountId,
      savedAt: snap.savedAt,
      mailboxes: snap.mailboxes ?? [],
      labels: snap.labels ?? [],
      identities: snap.identities ?? [],
      areas: snap.areas ?? [],
      deskPreferences: snap.deskPreferences ?? null,
      deskSummary: snap.deskSummary ?? null,
      sections: (snap.sections ?? []).map((s) => ({ ...s, loading: false, error: null })),
      emails,
      threads,
    });
    return true;
  }

  /** The mail this device keeps, whether or not it is in the store: for a search of it
   * when the server can't be asked. Empty when reading offline is off. */
  async heldMail(): Promise<{ emails: Email[]; threads: Thread[] }> {
    const epoch = this.epoch;
    if (!this.active()) return { emails: [], threads: [] };
    const entries = await this.cache.readAll(this.user as string);
    // Wiped while it was read: it is nobody's to show any more.
    return epoch === this.epoch && this.active() ? heldIn(entries) : { emails: [], threads: [] };
  }

  /** Drops what restore() put in the store when a DIFFERENT user turns out to be
   * signed in, and removes the old user's cache. */
  async discardRestored(): Promise<void> {
    this.store.dropRestored();
    this.user = null;
    await this.clearAll();
  }

  /** Who the restored cache belongs to, or null. */
  restoredFor(): string | null {
    return this.store.getState().servedFromCache ? this.user : null;
  }

  // -- stats for Settings ----------------------------------------------------------

  async stats(): Promise<MirrorStats> {
    const available = await this.cache.available();
    let user: string | null = this.user;
    if (!user) {
      try {
        user = this.storage.getItem(OFFLINE_USER_KEY);
      } catch {
        user = null;
      }
    }
    const s = user ? await this.cache.stats(user) : { opened: 0, fresh: 0, deskRows: 0, bytes: 0 };
    return { ...s, enabled: this.enabled, available };
  }

  // -- prefetching new mail ---------------------------------------------------------

  private rankContext(st: MailState): RankContext {
    const surface = new Set<Id>();
    const drawer = new Set<Id>();
    for (const s of Object.values(st.sections)) {
      const kind = s.key.split("/")[1];
      if (kind === "surface") for (const id of s.ids) surface.add(id);
      if (kind === "drawer") for (const id of s.ids) drawer.add(id);
    }
    return { vip: this.vip(), surface, drawer, labels: st.labels };
  }

  /** What is worth fetching now, from what the store already holds. */
  private refreshCandidates(st: MailState): void {
    if (!this.baseline) return;
    const ctx = this.rankContext(st);
    const horizon = this.env.now() - this.cache.limits.newWindowMs;
    const onTray = new Set<Id>();
    for (const s of Object.values(st.sections)) if (s.key.split("/")[1] === "tray") for (const id of s.ids) onTray.add(id);
    const roleOf = (id: Id): string | null => st.mailboxes[id]?.role ?? null;
    const next = new Map<Id, Candidate>();
    for (const e of Object.values(st.emails)) {
      if (this.opened.has(e.id) || this.fresh.has(e.id) || this.skipped.has(e.id)) continue;
      if (e.keywords[KEYWORD_DRAFT] === true) continue;
      const at = receivedMs(e);
      if (at < horizon) continue;
      const boxes = Object.keys(e.mailboxIds ?? {});
      if (boxes.length > 0 && boxes.every((b) => ["trash", "junk", "sent", "drafts"].includes(roleOf(b) ?? ""))) continue;
      const unread = e.keywords[KEYWORD_SEEN] !== true;
      const rank = newMailRank(e, ctx);
      // Unread mail, and whatever is on the first screen or in the tray.
      if (!unread && !ctx.surface.has(e.id) && !onTray.has(e.id) && rank > 1) continue;
      if (!this.worthFetching(rank, at)) continue;
      next.set(e.id, { id: e.id, at, rank, unread, email: e });
    }
    this.queue = next;
    if (next.size > 0) this.kick(this.startDelayMs);
  }

  /** With the budget full, only mail that beats the worst entry is worth a fetch. */
  private worthFetching(rank: number, at: number): boolean {
    if (this.fresh.size < this.cache.limits.maxNew) return true;
    let worst: Fresh | null = null;
    for (const f of this.fresh.values()) {
      if (!worst || f.rank > worst.rank || (f.rank === worst.rank && f.at < worst.at)) worst = f;
    }
    return !worst || rank < worst.rank || (rank === worst.rank && at > worst.at);
  }

  private kick(delay: number): void {
    if (this.prefetchTimer !== null || this.prefetching) return;
    this.prefetchTimer = this.env.setTimer(() => {
      this.prefetchTimer = null;
      void this.prefetchOnce();
    }, delay);
  }

  /** Why prefetching must not run right now, or null. `saveData` and "hidden
   * too long" are conditions the user set or implied; they are honored, not
   * worked around. */
  private blocked(): "off" | "saveData" | "hidden" | "offline" | null {
    const st = this.store.getState();
    if (!this.active() || !this.client || this.baseline === null) return "off";
    if (this.env.saveData()) return "saveData";
    if (st.conn !== "online" || st.servedFromCache || !this.env.online()) return "offline";
    if (this.env.hiddenForMs() >= this.hiddenPauseMs) return "hidden";
    return null;
  }

  /** One prefetch batch. Public so a test can run exactly one. */
  async prefetchOnce(): Promise<void> {
    const why = this.blocked();
    if (why === "saveData" || why === "off") return;
    if (why !== null) {
      if (this.queue.size > 0) this.kick(30_000);
      return;
    }
    if (this.queue.size === 0) return;
    void this.refreshVip();
    this.prefetching = true;
    const epoch = this.epoch;
    const user = this.user as string;
    const client = this.client as JmapClient;
    const batch = [...this.queue.values()]
      .sort((a, b) => a.rank - b.rank || Number(b.unread) - Number(a.unread) || b.at - a.at)
      .slice(0, this.batchSize);
    for (const c of batch) this.queue.delete(c.id);
    try {
      // 1. Ask only whether each is encrypted. This reads the blob and decrypts nothing.
      const probe = await client.emailGet({
        accountId: this.accountId,
        ids: batch.map((c) => c.id),
        properties: ["id", "encrypted"],
      });
      const encrypted = new Set((probe.list ?? []).filter((e) => e.encrypted === true).map((e) => e.id));
      const plainIds = (probe.list ?? []).filter((e) => e.encrypted !== true).map((e) => e.id);
      for (const id of probe.notFound ?? []) this.skipped.add(id);
      // 2. Fetch bodies for the rest. Text and HTML source only: no remote
      //    image, no attachment bytes.
      const bodies = plainIds.length === 0
        ? { list: [] as Email[] }
        : await client.emailGet({
            accountId: this.accountId,
            ids: plainIds,
            properties: EMAIL_BODY_PROPERTIES,
            fetchTextBodyValues: true,
            fetchHTMLBodyValues: true,
            maxBodyValueBytes: MAX_BODY_VALUE_BYTES,
            // Links Mailroom would warn about reach the pane as the warning page
            // (ADR-063). The hash-pinned frame script stays as narrow as ever.
            guardLinks: true,
          });
      const byId = new Map(batch.map((c) => [c.id, c]));
      const entries: CacheEntry[] = [];
      for (const e of bodies.list ?? []) {
        const c = byId.get(e.id);
        if (!c) continue;
        // A message that turned out to be encrypted between the two reads is a stub.
        entries.push({ kind: "new", key: e.id, value: forCache(e), at: c.at, ref: e.threadId, rank: c.rank });
      }
      for (const id of encrypted) {
        const c = byId.get(id);
        if (!c) continue;
        const stub = forCache({ ...c.email, encrypted: true } as Email);
        entries.push({ kind: "new", key: id, value: stub, at: c.at, ref: c.email.threadId, rank: c.rank });
      }
      if (epoch === this.epoch && this.active() && entries.length > 0) {
        for (const en of entries) {
          this.fresh.set(en.key, { at: en.at, rank: en.rank ?? 4 });
          const c = byId.get(en.key);
          if (c) this.written.set(en.key, c.email);
        }
        await this.run(async () => {
          if (epoch !== this.epoch) return;
          await this.cache.put(user, entries);
        });
        // The cache may have evicted some; the index follows what is really there.
        const rows = await this.cache.list(user);
        if (epoch === this.epoch) {
          this.fresh.clear();
          for (const m of rows) if (m.kind === "new") this.fresh.set(m.key, { at: m.at, rank: m.rank });
        }
      }
    } catch (err) {
      if (!(err instanceof JmapAuthError)) {
        // Transport trouble: put the batch back and try later, slowly.
        for (const c of batch) this.queue.set(c.id, c);
        this.prefetching = false;
        this.kick(30_000);
        return;
      }
    }
    this.prefetching = false;
    if (this.queue.size > 0) this.kick(this.gapMs);
  }
}
