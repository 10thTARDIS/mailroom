// SPDX-License-Identifier: AGPL-3.0-only

// ONE NAME FOR THE STARRED FLAG (wording review). The flag was "Star" in the message
// list and "the tray" on the Inbox (#162), then "In-tray" everywhere. The glossary
// now calls it Starred, because most people read the star as "starred". Starred is
// the flag, the page and the strip; the actions are Star and Unstar.
//
// This is a source scan, because the failure is a string somebody adds later: it
// reads the message catalog and the components and fails on a user-facing
// "in-tray" or "tray". A negative control proves the scan can see what it claims to
// exclude. The search operator (`is:starred`) and CSS or keyword names are code, not
// words the UI says, and are not scanned.

import { describe, expect, it } from "vitest";

// Every shipped source (tests excluded) and the catalog, as raw text.
const sources = import.meta.glob(["../../**/*.ts", "../../**/*.tsx", "!../../**/*.test.ts", "!../../**/*.test.tsx", "!../../app/locales/**", "!../../app/i18n.ts"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;
const catalog = import.meta.glob("../locales/en.ts", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

/** The retired words for the flag, as a user would read them. */
const TRAY_WORD = /\bin-?tray\b|\btray\b/i;

export function offending(text: string): string[] {
  return text
    .split("\n")
    .filter((line) => TRAY_WORD.test(line))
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

describe("the starred flag has one name", () => {
  it("no catalog string says in-tray or tray", () => {
    const values = catalogValues();
    expect(values.length).toBeGreaterThan(1000); // the scan really read the catalog
    expect(offending(values.join("\n"))).toEqual([]);
  });

  it("no component or action puts the word tray in a literal the user reads", () => {
    expect(Object.keys(sources).length).toBeGreaterThan(100); // the scan really read the sources
    const hits: string[] = [];
    for (const [f, raw] of Object.entries(sources)) {
      // Comments are not what the user reads; code identifiers (`isInTray`, `TrayRoute`,
      // CSS classes) are not quoted words with spaces around them.
      const text = raw
        .split("\n")
        .map((l: string) => (/^\s*(\/\/|\*|\/\*)/.test(l) ? "" : l))
        .join("\n");
      const re = /["'`>]\s*(In-tray|In the tray|Tray)\b[^"'`<]*["'`<]/g;
      for (let m = re.exec(text); m; m = re.exec(text)) {
        const line = text.slice(0, m.index).split("\n").length;
        hits.push(`${f}:${line}: ${m[0]}`);
      }
    }
    expect(hits).toEqual([]);
  });

  it("control: the scan sees a reintroduced label (it can fail)", () => {
    expect(offending('"action.star": "Put in the in-tray",')).toHaveLength(1);
    expect(offending('"undo.starred.one": "Put 1 message in the tray",')).toHaveLength(1);
    expect(offending('"x": "In-tray"')).toHaveLength(1);
    expect(offending('Try `is:starred` to find the Starred page')).toEqual([]);
  });

  it("the places that spoke twice now say the same thing", async () => {
    const { t } = await import("../i18n");
    expect(t("nav.starred")).toBe("Starred");
    expect(t("undo.starred.other", { n: 3 })).toBe(t("undo.trayed.other", { n: 3 }));
    expect(t("undo.unstarred.one")).toBe(t("undo.untrayed.one"));
    expect(t("action.star")).toBe("Star");
    expect(t("action.unstar")).toBe("Unstar");
    expect(t("desk.row.flagged")).toBe("Starred");
  });
});
