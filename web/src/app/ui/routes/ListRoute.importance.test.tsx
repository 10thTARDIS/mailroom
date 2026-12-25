// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE TWO IMPORTANCE VERBS (#392), through the classic list.
//
// The route is mounted for real (real MailStore, real MessageList, real
// useListVerbs); only the network is a stand-in. `setImportant` applies the
// correction to the store the way MailActions.setImportant does, so Undo is
// checked on the resulting rows, and the ids it was SENT are recorded so the
// "only the rows that change" rule is read off what went over the wire.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Area, Email, Id, Label, Mailbox } from "@mailroom/client-core/jmap";
import { MailStore, effectiveEmail } from "@mailroom/client-core/sync";
import { viewKey } from "@mailroom/client-core/sync";
import type { View } from "@mailroom/client-core/sync";

const store = new MailStore(null);
const view: View = { kind: "role", role: "inbox" };

const eid = (i: number): string => `e${i}`;
/** e0 important, e1 not, e2 important, e3 not, e4 NEVER SCORED (no score at all).
 * Scores are realistic: isImportant is derived from priorityScore on the server,
 * and the verbs judge a row's side by its score (ui/importantVerb importanceSide). */
const server: Email[] = [];

const setImportant = vi.fn(async (ids: Id[], important: boolean) => {
  store.applyImportance(ids, important);
  return true;
});
const actions = new Proxy({ setImportant }, { get: (t, k) => (k in t ? t[k as keyof typeof t] : vi.fn(async () => true)) });
const sync = new Proxy({}, { get: () => vi.fn(async () => ({ notFound: [], failed: false })) });
const undos: Array<{ label: string; inverse: () => Promise<boolean> }> = [];
const offerUndo = (label: string, inverse: () => Promise<boolean>): void => void undos.push({ label, inverse });
const listKeys: { current: { handleVerb: (ev: KeyboardEvent) => boolean } | null } = { current: null };

