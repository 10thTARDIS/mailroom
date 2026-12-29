// SPDX-License-Identifier: AGPL-3.0-only
// As much of vitest as the scenarios use, for a runtime where vitest does not run. The
// Node run (node.mjs) is the control that it judges as vitest does.
type T = { name: string; fn: () => unknown; skip: boolean };
const tests: T[] = []; const before: Array<() => unknown> = []; let path: string[] = []; let skipping = false;
export function describe(n: string, fn: () => void) { path.push(n); fn(); path.pop(); }
describe.skipIf = (c: boolean) => (n: string, fn: () => void) => { const s = skipping; skipping = s || c; describe(n, fn); skipping = s; };
export function it(n: string, fn: () => unknown) { tests.push({ name: [...path, n].join(" > "), fn, skip: skipping }); }
it.skipIf = (c: boolean) => (n: string, fn: () => unknown) => { tests.push({ name: [...path, n].join(" > "), fn, skip: skipping || c }); };
export function beforeAll(fn: () => unknown) { before.push(fn); }
const ANY = Symbol("arrayContaining");
const eq = (a: any, b: any): boolean => {
  if (Object.is(a, b)) return true;
  if (b && b[ANY]) return Array.isArray(a) && b[ANY].every((x: unknown) => a.some((y) => eq(y, x)));
  if (typeof a !== "object" || typeof b !== "object" || !a || !b) return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const ka = Object.keys(a), kb = Object.keys(b);
  return ka.length === kb.length && ka.every((k) => eq(a[k], b[k]));
};
const show = (v: unknown) => { try { return String(JSON.stringify(v)).slice(0, 300); } catch { return String(v); } };
export function expect(v: any, note?: string) {
  const make = (neg: boolean) => {
    const c = (what: string, ok: boolean, w?: unknown) => { if (ok === neg) throw new Error(`${note ? note + ": " : ""}expected ${show(v)} ${neg ? "not " : ""}${what} ${w === undefined ? "" : w instanceof RegExp ? String(w) : show(w)}`); };
    return {
      toBe: (w: unknown) => c("toBe", Object.is(v, w), w), toEqual: (w: unknown) => c("toEqual", eq(v, w), w),
      toMatch: (w: RegExp) => c("toMatch", w.test(v), w), toContain: (w: any) => c("toContain", v.includes(w), w),
      toBeTruthy: () => c("toBeTruthy", !!v), toBeFalsy: () => c("toBeFalsy", !v), toBeNull: () => c("toBeNull", v === null),
      toBeGreaterThan: (w: number) => c("toBeGreaterThan", v > w, w), toBeGreaterThanOrEqual: (w: number) => c("toBeGreaterThanOrEqual", v >= w, w),
      toHaveLength: (w: number) => c("toHaveLength", v.length === w, w),
    };
  };
  return Object.assign(make(false), { not: make(true) });
}
expect.arrayContaining = (w: unknown[]) => ({ [ANY]: w });
export async function run(log: (l: string) => void): Promise<void> {
  const limit = (p: Promise<unknown>, ms: number) => new Promise((res, rej) => { const t = setTimeout(() => rej(new Error("no end after " + ms + " ms")), ms); p.then((x) => { clearTimeout(t); res(x); }, (e) => { clearTimeout(t); rej(e); }); });
  const why = (e: any) => String(e?.stack && !String(e.stack).includes(e.message) ? e.message : e?.message ?? e).slice(0, 400);
  for (const b of before) { try { await limit(Promise.resolve().then(b), 60000); } catch (e) { log("RUNTIME BEFOREALL FAIL :: " + why(e)); } }
  let ok = 0, bad = 0;
  for (const t of tests) {
    if (t.skip) { log("RUNTIME SKIP " + t.name); continue; }
    try { await limit(Promise.resolve().then(t.fn), 60000); ok++; log("RUNTIME PASS " + t.name); } catch (e) { bad++; log("RUNTIME FAIL " + t.name + " :: " + why(e)); }
  }
  log(`RUNTIME DONE pass=${ok} fail=${bad}`);
}
