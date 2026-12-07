// SPDX-License-Identifier: AGPL-3.0-only

// A SMALL IN-MEMORY IndexedDB, for the offline cache's tests (ADR-059).
//
// `fake-indexeddb` is not a dependency and the brief forbids adding one, so this
// implements exactly the surface core/offlineCache.ts uses: open/upgrade, two
// keyPath "id" object stores, readonly/readwrite transactions with
// put/get/getAll/delete/clear, request callbacks, transaction completion, and a
// way to make writes fail like a full disk.
//
// Requests execute immediately in call order (which is IndexedDB's guarantee)
// and call back on a microtask; a transaction completes once no request is
// outstanding. Microtasks only, so tests may use fake timers.
//
// `dump()` returns EVERYTHING stored as one string. The PGP tests search it for
// plaintext, so it deliberately includes every store and every byte of payload.

interface Req<T> {
  result: T;
  error: unknown;
  onsuccess: ((ev: { target: Req<T> }) => void) | null;
  onerror: (() => void) | null;
}

class Tx {
  /** A transaction that never completes (a hung disk): see `hangClears`. */
  hung = false;
  pending = 0;
  done = false;
  error: unknown = null;
  oncomplete: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;
  constructor(
    private readonly db: Db,
    private readonly names: string[],
    readonly mode: string,
  ) {
    // An empty transaction still completes.
    queueMicrotask(() => this.maybeDone());
  }
  objectStore(name: string): Store {
    if (!this.names.includes(name)) throw new Error(`NotFoundError: ${name}`);
    return new Store(this, this.db.stores.get(name) as Map<string, unknown>);
  }
  maybeDone(): void {
    queueMicrotask(() => {
      queueMicrotask(() => {
        if (this.pending === 0 && !this.done && !this.hung) {
          this.done = true;
          this.oncomplete?.();
        }
      });
    });
  }
  run<T>(fn: () => T): Req<T> {
    const r: Req<T> = { result: undefined as T, error: null, onsuccess: null, onerror: null };
    this.pending += 1;
    r.result = fn();
    queueMicrotask(() => {
      r.onsuccess?.({ target: r });
      this.pending -= 1;
      this.maybeDone();
    });
    return r;
  }
}

class Store {
  constructor(
    private readonly tx: Tx,
    private readonly rows: Map<string, unknown>,
  ) {}
  private write(): void {
    if (this.tx.mode !== "readwrite") throw new Error("ReadOnlyError");
    const failure = (this.tx as unknown as { db: Db }).db.failWrites;
    if (failure) {
      const e = new Error("write refused");
      e.name = failure;
      throw e;
    }
  }
  put(v: { id: string }): Req<string> {
    this.write();
    return this.tx.run(() => {
      this.rows.set(v.id, structuredClone(v));
      return v.id;
    });
  }
  get(key: string): Req<unknown> {
    return this.tx.run(() => (this.rows.has(key) ? structuredClone(this.rows.get(key)) : undefined));
  }
  getAll(): Req<unknown[]> {
    return this.tx.run(() => [...this.rows.values()].map((v) => structuredClone(v)));
  }
  delete(key: string): Req<undefined> {
    this.write();
    return this.tx.run(() => {
      this.rows.delete(key);
      return undefined;
    });
  }
  clear(): Req<undefined> {
    this.write();
    if ((this.tx as unknown as { db: Db }).db.hangClears) {
      // The clear never runs and the transaction never ends.
      this.tx.hung = true;
      return this.tx.run(() => undefined);
    }
    return this.tx.run(() => {
      this.rows.clear();
      return undefined;
    });
  }
}

class Db {
  stores = new Map<string, Map<string, unknown>>();
  failWrites: string | null = null;
  hangClears = false;
  closed = false;
  close(): void {
    this.closed = true;
  }
  objectStoreNames = { contains: (n: string): boolean => this.stores.has(n) };
  createObjectStore(name: string): void {
    this.stores.set(name, new Map());
  }
  transaction(names: string | string[], mode: string): Tx {
    return new Tx(this, Array.isArray(names) ? names : [names], mode);
  }
}

export interface FakeIndexedDB {
  factory: IDBFactory;
  /** Everything stored, as one string. */
  dump(): string;
  /** Number of rows across both stores. */
  rowCount(): number;
  /** Make every write throw an error with this name (e.g. "QuotaExceededError"); null stops. */
  failWrites(name: string | null): void;
  /** Make every clear() hang forever (the transaction never completes). */
  hangClears(on: boolean): void;
  /** How many times deleteDatabase was called. */
  deleteCalls(): number;
  /** Make deleteDatabase report `blocked` and leave the data in place. */
  blockDeletes(on: boolean): void;
}

export function makeFakeIndexedDB(opts: { openFails?: boolean } = {}): FakeIndexedDB {
  failName = null; // a new fake never inherits another test's failure
  const dbs = new Map<string, Db>();
  let deletes = 0;
  let blockDelete = false;
  let hang = false;
  const factory = {
    deleteDatabase(name: string): unknown {
      deletes += 1;
      const req = {
        error: null as unknown,
        onsuccess: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onblocked: null as (() => void) | null,
      };
      queueMicrotask(() => {
        if (blockDelete) {
          req.onblocked?.();
          return;
        }
        dbs.delete(name);
        req.onsuccess?.();
      });
      return req;
    },
    open(name: string): unknown {
      const req = {
        result: undefined as unknown,
        error: null as unknown,
        onsuccess: null as (() => void) | null,
        onerror: null as (() => void) | null,
        onupgradeneeded: null as (() => void) | null,
        onblocked: null as (() => void) | null,
      };
      queueMicrotask(() => {
        if (opts.openFails) {
          req.error = new Error("SecurityError");
          req.onerror?.();
          return;
        }
        let db = dbs.get(name);
        const fresh = !db;
        if (!db) {
          db = new Db();
          db.failWrites = failName;
          db.hangClears = hang;
          dbs.set(name, db);
        }
        req.result = db;
        if (fresh) req.onupgradeneeded?.();
        req.onsuccess?.();
      });
      return req;
    },
  } as unknown as IDBFactory;
  const all = (): Db[] => [...dbs.values()];
  return {
    factory,
    dump: () => JSON.stringify(all().map((d) => [...d.stores.entries()].map(([n, m]) => [n, [...m.values()]]))),
    rowCount: () => all().reduce((n, d) => n + [...d.stores.values()].reduce((k, m) => k + m.size, 0), 0),
    hangClears: (on) => {
      hang = on;
      for (const d of all()) d.hangClears = on;
    },
    deleteCalls: () => deletes,
    blockDeletes: (on) => {
      blockDelete = on;
    },
    failWrites: (name) => {
      for (const d of all()) d.failWrites = name;
      failName = name;
    },
  };
}

// Databases opened AFTER failWrites() is called must fail too.
let failName: string | null = null;
export function currentFailure(): string | null {
  return failName;
}