vi.mock("../../state", () => ({
  useApp: () => ({ actions, sync, store, view, setView: () => {}, pushToast: () => 1, offerUndo }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({
  useShell: () =>
    new Proxy(
      { paneLayout: "right", paneSplit: 0.5, railKeys: { current: null }, listKeys },
      { get: (target, key) => (key in target ? target[key as keyof typeof target] : () => {}) },
    ),
}));
vi.mock("../PaneSplitter", () => ({ PaneSplitter: () => null }));
vi.mock("../ThreadPane", () => ({ ThreadPane: () => null }));
vi.mock("../CommandPalette", () => ({ CommandPalette: () => null }));

import { navigate } from "../../routing";
import { ListRoute } from "./ListRoute";

function email(i: number, important: boolean | undefined): Email {
  return {
    id: eid(i),
    blobId: "b",
    threadId: `t${i}`,
    mailboxIds: { "mb-in": true },
    keywords: { $seen: true },
    labelIds: {},
    size: 1,
    receivedAt: new Date(Date.UTC(2026, 9, 1) - i * 60_000).toISOString(),
    from: [{ name: `S${i}`, email: `s${i}@example.com` }],
    subject: `Message ${i}`,
    preview: "",
    hasAttachment: false,
    ...(important === undefined ? {} : { isImportant: important, priorityScore: important ? 0.9 : 0.2 }),
  } as unknown as Email;
}

const isImp = (id: Id): boolean => effectiveEmail(store.getState(), id)?.isImportant ?? false;

function seed(): void {
  store.setSession({ capabilities: {} } as never, "U1");
  store.putMailboxes(
    [{ id: "mb-in", accountId: "A1", name: "Inbox", parentId: null, role: "inbox", sortOrder: 0 }] as unknown as Mailbox[],
    true,
  );
  server.length = 0;
  server.push(email(0, true), email(1, false), email(2, true), email(3, false), email(4, undefined));
  store.putEmails(server);
  // The store is shared by every test here; an importance override left by the
  // previous test (an Undo really places e4 now) must not leak into the next.
  store.revertImportance(server.map((e) => e.id));
  store.setList({
    key: viewKey(view),
    ids: server.map((e) => e.id),
    total: server.length,
    limit: server.length,
    loading: false,
    error: null,
    searchUnavailable: false,
    epoch: 0,
  });
}

const settle = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));
async function click(el: Element): Promise<void> {
  flushSync(() => {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
  await settle();
}
const bar = (text: string): HTMLButtonElement => {
  const found = [...document.querySelectorAll<HTMLButtonElement>(".list-toolbar button")].find((n) => n.textContent?.trim() === text);
  if (!found) throw new Error(`no toolbar button ${text}`);
  return found;
};
const press = async (key: string): Promise<void> => {
  flushSync(() => void listKeys.current?.handleVerb(new KeyboardEvent("keydown", { key, cancelable: true })));
  await settle();
};

describe("Mark as important / Not important in the classic list (#392)", () => {
  let root: Root;
  beforeEach(async () => {
    undos.length = 0;
    setImportant.mockClear();
    window.sessionStorage.clear();
    seed();
    navigate({ page: "inbox", tab: null }, { replace: true });
    const app = document.createElement("div");
    document.body.replaceChildren(app);
    root = createRoot(app);
    flushSync(() => root.render(<ListRoute />));
    await settle();
  });
  afterEach(() => {
    flushSync(() => root.unmount());
  });

  const selectPage = async (): Promise<void> => {
    await click(document.querySelector('input[aria-label="Select all"], .list-toolbar input[type=checkbox]') as Element);
  };

  it("a mixed selection marked Not important sends only the important rows, and Undo restores exactly those", async () => {
    await selectPage();
    await click(bar("Not important"));
    // e0 and e2 were important, and e4 (never scored) has no side, so it is
    // placed too. e1 and e3 are already not important.
    expect(setImportant).toHaveBeenCalledTimes(1);
    expect(setImportant.mock.calls[0]).toEqual([[eid(0), eid(2), eid(4)], false]);
    expect([0, 1, 2, 3, 4].map((i) => isImp(eid(i)))).toEqual([false, false, false, false, false]);
    expect(undos).toHaveLength(1);
    expect(undos[0]!.label).toBe("Marked 3 as not important");
    await undos[0]!.inverse();
    // NEGATIVE CONTROL: Undo sent back the same three rows only. A row that was
    // already not important (e1, e3) must not be flipped to important.
    expect(setImportant.mock.calls[1]).toEqual([[eid(0), eid(2), eid(4)], true]);
    expect([0, 1, 2, 3].map((i) => isImp(eid(i)))).toEqual([true, false, true, false]);
  });

  it("Mark as important on the same mixed selection sends only the rows that are not important", async () => {
    await selectPage();
    await click(bar("Mark as important"));
    expect(setImportant.mock.calls[0]).toEqual([[eid(1), eid(3), eid(4)], true]);
    await undos[0]!.inverse();
    expect(setImportant.mock.calls[1]).toEqual([[eid(1), eid(3), eid(4)], false]);
    expect([0, 1, 2, 3, 4].map((i) => isImp(eid(i)))).toEqual([true, false, true, false, false]);
  });

  it("a never-scored message can be marked Not important, and the button is offered, not hidden", async () => {
    // Select e4 alone (the last row's checkbox).
    const boxes = [...document.querySelectorAll<HTMLInputElement>('.message-list input[type="checkbox"], #messages input[type="checkbox"]')];
    const row4 = boxes.find((b) => (b.getAttribute("aria-label") ?? "").includes("Message 4")) ?? boxes[boxes.length - 1]!;
    await click(row4);
    // A never-scored message is on NEITHER side: neither verb is pressed.
    expect(bar("Not important").getAttribute("aria-pressed")).toBe("false");
    expect(bar("Mark as important").getAttribute("aria-pressed")).toBe("false");
    // Pressing Not important places it (the rc.1 retest: it used to send nothing).
    await click(bar("Not important"));
    expect(setImportant.mock.calls[0]).toEqual([[eid(4)], false]);
    expect(undos).toHaveLength(1);
  });

  it("the keys: ! marks important, n marks not important, each with its own Undo", async () => {
    await selectPage();
    await press("n");
    expect(setImportant.mock.calls[0]).toEqual([[eid(0), eid(2), eid(4)], false]);
    await press("!");
    // After n every row is not important, so ! sends all five.
    expect(setImportant.mock.calls[1]).toEqual([server.map((e) => e.id), true]);
    expect(undos.map((u) => u.label)).toEqual(["Marked 3 as not important", "Marked 5 as important"]);
  });
});
