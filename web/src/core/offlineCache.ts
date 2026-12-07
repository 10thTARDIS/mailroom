// SPDX-License-Identifier: AGPL-3.0-only

// THE OFFLINE READING CACHE'S STORAGE LAYER (ADR-059, #44).
//
// A small, bounded, per-user store of mail in IndexedDB, written with the raw
// API (no dependency). It knows nothing about JMAP or React: it stores opaque
// JSON entries under (user, kind, key), counts their bytes, and evicts by the
// rules in `planEviction`. What may be put in it, and when it is cleared, is
// core/offlineMirror.ts's business; this file is only responsible for being
// bounded and for FAILING OPEN.
//
// FAILING OPEN IS THE CONTRACT. Every public method resolves; none rejects.
// IndexedDB can be absent (a private window in some browsers), blocked, full
// (QuotaExceededError) or simply broken, and the app has to work without the
// cache in every one of those cases. A method that could not do its job
// resolves with its "nothing" value and records `lastError`.
//
// TWO OBJECT STORES, so that counting and eviction never read a body: `meta`
// holds one small row per entry (kind, key, bytes, time, thread ref) and `data`
// holds the payloads under the same id. Eviction reads `meta` only.

/** What an entry is. `msg` is a message the user OPENED; `new` is a message
 * that ARRIVED and was prefetched; `desk` is one row of the desk's first screen
 * (list properties only); `thread` is a Thread object; `snap` is the desk
 * snapshot or the change-cursor record. */
export type EntryKind = "msg" | "new" | "desk" | "thread" | "snap";

export interface CacheEntry {
  kind: EntryKind;
  key: string;
  value: unknown;
  /** `msg`: when it was opened. `new`: when it was RECEIVED. Others: when saved. */
  at: number;
  /** The thread a message belongs to, so a thread record outlives its messages. */
  ref?: string | null;
  /** `new` only: how much the message matters, 0 (most) .. 5 (least). See
   * `newMailRank` in offlineMirror.ts. Eviction drops the highest rank first. */
  rank?: number;
}

export interface CacheMeta {
  id: string;
  u: string;
  kind: EntryKind;
  key: string;
  bytes: number;
  at: number;
  ref: string | null;
  rank: number;
}

export interface CacheLimits {
  /** Messages the user opened, most recent first. */
  maxOpened: number;
  /** Prefetched new mail, newest received first. */
  maxNew: number;
  /** Prefetched mail older than this (by received time) is dropped. */
  newWindowMs: number;
  /** One shared byte cap over everything stored for the user. */
  maxBytes: number;
  /** An entry bigger than this is not stored at all. */
  maxRecordBytes: number;
  /** Rows of the desk's first screen. */
  maxDeskRows: number;
}

export const DAY_MS = 24 * 60 * 60 * 1000;

/**
 * The defaults (ADR-059 §3).
 *
 *   200 opened   — the operator's number (Q107).
 *   200 new      — a second budget, so a flood of newsletters cannot push out
 *                  what the user deliberately read, and reading cannot starve new mail.
 *   14 days      — new mail older than that is no longer "new"; two weeks covers
 *                  a holiday without keeping a month of mail on a laptop.
 *   48 MiB       — 400 messages at about 120 KB each. This is a DESIGN BOUND,
 *                  not a measurement: typical bodies are far smaller, and the
 *                  cap exists for the pathological ones.
 *   4 MiB        — one message may not take a twelfth of the cap.
 */
export const DEFAULT_LIMITS: CacheLimits = {
  maxOpened: 200,
  maxNew: 200,
  newWindowMs: 14 * DAY_MS,
  maxBytes: 48 * 1024 * 1024,
  maxRecordBytes: 4 * 1024 * 1024,
  maxDeskRows: 100,
};

export const CACHE_DB_NAME = "mailroom-offline-v1";
const META = "meta";
const DATA = "data";

function idOf(u: string, kind: EntryKind, key: string): string {
  return `${u}\u0000${kind}\u0000${key}`;
}

/**
 * Which entries to delete, given everything stored. Pure, so the budgets are
 * tested without a database.
 *
 * Order of sacrifice when over the byte cap: NEW mail first (lowest ranked, then oldest), then
 * the oldest OPENED mail, then desk rows. The desk snapshot and the cursor
 * record are never sacrificed (they are small and nothing renders without them).
 */
