// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// "MARK AS JUNK" ON THE READER'S ROW (#310). It is a visible button beside Archive,
// not a More item, and its accessible name is its visible word both with the words
// shown and when the row has collapsed to icons. A message in Junk gets Not junk
// instead; the two never stand together.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { PaneToolbar } from "./PaneToolbar";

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

function render(props: { onMarkJunk?: () => void; onNotJunk?: () => void; compact?: boolean }): void {
  flushSync(() =>
    root.render(
      <PaneToolbar
        inTray={false}
        muted={false}
        snoozed={false}
        compact={props.compact ?? false}
        onBack={vi.fn()}
        onArchive={vi.fn()}
        important={false}
        onImportant={vi.fn()}
        onNotJunk={props.onNotJunk}
        onMarkJunk={props.onMarkJunk}
        onTray={vi.fn()}
        onSnooze={vi.fn()}
        onMute={vi.fn()}
        onReply={vi.fn()}
        onReplyAll={vi.fn()}
        menu={[]}
      />,
    ),
  );
}

const names = (): string[] =>
  [...host.querySelectorAll<HTMLButtonElement>('[role="toolbar"] > button')].map(
    (b) => b.getAttribute("aria-label") ?? (b.textContent ?? "").trim(),
  );

function openMore(): HTMLButtonElement[] {
  const more = host.querySelector<HTMLButtonElement>('.pane-more > button[aria-haspopup="menu"]');
  flushSync(() => more?.click());
  return [...host.querySelectorAll<HTMLButtonElement>('[role="menuitem"], [role="menuitemcheckbox"]')];
}

describe("PaneToolbar: Mark as junk (#310)", () => {
  it("is in More, after Mute, and the row keeps the fixed five and the importance pair", () => {
    const onMarkJunk = vi.fn();
    render({ onMarkJunk });
    expect(names().slice(1)).toEqual(["Archive", "In-tray", "Snooze", "Reply", "Reply all", "Mark as important", "Not important"]);
    const items = openMore();
    expect(items.map((b) => (b.textContent ?? "").trim()).slice(0, 2)).toEqual(["Mute conversation", "Mark as junk"]);
    flushSync(() => items[1]?.click());
    expect(onMarkJunk).toHaveBeenCalledTimes(1);
  });

  it("is in the same place on the phone's docked row (More does not depend on the device)", () => {
    render({ onMarkJunk: vi.fn(), compact: true });
    expect(names()).not.toContain("Mark as junk");
    expect(openMore().map((b) => (b.textContent ?? "").trim())).toContain("Mark as junk");
  });

  it("is absent when not offered (a message already in Junk offers Not junk instead)", () => {
    render({ onNotJunk: vi.fn() });
    expect(names()).toContain("Not junk");
    expect(openMore().map((b) => (b.textContent ?? "").trim())).not.toContain("Mark as junk");
  });
});
