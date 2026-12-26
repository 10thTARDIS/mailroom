// SPDX-License-Identifier: AGPL-3.0-only

// i18n (spec §12). No user-facing string is hardcoded in a component: every one
// goes through t(), so adding a locale is adding a catalog file, not auditing the
// JSX. Deliberately dependency-free: the shape (keys + {named} params) is what
// every ICU library consumes, and the platform's own Intl does the rest.
//
//   locales/en.ts   English, the source of truth. Loads with the app.
//   locales/<tag>.ts  one file per other language (default-exports a partial
//                   catalog). Loaded on demand by loadLocale; a key it lacks
//                   falls back to the English string.
//   pseudoLocale.ts the development locale: accented, lengthened, {params} intact.
//   localeCheck.ts  what CI checks of a catalog against English.
//
// The locale is chosen by negotiateLocale: the user's setting, then the browser's
// languages, then English. The setting is DeskPreferences.language, which syncs
// across devices (applyLanguageSetting); until it has loaded the browser decides.

import { en } from "./locales/en";
import { pseudoCatalog } from "./pseudoLocale";

export type MessageKey = keyof typeof en;

type Catalog = Record<string, string>;
type Params = Record<string, string | number>;

/** The tag of the development locale. Not a language; never offered to users. */
export const PSEUDO_LOCALE = "pseudo";

// Every other locale is one lazily loaded chunk, named by its file. With no
// translation files yet this is empty, and English is the only choice.
const loaders = import.meta.glob<{ default: Catalog }>(["./locales/*.ts", "!./locales/en.ts"]);

/** Locales that can be chosen: English, the pseudo-locale, and one per catalog file. */
export function availableLocales(): string[] {
  const files = Object.keys(loaders).map((p) => /\/([^/]+)\.ts$/.exec(p)![1]!);
  return ["en", ...files, PSEUDO_LOCALE];
}

const catalogs: Record<string, Catalog> = { en };
let active = "en";
// The tag Intl formatters use. Undefined means "the browser's own default", which
// is what the app used before locales existed, so English output is unchanged.
let formatTag: string | undefined;

// Components read t() while rendering and do not subscribe to anything, so a
// language change has to be announced for the app to draw itself again. The
// version moves whenever the active language or its formatting tag does.
let version = 0;
const listeners = new Set<() => void>();

