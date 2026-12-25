// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Settings, Keyboard shortcuts (#369): recording a key, being refused one, and what is
// written.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { DeskPreferences, ShortcutPrefs } from "@mailroom/client-core/jmap";

let state: { deskPreferences: DeskPreferences | null };
const updateDeskPreferences = vi.fn(async (_patch: { shortcuts: ShortcutPrefs }, _failed: string) => true);
const appValue = { actions: { updateDeskPreferences } };
vi.mock("../../../state", () => ({ useApp: () => appValue, useMailState: () => state }));

import { KeyboardBody } from "./KeyboardRow";

let root: Root;
let host: HTMLElement;
const outside = vi.fn();
beforeEach(() => {
  updateDeskPreferences.mockClear();
  outside.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  window.addEventListener("keydown", outside);
});
afterEach(() => {
  window.removeEventListener("keydown", outside);
  flushSync(() => root.unmount());
  host.remove();
});

function mount(shortcuts?: ShortcutPrefs): void {
  state = { deskPreferences: { shortcuts } as DeskPreferences };
  flushSync(() => root.render(<KeyboardBody />));
}
const row = (id: string): HTMLElement => host.querySelector<HTMLElement>(`[data-command="${id}"]`)!;
const button = (id: string, word: string): HTMLButtonElement | undefined =>
  Array.from(row(id).querySelectorAll("button")).find((b) => b.textContent?.startsWith(word));
const click = (b: HTMLButtonElement | undefined): void => {
  b!.focus();
  flushSync(() => b!.click());
};
/** Presses a key on whatever has focus; true when the page kept the default. */
function press(key: string, more: KeyboardEventInit = {}): boolean {
  let kept = true;
  flushSync(() => {
    kept = document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...more }));
  });
  return kept;
}
const ON: ShortcutPrefs = { singleKey: true, keys: {} };

describe("the keyboard settings", () => {
  it("ties every button to the command it is for", () => {
    mount({ singleKey: true, keys: { "mail.archive": "y" } });
    const buttons = Array.from(host.querySelectorAll("[data-command] button"));
    expect(buttons.length).toBeGreaterThan(50);
    for (const b of buttons) {
      const name = b.closest("[data-command]")!.querySelector(".shortcut-row-name");
      expect(document.getElementById(b.getAttribute("aria-describedby")!)).toBe(name);
    }
  });

  it("records the next key, writes only that, and keeps the key from the rest of the app", () => {
    mount({ singleKey: true, keys: { "mail.teleport": "q" } });
    expect(row("mail.archive").querySelector("kbd")?.textContent).toBe("e");
    click(button("mail.archive", "Change"));
    expect(button("mail.archive", "Press a key")).toBeDefined();
    expect(press("Shift", { shiftKey: true })).toBe(false); // on the way to a capital
    expect(press("Y", { shiftKey: true })).toBe(false);
    expect(updateDeskPreferences).toHaveBeenCalledOnce();
    expect(updateDeskPreferences.mock.calls[0]![0]).toEqual({
      shortcuts: { singleKey: true, keys: { "mail.teleport": "q", "mail.archive": "Y" } },
    });
    expect(outside).not.toHaveBeenCalled();
    expect(button("mail.archive", "Change")).toBeDefined();
  });

  it("says why a key is refused, writes nothing, and goes on listening", () => {
    mount(ON);
    click(button("mail.archive", "Change"));
    const alert = (): string | null | undefined => row("mail.archive").querySelector('[role="alert"]')?.textContent;
    press("s");
    expect(alert()).toContain("Star / remove the star already uses that key");
    press("k", { ctrlKey: true });
    expect(alert()).toContain("belong to your browser and system");
    press("3");
    expect(alert()).toContain("Numbers choose areas");
    expect(updateDeskPreferences).not.toHaveBeenCalled();
    expect(outside).not.toHaveBeenCalled(); // Ctrl+K did not open the palette
    press("y");
    expect(updateDeskPreferences).toHaveBeenCalledOnce();
    expect(alert()).toBeUndefined();
  });

  it("is left with Escape or Tab, so it can't trap the keyboard", () => {
    mount(ON);
    click(button("mail.archive", "Change"));
    press("Escape");
    expect(button("mail.archive", "Change")).toBe(document.activeElement);
    expect(outside).not.toHaveBeenCalled(); // Escape did not also leave Settings
    click(button("mail.archive", "Change"));
    expect(press("Tab")).toBe(true); // Tab still moves
    expect(button("mail.archive", "Change")).toBeDefined();
    expect(updateDeskPreferences).not.toHaveBeenCalled();
  });

  it("removes a key, and offers Remove and Reset only where they do something", () => {
    mount({ singleKey: false, keys: { "mail.archive": "y", "mail.mute": null } });
    const wrote = (): unknown => updateDeskPreferences.mock.lastCall![0].shortcuts;
    expect(row("mail.mute").textContent).toContain("No key");
    expect(button("mail.mute", "Remove")).toBeUndefined();
    expect(button("mail.star", "Reset")).toBeUndefined();
    click(button("mail.star", "Remove"));
    expect(wrote()).toEqual({ singleKey: false, keys: { "mail.archive": "y", "mail.mute": null, "mail.star": null } });
  });

  it("resets one command", () => {
    mount({ singleKey: false, keys: { "mail.archive": "y", "mail.mute": null } });
    click(button("mail.archive", "Reset"));
    expect(updateDeskPreferences.mock.lastCall![0].shortcuts).toEqual({ singleKey: false, keys: { "mail.mute": null } });
  });

  it("resets everything but the switch", () => {
    mount({ singleKey: false, keys: { "mail.archive": "y" } });
    click(Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "Reset all shortcuts"));
    expect(updateDeskPreferences.mock.lastCall![0].shortcuts).toEqual({ singleKey: false, keys: {} });
  });

  it("won't reset to a key another command has taken", () => {
    mount({ singleKey: true, keys: { "mail.archive": "y", "mail.star": "e" } });
    click(button("mail.archive", "Reset"));
    expect(updateDeskPreferences).not.toHaveBeenCalled();
    expect(row("mail.archive").querySelector('[role="alert"]')?.textContent).toContain("Star / remove the star already uses");
  });

  it("switches single keys off and leaves the keys alone", () => {
    mount({ singleKey: true, keys: { "mail.archive": "y" } });
    flushSync(() => host.querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    expect(updateDeskPreferences.mock.lastCall![0].shortcuts).toEqual({ singleKey: false, keys: { "mail.archive": "y" } });
  });

  it("offers nothing on a server that can't save it", () => {
    mount(undefined);
    expect(host.querySelectorAll("button, input")).toHaveLength(0);
  });
});
