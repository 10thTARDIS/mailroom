// SPDX-License-Identifier: AGPL-3.0-only

// WHO ASKS FOR GUARDED LINKS (urn:mailroom:linkwarnings, ADR-063, #319).
//
// `guardLinks: true` makes the server swap a warned link's address for the
// warning page's. That is right for the reading pane and WRONG for anything a
// person edits: a draft resumed with those addresses would seed and autosave
// them in place of the links its author wrote. So the reading pane (the thread
// read, and the single-message read for an opened message the thread left out)
// asks; every other body read does not; and a draft that comes back from the
// thread read is read again without it.

import { describe, expect, it } from "vitest";

import type { Call, CallResult, JmapClient } from "./jmap/client";
import type { Email } from "./jmap/types";
import { MailStore } from "./store";
import { SyncEngine } from "./sync";

const ACCOUNT = "U1";

const mail = (id: string, keywords: Record<string, true>, body: string): Email =>
  ({
    id,
    blobId: "b",
    threadId: "T",
    mailboxIds: { MB: true },
    keywords,
    size: 1,
    receivedAt: "2026-09-19T00:00:00Z",
    subject: id,
    preview: "",
    bodyValues: { "1": { value: body } },
  }) as unknown as Email;

const GUARDED = '<a href="/go/m/1/0">x</a>';
const REAL = '<a href="https://bank.example@evil.example.net/">x</a>';

class Server {
  /** The guardLinks flag of every Email/get, with the ids it named. */
  readonly gets: Array<{ ids: string[]; guard: boolean }> = [];
  async request(calls: Call[]): Promise<CallResult[]> {
    return calls.map((c) => {
      let value: unknown = {};
      if (c.name === "Thread/get") value = { list: [{ id: "T", emailIds: ["m", "d"] }], notFound: [], state: "t" };
      else if (c.name === "Email/get") {
        const guard = (c.args as { guardLinks?: boolean }).guardLinks === true;
        this.gets.push({ ids: ["m", "d"], guard });
        value = {
          list: [mail("m", { $seen: true }, guard ? GUARDED : REAL), mail("d", { $draft: true }, guard ? GUARDED : REAL)],
          notFound: [],
          state: "e",
        };
      }
      return { id: c.id, name: c.name, value: value as CallResult["value"], error: null };
    });
  }
  async emailGet(args: { ids: string[]; guardLinks?: boolean }) {
    const guard = args.guardLinks === true;
    this.gets.push({ ids: args.ids, guard });
    return {
      list: args.ids.map((id) => mail(id, id === "d" ? { $draft: true } : { $seen: true }, guard ? GUARDED : REAL)),
      notFound: [],
      state: "e",
    };
  }
}

function engineFor(server: Server): { store: MailStore; engine: SyncEngine } {
  const store = new MailStore(null);
  store.setSession({ capabilities: { "urn:ietf:params:jmap:core": { maxCallsInRequest: 64 } } } as never, ACCOUNT);
  store.setConn("online");
  const engine = new SyncEngine(server as unknown as JmapClient, store, {
    push: null,
    setTimer: () => 0,
    clearTimer: () => {},
  });
  return { store, engine };
}

const bodyOf = (store: MailStore, id: string): string | undefined =>
  (store.getState().emails[id] as Email | undefined)?.bodyValues?.["1"]?.value;

describe("guardLinks", () => {
  it("the thread read asks for it, so the pane gets the warning page's address", async () => {
    const server = new Server();
    const { store, engine } = engineFor(server);
    await engine.loadThread("T");
    expect(server.gets[0]?.guard).toBe(true);
    expect(bodyOf(store, "m")).toBe(GUARDED);
  });

  it("a draft that comes back from the thread read is re-read WITHOUT it", async () => {
    const server = new Server();
    const { store, engine } = engineFor(server);
    await engine.loadThread("T");
    expect(server.gets.map((g) => [g.ids.join(), g.guard])).toEqual([["m,d", true], ["d", false]]);
    expect(bodyOf(store, "d")).toBe(REAL);
  });

  it("resuming a draft (loadEmails) does not ask for it", async () => {
    const server = new Server();
    const { store, engine } = engineFor(server);
    await engine.loadEmails(["d"], { body: true });
    expect(server.gets).toEqual([{ ids: ["d"], guard: false }]);
    expect(bodyOf(store, "d")).toBe(REAL);
  });

  it("an opened message the thread left out is read for the pane, so it asks", async () => {
    const server = new Server();
    const { engine } = engineFor(server);
    await engine.loadThread("T", "other");
    expect(server.gets.at(-1)).toEqual({ ids: ["other"], guard: true });
  });
});
