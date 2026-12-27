// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SHIFT+X, ON EVERY LIST OF MAIL (#475).
//
// Each handler used to read Shift off an `x` that the browser had already turned
// into `X`, so the range select was written three times and reachable nowhere. The
// events here are the ones a browser sends, and what is checked is the selected
// rows. ui/keymap.test.ts covers the key; this covers what each screen does with it.
// ⚠ jsdom has no layout; the geometry is DeskRoute.tabs.test.tsx's stub.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import type { JSX } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { MailStore, SyncEngine } from "@mailroom/client-core/sync";
import type { View } from "@mailroom/client-core/sync";
import type { Call, CallResult, JmapClient } from "@mailroom/client-core/jmap";
import type { Route } from "../../../core/routes";

const ROW_H = 68;
const CHROME_H = 160;
const VIEWPORT = 4000;

let store: MailStore;
let engine: SyncEngine;
const view: View = { kind: "role", role: "inbox" };
const listKeys: { current: { handleVerb: (ev: KeyboardEvent) => boolean } | null } = { current: null };

vi.mock("../../state", () => ({
  useApp: () => ({ actions: {}, sync: engine, store, view, setView: () => {}, pushToast: () => 1, offerUndo: () => {} }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({
  useShell: () =>
    new Proxy(
      { paneLayout: "right", paneSplit: 0.5, railKeys: { current: null }, listKeys },
      { get: (target, key) => (key in target ? target[key as keyof typeof target] : () => {}) },
    ),
}));
vi.mock("../useAccounts", () => ({ useAccounts: () => ({ byId: new Map(), accounts: [] }) }));
vi.mock("../useHeaderState", () => ({ useHeaderState: () => ({ kind: "fine" }) }));
vi.mock("../useShadowNotices", () => ({ useShadowNotices: () => [] }));
vi.mock("../useMediaQuery", async (orig) => ({ ...(await orig<object>()), useMediaQuery: () => false }));
vi.mock("../desk/useFollowUps", () => ({ useFollowUps: () => ({ items: [] }) }));
vi.mock("../desk/FollowUpStrip", () => ({ FollowUpStrip: () => null }));
vi.mock("../desk/DeskHeader", () => ({ DeskHeader: () => null }));
vi.mock("../desk/TrayHeader", () => ({ TrayHeader: () => null }));
vi.mock("../desk/ShadowBanner", () => ({ ShadowBanners: () => null }));
vi.mock("../PaneSplitter", () => ({ PaneSplitter: () => null }));
vi.mock("../ThreadPane", () => ({ ThreadPane: () => null }));
vi.mock("../CommandPalette", () => ({ CommandPalette: () => null }));

import { navigate } from "../../routing";
import { DeskRoute } from "./DeskRoute";
import { ListRoute } from "./ListRoute";
import { TrayRoute } from "./TrayRoute";

const ACCOUNT = "U1";
const AREA = "AR-FAMILY";
const IDS = ["m0", "m1", "m2", "m3", "m4"];

/** Five starred messages in one area: the same five on all three screens. */
class FiveMessages {
  readonly accountId = ACCOUNT;
  pushUrl(): string {
    return "/jmap/eventsource/";
  }
  vapidPublicKey(): null {
    return null;
  }
  async connect() {
    return { capabilities: { "urn:ietf:params:jmap:core": { maxCallsInRequest: 64 } } } as never;
  }
  request(calls: Call[]): Promise<CallResult[]> {
    return Promise.resolve(calls.map((c) => ({ id: c.id, name: c.name, error: null, value: this.answer(c) }) as never));
  }
  private answer(c: Call): unknown {
    const list = (rows: unknown[]) => ({ accountId: ACCOUNT, state: "1", list: rows, notFound: [] });
    switch (c.name) {
      case "Mailbox/get":
        return list([{ id: "mb-in", accountId: "A1", name: "Inbox", parentId: null, role: "inbox", sortOrder: 0 }]);
      case "Area/get":
        return list([{ id: AREA, name: "Family", position: 0, labelId: "L1", tabs: [], labelIds: [] }]);
      case "Area/getSummary":
        return { ...list([{ areaId: AREA, surface: 5, drawer: 0, unscored: 0, archivedByDrawer: 0 }]), threshold: 0.4 };
      case "Email/query": {
        const filter = (c.args["filter"] ?? {}) as Record<string, unknown>;
        const ids = filter["unsorted"] || filter["onSurface"] === false ? [] : IDS;
        return { ids, total: ids.length, queryState: "1", position: 0 };
      }
      case "Email/get":
        return list(
          IDS.map((id, i) => ({
            id,
            blobId: "b",
            threadId: `t-${id}`,
            mailboxIds: { "mb-in": true },
            receivedAt: new Date(Date.UTC(2026, 9, 1) - i * 60_000).toISOString(),
            keywords: { $seen: true, $flagged: true },
            labelIds: {},
            size: 1,
            from: [{ name: "Someone", email: "someone@example.com" }],
            subject: `Subject ${id}`,
            preview: "",
          })),
        );
      default:
        return list([]);
    }
  }
}

let scrollTop = 0;
let restore: (() => void)[] = [];

function stubGeometry(): void {
  const proto = HTMLElement.prototype;
  const saved = {
    clientHeight: Object.getOwnPropertyDescriptor(proto, "clientHeight"),
    scrollTop: Object.getOwnPropertyDescriptor(proto, "scrollTop"),
    rect: proto.getBoundingClientRect,
    observer: globalThis.ResizeObserver,
  };
  const isPane = (el: HTMLElement): boolean => el.classList.contains("list-pane");
  Object.defineProperty(proto, "clientHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return isPane(this) ? VIEWPORT : 0;
    },
  });
  Object.defineProperty(proto, "scrollTop", {
    configurable: true,
    get(this: HTMLElement) {
      return isPane(this) ? scrollTop : 0;
    },
    set(this: HTMLElement, value: number) {
      if (!isPane(this)) return;
      scrollTop = Math.max(0, value);
      this.dispatchEvent(new Event("scroll"));
    },
  });
  proto.getBoundingClientRect = function (this: HTMLElement): DOMRect {
    const rect = (top: number, height: number): DOMRect =>
      ({ top, height, bottom: top + height, left: 0, right: 0, width: 0, x: 0, y: top }) as DOMRect;
    if (isPane(this)) return rect(0, VIEWPORT);
    if (this.classList.contains("desk-probe")) return rect(0, ROW_H);
    if (this.classList.contains("desk-list")) return rect(CHROME_H - scrollTop, 0);
    return rect(0, 0);
  };
  globalThis.ResizeObserver = class {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  };
  restore.push(() => {
    if (saved.clientHeight) Object.defineProperty(proto, "clientHeight", saved.clientHeight);
    if (saved.scrollTop) Object.defineProperty(proto, "scrollTop", saved.scrollTop);
    proto.getBoundingClientRect = saved.rect;
    globalThis.ResizeObserver = saved.observer;
  });
}

const wait = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));

