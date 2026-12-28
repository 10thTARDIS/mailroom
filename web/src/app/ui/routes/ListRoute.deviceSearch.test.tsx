// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// A search that was answered from the mail on this device says so (the engine's part is in
// client-core: sync.deviceSearch.test.ts).

import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { MailStore, viewKey } from "@mailroom/client-core/sync";
import type { ListState, View } from "@mailroom/client-core/sync";
import type { Email } from "@mailroom/client-core/jmap";

const store = new MailStore(null);
const view: View = { kind: "search", query: "invoice" };
const client = { findsByMeaning: () => false, aiProviders: () => [], aiHelp: () => null };
const actions = new Proxy({}, { get: () => vi.fn(async () => true) });
const sync = new Proxy({}, { get: () => vi.fn(async () => ({ notFound: [], failed: false })) });
const offerUndo = (): void => {};
const listKeys = { current: null };

vi.mock("../../state", () => ({
  useApp: () => ({ client, actions, sync, store, view, setView: () => {}, pushToast: () => 1, offerUndo }),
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

import { ListRoute } from "./ListRoute";
import { settle } from "../../../testing/settle";

let root: Root;
beforeEach(() => {
  store.setSession({ capabilities: {} } as never, "U1");
  store.putEmails([
    {
      id: "e1", blobId: "b", threadId: "t1", mailboxIds: {}, keywords: {}, labelIds: {}, size: 1,
      receivedAt: "2026-10-01T00:00:00Z", from: [{ name: "Ana", email: "ana@example.com" }],
      subject: "Your invoice", preview: "", hasAttachment: false,
    } as unknown as Email,
  ]);
  const app = document.createElement("div");
  document.body.replaceChildren(app);
  root = createRoot(app);
});
afterEach(() => flushSync(() => root.unmount()));

const show = async (patch: Partial<ListState>): Promise<string> => {
  store.setList({ key: viewKey(view), ids: ["e1"], total: 1, limit: 50, loading: false, error: null, fromDevice: true, onlyServer: [], ...patch });
  flushSync(() => root.render(<ListRoute />));
  await settle();
  return document.body.textContent ?? "";
};

it("says that there may be more than this device has", async () => {
  const text = await show({});
  expect(text).toContain("Your invoice");
  expect(text).toContain("Couldn't reach the server. These results are from the mail saved on this device");
});

it("says that the server has not answered yet", async () => {
  expect(await show({ loading: true })).toContain("The server hasn't answered yet.");
});

it("names what only the server can look for, and does not say that there is nothing", async () => {
  const text = await show({ ids: [], total: 0, onlyServer: ["about:", "area:"] });
  expect(text).toContain("Only the server can search with about:, area:.");
  expect(text).not.toContain("Nothing here");
});

it("says none of this about an answer of the server", async () => {
  const text = await show({ fromDevice: false });
  expect(text).toContain("Your invoice");
  expect(text).not.toMatch(/saved on this device|Only the server/);
});
