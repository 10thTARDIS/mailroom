// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE SYNCED LANGUAGE (#298): DeskPreferences.language is "the user's setting" in
// negotiation, replacing the browser-local value; and the Settings picker appears
// only when there is more than one real language to choose between.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { DeskPreferences } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { MailState } from "@mailroom/client-core/sync";

import { applyLanguageSetting, availableLocales, initLocale, localeVersion, pickableLocales, registerLocale, setLocale, subscribeLocale, t } from "./i18n";

let state: MailState;
const updateDeskPreferences = vi.fn(async () => true);
const appValue = { actions: { updateDeskPreferences } };
vi.mock("./state", () => ({
  useApp: () => appValue,
  useMailState: () => state,
}));

import { LanguageSetting } from "./ui/settings/rows/LanguageSetting";

afterEach(() => {
  setLocale("en");
  localStorage.clear();
  window.history.replaceState(null, "", "/");
});

describe("applying the saved language", () => {
  const have = ["en", "de", "fr", "pseudo"];
  beforeEach(() => {
    registerLocale("de", { "app.name": "Postraum" });
    registerLocale("fr", { "app.name": "Salle du courrier" });
  });

  it("the saved language wins over the browser's", async () => {
    expect(await applyLanguageSetting("de", have)).toBe(true);
    expect(t("app.name")).toBe("Postraum");
  });

  it("null follows the browser, which here has no match, so English", async () => {
    await applyLanguageSetting("de", have);
    expect(await applyLanguageSetting(null, have)).toBe(true);
    expect(t("app.name")).toBe(en("app.name"));
  });

  it("reports no change when the language is already the one in use", async () => {
    await applyLanguageSetting("de", have);
    expect(await applyLanguageSetting("de", have)).toBe(false);
  });

  it("the pseudo-locale can be the saved language, and an invalid tag is skipped", async () => {
    await applyLanguageSetting("pseudo", have);
    expect(t("app.name")).not.toBe(en("app.name"));
    await applyLanguageSetting("de_!!", have);
    expect(t("app.name")).toBe(en("app.name"));
  });

  it("the address flag still wins over the saved language", async () => {
    window.history.replaceState(null, "", "/?locale=fr");
    await applyLanguageSetting("de", have);
    expect(t("app.name")).toBe("Salle du courrier");
  });

  it("the old browser-only value is not read any more", async () => {
    localStorage.setItem("mailroom.locale", "de");
    await initLocale();
    expect(t("app.name")).toBe(en("app.name"));
  });

  it("announces a change so the app can draw itself again", async () => {
    const seen = vi.fn();
    const stop = subscribeLocale(seen);
    const v = localeVersion();
    await applyLanguageSetting("de", have);
    expect(seen).toHaveBeenCalled();
    expect(localeVersion()).toBeGreaterThan(v);
    stop();
  });

  it("plain English keeps the browser's own number and date formatting", async () => {
    const languages = vi.spyOn(navigator, "languages", "get").mockReturnValue([]);
    await applyLanguageSetting(null, have);
    languages.mockRestore();
    const { formatLocale } = await import("./i18n");
    expect(formatLocale()).toBeUndefined();
  });
});

function en(key: string): string {
  setLocale("en");
  return t(key as never);
}

describe("the Settings picker", () => {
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
  function mount(language: string | null | undefined, available?: readonly string[]): void {
    const store = new MailStore(null);
    const prefs: DeskPreferences = {
      id: "U1", lineThreshold: 0.5, drawerDefaultDays: 30, trayNagDays: 7, drawerSweepEnabled: false,
      setupCompletedAt: "2026-10-01T00:00:00Z",
    };
    if (language !== undefined) prefs.language = language;
    store.setDeskPreferences(prefs);
    state = store.getState();
    flushSync(() => root.render(<LanguageSetting {...(available ? { available } : {})} />));
  }

  it("is not shown today: this build ships English only, so there is no choice", () => {
    // The real build: English and the pseudo-locale, which is never offered.
    expect(pickableLocales(availableLocales()).length).toBeLessThan(2);
    mount(null);
    expect(host.childElementCount).toBe(0);
  });

  it("is not shown with only English and the pseudo-locale", () => {
    mount(null, ["en", "pseudo"]);
    expect(host.childElementCount).toBe(0);
  });

  it("appears once a second language exists, with labels that are the accessible names", () => {
    mount(null, ["en", "de", "pseudo"]);
    const radios = [...host.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
    expect(radios.map((r) => r.value)).toEqual(["auto", "en", "de"]);
    expect(radios.map((r) => r.closest("label")?.textContent)).toEqual(["Match my browser", "English", "Deutsch"]);
    expect(radios.every((r) => r.getAttribute("aria-label") === null)).toBe(true);
    expect(radios[0]!.checked).toBe(true);
    expect(host.textContent).not.toContain("pseudo");
  });

  it("shows the saved language and writes a change through the one preferences path", () => {
    mount("de", ["en", "de", "pseudo"]);
    const radios = [...host.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
    expect(radios.find((r) => r.checked)?.value).toBe("de");
    flushSync(() => radios[1]!.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ language: "en" }, "Couldn't save your language. Try again.");
  });

  it("writes null for Match my browser, so the saved language is cleared", () => {
    mount("de", ["en", "de", "pseudo"]);
    flushSync(() => host.querySelector<HTMLInputElement>('input[value="auto"]')!.click());
    expect(updateDeskPreferences).toHaveBeenCalledWith({ language: null }, "Couldn't save your language. Try again.");
  });
});
