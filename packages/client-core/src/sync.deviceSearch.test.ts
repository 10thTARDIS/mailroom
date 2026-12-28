// SPDX-License-Identifier: AGPL-3.0-only

// A search that the server doesn't answer is answered from the mail on this device, and
// says so; the server's answer takes its place as soon as there is one.

import { describe, expect, it } from "vitest";

import { JmapTransportError } from "./jmap/client";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Email, Thread } from "./jmap/types";
import type { OfflineMirror } from "./offlineMirror";
import { MailStore } from "./store";
import type { View } from "./views";
import { DEVICE_AFTER_MS, SyncEngine } from "./sync";

const mail = (id: string, subject: string, patch: Partial<Email> = {}): Email =>
  ({
    id,
    threadId: `t-${id}`,
    mailboxIds: { inbox: true },
    keywords: {},
    receivedAt: `2026-06-0${id}T10:00:00Z`,
    subject,
    preview: "",
    from: [{ name: null, email: "ana@example.com" }],
    ...patch,
  }) as Email;
const NETWORK = new JmapTransportError("network down");
const settle = () => new Promise((r) => setTimeout(r, 0));

function harness(kept: Email[], threads: Thread[] = []) {
  const store = new MailStore(null);
  store.setSession({ capabilities: {} } as never, "U1");
  store.setConn("online");
  store.putMailboxes([
    { id: "inbox", role: "inbox" },
    { id: "bin", role: "trash" },
  ] as never);
  const asked: { calls: Call[]; ok: (v: CallResult[]) => void; no: (e: Error) => void }[] = [];
  /** While it is closed, reading the kept mail takes long. */
  const gate = { open: Promise.resolve() };
  const timers = new Map<number, { fn: () => void; ms: number }>();
  let n = 0;
  const engine = new SyncEngine(
    {
      accountId: "U1",
      request: (calls: Call[]) => new Promise((ok, no) => asked.push({ calls, ok, no })),
      searchSnippetGet: async () => ({ list: [] }),
    } as unknown as JmapClient,
    store,
    {
      push: null,
      offline: { heldMail: () => gate.open.then(() => ({ emails: kept, threads })) } as unknown as OfflineMirror,
      setTimer: (fn, ms) => (timers.set(++n, { fn, ms }), n),
      clearTimer: (t) => timers.delete(t as number),
    },
  );
  const answer = (i: number, list: Email[]) =>
    asked[i]!.ok(
      asked[i]!.calls.map(
        (c) =>
          ({
            id: c.id,
            name: c.name,
            value: c.name === "Email/query" ? { ids: list.map((e) => e.id), total: list.length, queryState: "s" } : { list },
          }) as unknown as CallResult,
      ),
    );
  const search = (query: string) => engine.loadView({ kind: "search", query });
  return { gate, store, engine, asked, timers, answer, search, list: () => store.getState().list };
}
const KEPT = [mail("1", "Old invoice"), mail("2", "Lunch"), mail("3", "New invoice")];

describe("a search without an answer from the server", () => {
  it("finds what this device has, and says where it comes from", async () => {
    const h = harness(KEPT, [{ id: "t-1", emailIds: ["1"] } as Thread]);
    const done = h.search("invoice");
    h.asked[0]!.no(NETWORK);
    await done;
    expect(h.list()).toMatchObject({ ids: ["3", "1"], total: 2, fromDevice: true, loading: false, error: null });
    // Only what was found is put in the store.
    expect(Object.keys(h.store.getState().emails).sort()).toEqual(["1", "3"]);
    expect(h.store.getState().threads["t-1"]).toBeDefined();
    expect(h.timers.size).toBe(0);
  });

  it("goes by what was just done here, and by what the store knows better", async () => {
    const h = harness([...KEPT, mail("4", "invoice in the store too", { bodyValues: { "1": { value: "harbor" } } as never,
      textBody: [{ partId: "1", type: "text/plain" }] as never })]);
    h.store.putEmails([mail("1", "Old invoice"), mail("4", "invoice in the store too", { keywords: { $seen: true } })]);
    h.store.applyMove(["1"], "trash");
    h.store.applyKeyword(["3"], "$seen", true);
    const find = async (q: string) => {
      const done = h.search(q);
      h.asked.at(-1)!.no(NETWORK);
      await done;
      return h.list().ids;
    };
    expect(await find("invoice")).toEqual(["4", "3"]);
    expect(await find("invoice in:trash")).toEqual(["1"]);
    expect(await find("invoice is:read")).toEqual(["4", "3"]);
    expect(await find("harbor is:read")).toEqual(["4"]);
  });

  it("names what only the server can answer", async () => {
    const h = harness(KEPT);
    const done = h.search("about:money invoice");
    h.asked[0]!.no(NETWORK);
    await done;
    expect(h.list()).toMatchObject({ ids: [], fromDevice: true, onlyServer: ["about:"], error: null });
  });

  it("is an error when this device has no mail, or the server said no", async () => {
    const empty = harness([]);
    let done = empty.search("invoice");
    empty.asked[0]!.no(NETWORK);
    await done;
    expect(empty.list()).toMatchObject({ fromDevice: false, error: NETWORK.message });

    const refused = harness(KEPT);
    done = refused.search("invoice");
    refused.asked[0]!.no(new Error("no such thing"));
    await done;
    expect(refused.list()).toMatchObject({ fromDevice: false, error: "no such thing", ids: [] });
  });

  it("shows what is here while the server takes long, then the server's answer", async () => {
    const h = harness(KEPT);
    const done = h.search("invoice");
    expect([...h.timers.values()].map((t) => t.ms)).toEqual([DEVICE_AFTER_MS]);
    h.timers.get(1)!.fn();
    await settle();
    expect(h.list()).toMatchObject({ ids: ["3", "1"], fromDevice: true, loading: true });
    h.answer(0, [mail("9", "invoice from long ago"), mail("3", "New invoice")]);
    await done;
    expect(h.list()).toMatchObject({ ids: ["9", "3"], fromDevice: false, loading: false });
  });

  it("never puts what is here over an answer that came first", async () => {
    const h = harness(KEPT);
    let open = () => {};
    h.gate.open = new Promise((r) => (open = r));
    const done = h.search("invoice");
    h.timers.get(1)!.fn();
    h.answer(0, [mail("9", "invoice from long ago")]);
    await done;
    open();
    await settle();
    expect(h.list()).toMatchObject({ ids: ["9"], fromDevice: false });
  });

  it("leaves a search alone that another one took the place of", async () => {
    const h = harness(KEPT);
    let open = () => {};
    h.gate.open = new Promise((r) => (open = r));
    void h.search("invoice");
    h.asked[0]!.no(NETWORK);
    await settle();
    h.gate.open = Promise.resolve();
    const done = h.search("lunch");
    h.asked[1]!.no(NETWORK);
    await done;
    open();
    await settle();
    expect(h.list()).toMatchObject({ key: "search:lunch", ids: ["2"] });
  });

  it("keeps the server's answer when that can't be renewed", async () => {
    const h = harness(KEPT);
    let done = h.search("invoice");
    h.answer(0, [mail("9", "invoice from long ago")]);
    await done;
    done = h.engine.refreshView();
    h.asked[1]!.no(NETWORK);
    await done;
    expect(h.list()).toMatchObject({ ids: ["9"], fromDevice: false });
  });

  it("asks the server again when it is back", async () => {
    const h = harness(KEPT);
    const done = h.search("invoice");
    h.asked[0]!.no(NETWORK);
    await done;
    h.store.setConn("offline");
    h.store.setCursor({ ...h.store.getState().cursor, Email: "s" });
    const polled = h.engine.poll();
    await settle();
    h.asked[1]!.ok(h.asked[1]!.calls.map((c) => ({ id: c.id, name: c.name, value: { oldState: "s", newState: "s", created: [], updated: [], destroyed: [] } }) as unknown as CallResult));
    await settle();
    expect(h.asked).toHaveLength(3);
    h.answer(2, [mail("9", "invoice from long ago")]);
    await polled;
    expect(h.list()).toMatchObject({ ids: ["9"], fromDevice: false });
  });
});

