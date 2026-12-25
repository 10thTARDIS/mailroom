// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SHORTCUT SHEET IS GROUPED (#162): Moving around, Acting on mail, Writing, The
// desk — the same four, in the same order, as docs/guide/keyboard-shortcuts.md. A
// key added to the sheet has to choose a group; one that was in the flat list before
// is still somewhere.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { ShortcutsHelp, shortcutGroups } from "./ShortcutsHelp";
import { applyShortcuts } from "./shortcuts";

const guides = import.meta.glob("../../../../docs/guide/keyboard-shortcuts.md", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("the shortcut sheet", () => {
  it("has the four groups, named and ordered as the guide has them", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const headings = Array.from(host.querySelectorAll("h3")).map((h) => h.textContent);
    expect(headings).toEqual(["Moving around", "Acting on mail", "Writing", "Inbox"]);
    const guide = Object.values(guides)[0] ?? "";
    expect(guide.length).toBeGreaterThan(100); // the guide was really read
    const guideHeadings = Array.from(guide.matchAll(/^## (.+)$/gm)).map((m) => m[1]);
    expect(guideHeadings.slice(0, 4)).toEqual(headings);
  });

  it("each group is a named region holding its own list, and every row has a key and a sentence", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const groups = Array.from(host.querySelectorAll("section.shortcut-group"));
    expect(groups).toHaveLength(4);
    for (const g of groups) {
      const label = g.getAttribute("aria-labelledby")!;
      expect(g.querySelector(`#${label}`)?.tagName).toBe("H3");
      for (const row of g.querySelectorAll(".shortcut")) {
        expect(row.querySelector("kbd")?.textContent).toBeTruthy();
        expect(row.querySelector("dd")?.textContent).toBeTruthy();
      }
    }
  });

  it("puts the keys where the guide does", () => {
    const where = (key: string): string | undefined => shortcutGroups().find((g) => g.keys.some(([k]) => k === key))?.id;
    expect(where("j / k / ↑ / ↓")).toBe("moving");
    expect(where("g then g")).toBe("moving");
    expect(where("e")).toBe("acting");
    expect(where("x / Space")).toBe("acting");
    expect(where("Ctrl/⌘+Z")).toBe("acting");
    expect(where("r")).toBe("writing");
    expect(where("Ctrl/⌘+Enter")).toBe("writing");
    expect(where("1–9")).toBe("desk");
    expect(where("← / →")).toBe("desk");
    expect(where("[ / ]")).toBe("desk");
  });

  it("lists the next-tab keys in the sheet and in the guide, and no longer names the old halves (#151)", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const text = host.textContent ?? "";
    expect(text).toContain("Previous / next tab");
    expect(text).not.toContain("Review first");
    expect(text).not.toContain("Everything else");
    const guide = Object.values(guides)[0] ?? "";
    expect(guide).toContain("| `[` / `]` |");
    expect(guide).not.toContain("Review first");
  });

  it("the - key's row says it works in the Needs sorting queue", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const row = Array.from(host.querySelectorAll(".shortcut")).find((r) => r.querySelector("kbd")?.textContent === "-");
    expect(row?.querySelector("dd")?.textContent).toContain("Needs sorting");
    expect(row?.querySelector("dd")?.textContent).not.toMatch(/category/i);
  });

  it("no key is listed twice, and the in-tray flag is called the in-tray", () => {
    const all = shortcutGroups().flatMap((g) => g.keys.map(([k]) => k));
    expect(new Set(all).size).toBe(all.length);
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const s = Array.from(host.querySelectorAll(".shortcut")).find((r) => r.querySelector("kbd")?.textContent === "s");
    expect(s?.querySelector("dd")?.textContent).toContain("Star");
  });

  it("lists the digest's keys in the sheet and the guide (#334)", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    const rows = Array.from(host.querySelectorAll(".shortcut")).map((r) => [r.querySelector("kbd")?.textContent, r.querySelector("dd")?.textContent]);
    expect(rows).toContainEqual(["Shift+E", "Archive all read messages (in a digest)"]);
    expect(rows.find(([k]) => k === "e")?.[1]).toContain("in a digest");
    expect(rows.find(([k]) => k === "j / k / ↑ / ↓")?.[1]).toContain("digest");
    expect(rows.find(([k]) => k === "u / Esc")?.[1]).toContain("digest");
    const guide = Object.values(guides)[0] ?? "";
    expect(guide).toContain("| `Shift+E` | Archive all read messages (in a digest) |");
  });

  it("prints the user's own keys, and leaves out what has none (#369)", () => {
    const shown = (): string[] => Array.from(host.querySelectorAll("kbd")).map((k) => k.textContent ?? "");
    applyShortcuts({ singleKey: true, keys: { "mail.archive": "y", "mail.mute": null, "app.goto": "G" } });
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} />));
    expect(shown()).toContain("y");
    expect(shown()).not.toContain("e");
    expect(shown()).not.toContain("m");
    expect(shown()).toContain("Shift+G then g");
    applyShortcuts({ singleKey: false, keys: {} });
    flushSync(() => root.render(<ShortcutsHelp onClose={() => {}} key="off" />));
    expect(host.textContent).toContain("Single-key shortcuts are off");
    expect(shown()).toContain("Ctrl/⌘+K");
    expect(shown().filter((k) => /^\S$/.test(k) && !/[↑↓←→]/.test(k))).toEqual([]);
    applyShortcuts(undefined);
  });
});
