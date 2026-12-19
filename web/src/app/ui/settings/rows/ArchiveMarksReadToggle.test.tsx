// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// "Mark as read when archiving" in Settings (#393): a checkbox whose accessible
// name is its visible text (WCAG 2.5.3), reflecting DeskPreferences.archiveMarksRead,
// writing the flipped value through the one DeskPreferences write path, with the
// explanatory sentence printed beside it (nothing folded away).

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { DeskPreferences } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { MailState } from "@mailroom/client-core/sync";

let state: MailState;
const updateDeskPreferences = vi.fn(async () => true);
const appValue = { actions: { updateDeskPreferences } };
vi.mock("../../../state", () => ({
  useApp: () => appValue,
  useMailState: () => state,
}));

import { ArchiveMarksReadToggle } from "./ArchiveMarksReadToggle";

function prefs(over: Partial<DeskPreferences>): DeskPreferences {
  return {
    id: "U1",
    lineThreshold: 0.5,
    drawerDefaultDays: 30,
    trayNagDays: 7,
    drawerSweepEnabled: false,
    setupCompletedAt: "2026-10-01T00:00:00Z",
    ...over,
  };
}

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  updateDeskPreferences.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function mount(p: DeskPreferences | null): void {
  const store = new MailStore(null);
  if (p) store.setDeskPreferences(p);
  state = store.getState();
  flushSync(() => root.render(<ArchiveMarksReadToggle />));
}

function box(): HTMLInputElement | null {
  return host.querySelector('input[type="checkbox"]');
}

describe("ArchiveMarksReadToggle (#393)", () => {
  it("shows ON as checked, named by its visible text, with its explanation printed", () => {
    mount(prefs({ archiveMarksRead: true }));
    expect(box()?.checked).toBe(true);
    expect(box()?.getAttribute("aria-label")).toBeNull();
    expect(box()?.closest("label")?.textContent).toBe("Mark as read when archiving");
    expect(host.textContent).toContain("Turn it off to archive without changing whether a message is read.");
  });

  it("switching it off writes archiveMarksRead: false", () => {
    mount(prefs({ archiveMarksRead: true }));
    flushSync(() => box()?.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ archiveMarksRead: false }, expect.any(String));
  });

  it("shows OFF as unchecked, and switching it on writes true", () => {
    mount(prefs({ archiveMarksRead: false }));
    expect(box()?.checked).toBe(false);
    flushSync(() => box()?.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ archiveMarksRead: true }, expect.any(String));
  });

  it("draws nothing against a server that does not send it, or before preferences arrive", () => {
    mount(prefs({}));
    expect(box()).toBeNull();
    mount(null);
    expect(box()).toBeNull();
  });
});