describe("another list without an answer from the server", () => {
  const kept = [
    mail("1", "in the archive", { mailboxIds: { arc: true }, keywords: { $flagged: true } }),
    mail("2", "in the inbox", { keywords: { $seen: true, "MailroomLabel-bills": true } }),
    mail("3", "asleep", { snoozedUntil: "2999-01-01T00:00:00Z" }),
    mail("4", "deleted", { mailboxIds: { bin: true }, keywords: { $flagged: true } }),
    mail("5", "local label", { labelIds: { l2: true }, keywords: { $seen: true } }),
    mail("6", "elsewhere", { mailboxIds: { inbox2: true }, keywords: { $seen: true } }),
  ];
  const show = async (view: View, before?: (h: ReturnType<typeof harness>) => void) => {
    const h = harness(kept);
    h.store.putMailboxes([
      { id: "arc", role: "archive", accountId: "A" },
      { id: "inbox", role: "inbox", accountId: "A" },
      { id: "inbox2", role: "inbox", accountId: "B" },
      { id: "club", role: null, accountId: "B" },
    ] as never);
    h.store.putLabels([
      { id: "l1", name: "Bills", keyword: "MailroomLabel-bills" },
      { id: "l2", name: "At home", keyword: null },
    ] as never);
    before?.(h);
    const done = h.engine.loadView(view);
    h.asked[0]!.no(NETWORK);
    await done;
    return h.list();
  };

  it.each<[View, string[]]>([
    [{ kind: "role", role: "archive" }, ["1"]],
    [{ kind: "role", role: "inbox" }, ["6", "5", "2"]],
    [{ kind: "role", role: "inbox", accountId: "B" }, ["6"]],
    [{ kind: "role", role: "trash" }, ["4"]],
    [{ kind: "mailbox", mailboxId: "club" }, []],
    [{ kind: "starred" }, ["1"]],
    [{ kind: "unread" }, ["3", "1"]],
    [{ kind: "snoozed" }, ["3"]],
    [{ kind: "all" }, ["6", "5", "3", "2", "1"]],
    [{ kind: "all", labelId: "l1" }, ["2"]],
    [{ kind: "label", labelId: "l1" }, ["2"]],
    [{ kind: "label", labelId: "l2" }, ["5"]],
  ])("%j", async (view, ids) => {
    expect(await show(view)).toMatchObject({ ids, fromDevice: true, error: null });
  });

  it("goes by where a message was just moved to", async () => {
    const move = (h: ReturnType<typeof harness>) => {
      h.store.putEmails(kept);
      h.store.applyMove(["2"], "archive");
    };
    expect((await show({ kind: "role", role: "archive" }, move)).ids).toEqual(["2", "1"]);
    expect((await show({ kind: "role", role: "inbox" }, move)).ids).toEqual(["6", "5"]);
  });

  it("is an error when only the server knows what is in it", async () => {
    expect(await show({ kind: "all", areaId: "a1" })).toMatchObject({ fromDevice: false, error: NETWORK.message });
    expect(await show({ kind: "tab", tab: "social" })).toMatchObject({ fromDevice: false, error: NETWORK.message });
  });
});
