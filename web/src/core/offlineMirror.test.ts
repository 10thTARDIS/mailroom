// SPDX-License-Identifier: AGPL-3.0-only

// OFFLINE READING (ADR-059, #44): the cache's contract, tested against a fake
// IndexedDB (core/idbShim.testdata.ts) and a scripted server.
//
// THE HEADLINE TEST is the operator's own scenario: mail arrives while the app
// is open, is never opened, the network goes away, the page is reloaded, and
// the mail is still readable. Everything else defends a rule that scenario
// depends on or a promise the settings page makes.
//
// EVERY SAFETY ASSERTION HAS A NEGATIVE CONTROL (CLAUDE.md). The plaintext
// scan is run once against a cache that DID store plaintext, to show it can
// see it; "sign-out clears" is asserted against a cache that visibly had rows
// first.

import { describe, expect, it } from "vitest";

import { makeFakeIndexedDB } from "./idbShim.testdata";
import type { FakeIndexedDB } from "./idbShim.testdata";
import type { JmapClient } from "./jmap/client";
import { JmapTransportError } from "./jmap/client";
import type { Email, Label } from "./jmap/types";
import { DAY_MS, DEFAULT_LIMITS, OfflineCache, planEviction } from "./offlineCache";
import type { CacheLimits, CacheMeta } from "./offlineCache";
import { OFFLINE_ENABLED_KEY, OFFLINE_USER_KEY, OFFLINE_WIPE_KEY, OfflineMirror, forCache, listRow, newMailRank } from "./offlineMirror";
import type { MirrorEnv } from "./offlineMirror";
import { MemoryStorage } from "./storage";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";

const NOW = Date.parse("2026-12-07T12:00:00Z");
const SESSION = {
  capabilities: { "urn:ietf:params:jmap:core": { maxCallsInRequest: 64 } },
  accounts: { A1: { name: "alice", isPersonal: true, isReadOnly: false, accountCapabilities: {} } },
  primaryAccounts: { "urn:ietf:params:jmap:mail": "A1" },
  username: "alice@example.com",
  apiUrl: "/jmap",
  downloadUrl: "",
  uploadUrl: "",
  eventSourceUrl: "",
  state: "s0",
} as never;

const PLAINTEXT = "DECRYPTED-SECRET-PLAINTEXT-7f3a";

// -- a scripted server ---------------------------------------------------------

class Server {
  online = true;
  username = "alice@example.com";
  emails = new Map<string, Email>();
  encrypted = new Set<string>();
  state = 1;
  log: { state: number; created: string[]; updated: string[]; destroyed: string[] }[] = [];
  cannotCalculate = false;
  gets: { ids: string[]; properties: string[] | null | undefined }[] = [];
  private session: unknown = null;

  get currentSession(): unknown {
    return this.session;
  }
  get accountId(): string {
    return "A1";
  }
  vipContacts: { addresses: { address: string }[] }[] = [];
  contactsFail = false;
  contactListener: (() => void) | null = null;
  onContactsChanged(fn: () => void): void {
    this.contactListener = fn;
  }
  async contactsMarked(): Promise<{ list: { addresses: { address: string }[] }[]; total: number }> {
    if (this.contactsFail) throw new Error("could not read contacts");
    return { list: this.vipContacts, total: this.vipContacts.length };
  }
  adoptSession(session: unknown): void {
    if (this.session === null) this.session = session;
  }
  async connect(): Promise<unknown> {
    if (!this.online) throw new JmapTransportError("network down");
    this.session = { ...(SESSION as object), username: this.username };
    return this.session;
  }

  add(e: Email, encrypted = false): void {
    this.emails.set(e.id, e);
    if (encrypted) this.encrypted.add(e.id);
    this.state += 1;
    this.log.push({ state: this.state, created: [e.id], updated: [], destroyed: [] });
  }
  destroy(id: string): void {
    this.emails.delete(id);
    this.state += 1;
    this.log.push({ state: this.state, created: [], updated: [], destroyed: [id] });
  }
  flag(id: string, keyword: string): void {
    const e = this.emails.get(id) as Email;
    this.emails.set(id, { ...e, keywords: { ...e.keywords, [keyword]: true } });
    this.state += 1;
    this.log.push({ state: this.state, created: [], updated: [id], destroyed: [] });
  }

  async emailGet(args: { ids?: string[] | null; properties?: string[] | null }): Promise<{
    list: Email[];
    notFound: string[];
    state: string;
  }> {
    if (!this.online) throw new JmapTransportError("network down");
    const ids = args.ids ?? [];
    this.gets.push({ ids: [...ids], properties: args.properties });
    const list: Email[] = [];
    const notFound: string[] = [];
    for (const id of ids) {
      const e = this.emails.get(id);
      if (!e) {
        notFound.push(id);
        continue;
      }
      const asked = args.properties ?? [];
      if (asked.length === 2 && asked.includes("encrypted")) {
        list.push({ id, ...(this.encrypted.has(id) ? { encrypted: true } : {}) } as Email);
      } else if (this.encrypted.has(id) && asked.includes("bodyValues")) {
        // What the REAL server does: a body property decrypts.
        list.push({
          ...e,
          encrypted: true,
          decrypted: true,
          preview: PLAINTEXT,
          bodyValues: { "1": { value: PLAINTEXT } },
        } as unknown as Email);
      } else {
        list.push(e);
      }
    }
    return { list, notFound, state: `s${this.state}` };
  }

