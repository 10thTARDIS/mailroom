// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// NEGATIVE CONTROL FOR THE PSEUDO-LOCALE (#297). A string written directly in JSX
// bypasses t(), so in the pseudo-locale it stays plain English among accented text.
// This renders a component in the pseudo-locale and asserts that every visible text
// node went through the transform. The check is only worth anything if it can fail,
// so the same walk is pointed at a fixture component with one hard-coded string and
// must report exactly that string.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import type { JSX } from "react";

import { setLocale, t, tCount } from "./i18n";
import { isPseudo } from "./pseudoLocale";
import { ShortcutsHelp } from "./ui/ShortcutsHelp";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  setLocale("pseudo");
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
  setLocale("en");
});

/** Every visible text node under `el` that did not go through the pseudo transform. */
function plainTextNodes(el: HTMLElement): string[] {
  const out: string[] = [];
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const text = (n.textContent ?? "").trim();
    // Key caps name physical keys ("Shift", "j"); they are not words the catalog owns.
    if (text && !n.parentElement?.closest("kbd") && !isPseudo(text)) out.push(text);
  }
  return out;
}

function Clean(): JSX.Element {
  return (
    <section>
      <h2>{t("app.name")}</h2>
      <p>{t("app.signedInAs", { email: "ann@example.com" })}</p>
    </section>
  );
}

function WithHardCodedString(): JSX.Element {
  return (
    <section>
      <h2>{t("app.name")}</h2>
      <p>Signed in, and here is a plain English sentence</p>
    </section>
  );
}

describe("the pseudo-locale render", () => {
  it("transforms every visible word of a real component", () => {
    flushSync(() => root.render(<ShortcutsHelp onClose={() => undefined} />));
    expect(host.textContent?.length).toBeGreaterThan(100); // it did render something
    expect(plainTextNodes(host)).toEqual([]);
  });

  it("leaves {params} intact and fills them", () => {
    flushSync(() => root.render(<Clean />));
    expect(plainTextNodes(host)).toEqual([]);
    expect(host.textContent).toContain("ann@example.com");
    expect(host.textContent).not.toContain("{email}");
    expect(t("app.name")).not.toBe("Mailroom");
  });

  it("NEGATIVE CONTROL: a string written directly in JSX is caught", () => {
    flushSync(() => root.render(<WithHardCodedString />));
    expect(plainTextNodes(host)).toEqual(["Signed in, and here is a plain English sentence"]);
  });

  it("lengthens strings and keeps plural keys working", () => {
    expect(t("app.loading").length).toBeGreaterThan("Loading your mail…".length);
    expect(isPseudo(tCount("settings.search.skipped", 1))).toBe(true);
  });
});
