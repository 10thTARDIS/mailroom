// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A search by meaning in the real list (ADR-067): the rows that were found only by
// meaning say so, and the choice is there only when the server has it.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Email } from "@mailroom/client-core/jmap";
import { MailStore, viewKey } from "@mailroom/client-core/sync";
import type { View } from "@mailroom/client-core/sync";

const store = new MailStore(null);
const about: View = { kind: "search", query: 'about:"money I lent"' };
let view: View = about;
let on = true;
const noop = new Proxy({}, { get: () => vi.fn(async () => true) });

vi.mock("../../state", () => ({
  useApp: () => ({
    actions: noop, sync: noop, store, view, client: { aiProviders: () => null, findsByMeaning: () => on },
    setView: () => {}, pushToast: () => 1, offerUndo: () => {},
  }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../shellContext", () => ({
  useShell: () =>
    new Proxy(
      { paneLayout: "right", paneSplit: 0.5, railKeys: { current: null } },
      { get: (target, key) => (key in target ? target[key as keyof typeof target] : () => {}) },
    ),
}));
vi.mock("../PaneSplitter", () => ({ PaneSplitter: () => null }));
vi.mock("../ThreadPane", () => ({ ThreadPane: () => null }));
vi.mock("../CommandPalette", () => ({ CommandPalette: () => null }));

import { ListRoute } from "./ListRoute";
import { settle } from "../../../testing/settle";

function email(id: string): Email {
  return {
    id, blobId: "b", threadId: "t-" + id, mailboxIds: { in: true }, keywords: { $seen: true }, labelIds: {}, size: 1,
    receivedAt: "2026-01-01T00:00:00Z", from: [{ name: id, email: `${id}@example.com` }], subject: `Message ${id}`,
    preview: "", hasAttachment: false,
  } as unknown as Email;
}

describe("a list found by meaning", () => {
  let root: Root;
  const render = async (): Promise<void> => {
    const host = document.createElement("div");
    document.body.replaceChildren(host);
    root = createRoot(host);
    flushSync(() => root.render(<ListRoute />));
    await settle();
  };
  beforeEach(() => {
    on = true;
    view = about;
    store.setSession({ capabilities: {} } as never, "U1");
    store.putEmails([email("words"), email("meaning")]);
    store.setList({ key: viewKey(view), ids: ["words", "meaning"], foundByMeaning: ["meaning"], total: 2, limit: 50, loading: false, error: null });
  });
  afterEach(() => flushSync(() => root.unmount()));

  it("marks only what was found by meaning", async () => {
    await render();
    const tags = [...document.querySelectorAll(".tag-meaning")];
    expect(tags).toHaveLength(1);
    expect(tags[0]?.closest(".subject")?.textContent).toContain("Message meaning");
    expect(document.querySelector(".subject")?.textContent).toBe("Message words");
    expect(document.querySelector(".search-meaning-note")).not.toBeNull();
  });

  it("says when the contact group of a search is gone, and not that nothing was found", async () => {
    store.setList({ key: viewKey(view), ids: [], total: 0, limit: 50, loading: false, error: "jmap: invalidArguments", noGroup: "Family" });
    await render();
    expect(document.querySelector('.empty[role="alert"]')?.textContent).toBe("There is no contact group named “Family”. It may have been renamed or deleted.");
    expect(document.querySelectorAll(".empty")).toHaveLength(1);
  });

  it("offers the choice by what the server says", async () => {
    const names = (): string[] => [...document.querySelectorAll(".search-sort button")].map((b) => b.textContent ?? "");
    await render();
    expect(names()).toContain("By meaning");
    // Typed on a server without it, it still shows what the search is, and the way back.
    on = false;
    flushSync(() => root.unmount());
    await render();
    expect(names()).toContain("By meaning");
  });

  it("says what a list of messages like another one is", async () => {
    view = { kind: "search", query: "like:words" };
    store.setList({ key: viewKey(view), ids: ["words", "meaning"], foundByMeaning: ["meaning"], comparedByMeaning: 1234, total: 2, limit: 50, loading: false, error: null });
    await render();
    const note = document.querySelector(".search-meaning-note")?.textContent ?? "";
    expect(note).toContain("closest in meaning to “Message words”");
    expect(note).toContain((1234).toLocaleString());
    expect(document.querySelector(".search-sort")).toBeNull();
    // The rows are the ordinary ones, to be checked and moved together.
    expect(document.querySelectorAll('.messages input[type="checkbox"], .messages [role="checkbox"]').length).toBeGreaterThanOrEqual(2);
  });

  it("says why a message can't be compared", async () => {
    view = { kind: "search", query: "like:gone" };
    store.setList({ key: viewKey(view), ids: [], total: 0, limit: 50, loading: false, error: "jmap: invalidArguments", nothingToCompare: true });
    await render();
    expect(document.querySelector('.empty[role="alert"]')?.textContent).toContain("can't compare this message");
    expect(document.querySelectorAll(".empty")).toHaveLength(1);
    expect(document.querySelector(".search-meaning-note")).toBeNull();
  });
});
