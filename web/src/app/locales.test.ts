// SPDX-License-Identifier: AGPL-3.0-only

// The locale machinery (#297): the CI check on catalogs and its negative control,
// plural forms through Intl.PluralRules, negotiation, per-key fallback, and the
// shared formatters.

import { afterEach, describe, expect, it } from "vitest";

import { formatDate, formatDateTime, formatDecimal, formatNumber } from "./format";
import { availableLocales, canonicalTag, formatLocale, negotiateLocale, registerLocale, setLocale, t, tCount } from "./i18n";
import type { MessageKey } from "./i18n";
import { checkCatalog, paramsOf } from "./localeCheck";
import { en } from "./locales/en";
import { pseudoCatalog, pseudoize } from "./pseudoLocale";

const source = en as Record<string, string>;
const translations = import.meta.glob<{ default: Record<string, string> }>(["./locales/*.ts", "!./locales/en.ts"], { eager: true });

afterEach(() => setLocale("en"));

describe("catalog check (CI)", () => {
  it("every shipped translation has only English's keys and parameters", () => {
    for (const [file, mod] of Object.entries(translations)) {
      expect({ file, problems: checkCatalog(source, mod.default) }).toEqual({ file, problems: [] });
    }
  });

  it("the pseudo-locale passes the same check", () => {
    expect(checkCatalog(source, pseudoCatalog(source))).toEqual([]);
  });

  it("NEGATIVE CONTROL: a catalog with an unknown key and a changed parameter fails", () => {
    const bad = {
      "app.name": "Boîte",
      "app.signedInAs": "Connecté en tant que {mail}", // English says {email}
      "app.noSuchKey": "Introuvable",
      "app.loading.few": "extra form of a key English has no plural pair for",
    };
    expect(checkCatalog(source, bad)).toEqual([
      "app.signedInAs: params {mail} differ from English {email}",
      "app.noSuchKey: not a key in English",
      "app.loading.few: not a key in English",
    ]);
  });

  it("a dropped parameter fails, and extra plural forms and omitted keys pass", () => {
    expect(checkCatalog(source, { "app.signedInAs": "Connecté" })).toHaveLength(1);
    expect(
      checkCatalog(source, {
        "settings.search.skipped.few": "{count} few",
        "settings.search.skipped.many": "{count} many",
        "settings.search.skipped.one": "one",
      }),
    ).toEqual([]);
    expect(checkCatalog(source, { "settings.search.skipped.few": "{total} few" })).toHaveLength(1);
  });

  it("reads parameters as a sorted set", () => {
    expect(paramsOf("{b} and {a} and {b}")).toEqual(["a", "b"]);
  });
});

describe("pseudo-locale", () => {
  it("accents letters, lengthens, and leaves {params} exactly as written", () => {
    const out = pseudoize("Signed in as {email}");
    expect(out).toContain("{email}");
    expect(out).not.toMatch(/[A-Za-z]{2,}(?![^{]*\})/);
    expect(out.length).toBeGreaterThan("Signed in as {email}".length);
    expect(pseudoize("42")).toBe("42");
  });
});

describe("plurals through Intl.PluralRules", () => {
  it("English one/other keys keep working", () => {
    expect(tCount("settings.search.skipped", 1)).toBe("1 could not be searched (held, risky, with macros, too large, or damaged).");
    expect(tCount("settings.search.skipped", 0)).toBe("0 could not be searched (held, risky, with macros, too large, or damaged).");
    expect(tCount("settings.search.skipped", 5)).toContain("5 could not");
  });

  it("a language with more forms supplies them without any English key changing", () => {
    registerLocale("ru", {
      "settings.search.skipped.one": "{count} файл",
      "settings.search.skipped.few": "{count} файла",
      "settings.search.skipped.many": "{count} файлов",
      "settings.search.skipped.other": "{count} файла (дробное)",
    });
    setLocale("ru");
    expect(tCount("settings.search.skipped", 1)).toBe("1 файл");
    expect(tCount("settings.search.skipped", 21)).toBe("21 файл");
    expect(tCount("settings.search.skipped", 3)).toBe("3 файла");
    expect(tCount("settings.search.skipped", 5)).toBe("5 файлов");
    expect(tCount("settings.search.skipped", 1.5)).toBe("1.5 файла (дробное)");
  });

  it("a form the language lacks falls back to its .other, then to English", () => {
    registerLocale("xx", { "settings.search.skipped.other": "{count} others" });
    setLocale("xx");
    expect(tCount("settings.search.skipped", 1)).toBe("1 others");
    expect(tCount("settings.offline.stored", 1)).toBe(en["settings.offline.stored.one"]);
  });
});

