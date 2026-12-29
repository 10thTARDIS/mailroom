// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Saved searches above the Inbox list (ADR-069): what each block shows, which ones run,
// and arranging them by button, by dragging and on a phone.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { Email, SavedSearch } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { SearchBlock } from "@mailroom/client-core/sync";

let store: MailStore;
const showSearchBlocks = vi.fn();
const offerUndo = vi.fn();
const onOpen = vi.fn();
const arrange = vi.fn();
let max = 5;

vi.mock("../../state", () => ({
  useApp: () => ({
    sync: { showSearchBlocks },
    offerUndo,
    client: { maxInInbox: () => max },
    actions: { arrangeInboxSearches: arrange },
  }),
  useMailState: () => store.getState(),
}));

const { InboxBlocks } = await import("./InboxBlocks");
const { ShowInInbox } = await import("../ShowInInbox");

const NOW = Date.parse("2026-07-10T12:00:00Z");
let root: Root;
let host: HTMLElement;

function saved(id: string, inboxPosition: number, over: Partial<SavedSearch> = {}): SavedSearch {
  return { id, name: `Name ${id}`, query: `from:${id}`, inSidebar: false, position: 0, showInInbox: true, inboxPosition, isInboxCollapsed: false, ...over };
}

function answer(id: string, over: Partial<SearchBlock> = {}): void {
  store.putSearchBlock(id, { query: `from:${id}`, ids: [], total: 0, searchCapped: null, error: null, searchUnavailable: false, noGroup: null, epoch: 0, ...over });
}

function mail(id: string, over: Partial<Email> = {}): Email {
  return { id, threadId: `t-${id}`, mailboxIds: {}, keywords: { $seen: true }, receivedAt: "2026-07-09T09:00:00Z", subject: `Subject ${id}`, preview: "", from: [{ email: "ada@example.com", name: "Ada" }], ...over } as unknown as Email;
}

function draw(phone = false): void {
  flushSync(() => root.render(<InboxBlocks openId={null} onOpen={onOpen} phone={phone} now={NOW} />));
}

const block = (id: string): HTMLElement => host.querySelector<HTMLElement>(`[data-block="${id}"]`)!;
const names = (): Array<string | null> => Array.from(host.querySelectorAll("h2")).map((h) => h.textContent);
const button = (within: HTMLElement, label: string): HTMLButtonElement => within.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
const click = (el: HTMLElement): void => flushSync(() => el.click());
const running = (): string[] => (showSearchBlocks.mock.calls.at(-1)?.[0] as Array<{ id: string }>).map((b) => b.id);

