// SPDX-License-Identifier: AGPL-3.0-only

// Saved searches in the Inbox (ADR-069): the same search as typing it, one at a time,
// after the Inbox, and no more often than their cost allows.

import { describe, expect, it, vi } from "vitest";

import { JmapMethodError, JmapTransportError } from "./jmap/client";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Email, SavedSearch } from "./jmap/types";
import {
  BLOCK_BEHIND_MAX_MS,
  BLOCK_MIN_WAIT_MS,
  BLOCK_RETRY_MS,
  SearchBlockRunner,
  inboxSearches,
  positionsFor,
  searchBlockRows,
} from "./searchBlocks";
import type { BlockRun, WantedBlock } from "./searchBlocks";
import { PUSH_TYPES, emptySyncCursor, pushTypesFor } from "./session";
import { MailActions } from "./actions";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";

const ACCOUNT = "U1";

function saved(id: string, over: Partial<SavedSearch> = {}): SavedSearch {
  return { id, name: id, query: `from:${id}`, inSidebar: true, position: 0, showInInbox: true, inboxPosition: 0, isInboxCollapsed: false, ...over };
}

function email(id: string, threadId = `t-${id}`, day = 1): Email {
  return {
    id,
    threadId,
    mailboxIds: {},
    keywords: {},
    receivedAt: `2026-07-0${day}T00:00:00Z`,
    subject: id,
    preview: "",
    from: null,
  } as unknown as Email;
}

type Answer = { ids?: string[]; total?: number; searchCapped?: number; searchBehind?: boolean; error?: JmapMethodError };

/** A server that answers a search by its text, in the order given. */
function server(answers: Record<string, Answer>, mail: Email[] = []) {
  const requests: Call[][] = [];
  const byId = new Map(mail.map((m) => [m.id, m]));
  let fail: Error | null = null;
  const client = {
    accountId: ACCOUNT,
    pushUrl: () => "/jmap/eventsource/",
    searchSnippetGet: async () => ({ list: [] }),
    async request(calls: Call[]): Promise<CallResult[]> {
      requests.push(calls);
      if (fail) throw fail;
      const out: CallResult[] = [];
      for (const c of calls) {
        const text = (c.args["filter"] as { query?: string } | undefined)?.query ?? "";
        const a = answers[text] ?? { ids: [] };
        if (c.name === "Email/query") {
          const ids = a.ids ?? [];
          out.push({
            id: c.id,
            name: c.name,
            error: a.error ?? null,
            value: a.error ? null : { ids, total: a.total ?? ids.length, queryState: "q1", position: 0, ...(a.searchCapped ? { searchCapped: a.searchCapped } : {}), ...(a.searchBehind ? { searchBehind: true } : {}) },
          } as unknown as CallResult);
        } else if (c.name === "Email/get") {
          const query = out.at(-1);
          const ids = (query?.value as { ids?: string[] } | null)?.ids;
          out.push({
            id: c.id,
            name: c.name,
            error: ids ? null : new JmapMethodError("q0", { type: "invalidResultReference", description: "no result" }),
            value: ids ? { list: ids.map((i) => byId.get(i) ?? email(i)), notFound: [], state: "e1" } : null,
          } as unknown as CallResult);
        } else {
          out.push({ id: c.id, name: c.name, error: null, value: {} } as unknown as CallResult);
        }
      }
      return out;
    },
  };
  return { client, requests, fail: (e: Error | null) => (fail = e) };
}

function engineOn(s: ReturnType<typeof server>) {
  const store = new MailStore(null);
  store.setSession({ capabilities: {} } as never, ACCOUNT);
  const timers: Array<() => void> = [];
  const engine = new SyncEngine(s.client as unknown as JmapClient, store, {
    push: null,
    setTimer: (fn) => timers.push(fn),
    clearTimer: () => {},
  });
  return { store, engine, timers };
}

const settle = async (): Promise<void> => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};

/** The search a batch asks for, without how many it wants. */
function searchOf(calls: Call[]): unknown {
  return calls.map((c) => ({ ...c, args: { ...c.args, limit: undefined } }));
}

