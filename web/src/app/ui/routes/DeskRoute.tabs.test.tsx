// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE DESK'S TABS, MOUNTED FOR REAL (#151, v1.105 beta 2).
//
// Over the real SyncEngine and a client that answers the desk's queries: what
// is on screen is what the engine fetched, not a stand-in. The facts worth
// pinning are the ones the screen could get wrong in silence — which area's
// mail is under which tab, that the drawer is BELOW THE LINE IN THE SAME GRID
// (not another list, not another page), that All is grouped under labels that
// do nothing, that an empty area is dimmed rather than gone, and that the strip
// above the tabs never grows. ⚠ jsdom has no layout; the geometry is the same
// stub DeskRoute.archiveScroll.test.tsx uses.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { MailStore } from "@mailroom/client-core/sync";
import { SyncEngine } from "@mailroom/client-core/sync";
import type { Call, CallResult, JmapClient } from "@mailroom/client-core/jmap";

const ROW_H = 68;
const CHROME_H = 160;
const VIEWPORT = 4000;

const store = new MailStore(null);
let engine: SyncEngine;
const listKeys: { current: { handleVerb: (ev: KeyboardEvent) => boolean } | null } = { current: null };

const actions = {
  archive: vi.fn(async () => true),
  restoreToInbox: vi.fn(async () => true),
  setSeen: vi.fn(async () => {}),
};

