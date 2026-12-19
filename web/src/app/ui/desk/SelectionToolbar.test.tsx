// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SELECTION TOOLBAR'S TWO IMPORTANCE VERBS (#392, after #921). "Mark as
// important" and "Not important" are both always on the bar, each with its word as
// its accessible name; a selection already on one side shows that verb pressed
// instead of hiding it.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { SelectionToolbar } from "./SelectionToolbar";

const onImportant = vi.fn();

let root: Root;
let host: HTMLElement;

function render(sides = { important: false, notImportant: false }): void {
  flushSync(() =>
    root.render(
      <SelectionToolbar
        count={2}
        areas={[]}
        refileOpen={false}
        onArchive={() => {}}
        onTray={() => {}}
        onMarkRead={() => {}}
        onMarkUnread={() => {}}
        onImportant={onImportant}
        onLabel={() => {}}
        onToggleRefile={() => {}}
        onRefile={() => {}}
        onClear={() => {}}
        sides={sides}
      />,
    ),
  );
}

function button(text: string): HTMLElement {
  const found = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === text);
  if (!found) throw new Error("no button " + text);
  return found;
}

function click(target: HTMLElement): void {
  flushSync(() => {
    target.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  });
}

beforeEach(() => {
  onImportant.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("SelectionToolbar importance verbs (#392)", () => {
  it("offers both verbs on the bar, out of More, each calling its own direction once", () => {
    render();
    const bar = Array.from(host.querySelectorAll(".desk-toolbar > button")).map((b) => b.textContent);
    expect(bar).toContain("Mark as important");
    expect(bar).toContain("Not important");
    click(button("Not important"));
    expect(onImportant).toHaveBeenLastCalledWith(false);
    click(button("Mark as important"));
    expect(onImportant).toHaveBeenLastCalledWith(true);
    expect(onImportant).toHaveBeenCalledTimes(2);
  });

  it("shows the verb a selection is already on as pressed, and keeps the other offered", () => {
    render({ important: true, notImportant: false });
    expect(button("Mark as important").getAttribute("aria-pressed")).toBe("true");
    expect(button("Not important").getAttribute("aria-pressed")).toBe("false");
    render({ important: false, notImportant: true });
    expect(button("Mark as important").getAttribute("aria-pressed")).toBe("false");
    expect(button("Not important").getAttribute("aria-pressed")).toBe("true");
  });

  it("gives each button an accessible name equal to its visible label", () => {
    render();
    for (const label of ["Mark as important", "Not important"]) {
      const b = button(label);
      // No aria-label override: the name IS the visible text.
      expect(b.hasAttribute("aria-label")).toBe(false);
      expect(b.textContent).toBe(label);
    }
  });
});

describe("SelectionToolbar keeps one row (#162)", () => {
  it("has Archive, In-tray, Re-file, the importance verbs, More and Clear on the bar, and the bulk actions in More", () => {
    render();
    const bar = Array.from(host.querySelectorAll(".desk-toolbar button")).map((b) => b.textContent);
    expect(bar).toEqual(["Archive", "In-tray", "Re-file ▾", "Mark as important", "Not important", "More ▾", "Clear"]);
    click(button("More ▾"));
    const items = Array.from(host.querySelectorAll('[role="menuitem"]')).map((b) => b.getAttribute("aria-label"));
    expect(items).toEqual(["Mark read", "Mark unread", "Label…"]);
  });

  it("Label is reached through More and opens the label menu", () => {
    const onLabel = vi.fn();
    flushSync(() =>
      root.render(
        <SelectionToolbar
          count={1}
          areas={[]}
          refileOpen={false}
          onArchive={() => {}}
          onTray={() => {}}
          onMarkRead={() => {}}
          onMarkUnread={() => {}}
          onImportant={() => {}}
          onLabel={onLabel}
          onToggleRefile={() => {}}
          onRefile={() => {}}
          onClear={() => {}}
          sides={{ important: false, notImportant: false }}
        />,
      ),
    );
    click(button("More ▾"));
    click(Array.from(host.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((b) => b.getAttribute("aria-label") === "Label…")!);
    expect(onLabel).toHaveBeenCalledTimes(1);
  });
});
