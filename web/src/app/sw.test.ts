// SPDX-License-Identifier: AGPL-3.0-only

// THE SERVICE WORKER'S NOTIFICATIONS (#366, ADR-073 section 4). public/sw.js is plain
// JavaScript that no bundler touches, so it is loaded here as the browser loads it: the
// file's own text, run with a stand-in for the worker's global scope. The server in this
// file keeps mailboxes, so "was it archived" is read from the mailbox and not from which
// requests were made. A real browser runs the same presses in scripts/a11y-check.cjs.

import { beforeEach, describe, expect, it } from "vitest";

import SOURCE from "../../public/sw.js?raw";
// What the server sends, held to the server's own code by
// internal/syncrunner/push_payload_test.go.
import PAYLOAD from "./pushMessage.testdata.json";

const ID = PAYLOAD.ref;
const ORIGIN = "https://mail.example.com";

interface Shown {
  title: string;
  body: string;
  tag: string;
  data: Record<string, unknown>;
  actions?: { action: string; title: string }[];
}

type Handler = (event: Record<string, unknown>) => void;

class World {
  handlers: Record<string, Handler> = {};
  shown: Shown[] = [];
  opened: string[] = [];
  tabs: { url: string; focused: boolean }[] = [];
  /** The one message; null when whoever is signed in has no such message. */
  message: { mailboxIds: Record<string, true>; keywords: Record<string, true> } | null = {
    mailboxIds: { in: true },
    keywords: {},
  };
  boxes = [
    { id: "in", role: "inbox" },
    { id: "ar", role: "archive" },
  ];
  marksRead: boolean | undefined = true;
  sets = 0;
  /** The server answers, and refuses the move. */
  refusesMove = false;
  /** Replaces the server's answer. */
  answer: (() => Response | Promise<Response>) | null = null;

  constructor() {
    const world = this;
    const self = {
      location: { origin: ORIGIN },
      addEventListener: (name: string, h: Handler) => {
        world.handlers[name] = h;
      },
      registration: {
        showNotification: async (title: string, o: Omit<Shown, "title">) => {
          world.shown.push({ title, ...o });
        },
      },
      clients: {
        matchAll: async () =>
          world.tabs.map((tab) => ({
            get url() {
              return tab.url;
            },
            focus: async () => {
              tab.focused = true;
            },
            navigate: async (url: string) => {
              tab.url = url;
            },
          })),
        openWindow: async (url: string) => {
          world.opened.push(url);
        },
      },
    };
    new Function("self", "caches", "fetch", SOURCE)(self, {}, (url: string, init: RequestInit) => world.fetch(url, init));
  }

  async fetch(url: string, init: RequestInit): Promise<Response> {
    expect(url).toBe("/jmap");
    // What the CSRF guard asks of a request (internal/auth/csrf.go).
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe("application/json");
    if (this.answer) return this.answer();
    const { methodCalls } = JSON.parse(init.body as string) as { methodCalls: [string, any, string][] };
    const methodResponses = methodCalls.map(([name, args, id]) => {
      if (name === "Email/get") return [name, { list: this.message ? [{ id: ID, ...this.message }] : [] }, id];
      if (name === "Mailbox/get") return [name, { list: this.boxes }, id];
      if (name === "DeskPreferences/get") {
        return [name, { list: [{ id: "u", ...(this.marksRead === undefined ? {} : { archiveMarksRead: this.marksRead }) }] }, id];
      }
      this.sets += 1;
      if (this.refusesMove) return [name, { updated: {}, notUpdated: { [ID]: { type: "forbidden" } } }, id];
      const patch = args.update[ID] as Record<string, true>;
      for (const key of Object.keys(patch)) {
        // A message is in one mailbox: naming one moves it, as on the server.
        if (key.startsWith("mailboxIds/")) this.message!.mailboxIds = { [key.slice(11)]: true };
        if (key.startsWith("keywords/")) this.message!.keywords[key.slice(9)] = true;
      }
      return [name, { updated: { [ID]: null } }, id];
    });
    return new Response(JSON.stringify({ methodResponses }), { status: 200 });
  }

  private async run(name: string, event: Record<string, unknown>): Promise<void> {
    const waits: Promise<unknown>[] = [];
    this.handlers[name]!({ ...event, waitUntil: (p: Promise<unknown>) => waits.push(p) });
    // The browser may stop the worker once these are done, so all work must be in them.
    expect(waits).toHaveLength(1);
    await Promise.all(waits);
  }

  async push(payload: unknown): Promise<Shown> {
    await this.run("push", { data: { json: () => payload, text: () => String(payload) } });
    return this.shown.at(-1)!;
  }

  /** Presses a button of a shown notification ("" is the notification itself). */
  async press(n: Shown, action: string): Promise<void> {
    let closed = false;
    await this.run("notificationclick", { action, notification: { ...n, close: () => (closed = true) } });
    expect(closed).toBe(true);
  }
}

let w: World;
beforeEach(() => {
  w = new World();
});

/** Shows the message's notification, presses Archive, and returns what was said then. */
async function archive(): Promise<string[]> {
  const n = await w.push(PAYLOAD);
  await w.press(n, "archive");
  return w.shown.slice(1).map((s) => s.body);
}

