// SPDX-License-Identifier: AGPL-3.0-only

// Numbers, dates, times and sizes, in the active locale, through Intl. Every place
// that formatted these by hand goes through here, so a language changes them all
// at once. In English the output is what it was before locales existed: with no
// locale chosen the formatters use the browser's own default.

import { activeLocale, formatLocale } from "./i18n";

const cache = new Map<string, Intl.NumberFormat | Intl.DateTimeFormat>();

function numberFormat(options?: Intl.NumberFormatOptions): Intl.NumberFormat {
  const tag = formatLocale();
  const key = `n|${tag ?? ""}|${JSON.stringify(options ?? {})}`;
  let f = cache.get(key) as Intl.NumberFormat | undefined;
  if (!f) {
    f = new Intl.NumberFormat(tag, options);
    cache.set(key, f);
  }
  return f;
}

function dateFormat(options?: Intl.DateTimeFormatOptions, englishTag?: string): Intl.DateTimeFormat {
  const tag = englishTag && activeLocale() === "en" ? englishTag : formatLocale();
  const key = `d|${tag ?? ""}|${JSON.stringify(options ?? {})}`;
  let f = cache.get(key) as Intl.DateTimeFormat | undefined;
  if (!f) {
    f = new Intl.DateTimeFormat(tag, options);
    cache.set(key, f);
  }
  return f;
}

/** 1234567 -> "1,234,567" in English; "1.234.567" in German. */
export function formatNumber(n: number, options?: Intl.NumberFormatOptions): string {
  return numberFormat(options).format(n);
}

/** A fixed number of decimals, grouping off: 0.6 -> "0.60", 2.46 -> "2.5" with one. */
export function formatDecimal(n: number, digits: number): string {
  return numberFormat({ minimumFractionDigits: digits, maximumFractionDigits: digits, useGrouping: false }).format(n);
}

/**
 * The date, the time, or both, as the locale writes them. `englishTag` pins the
 * order for English only (one screen has always written "21 Dec 2026"); every other
 * language uses its own.
 */
export function formatDate(d: Date, options?: Intl.DateTimeFormatOptions, englishTag?: string): string {
  return dateFormat(options, englishTag).format(d);
}

/** Date and time together with the default options (what `toLocaleString()` printed). */
export function formatDateTime(d: Date): string {
  return dateFormat({ year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", second: "numeric" }).format(d);
}

/** "23 – 29 March 2026": from one day to another, without saying anything twice. */
export function formatDateRange(from: Date, to: Date, options: Intl.DateTimeFormatOptions): string {
  return dateFormat(options).formatRange(from, to);
}

/** The day weeks start on, 1 for Monday to 7 for Sunday, where the reader is. */
export function firstWeekday(tag: string | undefined = typeof navigator === "undefined" ? undefined : navigator.language): number {
  try {
    const locale = new Intl.Locale(tag ?? "en-GB") as Intl.Locale & { getWeekInfo?: () => { firstDay: number }; weekInfo?: { firstDay: number } };
    return (locale.getWeekInfo?.() ?? locale.weekInfo)?.firstDay ?? 1;
  } catch {
    return 1;
  }
}
