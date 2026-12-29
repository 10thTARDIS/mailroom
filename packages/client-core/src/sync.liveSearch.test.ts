// SPDX-License-Identifier: AGPL-3.0-only

// LIVE SEARCH AT THE REQUEST LAYER (#724): one list load per pause in typing,
// so the loads overlap, and what is on screen must always be the NEWEST
// search's answer — never an older one that happened to arrive later — without
// the list blanking between them.

import { describe, expect, it } from "vitest";

import { JmapMethodError } from "./jmap/client";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Email } from "./jmap/types";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";
import type { View } from "./views";
import { viewKey } from "./views";

const ACCOUNT = "U1";

function email(id: string, receivedAt: string): Email {
  return {
    id,
    blobId: "b-" + id,
    threadId: "t-" + id,
    mailboxIds: {},
    keywords: {},
    size: 1,
    receivedAt,
    subject: id,
    preview: "",
    hasAttachment: false,
  } as Email;
}

interface Pending {
  calls: Call[];
  signal: AbortSignal | undefined;
  answer: (ids: string[], extra?: Record<string, unknown>) => void;
  fail: (err: Error) => void;
  resolve: (results: CallResult[]) => void;
}

/** A client whose every request waits until the test answers it, in any order. */
function harness() {
  const store = new MailStore(null);
  store.setSession(
    { capabilities: { "urn:ietf:params:jmap:core": { maxCallsInRequest: 64 } } } as never,
    ACCOUNT,
  );
  store.setConn("online");
  const pending: Pending[] = [];
  const emails: Record<string, Email> = {};
  const client = {
    accountId: ACCOUNT,
    request: (calls: Call[], _using?: unknown, signal?: AbortSignal): Promise<CallResult[]> =>
      new Promise((resolve, reject) => {
        pending.push({
          fail: reject,
          resolve,
          calls,
          signal,
          answer: (ids, extra = {}) =>
            resolve(
              calls.map((c) =>
                c.name === "Email/query"
                  ? ({ id: c.id, name: c.name, value: { ids, total: ids.length, queryState: "s1", ...extra } } as unknown as CallResult)
                  : ({ id: c.id, name: c.name, value: { list: ids.map((i) => emails[i]).filter(Boolean) } } as unknown as CallResult),
              ),
            ),
        });
      }),
    searchSnippetGet: async () => ({ list: [] }),
  };
  const timers = new Map<number, { fn: () => void; ms: number }>();
  let made = 0;
  const engine = new SyncEngine(client as unknown as JmapClient, store, {
    push: null,
    setTimer: (fn, ms) => {
      timers.set(++made, { fn, ms });
      return made;
    },
    clearTimer: (n) => timers.delete(n as number),
  });
  /** The waits that are running. */
  const waits = (): number[] => [...timers.values()].map((t) => t.ms);
  const fire = (): void => {
    const [n, t] = [...timers][0] ?? [];
    if (n !== undefined) timers.delete(n);
    t?.fn();
  };
  return { store, engine, pending, emails, waits, fire };
}

const flush = (): Promise<void> => new Promise((r) => setTimeout(r, 0));

const INV: View = { kind: "search", query: "inv", prefix: true };
const INVOICE: View = { kind: "search", query: "invoice" };