  async emailChanges(args: { sinceState: string }): Promise<{
    oldState: string;
    newState: string;
    hasMoreChanges: boolean;
    created: string[];
    updated: string[];
    destroyed: string[];
  }> {
    if (!this.online) throw new JmapTransportError("network down");
    if (this.cannotCalculate) throw Object.assign(new Error("cannotCalculateChanges"), { type: "cannotCalculateChanges" });
    const since = Number(args.sinceState.slice(1));
    const out = { created: [] as string[], updated: [] as string[], destroyed: [] as string[] };
    for (const l of this.log) {
      if (l.state <= since) continue;
      out.created.push(...l.created);
      out.updated.push(...l.updated);
      out.destroyed.push(...l.destroyed);
    }
    return { oldState: args.sinceState, newState: `s${this.state}`, hasMoreChanges: false, ...out };
  }

  async request(calls: { id: string; name: string }[]): Promise<unknown[]> {
    if (!this.online) throw new JmapTransportError("network down");
    return calls.map((c) => ({
      id: c.id,
      name: c.name,
      error: null,
      value: { list: [], ids: [], total: 0, notFound: [], state: `s${this.state}`, queryState: `s${this.state}` },
    }));
  }
  asClient(): JmapClient {
    return this as unknown as JmapClient;
  }
}

function mk(id: string, o: Partial<Email> & { body?: string; ageDays?: number } = {}): Email {
  const received = new Date(NOW - (o.ageDays ?? 0) * DAY_MS - Number(id.replace(/\D/g, "") || 0) * 1000).toISOString();
  const { body, ageDays: _a, ...rest } = o;
  return {
    id,
    blobId: `b-${id}`,
    threadId: `T-${id}`,
    mailboxIds: { INBOX: true },
    keywords: {},
    size: 100,
    receivedAt: received,
    sentAt: received,
    subject: `Subject ${id}`,
    preview: `preview ${id}`,
    hasAttachment: false,
    from: [{ name: null, email: "someone@example.com" }],
    messageId: null,
    inReplyTo: null,
    references: null,
    deliveredTo: null,
    identityId: null,
    textBody: [{ partId: "1", type: "text/plain" }],
    htmlBody: [{ partId: "1", type: "text/plain" }],
    attachments: [],
    bodyValues: { "1": { value: body ?? `the body of ${id}` } },
    ...rest,
  } as unknown as Email;
}

const LABELS: Label[] = [
  { id: "L-promo", name: "Promo", color: null, parentId: null, mirrorToImap: false, keyword: null, tab: "promotions" },
  { id: "L-primary", name: "Primary", color: null, parentId: null, mirrorToImap: false, keyword: null, tab: "primary" },
] as unknown as Label[];

// -- the harness ---------------------------------------------------------------

interface Harness {
  server: Server;
  idb: FakeIndexedDB;
  store: MailStore;
  storage: MemoryStorage;
  cache: OfflineCache;
  mirror: OfflineMirror;
  clock: { now: number };
  flags: { saveData: boolean; hiddenForMs: number };
  /** Runs every pending timer (prefetch, snapshot), and lets storage settle. */
  runTimers(): Promise<void>;
  settle(): Promise<void>;
  /** Mail arrives: the server has it and the store learns of it, as a poll would. */
  arrive(e: Email, opts?: { encrypted?: boolean; surface?: boolean; drawer?: boolean }): void;
}

async function settle(): Promise<void> {
  for (let i = 0; i < 40; i++) await Promise.resolve();
  await new Promise((r) => setTimeout(r, 0));
  for (let i = 0; i < 40; i++) await Promise.resolve();
}

async function boot(
  o: {
    server?: Server;
    idb?: FakeIndexedDB;
    storage?: MemoryStorage;
    limits?: Partial<CacheLimits>;
    startSession?: boolean;
  } = {},
): Promise<Harness> {
  const server = o.server ?? new Server();
  const idb = o.idb ?? makeFakeIndexedDB();
  const storage = o.storage ?? new MemoryStorage();
  const clock = { now: NOW };
  const flags = { saveData: false, hiddenForMs: 0 };
  const timers: { fn: () => void; ms: number }[] = [];
  const env: Partial<MirrorEnv> = {
    now: () => clock.now,
    online: () => server.online,
    saveData: () => flags.saveData,
    hiddenForMs: () => flags.hiddenForMs,
    setTimer: (fn, ms) => {
      const t = { fn, ms };
      timers.push(t);
      return t;
    },
    clearTimer: (h) => {
      const i = timers.indexOf(h as never);
      if (i >= 0) timers.splice(i, 1);
    },
  };
  const store = new MailStore(null);
  const cache = new OfflineCache(idb.factory, { ...DEFAULT_LIMITS, ...o.limits }, () => clock.now);
  const mirror = new OfflineMirror({ cache, store, storage, env, startDelayMs: 1, gapMs: 1 });
  const h: Harness = {
    server,
    idb,
    store,
    storage,
    cache,
    mirror,
    clock,
    flags,
    settle,
    async runTimers() {
      for (let round = 0; round < 30 && timers.length > 0; round++) {
        const due = timers.splice(0, timers.length);
        for (const t of due) t.fn();
        await settle();
      }
    },
    arrive(e, opts = {}) {
      server.add(e, opts.encrypted === true);
      store.putEmails([listRow(e)]);
      const key = `all/${opts.drawer ? "drawer" : "surface"}/AREA1`;
      const cur = store.getState().sections[key];
      store.setSection({
        key,
        ids: [...(cur?.ids ?? []), e.id],
        total: (cur?.total ?? 0) + 1,
        loading: false,
        error: null,
        loadedAt: NOW,
      });
    },
  };
  if (o.startSession !== false) {
    store.setSession(SESSION, "A1");
    store.putMailboxes([{ id: "INBOX", role: "inbox", name: "Inbox" } as never]);
    store.putLabels(LABELS);
    store.setConn("online");
    await mirror.sessionStarted({ ...(SESSION as object), username: server.username } as never, server.asClient(), "A1");
    await settle();
  }
  return h;
}

