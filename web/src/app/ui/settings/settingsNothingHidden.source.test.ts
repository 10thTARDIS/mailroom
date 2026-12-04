// SPDX-License-Identifier: AGPL-3.0-only

// NOTHING IN SETTINGS IS FOLDED AWAY (v1.105 beta 4).
//
// The operator's rule: if a setting is important enough to be in Settings it is
// important enough to be shown, at first glance, with nothing behind a More, a Show
// more, an Advanced or a collapsed row. This walks EVERY section Settings has (from the
// same list the page's navigation is built from) and, for each, every source file that
// draws it, and refuses a `<details>`, a `<summary>`, a tab, a "more" disclosure or an
// `aria-expanded` toggle that is not a menu. The accessibility lane makes the same
// claim about the live DOM of every section in a browser (NOTHINGHIDDEN, exit 38); this
// is the half that runs in every pull request in a second.
//
// Two files are knowingly outside it: the collapsed form of the key History section and
// of a correspondent key's history are still used by the Contacts page (which is not
// Settings), and Settings opts out of both with `shown` / `historyShown`.

import { describe, expect, it } from "vitest";

import { SETTINGS_SECTION_DEFS } from "./sections";
import { SETTINGS_ROWS } from "../../../core/routes";

const sources = import.meta.glob(["./**/*.tsx", "../routes/SettingsRoute.tsx", "../RuleEditor.tsx", "!./**/*.test.tsx"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;

const strip = (src: string): string => src.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^[^\n]*\/\/.*$/gm, "");

const FORBIDDEN: ReadonlyArray<[string, RegExp]> = [
  ["a <details>", /<details[\s>]/],
  ["a <summary>", /<summary[\s>]/],
  ["a tab", /role="tab(list|panel)?"/],
  ["a settings.more / settings.less string", /t\("settings\.(more|less)"\)/],
  ["a 'more' region", /setting-more/],
];

// Files where `aria-expanded` is allowed, and why.
const EXPANDED_OK: Record<string, string> = {
  "./keys/HistoryDisclosure.tsx": "the collapsed form is the Contacts page's; Settings passes `shown`",
  "./keys/CorrespondentKeyCard.tsx": "the Show history button is the Contacts page's; Settings passes `historyShown`",
};

describe("every Settings section is shown whole", () => {
  it("finds the sections and the files it claims to check", () => {
    expect(SETTINGS_SECTION_DEFS.length).toBeGreaterThanOrEqual(18);
    expect(Object.keys(sources).length).toBeGreaterThan(40);
    // Every row id belongs to a section (the page's own invariant), so walking sections walks rows.
    expect(SETTINGS_ROWS.every((r) => SETTINGS_SECTION_DEFS.some((s) => s.rows.includes(r)))).toBe(true);
  });

  it.each(SETTINGS_SECTION_DEFS.map((s) => [s.id, s.rows] as const))("section %s: the page that draws it folds nothing", (_id, rows) => {
    const route = strip(sources["../routes/SettingsRoute.tsx"] ?? "");
    for (const row of rows) {
      // The row is built in the route; its body comes from a file under settings/.
      expect(route, "row " + row).toContain(`"${row}"`);
    }
    for (const [what, re] of FORBIDDEN) expect(route, `SettingsRoute has ${what}`).not.toMatch(re);
  });

  it.each(Object.entries(sources))("%s has no disclosure", (name, raw) => {
    const src = strip(raw);
    for (const [what, re] of FORBIDDEN) expect(src, `${name} has ${what}`).not.toMatch(re);
    if (/aria-expanded=/.test(src) && !EXPANDED_OK[name]) {
      // Menus and listboxes may say whether they are open; only with the popup they open.
      const bad = src.split("\n").filter((l) => /aria-expanded=/.test(l));
      expect(bad.length === 0 || /aria-haspopup/.test(src), `${name} has an aria-expanded toggle`).toBe(true);
    }
  });

  it("the probe can fail: a disclosure planted in a source is named", () => {
    expect(strip('<details className="x"><summary>More</summary></details>')).toMatch(FORBIDDEN[0]![1]);
    expect(strip('<button aria-expanded={open}>More</button>')).toMatch(/aria-expanded=/);
  });
});