export function planEviction(
  metas: readonly CacheMeta[],
  u: string,
  limits: CacheLimits,
  now: number,
): CacheMeta[] {
  const mine = metas.filter((m) => m.u === u);
  const doomed = new Set<string>();
  const newestFirst = (a: CacheMeta, b: CacheMeta): number => b.at - a.at;
  // Best first: lowest rank, and within a rank the newest received (ADR-059 §3).
  const bestFirst = (a: CacheMeta, b: CacheMeta): number => a.rank - b.rank || b.at - a.at;

  const opened = mine.filter((m) => m.kind === "msg").sort(newestFirst);
  for (const m of opened.slice(limits.maxOpened)) doomed.add(m.id);

  const fresh = mine.filter((m) => m.kind === "new").sort(bestFirst);
  const live: CacheMeta[] = [];
  for (const m of fresh) {
    if (m.at < now - limits.newWindowMs) doomed.add(m.id);
    else live.push(m);
  }
  for (const m of live.slice(limits.maxNew)) doomed.add(m.id);

  const survivors = (): CacheMeta[] => {
    const rest = mine.filter((m) => !doomed.has(m.id));
    const referenced = new Set(
      rest.filter((m) => m.kind !== "thread" && m.kind !== "snap" && m.ref).map((m) => m.ref as string),
    );
    return rest.filter((m) => m.kind !== "thread" || referenced.has(m.key));
  };
  const total = (): number => survivors().reduce((n, m) => n + m.bytes, 0);

  const sacrifice = [
    ...fresh.filter((m) => !doomed.has(m.id)).reverse(), // worst-ranked, then oldest, new mail first
    ...opened.filter((m) => !doomed.has(m.id)).reverse(), // then oldest opened
    ...mine.filter((m) => m.kind === "desk"),
  ];
  for (const m of sacrifice) {
    if (total() <= limits.maxBytes) break;
    doomed.add(m.id);
  }

  const keep = new Set(survivors().map((m) => m.id));
  return mine.filter((m) => !keep.has(m.id));
}

export interface CacheStats {
  /** Messages the user opened. */
  opened: number;
  /** Prefetched new messages. */
  fresh: number;
  /** Desk rows. */
  deskRows: number;
  /** Everything stored for the user, in bytes of JSON. */
  bytes: number;
}

export class OfflineCache {
  private readonly factory: IDBFactory | null;
  readonly limits: CacheLimits;
  private dbPromise: Promise<IDBDatabase | null> | null = null;
  /** Bumped, synchronously, by every wipe. A write that began before a wipe
   * never creates its transaction after it: the wipe wins every race. */
  private gen = 0;
  /** The last failure, or null. Shown nowhere as an error: the cache is optional. */
  lastError: string | null = null;
  private readonly now: () => number;

  constructor(
    factory: IDBFactory | null | undefined,
    limits: CacheLimits = DEFAULT_LIMITS,
    now: () => number = () => Date.now(),
  ) {
    this.factory = factory ?? null;
    this.limits = limits;
    this.now = now;
  }

  private fail(err: unknown): void {
    this.lastError = err instanceof Error ? `${err.name}: ${err.message}` : String(err);
  }

  private open(): Promise<IDBDatabase | null> {
    if (this.dbPromise) return this.dbPromise;
    this.dbPromise = new Promise<IDBDatabase | null>((resolve) => {
      if (!this.factory) {
        resolve(null);
        return;
      }
      try {
        const req = this.factory.open(CACHE_DB_NAME, 1);
        req.onupgradeneeded = () => {
          const db = req.result;
          if (!db.objectStoreNames.contains(META)) db.createObjectStore(META, { keyPath: "id" });
          if (!db.objectStoreNames.contains(DATA)) db.createObjectStore(DATA, { keyPath: "id" });
        };
        req.onsuccess = () => resolve(req.result);
        req.onerror = () => {
          this.fail(req.error);
          resolve(null);
        };
        req.onblocked = () => {
          this.fail("blocked");
          resolve(null);
        };
      } catch (err) {
        this.fail(err);
        resolve(null);
      }
    });
    return this.dbPromise;
  }

  /** Whether storage could be opened at all. */
  async available(): Promise<boolean> {
    return (await this.open()) !== null;
  }