function plaintextIn(idb: FakeIndexedDB): boolean {
  return idb.dump().includes(PLAINTEXT);
}

// ===========================================================================

describe("THE HEADLINE: mail that arrived and was never opened is readable after an offline reload", () => {
  it("is prefetched while online, and shows after reload with the network gone", async () => {
    const h = await boot();
    h.arrive(mk("M1", { body: "Hello from the unopened message" }));
    await h.runTimers(); // prefetch + desk snapshot
    // Never opened: no thread load, no noteOpened. It is nonetheless on disk.
    expect((await h.cache.stats("alice@example.com")).fresh).toBe(1);

    // The network goes away and the page reloads: a NEW store, a NEW engine, the
    // same browser storage and the same IndexedDB.
    h.server.online = false;
    const store2 = new MailStore(null);
    const cache2 = new OfflineCache(h.idb.factory, DEFAULT_LIMITS, () => NOW);
    const mirror2 = new OfflineMirror({ cache: cache2, store: store2, storage: h.storage, env: { now: () => NOW } });
    const engine = new SyncEngine(h.server.asClient(), store2, { offline: mirror2, push: null });
    await engine.start({ kind: "role", role: "inbox" });

    const st = store2.getState();
    expect(st.servedFromCache).toBe(true);
    expect(st.conn).toBe("offline");
    const m1 = st.emails["M1"];
    expect(m1).toBeDefined();
    expect(m1?.bodyValues?.["1"]?.value).toBe("Hello from the unopened message");
    // The desk's first screen is there too, and says when it was last true.
    const section = Object.values(st.sections)[0];
    expect(section?.ids).toContain("M1");
    expect(st.lastSyncAt).not.toBeNull();
    // A thread exists for the pane to open, listing only what is held.
    expect(st.threads["T-M1"]?.emailIds).toEqual(["M1"]);
  });

  it("the REAL client answers accountId and capabilities after an offline restore (no 'not connected' in the UI's effects)", async () => {
    const h = await boot();
    h.arrive(mk("M1"));
    await h.runTimers();
    const { JmapClient } = await import("./jmap/client");
    const real = new JmapClient({ fetch: (async () => { throw new TypeError("network down"); }) as never });
    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({ cache: new OfflineCache(h.idb.factory), store: store2, storage: h.storage });
    // What the UI's effects do the moment the store has an account id.
    let threwWhileHydrating = false;
    store2.subscribe(() => {
      if (!store2.getState().accountId) return;
      try {
        void real.accountId;
      } catch {
        threwWhileHydrating = true;
      }
    });
    await new SyncEngine(real, store2, { offline: mirror2, push: null }).start({ kind: "role", role: "inbox" });
    expect(store2.getState().servedFromCache).toBe(true);
    expect(threwWhileHydrating).toBe(false);
    // The first lane run unmounted the whole app: an effect read this and threw.
    expect(real.accountId).toBe("A1");
    expect(() => real.hasCapability("urn:mailroom:apikeys")).not.toThrow();
  });

  it("negative control: with the cache switched off, the same reload has nothing to show", async () => {
    const h = await boot();
    h.storage.setItem(OFFLINE_ENABLED_KEY, "0");
    await h.mirror.setEnabled(false);
    h.arrive(mk("M1"));
    await h.runTimers();
    h.server.online = false;
    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({
      cache: new OfflineCache(h.idb.factory),
      store: store2,
      storage: h.storage,
    });
    await new SyncEngine(h.server.asClient(), store2, { offline: mirror2, push: null }).start({ kind: "role", role: "inbox" });
    expect(store2.getState().servedFromCache).toBe(false);
    expect(store2.getState().emails["M1"]).toBeUndefined();
  });

  it("comes back: reconnect reconciles first, so mail destroyed while away disappears", async () => {
    const h = await boot();
    h.arrive(mk("M1"));
    h.arrive(mk("M2"));
    await h.runTimers();
    h.server.online = false;
    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({ cache: new OfflineCache(h.idb.factory), store: store2, storage: h.storage, env: { now: () => NOW } });
    const engine = new SyncEngine(h.server.asClient(), store2, { offline: mirror2, push: null });
    await engine.start({ kind: "role", role: "inbox" });
    expect(Object.keys(store2.getState().emails).sort()).toEqual(["M1", "M2"]);

    // Elsewhere: M1 is destroyed and M2 flagged. Then the network returns.
    h.server.destroy("M1");
    h.server.flag("M2", "$flagged");
    h.server.online = true;
    await engine.poll();
    await settle();

    const after = store2.getState();
    expect(after.servedFromCache).toBe(false);
    expect(after.emails["M1"]).toBeUndefined();
    expect(after.emails["M2"]?.keywords["$flagged"]).toBe(true);
    // ...and the cache itself agrees.
    const rows = await h.cache.list("alice@example.com");
    expect(rows.map((r) => r.key).filter((k) => k === "M1")).toEqual([]);
  });
});