describe("a block and the same words typed into the search box", () => {
  const queries = [
    "from:ada@example.com",
    "label:receipts",
    "has:attachment",
    "after:2026-01-01 before:2026-02-01",
    "quarterly report",
    "invoice -draft",
    "about:money I lent",
    "is:unread OR is:starred",
  ];
  it.each(queries)("asks the server the same question and reads the same answer: %s", async (query) => {
    const mail = [email("a", "t1", 1), email("b", "t2", 3), email("c", "t3", 2)];
    const s = server({ [query]: { ids: ["a", "b", "c"], total: 40, searchCapped: 500 } }, mail);

    const typed = engineOn(s);
    await typed.engine.loadView({ kind: "search", query });
    const block = engineOn(s);
    block.engine.showSearchBlocks([{ id: "s1", query }]);
    await settle();

    expect(s.requests).toHaveLength(2);
    expect(searchOf(s.requests[1] ?? [])).toEqual(searchOf(s.requests[0] ?? []));
    const list = typed.store.getState().list;
    const got = block.store.getState().searchBlocks["s1"];
    expect(got?.ids).toEqual(list.ids);
    expect(got?.ids).toHaveLength(3);
    expect(got?.total).toBe(40);
    expect(got?.searchCapped).toBe(500);
  });

  it("shows why a search could not be read, never an empty block", async () => {
    const s = server({ "from:(": { error: new JmapMethodError("q0", { type: "invalidArguments", description: "a bracket is not closed" }) } });
    const { store, engine } = engineOn(s);
    engine.showSearchBlocks([{ id: "s1", query: "from:(" }]);
    await settle();
    expect(store.getState().searchBlocks["s1"]?.error).toContain("a bracket is not closed");
  });

  it("says so when the server cannot search", async () => {
    const s = server({ hello: { error: new JmapMethodError("q0", { type: "unsupportedFilter", description: "no index" }) } });
    const { store, engine } = engineOn(s);
    engine.showSearchBlocks([{ id: "s1", query: "hello" }]);
    await settle();
    expect(store.getState().searchBlocks["s1"]).toMatchObject({ searchUnavailable: true, error: null });
  });

  it("keeps what it shows when the server cannot be reached", async () => {
    const s = server({ hello: { ids: ["a"] } });
    const { store, engine } = engineOn(s);
    engine.showSearchBlocks([{ id: "s1", query: "hello" }]);
    await settle();
    s.fail(new JmapTransportError("offline"));
    engine.showSearchBlocks([]);
    engine.showSearchBlocks([{ id: "s1", query: "hello" }]);
    await settle();
    expect(store.getState().searchBlocks["s1"]?.ids).toEqual(["a"]);
  });
});

describe("what a block shows", () => {
  it("shows the newest message of three conversations", () => {
    const store = new MailStore(null);
    const mail = [email("a", "t1", 9), email("b", "t1", 8), email("c", "t2", 7), email("d", "t3", 6), email("e", "t4", 5)];
    store.putEmails(mail);
    store.putSearchBlock("s1", { query: "x", ids: mail.map((m) => m.id), total: 5, searchCapped: null, error: null, searchUnavailable: false, noGroup: null, epoch: 0 });
    expect(searchBlockRows(store.getState(), "s1").map((e) => e.id)).toEqual(["a", "c", "d"]);
    // Trashed: gone at once, and the next conversation takes its place.
    store.applyMove(["c"], "trash");
    expect(searchBlockRows(store.getState(), "s1").map((e) => e.id)).toEqual(["a", "d", "e"]);
  });
});

describe("the order of the blocks", () => {
  it("is by position, and only what the Inbox shows", () => {
    const all = [saved("b", { inboxPosition: 1 }), saved("a", { inboxPosition: 2 }), saved("c", { showInInbox: false }), saved("d", { inboxPosition: 0.5 })];
    expect(inboxSearches(Object.fromEntries(all.map((s) => [s.id, s]))).map((s) => s.id)).toEqual(["d", "b", "a"]);
  });

  const apply = (list: SavedSearch[], id: string, to: number): string[] => {
    const moved = positionsFor(list, id, to);
    const next = list.map((s) => ({ ...s, inboxPosition: moved[s.id] ?? s.inboxPosition ?? 0 }));
    return inboxSearches(Object.fromEntries(next.map((s) => [s.id, s]))).map((s) => s.id);
  };

  it("moves any block to any place, writing one row when there is room", () => {
    const list = ["a", "b", "c", "d"].map((id, i) => saved(id, { inboxPosition: i }));
    for (const [from, s] of list.entries()) {
      for (let to = 0; to < list.length; to++) {
        const want = list.map((x) => x.id).filter((x) => x !== s.id);
        want.splice(to, 0, s.id);
        expect(apply(list, s.id, to)).toEqual(want);
        expect(Object.keys(positionsFor(list, s.id, to))).toHaveLength(from === to ? 0 : 1);
      }
    }
  });

  it("numbers them again when two have the same position", () => {
    const list = ["a", "b", "c"].map((id) => saved(id, { inboxPosition: 4 }));
    expect(apply(list, "c", 1)).toEqual(["a", "c", "b"]);
    expect(Object.keys(positionsFor(list, "c", 1))).toHaveLength(3);
  });

  it("still works after a gap was halved until nothing was left of it", () => {
    let list = ["a", "b", "c"].map((id, i) => saved(id, { inboxPosition: i }));
    for (let i = 0; i < 200; i++) {
      const last = list[2];
      if (!last) throw new Error("three blocks");
      const moved = positionsFor(list, last.id, 1);
      list = inboxSearches(Object.fromEntries(list.map((s) => [s.id, { ...s, inboxPosition: moved[s.id] ?? s.inboxPosition ?? 0 }])));
      expect(list[1]?.id).toBe(last.id);
    }
  });
});