  /** One readwrite/readonly transaction; resolves with `fallback` on any failure. */
  private async tx<T>(
    mode: IDBTransactionMode,
    body: (meta: IDBObjectStore, data: IDBObjectStore, out: { value: T }) => void,
    fallback: T,
  ): Promise<T> {
    // Read BEFORE the first await: this is the generation the caller saw.
    const gen = this.gen;
    const db = await this.open();
    if (!db) return fallback;
    if (gen !== this.gen) return fallback; // a wipe began in between: do nothing
    return new Promise<T>((resolve) => {
      try {
        const t = db.transaction([META, DATA], mode);
        const out = { value: fallback };
        t.oncomplete = () => resolve(out.value);
        t.onerror = () => {
          this.fail(t.error);
          resolve(fallback);
        };
        t.onabort = () => {
          this.fail(t.error);
          resolve(fallback);
        };
        body(t.objectStore(META), t.objectStore(DATA), out);
      } catch (err) {
        this.fail(err);
        resolve(fallback);
      }
    });
  }

  /**
   * Stores entries, then enforces the budgets, in ONE transaction: a crash
   * between the two cannot leave the cache over its caps. An entry over
   * `maxRecordBytes` is silently not stored (it is the pathological case the
   * cap exists for).
   */
  async put(u: string, entries: readonly CacheEntry[]): Promise<void> {
    if (entries.length === 0) return;
    const prepared: { meta: CacheMeta; value: unknown }[] = [];
    for (const e of entries) {
      let bytes: number;
      try {
        bytes = new TextEncoder().encode(JSON.stringify(e.value)).length;
      } catch {
        continue;
      }
      if (bytes > this.limits.maxRecordBytes) continue;
      prepared.push({
        meta: { id: idOf(u, e.kind, e.key), u, kind: e.kind, key: e.key, bytes, at: e.at, ref: e.ref ?? null, rank: e.rank ?? 4 },
        value: e.value,
      });
    }
    if (prepared.length === 0) return;
    const now = this.now();
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        for (const p of prepared) {
          meta.put(p.meta);
          data.put({ id: p.meta.id, v: p.value });
        }
        const all = meta.getAll();
        all.onsuccess = () => {
          for (const m of planEviction(all.result as CacheMeta[], u, this.limits, now)) {
            meta.delete(m.id);
            data.delete(m.id);
          }
        };
      },
      undefined,
    );
  }

  /**
   * Rewrites one entry's payload in place, keeping its time, rank and ref.
   * `fn` returns the new value, or null to leave the entry alone. Nothing is
   * created: an entry that is not there stays absent (it may have been evicted).
   */
  async update(
    u: string,
    kind: EntryKind,
    key: string,
    fn: (current: unknown) => unknown | null,
  ): Promise<void> {
    const id = idOf(u, kind, key);
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        const m = meta.get(id);
        m.onsuccess = () => {
          const row = m.result as CacheMeta | undefined;
          if (!row) return;
          const d = data.get(id);
          d.onsuccess = () => {
            const cur = d.result as { v: unknown } | undefined;
            if (!cur) return;
            const next = fn(cur.v);
            if (next === null) return;
            let bytes: number;
            try {
              bytes = new TextEncoder().encode(JSON.stringify(next)).length;
            } catch {
              return;
            }
            if (bytes > this.limits.maxRecordBytes) return;
            data.put({ id, v: next });
            meta.put({ ...row, bytes });
          };
        };
      },
      undefined,
    );
  }

  /** Deletes entries by kind and key. */
  async remove(u: string, kind: EntryKind, keys: readonly string[]): Promise<void> {
    if (keys.length === 0) return;
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        for (const k of keys) {
          meta.delete(idOf(u, kind, k));
          data.delete(idOf(u, kind, k));
        }
      },
      undefined,
    );
  }

  /** Deletes every entry of a kind for a user whose key is NOT in `keep`. */
  async removeKindExcept(u: string, kind: EntryKind, keep: ReadonlySet<string>): Promise<void> {
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        const all = meta.getAll();
        all.onsuccess = () => {
          for (const m of all.result as CacheMeta[]) {
            if (m.u === u && m.kind === kind && !keep.has(m.key)) {
              meta.delete(m.id);
              data.delete(m.id);
            }
          }
        };
      },
      undefined,
    );
  }

  /** The small rows for one user. No payloads are read. */
  async list(u: string): Promise<CacheMeta[]> {
    return this.tx<CacheMeta[]>(
      "readonly",
      (meta, _data, out) => {
        const all = meta.getAll();
        all.onsuccess = () => {
          out.value = (all.result as CacheMeta[]).filter((m) => m.u === u);
        };
      },
      [],
    );
  }

  /** Every entry for one user, payloads included. */
  async readAll(u: string): Promise<CacheEntry[]> {
    return this.tx<CacheEntry[]>(
      "readonly",
      (meta, data, out) => {
        const all = meta.getAll();
        all.onsuccess = () => {
          const mine = (all.result as CacheMeta[]).filter((m) => m.u === u);
          const entries: CacheEntry[] = [];
          out.value = entries;
          for (const m of mine) {
            const r = data.get(m.id);
            r.onsuccess = () => {
              const row = r.result as { v: unknown } | undefined;
              if (row) entries.push({ kind: m.kind, key: m.key, value: row.v, at: m.at, ref: m.ref, rank: m.rank });
            };
          }
        };
      },
      [],
    );
  }

  async readOne(u: string, kind: EntryKind, key: string): Promise<unknown | null> {
    return this.tx<unknown | null>(
      "readonly",
      (_meta, data, out) => {
        const r = data.get(idOf(u, kind, key));
        r.onsuccess = () => {
          const row = r.result as { v: unknown } | undefined;
          out.value = row ? row.v : null;
        };
      },
      null,
    );
  }

  /** Removes every entry of one user. */
  async clearUser(u: string): Promise<void> {
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        const all = meta.getAll();
        all.onsuccess = () => {
          for (const m of all.result as CacheMeta[]) {
            if (m.u === u) {
              meta.delete(m.id);
              data.delete(m.id);
            }
          }
        };
      },
      undefined,
    );
  }

  /** Removes every entry of every user EXCEPT `u`: one browser profile never
   * holds two people's mail once the second has signed in. */
  async clearOthers(u: string): Promise<void> {
    await this.tx<void>(
      "readwrite",
      (meta, data) => {
        const all = meta.getAll();
        all.onsuccess = () => {
          for (const m of all.result as CacheMeta[]) {
            if (m.u !== u) {
              meta.delete(m.id);
              data.delete(m.id);
            }
          }
        };
      },
      undefined,
    );
  }

  /**
   * Removes everything, for everyone. Resolves true only when the clear
   * COMMITTED (or when there is no storage to clear); false means mail may
   * still be on disk and the caller must keep its pending-wipe marker.
   */
  async clearAll(): Promise<boolean> {
    this.gen += 1; // synchronous: every write already in flight loses the race
    const done = await this.tx<boolean>(
      "readwrite",
      (meta, data, out) => {
        meta.clear();
        data.clear();
        out.value = true;
      },
      false,
    );
    if (done) return true;
    return (await this.open()) === null && this.factory === null;
  }

  /**
   * The blunt instrument: closes our connection and deletes the whole database.
   * Used when a clear is slow or failing and the page is about to leave. Resolves
   * true when the database is gone (or never existed), false on error or when
   * another tab holds it open and the deletion is still pending.
   */
  async deleteDatabase(): Promise<boolean> {
    this.gen += 1;
    if (!this.factory) return true;
    try {
      const db = await Promise.race([this.open(), new Promise<null>((r) => setTimeout(() => r(null), 300))]);
      db?.close();
    } catch {
      /* deleting anyway */
    }
    this.dbPromise = null;
    const factory = this.factory;
    return new Promise<boolean>((resolve) => {
      try {
        const req = factory.deleteDatabase(CACHE_DB_NAME);
        req.onsuccess = () => resolve(true);
        req.onerror = () => {
          this.fail(req.error);
          resolve(false);
        };
        req.onblocked = () => resolve(false);
      } catch (err) {
        this.fail(err);
        resolve(false);
      }
    });
  }

  async stats(u: string): Promise<CacheStats> {
    const rows = await this.list(u);
    const s: CacheStats = { opened: 0, fresh: 0, deskRows: 0, bytes: 0 };
    for (const m of rows) {
      s.bytes += m.bytes;
      if (m.kind === "msg") s.opened += 1;
      else if (m.kind === "new") s.fresh += 1;
      else if (m.kind === "desk") s.deskRows += 1;
    }
    return s;
  }
}