describe("cache: opened mail, bounds, eviction", () => {
  it("puts and reads back an opened message with its body", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1", { body: "opened body" })], [{ id: "T-O1", emailIds: ["O1"] }]);
    await h.settle();
    const all = await h.cache.readAll("alice@example.com");
    const o1 = all.find((e) => e.kind === "msg" && e.key === "O1");
    expect((o1?.value as Email).bodyValues?.["1"]?.value).toBe("opened body");
  });

  it("keeps the 200 most recently opened, and drops the oldest", async () => {
    const h = await boot();
    for (let i = 1; i <= 205; i++) {
      h.clock.now = NOW + i * 1000;
      h.mirror.noteOpened([mk(`O${i}`)], []);
    }
    await h.settle();
    const rows = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "msg");
    expect(rows).toHaveLength(200);
    const keys = new Set(rows.map((r) => r.key));
    for (let i = 1; i <= 5; i++) expect(keys.has(`O${i}`)).toBe(false);
    expect(keys.has("O6")).toBe(true);
    expect(keys.has("O205")).toBe(true);
  });

  it("evicts to the byte cap, new mail first, and reports what it holds", async () => {
    const h = await boot({ limits: { maxBytes: 9000 } });
    const big = "x".repeat(1500);
    h.mirror.noteOpened([mk("O1", { body: big }), mk("O2", { body: big })], []);
    await h.settle();
    // New mail is prefetched afterwards and should be the first to go.
    for (let i = 1; i <= 4; i++) h.arrive(mk(`N${i}`, { body: big }));
    await h.runTimers();
    const s = await h.cache.stats("alice@example.com");
    expect(s.bytes).toBeLessThanOrEqual(9000);
    expect(s.opened).toBe(2);
    expect(s.fresh).toBeLessThan(4);
  });

  it("does not store one record bigger than the per-record cap", async () => {
    const h = await boot({ limits: { maxRecordBytes: 1500 } });
    h.mirror.noteOpened([mk("HUGE", { body: "y".repeat(5000) }), mk("SMALL", { body: "z" })], []);
    await h.settle();
    const keys = (await h.cache.list("alice@example.com")).map((r) => r.key);
    expect(keys).toContain("SMALL");
    expect(keys).not.toContain("HUGE");
  });
});

describe("two budgets that cannot evict each other", () => {
  it("a flood of new mail leaves every opened message in place", async () => {
    const h = await boot({ limits: { maxNew: 5 } });
    h.mirror.noteOpened([mk("O1"), mk("O2")], []);
    await h.settle();
    for (let i = 1; i <= 12; i++) h.arrive(mk(`N${i}`));
    for (let r = 0; r < 4; r++) await h.runTimers();
    const s = await h.cache.stats("alice@example.com");
    expect(s.fresh).toBe(5);
    expect(s.opened).toBe(2);
  });

  it("opening many messages leaves new mail in place", async () => {
    const h = await boot({ limits: { maxOpened: 3 } });
    h.arrive(mk("N1"));
    await h.runTimers();
    for (let i = 1; i <= 8; i++) {
      h.clock.now = NOW + i * 1000;
      h.mirror.noteOpened([mk(`O${i}`)], []);
    }
    await h.settle();
    const s = await h.cache.stats("alice@example.com");
    expect(s.opened).toBe(3);
    expect(s.fresh).toBe(1);
  });

  it("opening a new message moves it to the opened budget, once", async () => {
    const h = await boot();
    h.arrive(mk("N1"));
    await h.runTimers();
    h.mirror.noteOpened([mk("N1")], []);
    await h.settle();
    const rows = await h.cache.list("alice@example.com");
    expect(rows.filter((r) => r.key === "N1" && (r.kind === "msg" || r.kind === "new")).map((r) => r.kind)).toEqual(["msg"]);
  });

  it("drops new mail older than 14 days", async () => {
    const h = await boot();
    h.arrive(mk("N1"));
    await h.runTimers();
    expect((await h.cache.stats("alice@example.com")).fresh).toBe(1);
    h.clock.now = NOW + 15 * DAY_MS;
    // Any write enforces the window.
    h.mirror.noteOpened([mk("O1")], []);
    await h.settle();
    expect((await h.cache.stats("alice@example.com")).fresh).toBe(0);
  });
});