vi.mock("../../state", () => ({
  useApp: () => ({ actions, sync: engine, store, pushToast: () => {}, offerUndo: () => {} }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({
  useShell: () =>
    new Proxy(
      { paneLayout: "right", paneSplit: 0.5, listKeys },
      { get: (target, key) => (key in target ? target[key as keyof typeof target] : () => {}) },
    ),
}));
vi.mock("../useAccounts", () => ({ useAccounts: () => ({ byId: new Map(), accounts: [] }) }));
vi.mock("../useHeaderState", () => ({ useHeaderState: () => ({ kind: "fine" }) }));
vi.mock("../useShadowNotices", () => ({ useShadowNotices: () => [] }));
vi.mock("../useMediaQuery", async (orig) => ({
  ...(await orig<object>()),
  useMediaQuery: () => false,
}));
vi.mock("../desk/DeskHeader", () => ({ DeskHeader: () => null }));
vi.mock("../desk/ShadowBanner", () => ({ ShadowBanners: () => null }));
vi.mock("../PaneSplitter", () => ({ PaneSplitter: () => null }));
vi.mock("../ThreadPane", () => ({ ThreadPane: () => null }));

import { navigate } from "../../routing";
import { DeskRoute } from "./DeskRoute";

const ACCOUNT = "U1";
// Two areas with mail, one with none anywhere, and Needs sorting.
const FAMILY = "AR-FAMILY";
const BILLS = "AR-BILLS";
const EMPTY = "AR-EMPTY";

const SURFACE: Record<string, string[]> = {
  [FAMILY]: ["f1", "f2"],
  [BILLS]: ["b1"],
  [EMPTY]: [],
};
const DRAWER: Record<string, string[]> = {
  [FAMILY]: ["fd1", "fd2"],
  [BILLS]: [],
  [EMPTY]: [],
};
const UNSORTED_IDS = ["u1"];

const msg = (id: string) => ({
  id,
  blobId: "b",
  threadId: `t-${id}`,
  mailboxIds: { "mb-in": true },
  receivedAt: "2026-10-01T00:00:00Z",
  keywords: { $seen: true },
  size: 1,
  from: [{ name: "Someone", email: "someone@example.com" }],
  subject: `Subject ${id}`,
  preview: "",
});

class DeskClient {
  readonly calls: Call[][] = [];
  get accountId(): string {
    return ACCOUNT;
  }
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
    this.calls.push(calls);
    return Promise.resolve(calls.map((c) => this.answer(c)));
  }
  private answer(c: Call): CallResult {
    const ok = (value: unknown): CallResult => ({ id: c.id, name: c.name, error: null, value }) as never;
    switch (c.name) {
      case "Mailbox/get":
        return ok({
          accountId: ACCOUNT,
          state: "m1",
          list: [{ id: "mb-in", accountId: "A1", name: "Inbox", parentId: null, role: "inbox", sortOrder: 0 }],
        });
      case "Area/get":
        return ok({
          accountId: ACCOUNT,
          state: "ar1",
          list: [
            { id: FAMILY, name: "Family", position: 0, labelId: "L1", tabs: [], labelIds: [] },
            { id: BILLS, name: "Bills", position: 1, labelId: "L2", tabs: [], labelIds: [] },
            { id: EMPTY, name: "Receipts", position: 2, labelId: "L3", tabs: [], labelIds: [] },
          ],
        });
      case "Area/getSummary":
        return ok({
          accountId: ACCOUNT,
          state: "s",
          threshold: 0.4,
          list: [
            { areaId: FAMILY, surface: 2, drawer: 2, unscored: 0, archivedByDrawer: 0 },
            { areaId: BILLS, surface: 1, drawer: 0, unscored: 0, archivedByDrawer: 0 },
            { areaId: EMPTY, surface: 0, drawer: 0, unscored: 0, archivedByDrawer: 0 },
            { areaId: null, surface: 1, drawer: 0, unscored: 0, archivedByDrawer: 0 },
          ],
        });
      case "Email/query": {
        const f = (c.args["filter"] ?? {}) as Record<string, unknown>;
        let ids: string[] = [];
        if (c.id === "all") ids = [];
        else if (f["unsorted"]) ids = UNSORTED_IDS;
        else if (typeof f["inArea"] === "string") {
          const area = f["inArea"] as string;
          ids = (f["onSurface"] === false ? DRAWER[area] : SURFACE[area]) ?? [];
        }
        return ok({ ids, total: ids.length, queryState: "q1", position: 0 });
      }
      case "Email/get": {
        const ids = [
          ...Object.values(SURFACE).flat(),
          ...Object.values(DRAWER).flat(),
          ...UNSORTED_IDS,
        ];
        return ok({ accountId: ACCOUNT, state: "e1", list: ids.map(msg), notFound: [] });
      }
      default:
        return ok({ accountId: ACCOUNT, state: "x", list: [], notFound: [] });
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

let root: Root;
let client: DeskClient;

/** Mount the desk at `tab`, boot the engine as App does, and let it settle. */
async function openDesk(tab: string | null): Promise<void> {
  navigate({ page: "inbox", tab }, { replace: true });
  flushSync(() => root.render(<DeskRoute />));
  await engine.start({ kind: "role", role: "inbox" });
  await wait(120);
}

/** The grid's rows as text, in order: a row's subject, a label's name, or the
 * line / drawer label. */
function gridShape(): string[] {
  return [...document.querySelectorAll("#desk-grid > li.desk-item")].map((li) => {
    if (li.classList.contains("desk-item-row")) {
      return li.querySelector(".desk-subject")?.textContent?.trim() ?? li.id;
    }
    if (li.classList.contains("desk-item-heading")) return `# ${li.querySelector(".desk-heading-name")?.textContent}`;
    if (li.classList.contains("desk-item-line")) return "---";
    if (li.classList.contains("desk-item-drawer")) return `~ ${li.querySelector(".desk-drawer-name")?.textContent}`;
    return li.className;
  });
}

const tabEl = (id: string): HTMLElement => document.getElementById(`desk-tab-${id}`) as HTMLElement;

describe("the desk's tabs", () => {
  beforeEach(() => {
    scrollTop = 0;
    restore = [];
    stubGeometry();
    client = new DeskClient();
    engine = new SyncEngine(client as unknown as JmapClient, store, {
      push: null,
      setTimer: () => 0,
      clearTimer: () => {},
    });
    const app = document.createElement("div");
    document.body.replaceChildren(app);
    root = createRoot(app);
  });

  afterEach(() => {
    flushSync(() => root.unmount());
    engine.stop();
    for (const undo of restore) undo();
    navigate({ page: "inbox", tab: null }, { replace: true });
  });

  it("is a tab row: All, then one tab per area in rail order, each with its count", async () => {
    await openDesk(null);
    const tabs = [...document.querySelectorAll("[role=tab]")];
    expect(tabs.map((t) => t.textContent)).toEqual([
      "All 4",
      "Family 2",
      "Bills 1",
      "Receipts 0",
      // Needs sorting has a tab while it holds mail.
      "Needs sorting 1",
    ]);
    expect(tabEl("all").getAttribute("aria-selected")).toBe("true");
    // The old two halves are gone.
    expect(document.body.textContent).not.toContain("Review first");
    expect(document.body.textContent).not.toContain("Everything else");
  });

  it("dims an empty area instead of dropping it", async () => {
    await openDesk(null);
    expect(tabEl(EMPTY)).not.toBeNull();
    expect(tabEl(EMPTY).classList.contains("is-dimmed")).toBe(true);
    expect(tabEl(FAMILY).classList.contains("is-dimmed")).toBe(false);
  });

  it("All: every area's mail under its own non-interactive label, ONE line, then every drawer", async () => {
    await openDesk(null);
    expect(gridShape()).toEqual([
      "# Family",
      "Subject f1",
      "Subject f2",
      "# Bills",
      "Subject b1",
      "# Needs sorting",
      "Subject u1",
      "---",
      "~ Family drawer",
      "Subject fd1",
      "Subject fd2",
    ]);
    // A label is not a control: no button, nothing to fold.
    const labels = document.querySelectorAll("#desk-grid .desk-heading");
    expect(labels.length).toBe(3);
    for (const label of labels) {
      expect(label.querySelector("button")).toBeNull();
      expect(label.closest("[aria-expanded]")).toBeNull();
    }
    expect(document.querySelectorAll("#desk-grid [aria-expanded]")).toHaveLength(0);
  });

  it("an area's tab: its mail, then the line saying what is below it, then its drawer — in the SAME grid", async () => {
    await openDesk(FAMILY);
    expect(tabEl(FAMILY).getAttribute("aria-selected")).toBe("true");
    expect(gridShape()).toEqual(["Subject f1", "Subject f2", "---", "Subject fd1", "Subject fd2"]);
    // The line's own words: what is on the far side of it, and what the drawer
    // does on its own.
    const line = document.querySelector("#desk-grid .desk-item-line")?.textContent ?? "";
    expect(line).toContain("the line");
    expect(line).toContain("2 in the drawer");
    expect(line).toContain("never archives");
    // Same grid, one grid: the drawer's rows are rows of the list above them.
    expect(document.querySelectorAll("[role=grid]")).toHaveLength(1);
    const below = [...document.querySelectorAll("#desk-grid li.desk-item-row")].map((li) =>
      li.classList.contains("is-quiet"),
    );
    expect(below).toEqual([false, false, true, true]);
  });

  it("an area with nothing in its drawer ends at the line", async () => {
    await openDesk(BILLS);
    expect(gridShape()).toEqual(["Subject b1", "---"]);
    expect(document.querySelector("#desk-grid .desk-item-line")?.textContent).toContain("0 in the drawer");
  });

  it("an empty area says so, and still has its line", async () => {
    await openDesk(EMPTY);
    expect(document.querySelector("#desk-grid .desk-nothing")?.textContent).toBe(
      "Nothing to review in Receipts.",
    );
    expect(gridShape()).toEqual(["desk-item desk-item-empty", "---"]);
  });

  it("puts the grid inside a tab panel named by the selected tab", async () => {
    await openDesk(FAMILY);
    const panel = document.getElementById("desk-panel");
    expect(panel?.getAttribute("role")).toBe("tabpanel");
    expect(panel?.getAttribute("aria-labelledby")).toBe("desk-tab-AR-FAMILY");
    expect(panel?.querySelector("[role=grid]")).not.toBeNull();
    expect(tabEl(FAMILY).getAttribute("aria-controls")).toBe("desk-panel");
    expect(document.getElementById("desk-grid")?.getAttribute("aria-labelledby")).toBe("desk-tab-AR-FAMILY");
  });

  it("opens All for a tab it does not know — a deleted area is not an error", async () => {
    await openDesk("AR-GONE");
    expect(tabEl("all").getAttribute("aria-selected")).toBe("true");
    expect(gridShape()[0]).toBe("# Family");
  });

  it("selecting a tab is a navigation: the URL says which, so a link opens it", async () => {
    await openDesk(null);
    flushSync(() => tabEl(BILLS).click());
    expect(window.location.hash).toBe(`#/inbox/${BILLS}`);
    await wait(50);
    expect(tabEl(BILLS).getAttribute("aria-selected")).toBe("true");
    expect(gridShape()).toEqual(["Subject b1", "---"]);
    // ...and the arrow keys walk the row, selecting as they go.
    tabEl(BILLS).focus();
    flushSync(() => {
      tabEl(BILLS).dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true, cancelable: true }));
    });
    await wait(50);
    expect(window.location.hash).toBe(`#/inbox/${FAMILY}`);
    expect(document.activeElement).toBe(tabEl(FAMILY));
  });

  it("[ and ] step through the tabs, from anywhere on the desk, and stop at the ends", async () => {
    await openDesk(null);
    const key = (k: string): boolean => {
      let handled = false;
      flushSync(() => {
        handled = listKeys.current?.handleVerb(new KeyboardEvent("keydown", { key: k, cancelable: true })) ?? false;
      });
      return handled;
    };
    expect(key("]")).toBe(true);
    await wait(30);
    expect(window.location.hash).toBe(`#/inbox/${FAMILY}`);
    key("]");
    await wait(30);
    expect(window.location.hash).toBe(`#/inbox/${BILLS}`);
    key("[");
    await wait(30);
    expect(window.location.hash).toBe(`#/inbox/${FAMILY}`);
    key("[");
    await wait(30);
    expect(window.location.hash).toBe("#/inbox/all");
    key("[");
    await wait(30);
    expect(window.location.hash).toBe("#/inbox/all");
  });

  it("j/k cross the line inside a tab, into the drawer and back", async () => {
    await openDesk(FAMILY);
    const verb = (k: string): void =>
      void flushSync(() => listKeys.current?.handleVerb(new KeyboardEvent("keydown", { key: k, cancelable: true })));
    const active = (): string =>
      document.getElementById("desk-grid")?.getAttribute("aria-activedescendant") ?? "";
    verb("j"); // f1 is the cursor after load; j goes to f2
    verb("j"); // across the line, into the drawer
    expect(active()).toMatch(/-item-r-fd1$/);
    verb("k");
    expect(active()).toMatch(/-item-r-f2$/);
  });

  it("the strip above the tabs is one line of links and never expands", async () => {
    await openDesk(null);
    const strip = document.querySelector("nav.desk-strip");
    expect(strip).not.toBeNull();
    expect(strip?.querySelectorAll("a[href^='#/tray']").length).toBeGreaterThan(0);
    expect(strip?.querySelector("button, [aria-expanded]")).toBeNull();
    const before = document.querySelector(".desk-chrome")?.textContent?.length;
    flushSync(() => (strip?.querySelector("a") as HTMLElement).click());
    await wait(30);
    // It navigated to the tray (that is all a click does) and drew no rows.
    expect(window.location.hash).toBe("#/tray");
    expect(before).toBeGreaterThan(0);
    expect(document.querySelectorAll(".desk-tray-row")).toHaveLength(0);
  });
});