describe("when a block runs again", () => {
  function runner(took: number[] = []) {
    let now = 1_000;
    let inbox: Promise<unknown> | null = null;
    const ran: string[] = [];
    let timer: { fn: () => void; ms: number } | null = null;
    let gate: Promise<void> | null = null;
    let how: BlockRun = "done";
    const r = new SearchBlockRunner({
      run: async (b) => {
        ran.push(b.id);
        if (gate) await gate;
        now += took.shift() ?? 0;
        return how;
      },
      inbox: () => inbox,
      setTimer: (fn, ms) => (timer = { fn, ms }),
      clearTimer: () => (timer = null),
      now: () => now,
    });
    return {
      r,
      ran,
      timer: () => timer?.ms ?? null,
      fire: () => {
        const t = timer;
        timer = null;
        now += t?.ms ?? 0;
        t?.fn();
      },
      hold: (g: Promise<void> | null) => (gate = g),
      inbox: (p: Promise<unknown> | null) => (inbox = p),
      answers: (v: BlockRun) => (how = v),
    };
  }
  const block = (id: string, query = id): WantedBlock => ({ id, query });

  it("runs them one at a time, in order", async () => {
    const h = runner();
    let open: () => void = () => {};
    h.hold(new Promise<void>((res) => (open = res)));
    h.r.show([block("a"), block("b")]);
    await settle();
    // Asked again meanwhile, as every refresh of the Inbox does.
    h.r.mailChanged();
    h.r.next();
    await settle();
    expect(h.ran).toEqual(["a"]);
    open();
    await settle();
    expect(h.ran).toEqual(["a", "b"]);
  });

  it("does nothing while no mail has changed", async () => {
    const h = runner();
    h.r.show([block("a")]);
    await settle();
    h.r.next();
    await settle();
    expect(h.ran).toEqual(["a"]);
    expect(h.timer()).toBeNull();
  });

  it("waits five seconds after a quick run, and ten times as long as a slow one took", async () => {
    const h = runner([10, 2_000]);
    h.r.show([block("a")]);
    await settle();
    h.r.mailChanged();
    h.r.next();
    expect(h.timer()).toBe(BLOCK_MIN_WAIT_MS);
    h.fire();
    await settle();
    expect(h.ran).toEqual(["a", "a"]);
    h.r.mailChanged();
    h.r.next();
    expect(h.timer()).toBe(20_000);
  });

  it("runs a changed search at once", async () => {
    const h = runner();
    h.r.show([block("a", "old")]);
    await settle();
    h.r.show([block("a", "new")]);
    await settle();
    expect(h.ran).toEqual(["a", "a"]);
  });

  it("lets the Inbox finish first", async () => {
    const h = runner();
    let done: () => void = () => {};
    h.inbox(new Promise<void>((res) => (done = res)));
    h.r.show([block("a")]);
    await settle();
    expect(h.ran).toEqual([]);
    h.inbox(null);
    done();
    await settle();
    expect(h.ran).toEqual(["a"]);
  });

  it("runs again for mail that changed while it ran", async () => {
    const h = runner();
    let open: () => void = () => {};
    h.hold(new Promise<void>((res) => (open = res)));
    h.r.show([block("a")]);
    await settle();
    h.r.mailChanged();
    open();
    await settle();
    expect(h.timer()).toBe(BLOCK_MIN_WAIT_MS);
  });

  it("stops when the Inbox is left", async () => {
    const h = runner();
    h.r.show([block("a")]);
    await settle();
    h.r.mailChanged();
    h.r.next();
    h.r.show([]);
    expect(h.timer()).toBeNull();
    expect(h.ran).toEqual(["a"]);
  });

  it("asks an index that stays behind less and less often, also when mail keeps coming", async () => {
    const h = runner();
    h.answers("behind");
    h.r.show([block("a")]);
    await settle();
    const waits: Array<number | null> = [];
    for (let i = 0; i < 9; i++) {
      waits.push(h.timer());
      h.r.mailChanged();
      h.r.next();
      h.fire();
      await settle();
    }
    expect(waits.map((w) => (w ?? 0) / 1_000)).toEqual([5, 10, 20, 40, 80, 160, 300, 300, 300]);
    expect(waits.at(-1)).toBe(BLOCK_BEHIND_MAX_MS);

    // It has caught up: nothing more to do, and the next change starts from five seconds.
    h.answers("done");
    h.fire();
    await settle();
    expect(h.timer()).toBeNull();
    h.answers("behind");
    h.r.mailChanged();
    h.r.next();
    h.fire();
    await settle();
    expect(h.timer()).toBe(BLOCK_MIN_WAIT_MS);
  });

  it("keeps to ten times the cost of a slow search when the index is behind", async () => {
    const h = runner([3_000, 3_000]);
    h.answers("behind");
    h.r.show([block("a")]);
    await settle();
    expect(h.timer()).toBe(30_000);
    h.fire();
    await settle();
    expect(h.timer()).toBe(30_000);
  });

  it("tries again later when the server was not reached", async () => {
    const h = runner();
    h.answers("unreached");
    h.r.show([block("a")]);
    await settle();
    expect(h.timer()).toBe(BLOCK_RETRY_MS);
  });
});