describe("new mail is saved most important first", () => {
  const full = (): Promise<Harness> => boot({ limits: { maxNew: 3 } });

  it("with a full budget, an arriving promotion is not cached and nothing important is displaced", async () => {
    const h = await full();
    h.arrive(mk("A1", { isImportant: true }));
    h.arrive(mk("A2", { keywords: { $flagged: true } as never }));
    h.arrive(mk("A3")); // above the line (surface section)
    await h.runTimers();
    expect((await h.cache.stats("alice@example.com")).fresh).toBe(3);
    h.server.gets.length = 0;

    h.clock.now = NOW + 1000;
    h.arrive(mk("P1", { labelIds: { "L-promo": true } as never }), { drawer: true });
    await h.runTimers();

    const keys = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "new").map((r) => r.key).sort();
    expect(keys).toEqual(["A1", "A2", "A3"]);
    // And it was not even fetched: the budget was full of better mail.
    expect(h.server.gets.flatMap((g) => g.ids)).not.toContain("P1");
  });

  it("an arriving VIP displaces the lowest-ranked entry", async () => {
    const h = await boot({ limits: { maxNew: 3 } });
    const vip = new Set(["boss@example.com"]);
    (h.mirror as unknown as { vip: () => Set<string> }).vip = () => vip;
    h.arrive(mk("A1", { isImportant: true }));
    h.arrive(mk("A3"));
    h.arrive(mk("P1", { labelIds: { "L-promo": true } as never }), { drawer: true });
    await h.runTimers();
    const before = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "new").map((r) => r.key).sort();
    expect(before).toEqual(["A1", "A3", "P1"]);

    h.arrive(mk("V1", { from: [{ name: "Boss", email: "boss@example.com" }] as never }));
    await h.runTimers();
    const after = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "new").map((r) => r.key).sort();
    expect(after).toEqual(["A1", "A3", "V1"]);
  });

  it("a VIP contact read through the REAL source ranks 0 and displaces the lowest entry (case-insensitive)", async () => {
    const h = await boot({ startSession: false, limits: { maxNew: 3 } });
    // The server's VIP contacts: no injected set anywhere in this test.
    h.server.vipContacts = [{ addresses: [{ address: "Boss@Example.COM" }] }];
    h.store.setSession(SESSION, "A1");
    h.store.putMailboxes([{ id: "INBOX", role: "inbox", name: "Inbox" } as never]);
    h.store.putLabels(LABELS);
    h.store.setConn("online");
    await h.mirror.sessionStarted({ ...(SESSION as object), username: h.server.username } as never, h.server.asClient(), "A1");
    await h.settle();

    h.arrive(mk("A1", { isImportant: true }));
    h.arrive(mk("A3"));
    h.arrive(mk("P1", { labelIds: { "L-promo": true } as never }), { drawer: true });
    await h.runTimers();
    expect((await h.cache.list("alice@example.com")).filter((r) => r.kind === "new").map((r) => r.key).sort()).toEqual(["A1", "A3", "P1"]);

    h.arrive(mk("V1", { from: [{ name: "Boss", email: "boss@example.com" }] as never }));
    await h.runTimers();
    const rows = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "new");
    expect(rows.map((r) => r.key).sort()).toEqual(["A1", "A3", "V1"]);
    expect(rows.find((r) => r.key === "V1")?.rank).toBe(0);
  });

  it("the VIP list follows a change made on the Contacts page, and a failure leaves no VIPs rather than breaking", async () => {
    const h = await boot();
    h.arrive(mk("V2", { from: [{ name: null, email: "new-vip@example.com" }] as never }));
    await h.runTimers();
    expect((await h.cache.list("alice@example.com")).find((r) => r.key === "V2" && r.kind === "new")?.rank).not.toBe(0);
    h.server.vipContacts = [{ addresses: [{ address: "new-vip@example.com" }] }];
    expect(h.server.contactListener).not.toBeNull();
    h.server.contactListener?.(); // the Contacts page just marked someone VIP
    await h.settle();
    h.arrive(mk("V3", { from: [{ name: null, email: "new-vip@example.com" }] as never }));
    await h.runTimers();
    expect((await h.cache.list("alice@example.com")).find((r) => r.key === "V3" && r.kind === "new")?.rank).toBe(0);

    const h2 = await boot();
    h2.server.contactsFail = true;
    await h2.mirror.refreshVip(true); // must not throw
    h2.arrive(mk("X1"));
    await h2.runTimers();
    expect((await h2.cache.stats("alice@example.com")).fresh).toBe(1);
  });

  it("within a rank, the newest wins", async () => {
    const h = await boot({ limits: { maxNew: 2 } });
    h.arrive(mk("N1", { ageDays: 3 }));
    h.arrive(mk("N2", { ageDays: 2 }));
    await h.runTimers();
    h.arrive(mk("N3", { ageDays: 1 }));
    await h.runTimers();
    const keys = (await h.cache.list("alice@example.com")).filter((r) => r.kind === "new").map((r) => r.key).sort();
    expect(keys).toEqual(["N2", "N3"]);
  });

  it("ranks: VIP/important, tray, above the line, primary, other, promotions", () => {
    const ctx = {
      vip: new Set(["vip@example.com"]),
      surface: new Set(["S"]),
      drawer: new Set(["D"]),
      labels: { "L-promo": LABELS[0] as Label, "L-primary": LABELS[1] as Label },
    };
    expect(newMailRank(mk("V", { from: [{ name: null, email: "VIP@example.com" }] as never }), ctx)).toBe(0);
    expect(newMailRank(mk("I", { isImportant: true }), ctx)).toBe(0);
    expect(newMailRank(mk("F", { keywords: { $flagged: true } as never }), ctx)).toBe(1);
    expect(newMailRank(mk("S"), ctx)).toBe(2);
    expect(newMailRank(mk("PR", { labelIds: { "L-primary": true } as never }), ctx)).toBe(3);
    expect(newMailRank(mk("X"), ctx)).toBe(4);
    expect(newMailRank(mk("PM", { labelIds: { "L-promo": true } as never }), ctx)).toBe(5);
    expect(newMailRank(mk("D"), ctx)).toBe(5);
    // Important beats being in a promotions label.
    expect(newMailRank(mk("IP", { isImportant: true, labelIds: { "L-promo": true } as never }), ctx)).toBe(0);
  });

  it("planEviction at the byte cap drops the lowest rank, then the oldest, before any opened mail", () => {
    const m = (id: string, kind: CacheMeta["kind"], at: number, rank: number, bytes = 100): CacheMeta => ({
      id,
      u: "u",
      kind,
      key: id,
      bytes,
      at,
      ref: null,
      rank,
    });
    const metas = [
      m("vip", "new", NOW, 0),
      m("promoNew", "new", NOW, 5),
      m("promoOld", "new", NOW - 1000, 5),
      m("opened", "msg", NOW - 5000, 4),
    ];
    const doomed = planEviction(metas, "u", { ...DEFAULT_LIMITS, maxBytes: 250 }, NOW).map((d) => d.id);
    expect(doomed).toContain("promoOld");
    expect(doomed).not.toContain("vip");
    expect(doomed).not.toContain("opened");
  });
});