beforeEach(() => {
  vi.clearAllMocks();
  max = 5;
  store = new MailStore(null);
  store.setDeskSummary({ scope: null, threshold: 0.5, rows: [], state: "1", allMail: null });
  arrange.mockImplementation(async (changes: Record<string, Partial<SavedSearch>>) => {
    store.putSavedSearches(Object.values(store.getState().savedSearches).map((s) => ({ ...s, ...changes[s.id] })));
    return true;
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("a block", () => {
  it("shows its name as a link to the results, the count and the messages", () => {
    store.putSavedSearches([saved("a", 0)]);
    store.putEmails([mail("m1", { keywords: {} }), mail("m2")]);
    answer("a", { ids: ["m1", "m2"], total: 12 });
    draw();
    expect(block("a").querySelector("h2 a")?.getAttribute("href")).toBe("#/search/from%3Aa");
    expect(block("a").querySelector(".inbox-block-count")?.textContent).toBe("12 messages");
    const rows = Array.from(block("a").querySelectorAll<HTMLElement>(".inbox-block-row"));
    expect(rows.map((r) => r.textContent?.trim().replace(/\s+/g, " "))).toEqual(["Unread Ada Subject m1 Yest.", "Ada Subject m2 Yest."]);
    click(rows[1]!);
    expect(onOpen).toHaveBeenCalledWith("m2");
  });

  it("says that a count is a lower bound", () => {
    store.putSavedSearches([saved("a", 0)]);
    answer("a", { total: 500, searchCapped: 500 });
    draw();
    expect(block("a").querySelector(".inbox-block-count")?.textContent).toBe("at least 500 messages");
  });

  it("shows why a search could not run, and never that nothing was found", () => {
    store.putSavedSearches([saved("a", 0)]);
    answer("a", { error: "a bracket is not closed" });
    draw();
    expect(block("a").querySelector('[role="alert"]')?.textContent).toContain("a bracket is not closed");
    expect(host.textContent).not.toContain("No messages match");
    expect(block("a").querySelector(".inbox-block-count")).toBeNull();
    // Its contact group was renamed (#523): in words, not the server's.
    answer("a", { error: "jmap: invalidArguments", noGroup: "Fam\u202eily" });
    draw();
    expect(block("a").querySelector('[role="alert"]')?.textContent).toBe("There is no contact group named “Family”. It may have been renamed or deleted.");
  });

  it("does not show the answer to the text it had before it was edited", () => {
    store.putSavedSearches([saved("a", 0, { query: "from:new" })]);
    store.putEmails([mail("m1")]);
    answer("a", { ids: ["m1"], total: 1 });
    draw();
    expect(block("a").textContent).toContain("Searching…");
    expect(block("a").textContent).not.toContain("Subject m1");
  });

  it("is absent when no saved search is shown in the Inbox", () => {
    store.putSavedSearches([saved("a", 0, { showInInbox: false })]);
    draw();
    expect(host.childElementCount).toBe(0);
    expect(showSearchBlocks).not.toHaveBeenCalled();
  });
});

describe("which ones run", () => {
  it("runs the open ones in order, and none after the Inbox is left", () => {
    store.putSavedSearches([saved("b", 1), saved("a", 0), saved("c", 2, { isInboxCollapsed: true })]);
    draw();
    expect(running()).toEqual(["a", "b"]);
    flushSync(() => root.render(null));
    expect(running()).toEqual([]);
  });

  it("waits until the Inbox has loaded", () => {
    store = new MailStore(null);
    store.putSavedSearches([saved("a", 0)]);
    draw();
    expect(running()).toEqual([]);
  });
});

describe("arranging", () => {
  beforeEach(() => store.putSavedSearches([saved("a", 0), saved("b", 1), saved("c", 2)]));

  it("folds one for every device", () => {
    draw();
    click(button(block("b"), "Messages of Name b"));
    draw();
    expect(arrange).toHaveBeenCalledWith({ b: { isInboxCollapsed: true } });
    expect(button(block("b"), "Messages of Name b").getAttribute("aria-expanded")).toBe("false");
    expect(running()).toEqual(["a", "c"]);
  });

  it("moves one, says so, and keeps the focus on its button", () => {
    draw();
    button(block("c"), "Move Name c earlier").focus();
    click(button(block("c"), "Move Name c earlier"));
    draw();
    expect(names()).toEqual(["Name a", "Name c", "Name b"]);
    expect(host.querySelector('[role="status"]')?.textContent).toBe("Name c is now number 2 of 3.");
    expect(document.activeElement).toBe(button(block("c"), "Move Name c earlier"));
    // At the end that button is off, and the other one takes the focus.
    click(button(block("c"), "Move Name c earlier"));
    draw();
    expect(names()).toEqual(["Name c", "Name a", "Name b"]);
    expect(document.activeElement).toBe(button(block("c"), "Move Name c later"));
  });

  it("moves one by dragging it onto another, and ignores anything else dropped there", () => {
    draw();
    const types: string[] = [];
    const transfer = { setData: (type: string) => types.push(type), types, effectAllowed: "" };
    /** Whether the event was taken. */
    const fire = (el: Element, type: string): boolean =>
      flushSync(() => {
        const ev = new Event(type, { bubbles: true, cancelable: true });
        Object.assign(ev, { dataTransfer: transfer });
        return !el.dispatchEvent(ev);
      });
    expect(fire(block("a"), "dragover")).toBe(false);
    fire(block("a"), "drop");
    expect(arrange).not.toHaveBeenCalled();
    fire(block("a").querySelector(".inbox-block-head")!, "dragstart");
    expect(fire(block("c"), "dragover")).toBe(true);
    fire(block("c"), "drop");
    draw();
    expect(names()).toEqual(["Name b", "Name c", "Name a"]);
  });

  it("takes one out, moves the focus on, and offers to put it back where it was", async () => {
    draw();
    click(button(block("b"), "Take Name b out of the Inbox"));
    draw();
    expect(names()).toEqual(["Name a", "Name c"]);
    expect(document.activeElement).toBe(block("c").querySelector("h2 a"));
    await Promise.resolve();
    const [, undo] = offerUndo.mock.calls[0] as [string, () => Promise<boolean>];
    await undo();
    draw();
    expect(names()).toEqual(["Name a", "Name b", "Name c"]);
  });
});

describe("on a phone", () => {
  it("shows the name and count, and opens the messages for this visit only", () => {
    store.putSavedSearches([saved("a", 0), saved("b", 1, { isInboxCollapsed: true })]);
    store.putEmails([mail("m1")]);
    answer("a", { ids: ["m1"], total: 1 });
    draw(true);
    expect(block("a").textContent).toContain("1 message");
    expect(host.textContent).not.toContain("Subject m1");
    expect(running()).toEqual(["a"]);
    click(button(block("a"), "Messages of Name a"));
    click(button(block("b"), "Messages of Name b"));
    expect(block("a").textContent).toContain("Subject m1");
    expect(running()).toEqual(["a", "b"]);
    expect(arrange).not.toHaveBeenCalled();
  });
});

describe("the checkbox", () => {
  const box = (already = false): HTMLInputElement | null => {
    flushSync(() => root.render(<ShowInInbox checked={already} already={already} onChange={() => {}} />));
    return host.querySelector("input");
  };
  it("is off, with the reason, when the Inbox is full, except for one that is there", () => {
    store.putSavedSearches(["a", "b", "c", "d", "e"].map((id, i) => saved(id, i)));
    expect(box()?.disabled).toBe(true);
    expect(host.textContent).toContain("already shows 5 searches");
    expect(box(true)?.disabled).toBe(false);
  });
  it("is absent on a server that cannot show any", () => {
    max = 0;
    expect(box()).toBeNull();
  });
});