describe("fallback and negotiation", () => {
  it("falls back to English per missing key", () => {
    registerLocale("xx", { "app.name": "Xxxx" });
    setLocale("xx");
    expect(t("app.name")).toBe("Xxxx");
    expect(t("app.loading")).toBe("Loading your mail…");
    expect(t("no.such.key" as MessageKey)).toBe("no.such.key");
  });

  it("English is the only locale until a translation file is added, plus the pseudo-locale", () => {
    expect(availableLocales()).toEqual(["en", ...Object.keys(translations).map((p) => /\/([^/]+)\.ts$/.exec(p)![1]!), "pseudo"]);
  });

  it("the setting wins, then the browser's languages in order, then English", () => {
    const have = ["en", "fr", "de", "pseudo"];
    expect(negotiateLocale("de", ["fr"], have)).toEqual({ locale: "de", tag: "de" });
    expect(negotiateLocale(null, ["es", "fr-CA", "de"], have)).toEqual({ locale: "fr", tag: "fr-CA" });
    expect(negotiateLocale(null, ["es", "ja"], have)).toEqual({ locale: "en", tag: "en" });
    expect(negotiateLocale("auto", ["en-GB"], have)).toEqual({ locale: "en", tag: "en-GB" });
    expect(negotiateLocale("tlh", ["de"], have)).toEqual({ locale: "de", tag: "de" });
  });

  it("only the setting or the dev flag selects the pseudo-locale, never the browser", () => {
    expect(negotiateLocale("pseudo", [], ["en", "pseudo"]).locale).toBe("pseudo");
    expect(negotiateLocale(null, ["pseudo"], ["en", "pseudo"]).locale).toBe("en");
  });
});

describe("formatters", () => {
  it("English output matches the platform's own", () => {
    const d = new Date(2026, 11, 21, 15, 4, 5);
    expect(formatLocale()).toBeUndefined();
    expect(formatNumber(1234567)).toBe((1234567).toLocaleString("en-US"));
    expect(formatDecimal(0.6, 2)).toBe("0.60");
    expect(formatDecimal(2.46, 1)).toBe("2.5");
    expect(formatDateTime(d)).toBe(d.toLocaleString());
    expect(formatDate(d, { month: "short", day: "numeric" })).toBe(d.toLocaleDateString(undefined, { month: "short", day: "numeric" }));
    expect(formatDate(d, { hour: "2-digit", minute: "2-digit", hour12: false })).toBe(
      d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hour12: false }),
    );
  });

  it("follow the active locale", () => {
    registerLocale("de", { "app.name": "Postraum" });
    setLocale("de");
    expect(formatLocale()).toBe("de");
    expect(formatNumber(1234567)).toBe("1.234.567");
    expect(formatDecimal(2.46, 1)).toBe("2,5");
    expect(formatDate(new Date(2026, 11, 21), { day: "numeric", month: "short", year: "numeric" }, "en-GB")).toMatch(/^21\. Dez/);
  });
});

// A locale tag can come from the page address (?locale=) or storage. An invalid one
// would make every Intl formatter throw on each render, so a crafted link could
// break the app. It is skipped in negotiation and dropped by setLocale.
describe("invalid locale tags never reach the formatters", () => {
  afterEach(() => setLocale("en"));
  it("canonicalizes valid tags and rejects invalid ones", () => {
    expect(canonicalTag("en-gb")).toBe("en-GB");
    expect(canonicalTag("en-!!x")).toBeUndefined();
    expect(canonicalTag("")).toBeUndefined();
  });
  it("skips an invalid setting and falls through to the browser, then English", () => {
    expect(negotiateLocale("en-!!x", [])).toEqual({ locale: "en", tag: "en" });
    expect(negotiateLocale("zz_bad tag", ["en-GB"])).toEqual({ locale: "en", tag: "en-GB" });
  });
  it("setLocale drops an invalid tag, and formatting still works", () => {
    setLocale("en", "en-!!x");
    expect(formatLocale()).toBeUndefined();
    expect(() => formatNumber(1234)).not.toThrow();
    expect(() => formatDate(new Date(0))).not.toThrow();
  });
});
