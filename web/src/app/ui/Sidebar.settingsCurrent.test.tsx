// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// SETTINGS IS A PLACE IN THE RAIL (v1.105 beta 4). It draws in the content area beside
// this sidebar, so the sidebar has to (a) be there, (b) mark SETTINGS as where you are
// and nothing else — the list underneath keeps its view in the store, and a rail that
// marked both Settings and the folder you came from would be wrong in the one way a
// current-page marker can be — and (c) leave Settings with one click on any entry.
// The real Sidebar is mounted over a real MailStore; only the route and the network are
// stand-ins.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useSyncExternalStore } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Route } from "../../core/routes";
import { MailStore } from "@mailroom/client-core/sync";

const store = new MailStore(null);
let current: Route = { page: "settings", section: null };

vi.mock("../state", () => ({
  useApp: () => ({
    actions: new Proxy({}, { get: () => vi.fn(async () => {}) }),
    sync: { loadEmails: async () => ({ notFound: [], failed: false }) },
    store,
    pushToast: () => 1,
    offerUndo: () => {},
  }),
  useMailState: () => useSyncExternalStore(store.subscribe, store.getState),
}));
vi.mock("../routing", () => ({
  useRoute: () => current,
  // The list underneath: Sent, which is what the rail would mark if it did not know better.
  useListRoute: () => ({ page: "view", view: { kind: "role", role: "sent" } }),
}));
vi.mock("./useAccounts", () => ({ useAccounts: () => ({ accounts: [] }) }));
vi.mock("./AccountSwitcher", () => ({ AccountSwitcher: () => null }));

import { Sidebar } from "./Sidebar";

let root: Root;
const navigated: Route[] = [];
beforeEach(() => {
  navigated.length = 0;
  store.setSession({ capabilities: {} } as never, "U1");
  const host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
  flushSync(() =>
    root.render(
      <Sidebar
        view={{ kind: "role", role: "sent" }}
        onNavigate={(r) => navigated.push(r)}
        onCompose={() => {}}
        dragIds={[]}
        showSwitcher={false}
      />,
    ),
  );
});
afterEach(() => flushSync(() => root.unmount()));

const labelOf = (el: Element): string => el.querySelector(".nav-item-label")?.textContent ?? el.textContent ?? "";

describe("the rail beside Settings", () => {
  it("is on screen and marks Settings as the current place, and only Settings", () => {
    expect(document.querySelector(".sidebar")).not.toBeNull();
    const marked = [...document.querySelectorAll('[aria-current="page"]')].map(labelOf);
    expect(marked).toEqual(["Settings"]);
  });

  it("one click on another entry leaves Settings for it", () => {
    const inbox = [...document.querySelectorAll<HTMLElement>("button.nav-item")].find((b) => labelOf(b) === "Inbox");
    expect(inbox).toBeDefined();
    flushSync(() => inbox!.click());
    expect(navigated).toHaveLength(1);
    expect(navigated[0]!.page).not.toBe("settings");
  });

  it("negative control: on the inbox the rail marks the inbox and not Settings", () => {
    current = { page: "inbox", tab: null };
    flushSync(() =>
      root.render(
        <Sidebar view={{ kind: "role", role: "sent" }} onNavigate={() => {}} onCompose={() => {}} dragIds={[]} showSwitcher={false} />,
      ),
    );
    const marked = [...document.querySelectorAll('[aria-current="page"]')].map(labelOf);
    expect(marked).not.toContain("Settings");
    expect(marked.length).toBeGreaterThan(0);
    current = { page: "settings", section: null };
  });
});