describe("showing", () => {
  it("shows the two buttons for one message, and none for a count", async () => {
    const one = await w.push(PAYLOAD);
    expect(one).toMatchObject({ title: "Ann", body: "Lunch", tag: PAYLOAD.tag, actions: PAYLOAD.actions });
    const count = await w.push({ title: "New mail", body: "4 new messages", url: "/" });
    expect(count).toMatchObject({ title: "New mail", tag: "mailroom", actions: [] });
  });

  it("offers no buttons when the message's id is not an id", async () => {
    const n = await w.push({ ...PAYLOAD, ref: `${ID}&compose=new` });
    expect(n.actions).toEqual([]);
    await w.press(n, "archive");
    expect(w.sets).toBe(0);
  });

  it("still shows something for a payload that says nothing", async () => {
    expect((await w.push(null)).title).toBe("Mailroom");
  });
});

describe("Archive", () => {
  it("moves the message, marks it read, and says nothing more", async () => {
    expect(await archive()).toEqual([]);
    expect(w.message).toEqual({ mailboxIds: { ar: true }, keywords: { $seen: true } });
    expect(w.opened).toEqual([]);
  });

  it("leaves it unread when the user turned that off, and marks it when the server does not say", async () => {
    w.marksRead = false;
    await archive();
    expect(w.message).toEqual({ mailboxIds: { ar: true }, keywords: {} });

    w = new World();
    w.marksRead = undefined;
    await archive();
    expect(w.message?.keywords).toEqual({ $seen: true });
  });

  it("pressed twice changes nothing the second time", async () => {
    const n = await w.push(PAYLOAD);
    await w.press(n, "archive");
    await w.press(n, "archive");
    expect(w.sets).toBe(1);
    expect(w.shown.at(-1)).toMatchObject({ title: "Ann", body: "Already handled", tag: PAYLOAD.tag });
  });

  it("leaves a message alone that is somewhere else by now", async () => {
    w.message!.mailboxIds = { trash: true };
    expect(await archive()).toEqual(["Already handled"]);
    expect(w.message?.mailboxIds).toEqual({ trash: true });
  });

  it("says nothing when the message is not theirs who is signed in", async () => {
    w.message = null;
    expect(await archive()).toEqual([]);
    expect(w.sets).toBe(0);
  });

  it.each([
    ["the session ended", () => new Response("", { status: 401 })],
    ["a sign-in page stands in front", () => ({ type: "opaqueredirect", status: 0, ok: false }) as Response],
  ])("opens the app when %s", async (_what, answer) => {
    w.answer = answer;
    expect(await archive()).toEqual([]);
    expect(w.opened).toEqual([`${ORIGIN}/`]);
  });

  it.each([
    ["there is no connection", () => Promise.reject(new TypeError("Failed to fetch"))],
    ["the server fails", () => new Response("", { status: 500 })],
    ["the server refuses the methods", () => new Response(JSON.stringify({ methodResponses: [["error", {}, "message"]] }))],
  ])("says so when %s, and opens the message when that is pressed", async (_what, answer) => {
    w.answer = answer;
    expect(await archive()).toEqual(["Not archived. Open Mailroom to try again."]);
    expect(w.message?.mailboxIds).toEqual({ in: true });
    await w.press(w.shown.at(-1)!, "");
    expect(w.opened).toEqual([`${ORIGIN}/#/inbox?m=${ID}`]);
  });

  it("says so when the server refuses the move", async () => {
    w.refusesMove = true;
    expect(await archive()).toEqual(["Not archived. Open Mailroom to try again."]);
    expect(w.message?.mailboxIds).toEqual({ in: true });
  });

  it("says so when there is no Archive folder", async () => {
    w.boxes = [{ id: "in", role: "inbox" }];
    expect(await archive()).toEqual(["Not archived. Open Mailroom to try again."]);
  });
});

describe("opening", () => {
  it("Reply opens a reply to the message and changes nothing", async () => {
    await w.press(await w.push(PAYLOAD), "reply");
    expect(w.opened).toEqual([`${ORIGIN}/#/inbox?m=${ID}&compose=reply:${ID}`]);
    expect(w.sets).toBe(0);
  });

  it("the notification itself, and a button it does not know, open the message in the open tab", async () => {
    for (const action of ["", "snooze"]) {
      w.tabs = [
        { url: "https://elsewhere.example/", focused: false },
        { url: `${ORIGIN}/#/all`, focused: false },
      ];
      await w.press(await w.push(PAYLOAD), action);
      expect(w.tabs[1]).toEqual({ url: `${ORIGIN}/#/inbox?m=${ID}`, focused: true });
      expect(w.tabs[0]?.focused).toBe(false);
    }
    expect(w.opened).toEqual([]);
    expect(w.sets).toBe(0);
  });

  it("never leaves the site, and finds a settings page named by its path", async () => {
    await w.press(await w.push({ title: "x", url: "https://evil.example/" }), "");
    await w.press(await w.push({ title: "x", url: "/settings/api-keys" }), "");
    expect(w.opened).toEqual([`${ORIGIN}/`, `${ORIGIN}/#/settings/api-keys`]);
  });
});
