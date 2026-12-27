// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A BUNDLE ON THE INBOX (ADR-065 section 1), mounted for real: an area whose
// presentation is "bundle" shows one row per member, with no line inside it, and
// its row actions (Mark all read, Archive all) run the ordinary verbs on exactly
// that member's messages, with the ordinary Undo. The grouped counts equal the
// section's server total when every page is loaded, and the screen says so when
// they are not.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { BUNDLE_LIMIT, MailStore } from "@mailroom/client-core/sync";
import { sectionKey } from "@mailroom/client-core/mail";
import type { Area, Email, Mailbox } from "@mailroom/client-core/jmap";

const ROW_H = 68;
const CHROME_H = 160;
const VIEWPORT = 1200;

const store = new MailStore(null);
const offerUndo = vi.fn();

const actions = {
  archiveTracked: vi.fn(async () => ({ ok: true, markedRead: [] as string[] })),
  restoreToInbox: vi.fn(async () => true),
  setSeen: vi.fn(async () => {}),
};
const sync = {
  currentDesk: { tab: "review", scope: null },
  loadDesk: vi.fn(async () => {}),
  refreshDesk: vi.fn(async () => {}),
  loadThread: vi.fn(async () => {}),
  loadDrawer: vi.fn(async () => {}),
  fillBundles: vi.fn(async () => {}),
  fillBundle: vi.fn(async () => {}),
  loadEmails: vi.fn(async () => {}),
  poll: vi.fn(async () => {}),
};

