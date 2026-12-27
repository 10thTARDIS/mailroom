// SPDX-License-Identifier: AGPL-3.0-only

// SHOW MORE PAST 500 CONVERSATIONS (#471). Each Show more asks again from the
// start with a larger window, and `Area/getDesk` clamps one section to 500 ids,
// so a client that asked for 550 in one section got the same 500 back. The
// server here clamps the same way; `Email/query` does not, as the real one does
// not, so the area below the line and the older path are covered as they are.

import { describe, expect, it } from "vitest";

import { sectionKey } from "./desk";
import { JmapMethodError } from "./jmap/client";
import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Area, Email } from "./jmap/types";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";

const MAX = 500; // maxObjectsInGet, and getDesk's cap on one section
const HELD = 1130;

const area = { id: "A1", name: "A1", position: 0, labelId: "L1", tabs: [], labelIds: [] } as unknown as Area;
const mail = (prefix: string): string[] => Array.from({ length: HELD }, (_, i) => `${prefix}${i}`);
const SURFACE = mail("s");
const DRAWER = mail("d");

class Server {
  readonly requests: Call[][] = [];
  /** Refuses every Email/get. */
  refuseGets = false;
  readonly accountId = "U1";
  pushUrl(): string {
    return "/jmap/eventsource/";
  }

  async request(calls: Call[]): Promise<CallResult[]> {
    this.requests.push(calls);
    const done = new Map<string, unknown>();
    return calls.map((c): CallResult => {
      const answer = this.answer(c, done);
      if (answer instanceof JmapMethodError) return { id: c.id, name: c.name, value: null, error: answer };
      done.set(c.id, answer);
      return { id: c.id, name: c.name, value: answer as CallResult["value"], error: null };
    });
  }

  private answer(c: Call, done: Map<string, unknown>): unknown {
    const refused = (type: string) => new JmapMethodError(c.id, { type });
    if (c.name === "Area/getDesk" || c.name === "Area/getSummary") {
      const asked = (c.args["sections"] ?? []) as { areaId: string | null; position?: number; limit: number }[];
      return {
        accountId: "U1",
        state: "a1",
        queryState: "e1",
        threshold: 0.4,
        list: [{ areaId: "A1", surface: HELD, drawer: HELD, unscored: 0, archivedByDrawer: 0 }],
        notFound: [],
        sections: asked.map((s) => {
          const all = s.areaId === null ? [] : SURFACE;
          const at = s.position ?? 0;
          return { areaId: s.areaId, position: at, total: all.length, ids: all.slice(at, at + Math.min(s.limit, MAX)) };
        }),
      };
    }
    if (c.name === "Email/query") {
      const f = c.args["filter"] as Record<string, unknown>;
      const all = f["inArea"] === undefined ? [] : f["onSurface"] === false ? DRAWER : SURFACE;
      const at = (c.args["position"] as number | undefined) ?? 0;
      return { ids: all.slice(at, at + (c.args["limit"] as number)), total: all.length, queryState: "e1", position: at };
    }
    const ref = c.args["#ids"] as { resultOf: string; path: string } | undefined;
    if (this.refuseGets) return refused("serverFail");
    let ids = c.args["ids"] as string[];
    if (ref) {
      const from = done.get(ref.resultOf) as { ids?: string[]; sections?: { ids: string[] }[] } | undefined;
      if (!from) return refused("invalidResultReference");
      ids = ref.path === "/ids" ? (from.ids ?? []) : (from.sections ?? []).flatMap((s) => s.ids);
    }
    return { list: ids.map((id) => ({ id, threadId: `t${id}`, keywords: {}, mailboxIds: {} }) as unknown as Email) };
  }
}

function harness(snapshot = true) {
  const store = new MailStore(null);
  store.setSession(
    {
      capabilities: {
        "urn:ietf:params:jmap:core": { maxCallsInRequest: 64, maxObjectsInGet: MAX },
        "urn:mailroom:desk": snapshot ? { getDesk: true } : {},
      },
    } as never,
    "U1",
  );
  store.putAreas([area]);
  const server = new Server();
  const engine = new SyncEngine(server as unknown as JmapClient, store, {
    push: null,
    setTimer: () => 0,
    clearTimer: () => {},
  });
  const section = (kind: "surface" | "drawer") => store.getState().sections[sectionKey(kind, "A1", null)]!;
  /** The section shows exactly the first `n`, in order, each with its message. */
  const expectFirst = (kind: "surface" | "drawer", n: number): void => {
    const s = section(kind);
    expect(s.error).toBeNull();
    expect(s.ids).toEqual((kind === "surface" ? SURFACE : DRAWER).slice(0, n));
    expect(s.total).toBe(HELD);
    const { emails } = store.getState();
    expect(s.ids.filter((id) => emails[id] === undefined)).toEqual([]);
  };
  return { store, server, engine, section, expectFirst };
}

describe.each([
  ["with Area/getDesk", true],
  ["without it", false],
])("Show more above the line, %s", (_, snapshot) => {
  it("goes on past 500, in order and with every message", async () => {
    const h = harness(snapshot);
    const key = sectionKey("surface", "A1", null);
    await h.engine.loadDesk("review", null);
    for (let n = 100; n <= 1100; n += 50) {
      await h.engine.loadDesk("review", null, { more: key });
      h.expectFirst("surface", n);
    }
    await h.engine.loadDesk("review", null, { more: key });
    h.expectFirst("surface", HELD);
  });

  it("says so when the messages could not be fetched", async () => {
    const h = harness(snapshot);
    const key = sectionKey("surface", "A1", null);
    await h.engine.loadDesk("review", null);
    for (let n = 100; n <= 500; n += 50) await h.engine.loadDesk("review", null, { more: key });
    h.server.refuseGets = true;
    await h.engine.loadDesk("review", null, { more: key });
    expect(h.section("surface").error).not.toBeNull();
    expect(h.section("surface").loading).toBe(false);
  });
});

describe("Show more below the line", () => {
  it("goes on past 500, in order and with every message", async () => {
    const h = harness();
    await h.engine.loadDesk("review", null);
    await h.engine.loadDrawer("A1");
    for (let n = 100; n <= 1100; n += 50) {
      await h.engine.loadDrawer("A1", { more: true });
      h.expectFirst("drawer", n);
    }
    await h.engine.loadDrawer("A1", { more: true });
    h.expectFirst("drawer", HELD);
  });

  it("says so when the messages could not be fetched", async () => {
    const h = harness();
    await h.engine.loadDesk("review", null);
    await h.engine.loadDrawer("A1");
    for (let n = 100; n <= 500; n += 50) await h.engine.loadDrawer("A1", { more: true });
    h.server.refuseGets = true;
    await h.engine.loadDrawer("A1", { more: true });
    expect(h.section("drawer").error).not.toBeNull();
    expect(h.section("drawer").loading).toBe(false);
  });
});