const selected = (): string[] =>
  // By subject: the Inbox's current tab carries the same class.
  [...document.querySelectorAll(".is-selected")].flatMap((row) => /Subject (m\d)/.exec(row.textContent ?? "")?.[1] ?? []);

const press = async (key: string, shiftKey = false): Promise<void> => {
  flushSync(() => void listKeys.current?.handleVerb(new KeyboardEvent("keydown", { key, shiftKey, cancelable: true })));
  await wait(0);
};

const SCREENS: [name: string, Screen: () => JSX.Element, route: Route][] = [
  ["the Inbox", DeskRoute, { page: "inbox", tab: AREA } as Route],
  ["Starred", TrayRoute, { page: "tray" } as Route],
  ["a message list", ListRoute, { page: "inbox", tab: null } as Route],
];

describe.each(SCREENS)("Shift+x in %s", (_name, Screen, route) => {
  let root: Root;

  beforeEach(async () => {
    scrollTop = 0;
    restore = [];
    stubGeometry();
    store = new MailStore(null);
    engine = new SyncEngine(new FiveMessages() as unknown as JmapClient, store, {
      push: null,
      setTimer: () => 0,
      clearTimer: () => {},
    });
    const app = document.createElement("div");
    document.body.replaceChildren(app);
    root = createRoot(app);
    navigate(route, { replace: true });
    flushSync(() => root.render(<Screen />));
    await engine.start(view);
    await wait(120);
    // Onto the first row, wherever the screen started, then select it.
    for (let i = 0; i < IDS.length; i += 1) await press("k");
    await press("x");
    expect(selected()).toEqual(["m0"]);
  });

  afterEach(() => {
    flushSync(() => root.unmount());
    engine.stop();
    for (const undo of restore) undo();
    navigate({ page: "inbox", tab: null }, { replace: true });
  });

  it("selects everything from the last selected message to this one", async () => {
    for (let i = 0; i < 3; i += 1) await press("j");
    await press("X", true);
    expect(selected()).toEqual(["m0", "m1", "m2", "m3"]);
  });

  it("does so with Caps Lock on, when Shift gives a small x", async () => {
    for (let i = 0; i < 2; i += 1) await press("j");
    await press("x", true);
    expect(selected()).toEqual(["m0", "m1", "m2"]);
  });

  it("leaves plain x as one message at a time", async () => {
    for (let i = 0; i < 3; i += 1) await press("j");
    await press("x");
    expect(selected()).toEqual(["m0", "m3"]);
    await press("x");
    expect(selected()).toEqual(["m0"]);
  });
});