describe("prefetch is polite", () => {
  it("saveData suppresses prefetch entirely, and nothing is requested", async () => {
    const h = await boot();
    h.flags.saveData = true;
    h.arrive(mk("M1"));
    h.server.gets.length = 0;
    await h.runTimers();
    expect(h.server.gets).toHaveLength(0);
    expect((await h.cache.stats("alice@example.com")).fresh).toBe(0);
    // Negative control: the same arrival IS fetched once the signal goes away.
    h.flags.saveData = false;
    h.arrive(mk("M2"));
    await h.runTimers();
    expect((await h.cache.stats("alice@example.com")).fresh).toBeGreaterThan(0);
  });

  it("waits while the tab has been hidden a long time", async () => {
    const h = await boot();
    h.flags.hiddenForMs = 10 * 60 * 1000;
    h.arrive(mk("M1"));
    h.server.gets.length = 0;
    await h.mirror.prefetchOnce();
    await h.settle();
    expect(h.server.gets).toHaveLength(0);
  });

  it("does nothing offline, and asks for at most one small batch at a time", async () => {
    const h = await boot();
    for (let i = 1; i <= 25; i++) h.arrive(mk(`M${i}`));
    h.server.gets.length = 0;
    await h.mirror.prefetchOnce();
    await h.settle();
    const bodyGets = h.server.gets.filter((g) => g.properties?.includes("bodyValues"));
    expect(bodyGets).toHaveLength(1);
    expect(bodyGets[0]?.ids.length).toBeLessThanOrEqual(10);
  });

  it("fetches text and HTML source only: no attachment or image is ever requested", async () => {
    const h = await boot();
    h.arrive(mk("M1"));
    await h.runTimers();
    for (const g of h.server.gets) {
      expect(g.properties).not.toContain("blob");
    }
    // Every request went through emailGet (JMAP), none through a download URL.
    expect(h.idb.dump()).not.toMatch(/https?:\/\//);
  });
});

describe("PGP: decrypted content is never cached (ADR-037)", () => {
  it("prefetch asks only whether it is encrypted, never for its body, and stores a stub", async () => {
    const h = await boot();
    h.arrive(mk("E1"), { encrypted: true });
    await h.runTimers();
    // The body request never named E1 (that is what would make the server decrypt).
    const bodyIds = h.server.gets.filter((g) => g.properties?.includes("bodyValues")).flatMap((g) => g.ids);
    expect(bodyIds).not.toContain("E1");
    const entry = (await h.cache.readAll("alice@example.com")).find((e) => e.key === "E1" && e.kind === "new");
    expect(entry).toBeDefined();
    const stub = entry?.value as Email;
    expect(stub.offlineStub).toBe(true);
    expect(stub.bodyValues).toBeUndefined();
    expect(stub.preview).toBe("");
    expect(plaintextIn(h.idb)).toBe(false);
  });

  it("an OPENED encrypted message is stored as a stub too", async () => {
    const h = await boot();
    const decrypted = mk("E2", {
      encrypted: true,
      decrypted: true,
      preview: PLAINTEXT,
      body: PLAINTEXT,
    } as never);
    h.mirror.noteOpened([decrypted], []);
    await h.settle();
    expect((await h.cache.list("alice@example.com")).map((r) => r.key)).toContain("E2");
    expect(plaintextIn(h.idb)).toBe(false);
  });

  it("a desk row never carries a body, even when the store merged one in", async () => {
    const h = await boot();
    const decrypted = mk("E3", { encrypted: true, decrypted: true, preview: PLAINTEXT, body: PLAINTEXT } as never);
    h.store.putEmails([decrypted]);
    h.store.setSection({ key: "all/surface/AREA1", ids: ["E3"], total: 1, loading: false, error: null, loadedAt: NOW });
    await h.runTimers();
    await h.mirror.writeSnapshot();
    await h.settle();
    expect((await h.cache.list("alice@example.com")).some((r) => r.kind === "desk" && r.key === "E3")).toBe(true);
    expect(plaintextIn(h.idb)).toBe(false);
  });

  it("NEGATIVE CONTROL: the same scan DOES see plaintext when it is stored, so the checks above can fail", async () => {
    const h = await boot();
    // Temporarily bypass the gate, inside this test only: write the decrypted
    // message straight into the cache.
    await h.cache.put("alice@example.com", [
      {
        kind: "msg",
        key: "LEAK",
        at: NOW,
        value: mk("LEAK", { encrypted: true, decrypted: true, body: PLAINTEXT } as never),
      },
    ]);
    expect(plaintextIn(h.idb)).toBe(true);
  });

  it("forCache turns an encrypted message into a bodiless stub, and leaves others alone", () => {
    const plain = mk("P");
    expect(forCache(plain)).toBe(plain);
    const stub = forCache(mk("E", { encrypted: true, decrypted: true, body: PLAINTEXT } as never));
    expect(JSON.stringify(stub)).not.toContain(PLAINTEXT);
    expect(stub.offlineStub).toBe(true);
  });

  it("a restored encrypted stub renders as 'open it online', not as an empty message", async () => {
    const { encryptionNotice } = await import("./encryption");
    expect(encryptionNotice({ encrypted: true, offlineStub: true })).toEqual({ kind: "offlineStub" });
  });
});

describe("users, the switch, sign-out and revocation", () => {
  it("one user's mail is never visible to, or kept for, another", async () => {
    const a = await boot();
    a.mirror.noteOpened([mk("A-ONLY")], []);
    await a.settle();
    // Bob signs in on the same browser profile.
    const server = new Server();
    server.username = "bob@example.com";
    const b = await boot({ server, idb: a.idb, storage: a.storage });
    expect(await b.cache.list("alice@example.com")).toEqual([]);
    expect((await b.cache.readAll("bob@example.com")).some((e) => e.key === "A-ONLY")).toBe(false);
    expect(a.idb.dump()).not.toContain("A-ONLY");
  });

  it("switching it off clears at once and stops all writes", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1")], []);
    h.arrive(mk("N1"));
    await h.runTimers();
    expect(h.idb.rowCount()).toBeGreaterThan(0);

    await h.mirror.setEnabled(false);
    expect(h.idb.rowCount()).toBe(0);
    expect(h.storage.getItem(OFFLINE_ENABLED_KEY)).toBe("0");
    expect(h.storage.getItem(OFFLINE_USER_KEY)).toBeNull();

    h.mirror.noteOpened([mk("O2")], []);
    h.arrive(mk("N2"));
    await h.runTimers();
    await h.mirror.writeSnapshot();
    expect(h.idb.rowCount()).toBe(0);
    const s = await h.mirror.stats();
    expect(s.enabled).toBe(false);
  });

  it("switching it back on starts caching again", async () => {
    const h = await boot();
    await h.mirror.setEnabled(false);
    await h.mirror.setEnabled(true);
    h.mirror.noteOpened([mk("O3")], []);
    await h.settle();
    expect((await h.cache.stats("alice@example.com")).opened).toBe(1);
  });

  it("a session the server rejects (revoked from another device) clears everything first", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1")], []);
    h.arrive(mk("N1"));
    await h.runTimers();
    expect(h.idb.rowCount()).toBeGreaterThan(0);

    // How a client learns: any 401/403 sets this state (sync.handleFatal).
    h.store.setConn("unauthenticated");
    await h.settle();
    expect(h.idb.rowCount()).toBe(0);
    expect(h.storage.getItem(OFFLINE_USER_KEY)).toBeNull();
    // And nothing is written afterwards.
    h.mirror.noteOpened([mk("O9")], []);
    await h.settle();
    expect(h.idb.rowCount()).toBe(0);
  });

  it("an unreachable server does NOT clear the cache", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1")], []);
    await h.settle();
    h.store.setConn("offline");
    await h.settle();
    expect(h.idb.rowCount()).toBeGreaterThan(0);
  });
});