/** For useSyncExternalStore: call back when the active language changes. */
export function subscribeLocale(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** A number that changes whenever the active language does. */
export function localeVersion(): number {
  return version;
}

/** Switch to a locale whose catalog is already loaded (English and the pseudo-locale always are). */
export function setLocale(locale: string, tag?: string): void {
  if (locale === PSEUDO_LOCALE && !catalogs[locale]) catalogs[locale] = pseudoCatalog(en as Catalog);
  if (!catalogs[locale]) return;
  // A tag reaches here from the page address or storage; an invalid one would make
  // every Intl formatter throw (a RangeError on each render), so it is dropped.
  tag = tag === undefined ? undefined : canonicalTag(tag);
  const before = `${active}|${formatTag}`;
  active = locale;
  formatTag = locale === "en" ? tag : locale === PSEUDO_LOCALE ? "en" : (tag ?? locale);
  if (`${active}|${formatTag}` !== before) {
    version += 1;
    listeners.forEach((l) => l());
  }
  if (typeof document !== "undefined") {
    document.documentElement.lang = locale === PSEUDO_LOCALE ? "en" : (tag ?? locale);
  }
}

/** Add a catalog already in memory (a test's fixture language). Shipped locales are files under locales/. */
export function registerLocale(locale: string, catalog: Catalog): void {
  catalogs[locale] = catalog;
}

/** Load a locale's catalog if needed, then switch to it. False when there is no such locale. */
export async function loadLocale(locale: string, tag?: string): Promise<boolean> {
  if (!catalogs[locale]) {
    const load = loaders[`./locales/${locale}.ts`];
    if (!load) {
      if (locale !== PSEUDO_LOCALE) return false;
    } else {
      catalogs[locale] = (await load()).default;
    }
  }
  setLocale(locale, tag);
  return true;
}

/** The catalog language now in use ("en", a translation's tag, or "pseudo"). */
export function activeLocale(): string {
  return active;
}

/** The BCP 47 tag Intl formatters should use, or undefined for the browser default. */
export function formatLocale(): string | undefined {
  return formatTag;
}

/**
 * Pick the locale: the user's setting, then each of the browser's languages in
 * order, then English. A tag matches an available locale exactly (case blind) or by
 * its language ("fr-CA" takes "fr"). Returns the catalog to load and the tag the
 * user actually asked for, which formatters keep (so "en-GB" still formats as en-GB).
 */
export function negotiateLocale(
  setting: string | null | undefined,
  browser: readonly string[],
  available: readonly string[] = availableLocales(),
): { locale: string; tag: string } {
  const find = (tag: string): string | undefined => {
    const lower = tag.toLowerCase();
    return (
      available.find((a) => a.toLowerCase() === lower) ??
      available.find((a) => a.toLowerCase() === lower.split("-")[0])
    );
  };
  for (const raw of [setting, ...browser]) {
    if (!raw || raw === "auto") continue;
    // The pseudo-locale is not a BCP 47 tag; everything else must be one, or it
    // is skipped (a link with ?locale=<garbage> must not break the app).
    const tag = raw === PSEUDO_LOCALE ? raw : canonicalTag(raw);
    if (!tag) continue;
    const hit = find(tag);
    // A browser language never selects the pseudo-locale; only the setting or the dev flag does.
    if (hit && (hit !== PSEUDO_LOCALE || raw === setting)) return { locale: hit, tag };
  }
  return { locale: "en", tag: "en" };
}

/** A BCP 47 tag in canonical form, or undefined when it is not a valid tag. */
export function canonicalTag(tag: string): string | undefined {
  try {
    return Intl.getCanonicalLocales(tag)[0];
  } catch {
    return undefined;
  }
}

/** Locales a person can choose between: the real ones, never the development pseudo-locale. */
export function pickableLocales(available: readonly string[] = availableLocales()): string[] {
  return available.filter((l) => l !== PSEUDO_LOCALE);
}

/** A language's own name ("Deutsch"), for the picker. Falls back to the tag. */
export function languageName(tag: string): string {
  try {
    return new Intl.DisplayNames([tag], { type: "language" }).of(tag) ?? tag;
  } catch {
    return tag;
  }
}

/** The development flag: `?pseudo` or `?locale=pseudo` on the page address. */
function devLocaleFlag(search: string): string | null {
  const q = new URLSearchParams(search);
  if (q.has("pseudo")) return PSEUDO_LOCALE;
  return q.get("locale");
}

export function browserLanguages(): readonly string[] {
  return typeof navigator === "undefined" ? [] : (navigator.languages ?? [navigator.language]);
}

function pageSearch(): string {
  return typeof location === "undefined" ? "" : location.search;
}

/**
 * Negotiate and load the locale at startup. The user's saved language is not known
 * yet (it comes with the desk preferences, after sign-in), so only the page address
 * flag and the browser decide here; applyLanguageSetting corrects it once it has loaded.
 * English needs no load.
 */
export async function initLocale(): Promise<string> {
  const { locale, tag } = negotiateLocale(devLocaleFlag(pageSearch()), browserLanguages());
  if (locale !== "en" || tag !== "en") await loadLocale(locale, tag);
  return active;
}

/**
 * Apply the user's saved language (DeskPreferences.language: a BCP 47 tag, "pseudo",
 * or null/undefined for "follow the browser"). The development flag on the page
 * address still wins, so `?pseudo` works for a person with a saved language. Returns
 * whether the active language changed. A language this build has no file for falls
 * through to the browser's, then English, like any other unavailable setting.
 */
export async function applyLanguageSetting(
  setting: string | null | undefined,
  available: readonly string[] = availableLocales(),
): Promise<boolean> {
  const { locale, tag } = negotiateLocale(devLocaleFlag(pageSearch()) ?? setting, browserLanguages(), available);
  const before = `${active}|${formatTag}`;
  // Plain English with nothing asked for keeps the browser's own formatting
  // (formatTag undefined), exactly as before there were locales.
  if (!(await loadLocale(locale, locale === "en" && tag === "en" ? undefined : tag))) return false;
  return `${active}|${formatTag}` !== before;
}

const pluralRules = new Map<string, Intl.PluralRules>();
function categoryOf(locale: string, count: number): Intl.LDMLPluralRule {
  const lang = locale === PSEUDO_LOCALE ? "en" : locale;
  let rules = pluralRules.get(lang);
  if (!rules) {
    rules = new Intl.PluralRules(lang);
    pluralRules.set(lang, rules);
  }
  return rules.select(count);
}

/**
 * `<base>.<form>`, with the form chosen by `Intl.PluralRules` for the active
 * language and `count` already bound. English has `.one` and `.other`. A language
 * that needs more adds `.zero`, `.two`, `.few` or `.many` to its own catalog; a
 * form it does not define falls back to its `.other`, and a base it does not
 * translate at all falls back to English's pair.
 *
 * It exists because the alternative (`count === 1 ? t("x.one") : t("x.other", …)`)
 * was being written out at every call site, and each copy is a chance to bind
 * `count` to only one of the two strings.
 */
export function tCount(base: string, count: number, params: Params = {}): string {
  const all = { count, ...params };
  const own: Catalog = catalogs[active] ?? (en as Catalog);
  for (const form of [categoryOf(active, count), "other"]) {
    const raw = own[`${base}.${form}`];
    if (raw !== undefined) return fill(raw, all);
  }
  const english = en as Catalog;
  const form = categoryOf("en", count);
  return fill(english[`${base}.${form}`] ?? english[`${base}.other`] ?? `${base}.other`, all);
}

function fill(raw: string, params?: Params): string {
  if (!params) return raw;
  return raw.replace(/\{(\w+)\}/g, (m, name: string) => (name in params ? String(params[name]) : m));
}

export function t(key: MessageKey, params?: Params): string {
  const catalog: Catalog = catalogs[active] ?? (en as Catalog);
  return fill(catalog[key] ?? (en[key] as string) ?? key, params);
}
