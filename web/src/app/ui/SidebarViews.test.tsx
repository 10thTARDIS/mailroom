// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SIDEBAR'S "VIEWS" GROUP (#162): Unread, In-tray and Snoozed, using the routes
// and searches that already exist, folded by default, and remembered per device.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { viewKey } from "@mailroom/client-core/sync";
import type { Route } from "../../core/routes";
import { SidebarViews } from "./SidebarViews";

let host: HTMLDivElement;
let root: Root;
const store = new Map<string, string>();

beforeEach(() => {
  store.clear();
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => void store.set(k, v),
    removeItem: (k: string) => void store.delete(k),
  });
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

function render(onNavigate: (r: Route) => void = () => {}, over: Partial<Parameters<typeof SidebarViews>[0]> = {}): void {
  flushSync(() =>
    root.render(<SidebarViews active={null} scope={null} onTray={false} onNavigate={onNavigate} {...over} />),
  );
}
const toggle = (): HTMLButtonElement => host.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
const entries = (): string[] => Array.from(host.querySelectorAll(".nav-item")).map((b) => b.textContent ?? "");

describe("the Views group", () => {
  it("is collapsed by default, and named Views", () => {
    render();
    expect(toggle().textContent).toContain("Views");
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    expect(entries()).toEqual([]);
  });

  it("opens to Unread, In-tray and Snoozed, in that order", () => {
    render();
    flushSync(() => toggle().click());
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    expect(entries()).toEqual(["Unread", "In-tray", "Snoozed"]);
  });

  it("each entry goes to the route that already exists for it", () => {
    const go = vi.fn();
    render(go);
    flushSync(() => toggle().click());
    const buttons = Array.from(host.querySelectorAll<HTMLButtonElement>(".nav-item"));
    flushSync(() => buttons[0]!.click());
    flushSync(() => buttons[1]!.click());
    flushSync(() => buttons[2]!.click());
    expect(go.mock.calls.map((c) => (c[0] as Route).page)).toEqual(["view", "tray", "view"]);
    expect(viewKey((go.mock.calls[0]![0] as { view: never }).view)).toBe("unread");
    expect(viewKey((go.mock.calls[2]![0] as { view: never }).view)).toBe("snoozed");
  });

  it("carries the rail's account scope on the two list views", () => {
    const go = vi.fn();
    render(go, { scope: "01JB00000000000000000000A1" });
    flushSync(() => toggle().click());
    flushSync(() => host.querySelectorAll<HTMLButtonElement>(".nav-item")[0]!.click());
    expect((go.mock.calls[0]![0] as { acct?: string }).acct).toBe("01JB00000000000000000000A1");
  });

  it("marks the entry you are on", () => {
    render(() => {}, { active: viewKey({ kind: "snoozed" }) });
    flushSync(() => toggle().click());
    const cur = Array.from(host.querySelectorAll(".nav-item")).filter((b) => b.getAttribute("aria-current") === "page");
    expect(cur.map((b) => b.textContent)).toEqual(["Snoozed"]);
  });

  it("remembers per device: opened once, it is open on the next mount, and closing is remembered too", () => {
    render();
    flushSync(() => toggle().click());
    expect(store.get("mailroom.sidebar.viewsOpen")).toBe("1");
    flushSync(() => root.unmount());
    root = createRoot(host);
    render();
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    flushSync(() => toggle().click());
    expect(store.has("mailroom.sidebar.viewsOpen")).toBe(false);
    flushSync(() => root.unmount());
    root = createRoot(host);
    render();
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
  });
});
