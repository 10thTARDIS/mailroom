// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SELECTION TOOLBAR'S IMPORTANCE BUTTON (#921). The label names the verb
// the bar is about to do: "Mark as important" while the selection is not all
// important, and "Not important" only when every selected message already is
// — so the bar can never offer to un-mark a selection it was built to mark.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { SelectionToolbar } from "./SelectionToolbar";

const onImportant = vi.fn();

let root: Root;
let host: HTMLElement;

function render(allImportant: boolean): void {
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
        allImportant={allImportant}
      />,
    ),
  );
}

function button(text: string): HTMLElement {
  const found = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === text);
  if (!found) throw new Error("no button " + text);
  return found;
}

/** The importance verb lives in More now (the less common bulk actions do). */
function item(text: string): HTMLElement {
  if (!host.querySelector('[role="menu"]')) click(button("More ▾"));
  const found = Array.from(host.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((b) => b.getAttribute("aria-label") === text);
  if (!found) throw new Error("no menu item " + text);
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

describe("SelectionToolbar importance button (#921)", () => {
  it("says 'Mark as important' while the selection is not all important, and the click invokes the verb once", () => {
    render(false);
    // Not on the bar: it is one of the less common bulk actions, in More.
    expect(host.querySelector(".desk-toolbar > button")?.textContent).not.toContain("important");
    expect(host.textContent).not.toContain("Not important");
    click(item("Mark as important"));
    expect(onImportant).toHaveBeenCalledTimes(1);
  });

  it("says 'Not important' — and not the other — when every selected message already is", () => {
    render(true);
    expect(host.textContent).not.toContain("Mark as important");
    click(item("Not important"));
    expect(onImportant).toHaveBeenCalledTimes(1);
  });
});

describe("SelectionToolbar keeps one row (#162)", () => {
  it("has Archive, In-tray, Re-file, More and Clear on the bar, and the bulk actions in More", () => {
    render(false);
    const bar = Array.from(host.querySelectorAll(".desk-toolbar button")).map((b) => b.textContent);
    expect(bar).toEqual(["Archive", "In-tray", "Re-file ▾", "More ▾", "Clear"]);
    click(button("More ▾"));
    const items = Array.from(host.querySelectorAll('[role="menuitem"]')).map((b) => b.getAttribute("aria-label"));
    expect(items).toEqual(["Mark read", "Mark unread", "Mark as important", "Label…"]);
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
          allImportant={false}
        />,
      ),
    );
    click(button("More ▾"));
    click(Array.from(host.querySelectorAll<HTMLElement>('[role="menuitem"]')).find((b) => b.getAttribute("aria-label") === "Label…")!);
    expect(onLabel).toHaveBeenCalledTimes(1);
  });
});