vi.mock("../../state", () => ({
  useApp: () => ({ actions, sync, pushToast: () => {}, offerUndo }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
const shellKeys = vi.hoisted(() => ({
  current: null as null | { blocksVerbs: () => boolean; closeTopPopover: () => boolean },
}));
vi.mock("../shellContext", () => ({
  useShell: () =>
    new Proxy(
      { paneLayout: "right", paneSplit: 0.5, listKeys: shellKeys },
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
vi.mock("../desk/DeskStrip", async (orig) => ({ ...(await orig<object>()), DeskStrip: () => null }));
vi.mock("../PaneSplitter", () => ({ PaneSplitter: () => null }));
vi.mock("../ThreadPane", () => ({
  ThreadPane: () => null,
  // The digest draws bodies with the pane's own component; its isolation is
  // tested in ui/desk/DigestView.test.tsx against the real one.
  MessageBody: ({ m }: { m: { id: string } }) => <p className="stub-body">{`body of ${m.id}`}</p>,
}));
vi.mock("../UnsubscribePanel", () => ({ UnsubscribePanel: () => <p>unsubscribe panel</p> }));

import { navigate } from "../../routing";
import { DeskRoute } from "./DeskRoute";
import { settle } from "../../../testing/settle";

// Three messages from one sender (two unread) and one from another.
const MAIL: Array<{ id: string; from: string; name: string; seen: boolean; list?: string }> = [
  { id: "m1", from: "news@example.com", name: "Example News", seen: false },
  { id: "m2", from: "News@Example.com", name: "Example News", seen: false },
  { id: "m3", from: "news@example.com", name: "Example News", seen: true },
  { id: "m4", from: "shop@example.com", name: "Example Shop", seen: false },
];

function seed(total = MAIL.length, loaded = MAIL.length): void {
  // More of the last sender's mail, for a bundle at its limit.
  const mail = Array.from({ length: loaded }, (_, i) => MAIL[i] ?? { ...MAIL[3]!, id: `x${i}` });
  store.setSession({ capabilities: {} } as never, "U1");
  store.putMailboxes(
    [{ id: "mb-in", accountId: "A1", name: "Inbox", parentId: null, role: "inbox", sortOrder: 0 }] as unknown as Mailbox[],
    true,
  );
  store.putAreas(
    [
      {
        id: "AR1",
        name: "Newsletters",
        position: 0,
        labelId: "L1",
        tabs: [],
        labelIds: [],
        presentation: "bundle",
        notify: false,
        members: [{ kind: "address", key: "news@example.com" }],
      } as unknown as Area,
    ],
    true,
  );
  store.putEmails(
    mail.map(
      (m, i) =>
        ({
          id: m.id,
          blobId: "b",
          threadId: `t${m.id}`,
          mailboxIds: { "mb-in": true },
          receivedAt: new Date(Date.UTC(2026, 9, 1) - i * 60_000).toISOString(),
          keywords: m.seen ? { $seen: true } : {},
          size: 1,
          from: [{ name: m.name, email: m.from }],
          subject: `Subject ${m.id}`,
          preview: "",
          listId: m.list ?? null,
        }) as unknown as Email,
    ),
  );
  store.setSection({
    key: sectionKey("surface", "AR1", null),
    ids: mail.map((m) => m.id),
    total,
    limit: 50,
    loading: false,
    error: null,
    loadedAt: 1,
    epoch: 0,
  });
}

let restore: (() => void)[] = [];

function stubGeometry(): void {
  const proto = HTMLElement.prototype;
  const saved = {
    clientHeight: Object.getOwnPropertyDescriptor(proto, "clientHeight"),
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
  proto.getBoundingClientRect = function (this: HTMLElement): DOMRect {
    const rect = (top: number, height: number): DOMRect =>
      ({ top, height, bottom: top + height, left: 0, right: 0, width: 0, x: 0, y: top }) as DOMRect;
    if (isPane(this)) return rect(0, VIEWPORT);
    if (this.classList.contains("desk-probe")) return rect(0, ROW_H);
    if (this.classList.contains("desk-list")) return rect(CHROME_H, 0);
    return rect(0, 0);
  };
  globalThis.ResizeObserver = class {
    observe(): void {}
    unobserve(): void {}
    disconnect(): void {}
  };
  restore.push(() => {
    if (saved.clientHeight) Object.defineProperty(proto, "clientHeight", saved.clientHeight);
    proto.getBoundingClientRect = saved.rect;
    globalThis.ResizeObserver = saved.observer;
  });
}

const drawn = async (): Promise<void> => {
  await new Promise((resolve) => requestAnimationFrame(resolve));
  await settle();
};

async function click(target: Element | null): Promise<void> {
  if (!target) throw new Error("nothing to click");
  flushSync(() => (target as HTMLElement).click());
  await drawn();
}

const memberRows = (): HTMLElement[] => [...document.querySelectorAll<HTMLElement>(".bundle-member")];
const messageRows = (): HTMLElement[] => [...document.querySelectorAll<HTMLElement>('li[id*="-item-r-"]')];
const button = (text: string, within: ParentNode = document): HTMLButtonElement | null =>
  [...within.querySelectorAll("button")].find((b) => b.textContent === text) ?? null;

describe("a bundle on the Inbox", () => {
  let root: Root;

  async function mount(total?: number, loaded?: number): Promise<void> {
    restore = [];
    window.sessionStorage.clear();
    for (const f of [actions.archiveTracked, actions.setSeen, actions.restoreToInbox, offerUndo, sync.fillBundles, sync.fillBundle]) f.mockClear();
    seed(total, loaded);
    stubGeometry();
    navigate({ page: "inbox", tab: "AR1" }, { replace: true });
    const app = document.createElement("div");
    document.body.replaceChildren(app);
    root = createRoot(app);
    flushSync(() => root.render(<DeskRoute />));
    await drawn();
    await drawn();
  }

  afterEach(() => {
    flushSync(() => root.unmount());
    for (const undo of restore) undo();
    navigate({ page: "inbox", tab: null }, { replace: true });
  });

  it("shows one row per member, with the unread count and the newest subject, and no line", async () => {
    await mount();
    const rows = memberRows();
    expect(rows).toHaveLength(2);
    // The newest first: the sender with three messages (two unread) and the other.
    expect(rows[0]?.textContent).toContain("Example News");
    expect(rows[0]?.textContent).toContain("2 unread");
    expect(rows[0]?.textContent).toContain("Subject m1");
    expect(rows[1]?.textContent).toContain("Example Shop");
    expect(messageRows()).toHaveLength(0);
    expect(document.querySelector(".desk-line")).toBeNull();
  });

  it("opening a member shows exactly that member's messages", async () => {
    await mount();
    await click(memberRows()[0] ?? null);
    expect(messageRows()).toHaveLength(3);
    expect(memberRows()[0]?.getAttribute("aria-expanded")).toBe("true");
  });

  it("Mark all read marks exactly the member's unread messages, with Undo", async () => {
    await mount();
    await click(button("Mark all read"));
    expect(actions.setSeen).toHaveBeenCalledWith(["m1", "m2"], true);
    expect(offerUndo).toHaveBeenCalledOnce();
  });

  it("Archive all archives exactly the member's messages, with Undo", async () => {
    await mount();
    await click(button("Archive all"));
    expect(actions.archiveTracked).toHaveBeenCalledWith(["m1", "m2", "m3"]);
    expect(offerUndo).toHaveBeenCalledOnce();
  });

  it("Unsubscribe opens the existing affordance and acts on nothing by itself", async () => {
    await mount();
    await click(button("Unsubscribe"));
    expect(document.querySelector("[role=dialog]")).not.toBeNull();
    expect(sync.loadEmails).toHaveBeenCalledWith(["m1"], { body: true });
    expect(actions.archiveTracked).not.toHaveBeenCalled();
    expect(actions.setSeen).not.toHaveBeenCalled();
  });

  it("grouped counts equal the section's server total when every page is loaded", async () => {
    await mount();
    await click(memberRows()[0] ?? null);
    await click(memberRows()[1] ?? null);
    expect(messageRows()).toHaveLength(MAIL.length);
    expect(document.querySelector(".bundle-partial")).toBeNull();
  });

  it("says so, and counts what it has, when the server holds more than is loaded", async () => {
    await mount(10);
    const note = document.querySelector(".bundle-partial");
    expect(note?.textContent).toContain("Showing 4 of 10 conversations");
    expect(note?.textContent).toContain("Show more");
  });

  it("loads the rest of itself, and asks for nothing when it has it all", async () => {
    await mount();
    expect(sync.fillBundles).not.toHaveBeenCalled();
    flushSync(() => root.unmount());
    await mount(10);
    expect(sync.fillBundles).toHaveBeenCalledWith(["AR1"]);
  });

  it("an archive on its way out does not make a whole bundle read as partly loaded", async () => {
    await mount();
    restore.push(() => store.revertMove(["m4"])); // the store outlives this test
    flushSync(() => void store.applyMove(["m4"], "archive"));
    await drawn();
    expect(memberRows()).toHaveLength(1); // the row did leave
    expect(document.querySelector(".bundle-partial")).toBeNull();
  });

  it("Show more on a bundle tries its missing part again", async () => {
    await mount(10);
    await click(button("Show more"));
    expect(sync.fillBundle).toHaveBeenCalledWith("AR1");
  });

  it("at the limit it says the rest comes later, offers no Show more and asks for nothing", async () => {
    await mount(BUNDLE_LIMIT + 20, BUNDLE_LIMIT);
    const note = document.querySelector(".bundle-partial");
    expect(note?.textContent).toContain("Showing 500 of 520 conversations");
    expect(note?.textContent).toContain("as you archive these");
    expect(document.querySelector(".desk-more")).toBeNull();
    expect(sync.fillBundles).not.toHaveBeenCalled();
  });
});

describe("Read as digest", () => {
  let root: Root;

  async function mount(): Promise<void> {
    restore = [];
    window.sessionStorage.clear();
    for (const f of [actions.archiveTracked, actions.setSeen, actions.restoreToInbox, offerUndo, sync.loadEmails]) f.mockClear();
    seed();
    stubGeometry();
    navigate({ page: "inbox", tab: "AR1" }, { replace: true });
    const app = document.createElement("div");
    document.body.replaceChildren(app);
    root = createRoot(app);
    flushSync(() => root.render(<DeskRoute />));
    await drawn();
    await drawn();
  }

  afterEach(() => {
    flushSync(() => root.unmount());
    for (const undo of restore) undo();
    navigate({ page: "inbox", tab: null }, { replace: true });
  });

  const digestRows = (): string[] =>
    [...document.querySelectorAll("article.digest-message h3")].map((h) => h.textContent ?? "");
  const digestButton = (name: string): HTMLButtonElement | null =>
    [...document.querySelectorAll<HTMLButtonElement>(".digest button")].find((b) => b.textContent === name) ?? null;

  it("on the bundle opens all its unread messages, newest first, and not the read one", async () => {
    await mount();
    const head = document.querySelector(".bundle-head")!;
    expect(head.textContent).toContain("Newsletters: 3 unread");
    await click(button("Read as digest", head));
    expect(document.querySelector(".digest h2")?.textContent).toBe("Digest: Newsletters");
    expect(digestRows()).toEqual(["Subject m1", "Subject m2", "Subject m4"]);
  });

  it("on a member opens only that member's unread messages", async () => {
    await mount();
    const actionsRow = document.querySelector(".bundle-actions")!;
    await click(button("Read as digest", actionsRow));
    expect(document.querySelector(".digest h2")?.textContent).toBe("Digest: Example News");
    expect(digestRows()).toEqual(["Subject m1", "Subject m2"]);
  });

  it("marking one read uses the app's set-seen action and leaves the message in the view", async () => {
    await mount();
    await click(button("Read as digest", document.querySelector(".bundle-actions")!));
    await click(digestButton("Mark as read"));
    expect(actions.setSeen).toHaveBeenCalledWith(["m1"], true);
    expect(digestRows()).toEqual(["Subject m1", "Subject m2"]);
  });

  it("Archive archives exactly that message, with the ordinary Undo, and it leaves the view", async () => {
    await mount();
    await click(button("Read as digest", document.querySelector(".bundle-actions")!));
    await click(digestButton("Archive"));
    expect(actions.archiveTracked).toHaveBeenCalledWith(["m1"]);
    expect(offerUndo).toHaveBeenCalledOnce();
  });

  it("Escape closes it and puts focus back on the button that opened it", async () => {
    await mount();
    const opener = button("Read as digest", document.querySelector(".bundle-actions")!)!;
    opener.focus();
    await click(opener);
    expect(document.querySelector(".digest")).not.toBeNull();
    const first = document.querySelector<HTMLElement>("article.digest-message")!;
    first.focus();
    flushSync(() => {
      first.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    await drawn();
    expect(document.querySelector(".digest")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("stands the Inbox's own keys down while open, and the shell's Escape closes it", async () => {
    await mount();
    expect(shellKeys.current?.blocksVerbs()).toBe(false);
    const opener = button("Read as digest", document.querySelector(".bundle-actions")!)!;
    opener.focus();
    await click(opener);
    expect(shellKeys.current?.blocksVerbs()).toBe(true);
    flushSync(() => {
      expect(shellKeys.current?.closeTopPopover()).toBe(true);
    });
    await drawn();
    expect(document.querySelector(".digest")).toBeNull();
    expect(shellKeys.current?.blocksVerbs()).toBe(false);
    expect(document.activeElement).toBe(opener);
  });
});
