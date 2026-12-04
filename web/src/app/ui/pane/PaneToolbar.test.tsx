// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// REPLY ALL IS ON THE BAR AT EVERY WIDTH (#798, then the v1.105 review). The
// phone's row once moved Reply all to the top of More, because six labelled
// buttons made it 416 px wide. A small desktop window is a phone to this code, so
// a desktop user lost Reply all just by narrowing the window. The phone's row now
// keeps all five actions as icons (named, so a screen reader still hears the word),
// and More holds the same items on every device.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { PaneToolbar } from "./PaneToolbar";
import type { PaneToolbarProps } from "./PaneToolbar";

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

function render(compact: boolean, onReplyAll = vi.fn()): void {
  const props: PaneToolbarProps = {
    inTray: false,
    muted: false,
    snoozed: false,
    compact,
    onBack: vi.fn(),
    onArchive: vi.fn(),
    onTray: vi.fn(),
    onSnooze: vi.fn(),
    onMute: vi.fn(),
    onReply: vi.fn(),
    onReplyAll,
    menu: [{ key: "trash", label: "Delete", onSelect: vi.fn() }],
  };
  flushSync(() => root.render(<PaneToolbar {...props} />));
}

/** The row's own buttons, by accessible name (an icon's aria-label, else its text). */
function rowLabels(): string[] {
  const row = host.querySelector('[role="toolbar"]');
  return [...(row?.querySelectorAll<HTMLButtonElement>(":scope > button, :scope > .pane-more > button") ?? [])]
    .filter((b) => !b.classList.contains("pane-back"))
    .map((b) => b.getAttribute("aria-label") ?? (b.textContent ?? "").trim());
}

function rowButton(name: string): HTMLButtonElement | undefined {
  return [...host.querySelectorAll<HTMLButtonElement>('[role="toolbar"] > button')].find(
    (b) => b.getAttribute("aria-label") === name,
  );
}

function openMore(): HTMLButtonElement[] {
  const more = host.querySelector<HTMLButtonElement>('.pane-more > button[aria-haspopup="menu"]');
  flushSync(() => more?.click());
  return [...host.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')];
}

describe("PaneToolbar: Reply all on every device", () => {
  it("is on the phone's row, with all five actions as named icons", () => {
    render(true);
    expect(rowLabels()).toEqual(["Archive", "In-tray", "Snooze", "Reply", "Reply all", "More ▾"]);
    const replyAll = rowButton("Reply all");
    expect(replyAll?.classList.contains("is-icon")).toBe(true);
    expect(replyAll?.getAttribute("title")).toBe("Reply all");
  });

  it("replies to all from the phone's row", () => {
    const onReplyAll = vi.fn();
    render(true, onReplyAll);
    flushSync(() => rowButton("Reply all")?.click());
    expect(onReplyAll).toHaveBeenCalledTimes(1);
  });

  it("is never in More, on the phone or the desktop", () => {
    render(true);
    expect(openMore().map((i) => i.textContent)).toEqual(["Mute conversation", "Delete"]);
  });

  it("stays in the desktop row too", () => {
    render(false);
    expect(rowLabels()).toContain("Reply all");
    expect(openMore().map((i) => i.textContent)).toEqual(["Mute conversation", "Delete"]);
  });
});