describe("loadView under live search", () => {
  it("a stale response never overwrites a newer one, whatever order they arrive in", async () => {
    const h = harness();
    h.emails["A1"] = email("A1", "2026-10-01T00:00:00Z");
    h.emails["B1"] = email("B1", "2026-10-02T00:00:00Z");

    const first = h.engine.loadView(INV);
    const second = h.engine.loadView(INVOICE);
    expect(h.pending.length).toBe(2);
    // The older request was canceled when the newer one started.
    expect(h.pending[0]?.signal?.aborted).toBe(true);
    expect(h.pending[1]?.signal?.aborted).toBe(false);

    // OUT OF ORDER: the newer answer lands first, then the older one.
    h.pending[1]?.answer(["B1"]);
    await second;
    h.pending[0]?.answer(["A1"]);
    await first;
    await flush();

    const list = h.store.getState().list;
    expect(list.key).toBe(viewKey(INVOICE));
    expect(list.ids).toEqual(["B1"]);
    expect(list.loading).toBe(false);
  });

  it("in order too: the older answer, arriving first, is dropped once a newer load has started", async () => {
    const h = harness();
    h.emails["A1"] = email("A1", "2026-10-01T00:00:00Z");
    h.emails["B1"] = email("B1", "2026-10-02T00:00:00Z");
    const first = h.engine.loadView(INV);
    const second = h.engine.loadView(INVOICE);
    h.pending[0]?.answer(["A1"]);
    await first;
    expect(h.store.getState().list.ids).not.toContain("A1");
    h.pending[1]?.answer(["B1"]);
    await second;
    expect(h.store.getState().list.ids).toEqual(["B1"]);
  });

  it("keeps the previous search's rows on screen while the next one loads (no flicker to empty)", async () => {
    const h = harness();
    h.emails["A1"] = email("A1", "2026-10-01T00:00:00Z");
    h.emails["B1"] = email("B1", "2026-10-02T00:00:00Z");
    const first = h.engine.loadView(INV);
    h.pending[0]?.answer(["A1"]);
    await first;

    const second = h.engine.loadView(INVOICE);
    // Between the keystroke's request and its answer: the new key, the OLD rows.
    const mid = h.store.getState().list;
    expect(mid.key).toBe(viewKey(INVOICE));
    expect(mid.ids).toEqual(["A1"]);
    expect(mid.loading).toBe(true);
    h.pending[1]?.answer(["B1"]);
    await second;
    expect(h.store.getState().list.ids).toEqual(["B1"]);

    // Leaving search for somewhere else is a different list: it starts empty.
    void h.engine.loadView({ kind: "role", role: "inbox" });
    expect(h.store.getState().list.ids).toEqual([]);
  });

  it("asks for the prefix and the relevance order, and keeps the server's order", async () => {
    const h = harness();
    h.emails["OLD"] = email("OLD", "2020-01-01T00:00:00Z");
    h.emails["NEW"] = email("NEW", "2026-10-02T00:00:00Z");
    const view: View = { kind: "search", query: "invo", prefix: true, sort: "relevance" };
    const load = h.engine.loadView(view);
    const q = h.pending[0]?.calls.find((c) => c.name === "Email/query");
    expect(q?.args["filter"]).toEqual({ query: "invo", queryPrefix: true });
    expect(q?.args["sort"]).toEqual([{ property: "relevance" }]);
    // Best match first, though it is the OLDER message: not re-sorted by date.
    h.pending[0]?.answer(["OLD", "NEW"]);
    await load;
    expect(h.store.getState().list.ids).toEqual(["OLD", "NEW"]);
  });

  it("records the index's bound when the search was capped, and clears it when it was not", async () => {
    const h = harness();
    h.emails["A1"] = email("A1", "2026-10-01T00:00:00Z");
    const capped = h.engine.loadView(INVOICE);
    h.pending[0]?.answer(["A1"], { searchCapped: 500, total: 500 });
    await capped;
    expect(h.store.getState().list.searchCapped).toBe(500);
    expect(h.store.getState().list.total).toBe(500);

    const plain = h.engine.loadView(INV);
    h.pending[1]?.answer(["A1"]);
    await plain;
    expect(h.store.getState().list.searchCapped).toBeNull();
  });
});