describe("when the search index is behind the mail", () => {
  it("runs the block again without more mail, and shows what it then finds", async () => {
    const answers: Record<string, Answer> = { zebrafinch: { searchBehind: true } };
    const s = server(answers);
    const { store, engine, timers } = engineOn(s);
    engine.showSearchBlocks([{ id: "s1", query: "zebrafinch" }]);
    await settle();
    expect(store.getState().searchBlocks["s1"]?.ids).toEqual([]);

    answers["zebrafinch"] = { ids: ["new"] };
    const now = Date.now();
    vi.spyOn(Date, "now").mockReturnValue(now + BLOCK_MIN_WAIT_MS + 1_000);
    try {
      expect(timers).toHaveLength(1);
      timers[0]?.();
      await settle();
    } finally {
      vi.restoreAllMocks();
    }
    expect(store.getState().searchBlocks["s1"]?.ids).toEqual(["new"]);
    expect(timers).toHaveLength(1);
  });
});

describe("arranging blocks", () => {
  function setup(refuse = false) {
    const store = new MailStore(null);
    store.setSession({ capabilities: {} } as never, ACCOUNT);
    let onServer = [saved("a"), saved("b", { inboxPosition: 1 })];
    const sent: unknown[] = [];
    const errors: string[] = [];
    store.putSavedSearches(onServer);
    const client = {
      savedSearchSet: async (args: { update: Record<string, Partial<SavedSearch>> }) => {
        sent.push(args.update);
        if (refuse) return { notUpdated: { a: { type: "overQuota", description: "the Inbox shows at most 5 saved searches" } } };
        onServer = onServer.map((s) => ({ ...s, ...args.update[s.id] }));
        return {};
      },
      savedSearchGet: async () => ({ list: onServer }),
    };
    const actions = new MailActions(client as never, store, {} as never, {} as never, { onError: (m: string) => errors.push(m) } as never);
    return { store, actions, sent, errors };
  }

  it("sends the whole search with the change, and shows it at once", async () => {
    const h = setup();
    const done = h.actions.arrangeInboxSearches({ a: { isInboxCollapsed: true } });
    expect(h.store.getState().savedSearches["a"]?.isInboxCollapsed).toBe(true);
    expect(await done).toBe(true);
    expect(h.sent).toEqual([{ a: { name: "a", query: "from:a", inSidebar: true, position: 0, isInboxCollapsed: true } }]);
  });

  it("puts it back when the server refuses", async () => {
    const h = setup(true);
    expect(await h.actions.arrangeInboxSearches({ a: { showInInbox: false } })).toBe(false);
    expect(h.store.getState().savedSearches["a"]?.showInInbox).toBe(true);
    expect(h.errors[0]).toContain("at most 5");
  });
});

describe("another device arranges them", () => {
  it("asks for the changes, and names the type only to a server that pushes it", async () => {
    const s = server({});
    const { store, engine } = engineOn(s);
    store.setCursor({ ...emptySyncCursor(ACCOUNT), SavedSearch: "s:1" });
    const request = s.client.request.bind(s.client);
    s.client.request = async (calls) => {
      const out = await request(calls);
      return out.map((r) => {
        if (r.name === "SavedSearch/changes") return { ...r, value: { created: [], updated: ["a"], destroyed: [], newState: "s:2" } } as unknown as CallResult;
        if (r.name === "SavedSearch/get") return { ...r, value: { list: [saved("a", { name: "Moved" })], state: "s:2" } } as unknown as CallResult;
        return r;
      });
    };
    await engine.poll();
    expect(store.getState().savedSearches["a"]?.name).toBe("Moved");
    expect(store.getState().cursor.SavedSearch).toBe("s:2");

    const older = { capabilities: { "urn:mailroom:savedsearches": { revision: 1 } } } as never;
    const current = { capabilities: { "urn:mailroom:savedsearches": { revision: 2, maxInInbox: 5 } } } as never;
    expect(pushTypesFor(older)).not.toContain("SavedSearch");
    expect(pushTypesFor(older)).toHaveLength(PUSH_TYPES.length - 1);
    expect(pushTypesFor(current)).toEqual(PUSH_TYPES);
  });
});