describe("reconciliation with /changes", () => {
  it("a message destroyed elsewhere is removed, and changed keywords are updated", async () => {
    const h = await boot();
    h.server.emails.set("O1", mk("O1"));
    h.server.emails.set("O2", mk("O2"));
    h.mirror.noteOpened([mk("O1"), mk("O2")], []);
    h.arrive(mk("N1"));
    await h.runTimers();

    // The app is closed; things happen; a new session starts.
    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({ cache: new OfflineCache(h.idb.factory), store: store2, storage: h.storage, env: { now: () => NOW } });
    h.server.destroy("O1");
    h.server.destroy("N1");
    h.server.flag("O2", "$seen");
    await mirror2.sessionStarted(SESSION, h.server.asClient(), "A1");
    await settle();

    const all = await new OfflineCache(h.idb.factory).readAll("alice@example.com");
    const keys = all.filter((e) => e.kind === "msg" || e.kind === "new").map((e) => e.key);
    expect(keys).toEqual(["O2"]);
    const o2 = all.find((e) => e.key === "O2")?.value as Email;
    expect(o2.keywords["$seen"]).toBe(true);
    // The body was kept: only the changed properties were re-read.
    expect(o2.bodyValues?.["1"]?.value).toBe("the body of O2");
  });

  it("cannotCalculateChanges empties the mail rather than showing what cannot be checked", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1")], []);
    await h.settle();
    h.server.cannotCalculate = true;
    const mirror2 = new OfflineMirror({
      cache: new OfflineCache(h.idb.factory),
      store: new MailStore(null),
      storage: h.storage,
      env: { now: () => NOW },
    });
    await mirror2.sessionStarted(SESSION, h.server.asClient(), "A1");
    await settle();
    const rows = await new OfflineCache(h.idb.factory).list("alice@example.com");
    expect(rows.filter((r) => r.kind === "msg")).toEqual([]);
  });

  it("while the store drops a message (destroyed during a poll), the cache copy goes too", async () => {
    const h = await boot();
    h.store.putEmails([mk("O1")]);
    h.mirror.noteOpened([mk("O1")], []);
    await h.settle();
    h.store.removeEmails(["O1"]);
    await h.settle();
    expect((await h.cache.list("alice@example.com")).filter((r) => r.kind === "msg")).toEqual([]);
  });
});

describe("fails open", () => {
  it("storage that cannot be opened: everything resolves and the app is unaffected", async () => {
    const h = await boot({ idb: makeFakeIndexedDB({ openFails: true }) });
    h.mirror.noteOpened([mk("O1")], []);
    h.arrive(mk("N1"));
    await h.runTimers();
    await h.mirror.writeSnapshot();
    expect(await h.mirror.restore()).toBe(false);
    const s = await h.mirror.stats();
    expect(s.available).toBe(false);
  });

  it("no IndexedDB at all (a private window): the same", async () => {
    const store = new MailStore(null);
    const mirror = new OfflineMirror({ cache: new OfflineCache(null), store, storage: new MemoryStorage() });
    await mirror.sessionStarted(SESSION, new Server().asClient(), "A1");
    mirror.noteOpened([mk("O1")], []);
    expect((await mirror.stats()).available).toBe(false);
  });

  it("a full disk (QuotaExceededError) never throws", async () => {
    const h = await boot();
    h.idb.failWrites("QuotaExceededError");
    await expect(
      (async () => {
        h.mirror.noteOpened([mk("O1")], []);
        await h.settle();
        await h.cache.put("alice@example.com", [{ kind: "msg", key: "x", value: {}, at: 1 }]);
      })(),
    ).resolves.toBeUndefined();
    expect(h.cache.lastError).toContain("QuotaExceededError");
  });
});