describe("a search by meaning (ADR-067)", () => {
  const ABOUT: View = { kind: "search", query: 'about:"money I lent"' };

  it("keeps the server's order, and which messages were found by meaning", async () => {
    const h = harness();
    h.emails["old"] = email("old", "2020-01-01T00:00:00Z");
    h.emails["new"] = email("new", "2026-01-01T00:00:00Z");
    const load = h.engine.loadView(ABOUT);
    expect(h.pending[0]!.calls[0]!.args).toMatchObject({ sort: [{ property: "relevance" }], filter: { query: ABOUT.query } });
    h.pending[0]!.answer(["old", "new"], { foundByMeaning: ["old"] });
    await load;
    expect(h.store.getState().list.ids).toEqual(["old", "new"]);
    expect(h.store.getState().list.foundByMeaning).toEqual(["old"]);

    // The next search has none.
    const next = h.engine.loadView(INVOICE);
    h.pending[1]!.answer(["new"]);
    await next;
    expect(h.store.getState().list.foundByMeaning).toEqual([]);
  });

  it("shows the server's reason when it is off, not that there is no search", async () => {
    const h = harness();
    const refuse = { type: "unsupportedFilter", message: "about: needs search by meaning, which is off on this server" };
    (h.engine as unknown as { client: { request: unknown } }).client.request = async (calls: Call[]) =>
      calls.map((c) => ({ id: c.id, name: c.name, error: refuse }));
    await h.engine.loadView(ABOUT);
    expect(h.store.getState().list).toMatchObject({ searchUnavailable: false, error: refuse.message });
    await h.engine.loadView(INVOICE);
    expect(h.store.getState().list.searchUnavailable).toBe(true);
  });
});

// The search index is a few seconds behind the mail, and nothing announces when it has
// caught up (#548).
describe("an open search whose index was behind", () => {
  async function opened() {
    const h = harness();
    h.emails["new"] = email("new", "2026-10-01T00:00:00Z");
    const load = h.engine.loadView(INVOICE);
    h.pending[0]!.answer([], { searchBehind: true });
    await load;
    return h;
  }

  it("asks again by itself, quietly, and shows the message", async () => {
    const h = await opened();
    expect(h.waits()).toEqual([5_000]);
    h.fire();
    expect(h.store.getState().list.loading).toBe(false);
    h.pending[1]!.answer(["new"]);
    await flush();
    expect(h.store.getState().list.ids).toEqual(["new"]);
    expect(h.waits()).toEqual([]);
  });

  it("waits longer each time, also when mail keeps coming, and starts over once it was answered in full", async () => {
    const h = await opened();
    for (const want of [10_000, 20_000]) {
      const again = h.engine.refreshView(); // more mail came
      h.pending.at(-1)!.answer([], { searchBehind: true });
      await again;
      expect(h.waits()).toEqual([want]);
    }
    h.fire();
    h.pending.at(-1)!.answer(["new"]);
    await flush();
    const later = h.engine.refreshView();
    h.pending.at(-1)!.answer(["new"], { searchBehind: true });
    await later;
    expect(h.waits()).toEqual([5_000]);
  });

  it("keeps trying when the server could not be reached in between", async () => {
    const h = await opened();
    h.fire();
    h.pending.at(-1)!.fail(new Error("offline"));
    await flush();
    expect(h.waits()).toEqual([10_000]);
  });

  it("stops when another search is typed, when the page is left, and when the engine stops", async () => {
    const typed = await opened();
    const load = typed.engine.loadView(INV);
    expect(typed.waits()).toEqual([]);
    typed.pending[1]!.answer([]);
    await load;
    expect(typed.waits()).toEqual([]);

    const left = await opened();
    void left.engine.loadDesk("review", null);
    const asked = left.pending.length;
    left.fire();
    expect(left.pending).toHaveLength(asked);

    const stopped = await opened();
    stopped.engine.stop();
    expect(stopped.waits()).toEqual([]);
  });
});

describe("a search for a contact group that is gone (#523)", () => {
  it("is kept apart from other errors, until a search that works", async () => {
    const h = harness();
    const run = h.engine.loadView({ kind: "search", query: "from:group:Family" });
    const calls = h.pending[0]?.calls ?? [];
    const gone = new JmapMethodError("q0", { type: "invalidArguments", description: "there is no contact group", unknownGroup: "Family" });
    h.pending[0]?.resolve(calls.map((c) => ({ id: c.id, name: c.name, value: null, error: c.name === "Email/query" ? gone : new JmapMethodError(c.id, { type: "invalidResultReference" }) })));
    await run;
    expect(h.store.getState().list).toMatchObject({ noGroup: "Family", error: gone.message, loading: false });

    const next = h.engine.loadView(INVOICE);
    h.pending[1]?.answer([]);
    await next;
    expect(h.store.getState().list).toMatchObject({ noGroup: null, error: null });
  });
});
