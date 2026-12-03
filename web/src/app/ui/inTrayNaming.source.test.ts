// SPDX-License-Identifier: AGPL-3.0-only

// ONE NAME FOR THE IN-TRAY (#162). The flag was "Star" in the message list and "the
// tray" on the desk: two words for one keyword. It is the in-tray everywhere the UI
// speaks (buttons, menus, toasts, Activity, the shortcut sheet, aria-labels). The
// star ICON stays, labelled In-tray.
//
// This is a source scan, because the failure is a string somebody adds later: it
// reads the message catalog and the components and fails on a user-facing "Star" or
// "Starred". Allowed: the search operator, which keeps working and is written as
// code (`is:starred`), and the CSS variable / keyword names, which are not words the
// UI says. A negative control proves the scan can see what it claims to exclude.

import { describe, expect, it } from "vitest";

// Every shipped source (tests excluded) and the catalog, as raw text.
const sources = import.meta.glob(["../../**/*.ts", "../../**/*.tsx", "!../../**/*.test.ts", "!../../**/*.test.tsx", "!../../app/i18n.ts"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;
const catalog = import.meta.glob("../i18n.ts", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

/** The words that name the flag as a star, as a user would read them. */
const STAR_WORD = /\b(un)?star(s|red)?\b/i;

/** Matches that are not user-facing words: the search operator, written as code. */
const ALLOWED = [/is:starred/i, /`?is:star(red)?`?/i];

export function offending(text: string): string[] {
  return text
    .split("\n")
    .filter((line) => STAR_WORD.test(line) && !ALLOWED.some((a) => a.test(line)))
    .map((l) => l.trim());
}

/** The catalog's string VALUES only (not keys, not comments). */
function catalogValues(): string[] {
  const text = Object.values(catalog)[0] ?? "";
  const out: string[] = [];
  const re = /^\s*"[A-Za-z0-9_.]+":\s*(?:\n\s*)?"((?:[^"\\]|\\.)*)",?\s*$/gm;
  for (let m = re.exec(text); m; m = re.exec(text)) out.push(m[1]!);
  return out;
}

describe("the in-tray has one name", () => {
  it("no catalog string says Star or Starred", () => {
    const values = catalogValues();
    expect(values.length).toBeGreaterThan(1000); // the scan really read the catalog
    expect(offending(values.join("\n"))).toEqual([]);
  });

  it("no component or action puts the word Star in a literal the user reads", () => {
    expect(Object.keys(sources).length).toBeGreaterThan(100); // the scan really read the sources
    const hits: string[] = [];
    for (const [f, raw] of Object.entries(sources)) {
      // Comments are not what the user reads; code identifiers (`"starred"` the view
      // kind, `star` the CSS class) are lower case, and the UI's words are capitalised.
      const text = raw
        .split("\n")
        .map((l: string) => (/^\s*(\/\/|\*|\/\*)/.test(l) ? "" : l))
        .join("\n");
      // A quoted literal or JSX text that is the word itself or begins with it. Code
      // identifiers (KEYWORD_*, `starred` view kinds, CSS var --star) are not quoted words.
      const re = /["'`>]\s*(Un)?Star(red)?\b[^"'`<]*["'`<]/g;
      for (let m = re.exec(text); m; m = re.exec(text)) {
        const line = text.slice(0, m.index).split("\n").length;
        hits.push(`${f}:${line}: ${m[0]}`);
      }
    }
    expect(hits).toEqual([]);
  });

  it("control: the scan sees a reintroduced label (it can fail)", () => {
    expect(offending('"action.star": "Star",')).toHaveLength(1);
    expect(offending('"undo.starred.one": "Starred 1 message",')).toHaveLength(1);
    expect(offending('"x": "Remove star"')).toHaveLength(1);
    expect(offending('Try `is:starred` to find the in-tray')).toEqual([]);
  });

  it("the three places that spoke twice now say the same thing", async () => {
    const { t } = await import("../i18n");
    expect(t("nav.starred")).toBe("In-tray");
    expect(t("undo.starred.other", { n: 3 })).toBe(t("undo.trayed.other", { n: 3 }));
    expect(t("undo.unstarred.one")).toBe(t("undo.untrayed.one"));
    expect(t("action.star")).toMatch(/in-tray/i);
    expect(t("action.unstar")).toMatch(/in-tray/i);
  });
});
