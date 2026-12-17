// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Search inside attachments' switch and progress in Settings (ADR-058 §9): a
// checkbox whose accessible name is its visible text (WCAG 2.5.3), reflecting the
// server's DeskPreferences.attachmentSearchEnabled, written through the one
// DeskPreferences write path; the progress in plain words; and what is never
// searched, printed and not folded away.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act } from "react";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { AttachmentSearchStatus, DeskPreferences } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { MailState } from "@mailroom/client-core/sync";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let state: MailState;
const updateDeskPreferences = vi.fn(async () => true);
const attachmentSearchStatus = vi.fn(async (): Promise<AttachmentSearchStatus | null> => null);
const appValue = { actions: { updateDeskPreferences, attachmentSearchStatus } };
vi.mock("../../../state", () => ({
  useApp: () => appValue,
  useMailState: () => state,
}));

import { AttachmentSearchBody, leftLine, progressLine, searchStateKey, skippedLine } from "./AttachmentSearchRow";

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

function status(over: Partial<AttachmentSearchStatus>): AttachmentSearchStatus {
  return {
    enabled: true,
    total: 3500,
    searched: 1240,
    extracted: 1100,
    refused: 130,
    failed: 10,
    pending: 2260,
    refusedByReason: { quarantined: 20, macroEnabled: 110 },
    estimatedMinutes: 226,
    ...over,
  };
}

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  updateDeskPreferences.mockClear();
  attachmentSearchStatus.mockReset();
  attachmentSearchStatus.mockImplementation(async () => null);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

async function mount(p: DeskPreferences | null): Promise<void> {
  const store = new MailStore(null);
  if (p) store.setDeskPreferences(p);
  state = store.getState();
  await act(async () => {
    root.render(<AttachmentSearchBody />);
  });
}

const box = (): HTMLInputElement | null => host.querySelector('input[type="checkbox"]');
const text = (id: string): string | null => host.querySelector(`[data-testid="${id}"]`)?.textContent ?? null;

describe("AttachmentSearchBody", () => {
  it("shows the server's ON as a checked box whose name is its visible text", async () => {
    await mount(prefs({ attachmentSearchEnabled: true }));
    const input = box();
    expect(input?.checked).toBe(true);
    expect(input?.getAttribute("aria-label")).toBeNull();
    expect(input?.closest("label")?.textContent).toBe("Search inside attachments");
  });

  it("switching it off writes attachmentSearchEnabled: false, and on writes true", async () => {
    await mount(prefs({ attachmentSearchEnabled: true }));
    await act(async () => box()?.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ attachmentSearchEnabled: false }, expect.any(String));
    updateDeskPreferences.mockClear();
    await mount(prefs({ attachmentSearchEnabled: false }));
    expect(box()?.checked).toBe(false);
    await act(async () => box()?.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ attachmentSearchEnabled: true }, expect.any(String));
  });

  it("prints what it does and what is never searched, with nothing folded away", async () => {
    await mount(prefs({ attachmentSearchEnabled: true }));
    const all = host.textContent ?? "";
    expect(all).toContain("Word, Excel, PowerPoint and OpenDocument");
    expect(all).toContain("Never searched: held or risky files, files with macros, and encrypted mail.");
    expect(host.querySelector("details, summary, [aria-expanded]")).toBeNull();
  });

  it("draws nothing against a server that does not send the switch", async () => {
    await mount(prefs({}));
    expect(box()).toBeNull();
    await mount(null);
    expect(box()).toBeNull();
    expect(attachmentSearchStatus).not.toHaveBeenCalled();
  });

  it("states the progress in plain words, the ones skipped, and the time left", async () => {
    attachmentSearchStatus.mockImplementation(async () => status({}));
    await mount(prefs({ attachmentSearchEnabled: true }));
    expect(text("attachment-search-progress")).toBe("1,240 of 3,500 attachments searched so far");
    expect(text("attachment-search-skipped")).toBe(
      "140 could not be searched (held, risky, with macros, too large, or damaged).",
    );
    expect(text("attachment-search-left")).toBe("About 4 hours left.");
  });

  it("says nothing it does not know: no status, no progress line, no error", async () => {
    await mount(prefs({ attachmentSearchEnabled: true }));
    expect(text("attachment-search-progress")).toBe("");
    expect(text("attachment-search-skipped")).toBeNull();
    expect(host.textContent).not.toMatch(/error|could not/i);
  });

  it("when off, says so, asks the server nothing, and shows no progress", async () => {
    await mount(prefs({ attachmentSearchEnabled: false }));
    expect(text("attachment-search-off")).toContain("Off.");
    expect(attachmentSearchStatus).not.toHaveBeenCalled();
    expect(text("attachment-search-progress")).toBeNull();
  });
});

describe("the sentences", () => {
  it("progress, skipped, left and the state line", () => {
    expect(progressLine(status({}))).toBe("1,240 of 3,500 attachments searched so far");
    expect(progressLine(status({ total: 0, searched: 0 }))).toBe(
      "You have no Word, Excel, PowerPoint or OpenDocument attachments yet.",
    );
    expect(skippedLine(status({ refused: 0, failed: 0 }))).toBe("");
    expect(skippedLine(status({ refused: 1, failed: 0 }))).toBe(
      "1 could not be searched (held, risky, with macros, too large, or damaged).",
    );
    expect(leftLine(0)).toBe("");
    expect(leftLine(45)).toBe("About 45 minutes left.");
    expect(leftLine(60 * 5)).toBe("About 5 hours left.");
    expect(leftLine(60 * 24 * 4)).toBe("About 4 days left.");
    expect(searchStateKey(undefined)).toBeNull();
    expect(searchStateKey(true)).toBe("settings.search.state.on");
    expect(searchStateKey(false)).toBe("settings.search.state.off");
  });
});
