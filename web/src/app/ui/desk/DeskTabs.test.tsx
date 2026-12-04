// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The tab row (#151): a real tablist with one tab stop, arrow-key navigation
// that selects and moves focus, a name on every tab that says what the count
// counts, and a dimmed state that never removes the tab.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { DESK_PANEL_ID, DeskTabs, deskTabId } from "./DeskTabs";
import type { TabSpec } from "./tabModel";

const TABS: TabSpec[] = [
  { id: "all", areaId: null, name: "All", count: 7, drawer: 2, dimmed: false },
  { id: "A", areaId: "A", name: "Family", count: 3, drawer: 2, dimmed: false },
  { id: "B", areaId: "B", name: "Bills", count: 4, drawer: 0, dimmed: false },
  { id: "C", areaId: "C", name: "Receipts", count: 0, drawer: 0, dimmed: true },
];

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

/** A controlled mount: the route is the truth, so a selection re-renders it. */
function mount(selected = "all") {
  const onSelect = vi.fn();
  const render = (sel: string): void =>
    flushSync(() =>
      root.render(
        <DeskTabs
          tabs={TABS}
          selected={sel}
          onSelect={(id) => {
            onSelect(id);
            render(id);
          }}
        />,
      ),
    );
  render(selected);
  return { onSelect };
}

const tab = (id: string): HTMLButtonElement =>
  document.getElementById(deskTabId(id)) as HTMLButtonElement;

const press = (el: Element, key: string): void => {
  flushSync(() => {
    el.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
  });
};

describe("DeskTabs", () => {
  it("is a tablist with one tab per entry, All first, each controlling the panel", () => {
    mount();
    const list = host.querySelector("[role=tablist]");
    expect(list).not.toBeNull();
    const tabs = [...host.querySelectorAll("[role=tab]")];
    expect(tabs.map((el) => el.firstChild?.textContent)).toEqual([
      "All",
      "Family",
      "Bills",
      "Receipts",
    ]);
    for (const el of tabs) expect(el.getAttribute("aria-controls")).toBe(DESK_PANEL_ID);
  });

  it("marks exactly the selected tab, and makes only it a tab stop (roving tabindex)", () => {
    mount("A");
    const selected = [...host.querySelectorAll("[role=tab]")].map((el) => el.getAttribute("aria-selected"));
    expect(selected).toEqual(["false", "true", "false", "false"]);
    const stops = [...host.querySelectorAll("[role=tab]")].map((el) => el.getAttribute("tabindex"));
    expect(stops).toEqual(["-1", "0", "-1", "-1"]);
  });

  it("names every tab for what its count counts, with the visible words inside the name", () => {
    mount();
    expect(tab("A").getAttribute("aria-label")).toBe("Family, 3 to review");
    // WCAG 2.5.3: what is printed ("Family 3") must be inside the name.
    expect(tab("A").textContent).toBe("Family 3");
  });

  it("clicking selects", () => {
    const { onSelect } = mount();
    flushSync(() => tab("B").click());
    expect(onSelect).toHaveBeenCalledWith("B");
  });

  it("arrow keys select the neighbour AND move focus to it", () => {
    const { onSelect } = mount("all");
    tab("all").focus();
    press(tab("all"), "ArrowRight");
    expect(onSelect).toHaveBeenLastCalledWith("A");
    expect(document.activeElement).toBe(tab("A"));
    press(tab("A"), "ArrowRight");
    expect(document.activeElement).toBe(tab("B"));
    press(tab("B"), "ArrowLeft");
    expect(document.activeElement).toBe(tab("A"));
  });

  it("Home and End go to the ends; the arrows stop there rather than wrapping", () => {
    const { onSelect } = mount("A");
    press(tab("A"), "End");
    expect(onSelect).toHaveBeenLastCalledWith("C");
    onSelect.mockClear();
    press(tab("C"), "ArrowRight");
    expect(onSelect).not.toHaveBeenCalled();
    press(tab("C"), "Home");
    expect(onSelect).toHaveBeenLastCalledWith("all");
    onSelect.mockClear();
    press(tab("all"), "ArrowLeft");
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("keeps the arrow keys from reaching the list's own handlers", () => {
    mount("all");
    const outer = vi.fn();
    // On the document, ABOVE React's own root: stopPropagation has to be what
    // keeps the shell's window-level chain from also acting on the key.
    document.addEventListener("keydown", outer);
    press(tab("all"), "ArrowRight");
    document.removeEventListener("keydown", outer);
    expect(outer).not.toHaveBeenCalled();
  });

  it("draws an empty area DIMMED and still reachable", () => {
    mount();
    expect(tab("C").classList.contains("is-dimmed")).toBe(true);
    expect(tab("B").classList.contains("is-dimmed")).toBe(false);
    // Present in the row, selectable, and named like any other tab.
    expect(tab("C")).not.toBeNull();
    expect(tab("C").getAttribute("aria-label")).toBe("Receipts, 0 to review");
    press(tab("B"), "End");
    expect(document.activeElement).toBe(tab("C"));
  });
});