describe("clearing is terminal: nothing can write after it (ADR-059 §5)", () => {
  it("a snapshot and a prefetch in flight when the clear starts cannot repopulate the cache", async () => {
    const h = await boot();
    h.arrive(mk("M1"));
    h.arrive(mk("M2"));
    // Both are mid-flight (not awaited) when the session ends.
    const snapshot = h.mirror.writeSnapshot();
    const prefetch = h.mirror.prefetchOnce();
    const cleared = h.mirror.clearAll();
    await Promise.all([snapshot, prefetch, cleared]);
    await h.settle();
    expect(h.idb.rowCount()).toBe(0);

    // ...and it STAYS empty whatever else happens afterwards.
    h.arrive(mk("M3"));
    h.mirror.noteOpened([mk("O1")], []);
    await h.runTimers();
    await h.mirror.writeSnapshot();
    await h.mirror.prefetchOnce();
    await h.mirror.reconcile();
    await h.settle();
    expect(h.idb.rowCount()).toBe(0);
    expect(h.storage.getItem(OFFLINE_USER_KEY)).toBeNull();
    // The clear committed, so no wipe is left pending.
    expect(h.storage.getItem(OFFLINE_WIPE_KEY)).toBeNull();
  });

  it("a write issued just before the clear does not survive it", async () => {
    const h = await boot();
    const user = "alice@example.com";
    const late = h.cache.put(user, [{ kind: "msg", key: "LATE", value: { id: "LATE" }, at: 1 }]);
    const cleared = h.cache.clearAll();
    await Promise.all([late, cleared]);
    expect(h.idb.rowCount()).toBe(0);
  });

  it("a snapshot needs a change cursor", async () => {
    const h = await boot({ startSession: false });
    h.store.setSession(SESSION, "A1");
    h.store.setConn("online");
    h.store.setSection({ key: "all/surface/X", ids: [], total: 0, loading: false, error: null, loadedAt: NOW });
    await h.mirror.writeSnapshot();
    expect(h.idb.rowCount()).toBe(0);
  });
});

describe("a clear that cannot finish (ADR-059 §5)", () => {
  it("leaves a pending-wipe marker, and the next start wipes BEFORE restoring anything", async () => {
    const h = await boot();
    h.arrive(mk("M1", { body: "must not survive" }));
    await h.runTimers();
    expect(h.idb.rowCount()).toBeGreaterThan(0);

    h.idb.hangClears(true);
    h.idb.blockDeletes(true);
    // The clear hangs: do not await it.
    void h.mirror.clearAll();
    await h.settle();
    expect(h.storage.getItem(OFFLINE_WIPE_KEY)).toBe("1");
    expect(h.storage.getItem(OFFLINE_USER_KEY)).toBeNull();
    // Negative control: the data really is still there, so only the marker protects the user.
    expect(h.idb.dump()).toContain("must not survive");

    // Next start, network down, disk healthy again.
    h.idb.hangClears(false);
    h.idb.blockDeletes(false);
    h.server.online = false;
    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({ cache: new OfflineCache(h.idb.factory), store: store2, storage: h.storage });
    await new SyncEngine(h.server.asClient(), store2, { offline: mirror2, push: null }).start({ kind: "role", role: "inbox" });
    expect(store2.getState().servedFromCache).toBe(false);
    expect(Object.keys(store2.getState().emails)).toEqual([]);
    expect(h.idb.dump()).not.toContain("must not survive");
    expect(h.storage.getItem(OFFLINE_WIPE_KEY)).toBeNull();
  });

  it("an online start with a pending wipe also finishes it before any cache read", async () => {
    const h = await boot();
    h.mirror.noteOpened([mk("O1", { body: "old session mail" })], []);
    await h.settle();
    h.storage.setItem(OFFLINE_WIPE_KEY, "1"); // as if a sign-out had died mid-clear
    const mirror2 = new OfflineMirror({
      cache: new OfflineCache(h.idb.factory),
      store: new MailStore(null),
      storage: h.storage,
    });
    await mirror2.sessionStarted(SESSION, h.server.asClient(), "A1");
    await settle();
    expect(h.idb.dump()).not.toContain("old session mail");
    expect(h.storage.getItem(OFFLINE_WIPE_KEY)).toBeNull();
  });
});

describe("the cache never holds up the first load", () => {
  it("the mailbox's reference data is requested while the cache is still reconciling", async () => {
    const h = await boot();
    // The cache has something to reconcile, so sessionStarted will call Email/changes.
    h.mirror.noteOpened([mk("O1")], []);
    await h.settle();
    h.server.emails.set("O1", mk("O1"));

    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const original = h.server.emailChanges.bind(h.server);
    h.server.emailChanges = async (args) => {
      await gate; // a slow reconcile
      return original(args);
    };
    const requested: string[] = [];
    const originalRequest = h.server.request.bind(h.server);
    h.server.request = async (calls) => {
      requested.push(...calls.map((c) => c.name));
      return originalRequest(calls);
    };

    const store2 = new MailStore(null);
    const mirror2 = new OfflineMirror({ cache: new OfflineCache(h.idb.factory), store: store2, storage: h.storage });
    const started = new SyncEngine(h.server.asClient(), store2, { offline: mirror2, push: null }).start({ kind: "role", role: "inbox" });
    await settle();
    // The reconcile is stuck behind the gate, and the first load has gone out regardless.
    expect(requested).toContain("Mailbox/get");
    release();
    await started;
  });
});
