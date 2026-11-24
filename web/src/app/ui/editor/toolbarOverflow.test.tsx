// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE COMPOSER'S FORMATTING BAR IS ONE ROW AT ANY WIDTH (#162). It used to wrap onto
// as many as thirty lines. Now: Text style, Bold, Italic, Underline, the lists,
// quote, link and More; when the row is too narrow the RIGHTMOST primary controls
// move into More (in the same order, ahead of More's own items) and nothing wraps.
// jsdom does no layout, so widths are stood in for: every control is 40 px wide and
// the bar is `barWidth`. What is under test is the DECISION; the real widths, and
// the fact that it never wraps, are measured in a browser by scripts/a11y-check.cjs.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { act } from "react";
import { button, click, mountEditor } from "./editorTestkit";
import type { Mounted } from "./editorTestkit";

let m: Mounted | null = null;
let barWidth = 1000;
const observers: Array<() => void> = [];
const realRO = globalThis.ResizeObserver;
const realRect = HTMLElement.prototype.getBoundingClientRect;
const realClient = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");

beforeEach(() => {
  observers.length = 0;
  globalThis.ResizeObserver = class {
    constructor(cb: () => void) {
      observers.push(cb);
    }
    observe(): void {}
    disconnect(): void {}
    unobserve(): void {}
  } as unknown as typeof ResizeObserver;
  HTMLElement.prototype.getBoundingClientRect = function (this: HTMLElement) {
    const w = this.hasAttribute("data-tool") ? 40 : 0;
    return { width: w, height: 30, top: 0, left: 0, right: w, bottom: 30, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  };
  Object.defineProperty(HTMLElement.prototype, "clientWidth", {
    configurable: true,
    get(this: HTMLElement) {
      return this.getAttribute("role") === "toolbar" ? barWidth : 0;
    },
  });
});

afterEach(async () => {
  await m?.unmount();
  m = null;
  globalThis.ResizeObserver = realRO;
  HTMLElement.prototype.getBoundingClientRect = realRect;
  if (realClient) Object.defineProperty(HTMLElement.prototype, "clientWidth", realClient);
});

const onBar = (mm: Mounted): string[] =>
  Array.from(mm.host.querySelectorAll<HTMLElement>(".editor-toolbar .editor-tool")).map((b) => b.getAttribute("aria-label")!);

const moreItems = async (mm: Mounted): Promise<string[]> => {
  if (!mm.host.querySelector('[role="menu"]')) await click(mm.host.querySelector<HTMLElement>('button[data-tool="more"]')!);
  return Array.from(mm.host.querySelectorAll<HTMLElement>('[role^="menuitem"]')).map((i) => i.getAttribute("aria-label")!);
};

const resize = async (w: number): Promise<void> => {
  barWidth = w;
  await act(async () => observers.forEach((cb) => cb()));
};

const PRIMARY = ["Bold", "Italic", "Underline", "Bulleted list", "Numbered list", "Block quote", "Insert link"];
// The design's seven, then the controls that existed before the one-row bar.
const MORE_OWN = [
  "Strikethrough", "Inline code", "Subscript", "Superscript", "Insert image", "Insert table", "Clear formatting",
];

describe("the composer's formatting bar", () => {
  it("has Text style, the seven primary controls and More on the bar when there is room, and More holds the rest", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>x</p>");
    expect(onBar(m)).toEqual(["Text style", ...PRIMARY, "More formatting options"]);
    const items = await moreItems(m);
    expect(items.slice(0, MORE_OWN.length)).toEqual(MORE_OWN);
    for (const p of PRIMARY) expect(items).not.toContain(p);
  });

  it("moves the RIGHTMOST primary controls into More, in order, ahead of its own items, when the bar is short", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>x</p>");
    await resize(200); // Text style 40, More 40: room for three of the seven
    expect(onBar(m)).toEqual(["Text style", "Bold", "Italic", "Underline", "More formatting options"]);
    const items = await moreItems(m);
    expect(items.slice(0, 4)).toEqual(["Bulleted list", "Numbered list", "Block quote", "Insert link"]);
    expect(items.slice(4, 4 + MORE_OWN.length)).toEqual(MORE_OWN);
  });

  it("brings them back when the bar widens again, and never leaves the bar empty of Text style and More", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>x</p>");
    await resize(60);
    expect(onBar(m)).toEqual(["Text style", "More formatting options"]);
    await resize(1000);
    expect(onBar(m)).toEqual(["Text style", ...PRIMARY, "More formatting options"]);
  });

  it("a control that moved into More still works from there (Bold, as a checkbox that says it is on)", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>hello</p>");
    await resize(60);
    await act(async () => {
      m!.editor.commands.selectAll();
    });
    const item = button(m, "Bold");
    expect(item.getAttribute("role")).toBe("menuitemcheckbox");
    expect(item.getAttribute("aria-checked")).toBe("false");
    await click(item);
    expect(m.html()).toBe("<p><strong>hello</strong></p>");
    expect(button(m, "Bold").getAttribute("aria-checked")).toBe("true");
  });

  it("Clear formatting removes marks and returns blocks to paragraphs", async () => {
    barWidth = 1000;
    m = await mountEditor('<blockquote><p><strong>hello</strong> <em>there</em></p></blockquote>');
    await act(async () => {
      m!.editor.commands.selectAll();
    });
    await click(button(m, "Clear formatting"));
    expect(m.html()).toBe("<p>hello there</p>");
  });

  it("the toolbar's arrow keys visit exactly what is on the bar, so More is last", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>x</p>");
    await resize(200);
    const tools = Array.from(m.host.querySelectorAll<HTMLElement>(".editor-toolbar .editor-tool"));
    expect(tools).toHaveLength(5);
    expect(tools.map((t) => t.tabIndex)).toEqual([0, -1, -1, -1, -1]);
    tools[0]!.focus();
    await act(async () => {
      tools[0]!.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true, cancelable: true }));
    });
    expect(document.activeElement).toBe(tools[4]);
    expect(tools[4]!.getAttribute("aria-haspopup")).toBe("menu");
  });

  it("More opens with ArrowDown from its button, and Escape closes it and returns focus to the button", async () => {
    barWidth = 1000;
    m = await mountEditor("<p>x</p>");
    const more = m.host.querySelector<HTMLElement>('button[data-tool="more"]')!;
    more.focus();
    await act(async () => {
      more.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true, cancelable: true }));
    });
    const menu = m.host.querySelector('[role="menu"]')!;
    expect(menu).not.toBeNull();
    expect(document.activeElement?.getAttribute("role")).toMatch(/^menuitem/);
    await act(async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(m.host.querySelector('[role="menu"]')).toBeNull();
    expect(document.activeElement).toBe(more);
  });
});
