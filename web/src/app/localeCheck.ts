// SPDX-License-Identifier: AGPL-3.0-only

// What CI requires of a translation catalog, as a pure function so the test can
// run it on the real catalogs AND on a deliberately bad fixture (the negative
// control: a check that cannot fail is documentation).
//
//   1. Every key exists in English. A translation never invents a key, so a typo
//      or a key removed from English cannot linger. The one exception is an extra
//      plural form (`.zero`, `.two`, `.few`, `.many`) of a base English has.
//   2. The {params} match English's. A missing {name} drops information; an extra
//      one is never filled in and shows up as "{name}" on screen.
//
// A key a translation lacks is NOT a problem: it falls back to English per key.

const EXTRA_FORMS = ["zero", "two", "few", "many"];
const PLURAL_FORMS = ["zero", "one", "two", "few", "many", "other"];

export function paramsOf(text: string): string[] {
  return [...new Set([...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]!))].sort();
}

export function checkCatalog(source: Record<string, string>, catalog: Record<string, string>): string[] {
  const problems: string[] = [];
  for (const [key, value] of Object.entries(catalog)) {
    const own = source[key];
    const dot = key.lastIndexOf(".");
    const base = dot < 0 ? "" : key.slice(0, dot);
    const form = dot < 0 ? "" : key.slice(dot + 1);
    if (own !== undefined) {
      const want = paramsOf(own);
      const got = paramsOf(value);
      const isPlural = PLURAL_FORMS.includes(form) && source[`${base}.other`] !== undefined;
      // A plural form may leave out {count} (a language's "one" may say "a message"), but may not add a name.
      const ok = isPlural ? got.every((p) => paramsOf(source[`${base}.other`]!).includes(p) || want.includes(p)) : same(want, got);
      if (!ok) problems.push(`${key}: params {${got.join(",")}} differ from English {${want.join(",")}}`);
      continue;
    }
    if (EXTRA_FORMS.includes(form) && source[`${base}.other`] !== undefined) {
      const allowed = paramsOf(source[`${base}.other`]!);
      const got = paramsOf(value);
      if (!got.every((p) => allowed.includes(p))) problems.push(`${key}: params {${got.join(",")}} are not in English's ${base}.other {${allowed.join(",")}}`);
      continue;
    }
    problems.push(`${key}: not a key in English`);
  }
  return problems;
}

function same(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((v, i) => v === b[i]);
}
