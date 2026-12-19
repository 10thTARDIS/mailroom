// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE READING TOOLBAR'S SET NEVER CHANGES (#162). Archive, In-tray, Snooze, Reply and
// Reply all are on the bar at every width, in that order; when the pane is short of
// room their WORDS become icons (aria-label + tooltip) instead of the buttons moving
// into More, and More holds the same items whatever the width. This replaces the old
// squeeze test, which pinned the opposite (Reply all and Mute moved into More below
// about 640 px).
//
// jsdom does no layout, so the row's width is stood in for: the labelled row needs
// 560 px (each of the 7 elements 80 px) and the pane gives it `paneWidth`. What is
// under test is the DECISION. The real widths are measured by scripts/a11y-check.cjs.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { PaneToolbar } from "./PaneToolbar";

let host: HTMLDivElement;
let root: Root;
let paneWidth = 1000;
const observers: Array<() => void> = [];
const realRO = globalThis.ResizeObserver;
const realScroll = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollWidth");
const realClient = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  observers.length = 0;
  globalThis.ResizeObserver = class {
    constructor(cb: () => void) {
      observers.push(cb);
    }
    observe(): void {}
    disconnect(): void {}
    unobserve(): void {}
  } as unknown as typeof ResizeObserver;
  Object.defineProperty(HTMLElement.prototype, "clientWidth", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "toolbar" ? paneWidth : 0;
    },
  });
  Object.defineProperty(HTMLElement.prototype, "scrollWidth", {
    configurable: true,
    get(this: HTMLElement) {
      if (this.getAttribute("role") !== "toolbar") return 0;
      // Labelled buttons are 80 px, icon-only ones 40 px.
      const row = this;
      const buttons = row.querySelectorAll(":scope > button, :scope > .pane-more > button");
      let w = 0;
      buttons.forEach((b) => {
        w += b.classList.contains("is-icon") ? 40 : 80;
      });
      return Math.max(paneWidth, w);
    },
  });
});

afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  globalThis.ResizeObserver = realRO;
  if (realScroll) Object.defineProperty(HTMLElement.prototype, "scrollWidth", realScroll);
  if (realClient) Object.defineProperty(HTMLElement.prototype, "clientWidth", realClient);
});

function render(): void {
  flushSync(() =>
    root.render(
      <PaneToolbar
        inTray={false}
        muted={false}
        snoozed={false}
        onBack={vi.fn()}
        onArchive={vi.fn()}
        onTray={vi.fn()}
        onSnooze={vi.fn()}
        onMute={vi.fn()}
        onReply={vi.fn()}
        onReplyAll={vi.fn()}
        important={false}
        onImportant={vi.fn()}
        menu={[{ key: "trash", label: "Delete", onSelect: vi.fn() }]}
      />,
    ),
  );
}

/** The seven fixed actions, by accessible name (aria-label when the words have gone). */
function bar(): string[] {
  const row = host.querySelector('[role="toolbar"]');
  return [...(row?.querySelectorAll<HTMLButtonElement>(":scope > button:not(.pane-back)") ?? [])].map(
    (b) => b.getAttribute("aria-label") ?? (b.textContent ?? "").trim(),
  );
}

function more(): string[] {
  const b = host.querySelector<HTMLButtonElement>('.pane-more > button[aria-haspopup="menu"]');
  flushSync(() => b?.click());
  const out = [...host.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].map((i) => (i.textContent ?? "").trim());
  flushSync(() => b?.click());
  return out;
}

const resize = (w: number): void => {
  paneWidth = w;
  flushSync(() => observers.forEach((cb) => cb()));
};

const FIXED = ["Archive", "In-tray", "Snooze", "Mark as important", "Not important", "Reply", "Reply all"];

describe("PaneToolbar: the seven actions are always on the bar", () => {
  it("shows words, and the fixed set in the fixed order, when there is room", () => {
    paneWidth = 1000;
    render();
    expect(bar().slice(0, 7)).toEqual(FIXED);
    expect(host.querySelector(".thread-toolbar")?.classList.contains("is-icons")).toBe(false);
  });

  it("keeps the same seven, in the same order, as icons with names and tooltips when it is short", () => {
    for (const w of [500, 300, 200]) {
      paneWidth = w;
      render();
      expect(bar().slice(0, 7)).toEqual(FIXED);
    }
    paneWidth = 500;
    render();
    const row = host.querySelector(".thread-toolbar");
    expect(row?.classList.contains("is-icons")).toBe(true);
    const buttons = [...(row?.querySelectorAll<HTMLButtonElement>(":scope > button.is-icon") ?? [])];
    expect(buttons).toHaveLength(7);
    for (const b of buttons) {
      expect(b.getAttribute("title")).toBe(b.getAttribute("aria-label"));
      expect(b.textContent).toBe("");
    }
  });

  it("has no is-squeezed form, and More holds the same items at every width", () => {
    paneWidth = 1000;
    render();
    const wide = more();
    resize(500);
    expect(host.querySelector(".thread-toolbar")?.classList.contains("is-squeezed")).toBe(false);
    expect(bar().slice(0, 7)).toEqual(FIXED);
    expect(more()).toEqual(wide);
    expect(wide).toEqual(["Mute conversation", "Delete"]);
  });

  it("gets its words back when the row is wide enough for them again, without flapping", () => {
    paneWidth = 500;
    render();
    expect(host.querySelector(".thread-toolbar")?.classList.contains("is-icons")).toBe(true);
    resize(700); // the labelled form needs 720 (back, seven actions, More at 80 each)
    expect(host.querySelector(".thread-toolbar")?.classList.contains("is-icons")).toBe(true);
    resize(800);
    expect(host.querySelector(".thread-toolbar")?.classList.contains("is-icons")).toBe(false);
  });
});
