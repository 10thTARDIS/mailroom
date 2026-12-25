// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE PALETTE OFFERS BOTH IMPORTANCE VERBS (#392), each by its visible name, and
// each runs its own direction. Before, only "Mark as important" was there.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

vi.mock("../state", () => ({
  useApp: () => ({ setView: () => {} }),
  useMailState: () => ({ labels: {} }),
}));

import { CommandPalette } from "./CommandPalette";

let host: HTMLElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function render(onImportant: (important: boolean) => void, hasSelection = true): void {
  const noop = (): void => {};
  flushSync(() =>
    root.render(
      <CommandPalette
        onClose={noop}
        onCompose={noop}
        onShowShortcuts={noop}
        onLabel={noop}
        onArchive={noop}
        onTrash={noop}
        onMarkRead={noop}
        onMarkUnread={noop}
        onPin={noop}
        onSnooze={noop}
        onImportant={onImportant}
        onMute={noop}
        onSearch={noop}
        hasSelection={hasSelection}
      />,
    ),
  );
}

const option = (name: string): HTMLElement | undefined =>
  [...host.querySelectorAll<HTMLElement>('[role="option"]')].find((o) => o.textContent === name);

describe("command palette importance verbs (#392)", () => {
  it("lists both verbs and each runs its own direction", () => {
    const onImportant = vi.fn();
    render(onImportant);
    expect(option("Mark as important")).toBeDefined();
    expect(option("Not important")).toBeDefined();
    flushSync(() => option("Not important")!.click());
    expect(onImportant).toHaveBeenLastCalledWith(false);
    flushSync(() => option("Mark as important")!.click());
    expect(onImportant).toHaveBeenLastCalledWith(true);
  });

  it("offers neither without something to act on", () => {
    render(vi.fn(), false);
    expect(option("Not important")).toBeUndefined();
    expect(option("Mark as important")).toBeUndefined();
  });
});
