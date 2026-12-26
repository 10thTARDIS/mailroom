// SPDX-License-Identifier: AGPL-3.0-only
//
// Library input (CodeQL, on the 2.0.0 release): client-core is a package an app
// calls with its own strings, so trailing trims and the searchable-address check
// must be linear, and the preferences ledger must not write a prototype key.
// Each rewrite is checked against the regex it replaced on many inputs (same
// answers), and against the worst case that regex was slow on (now fast).
import { describe, expect, it } from "vitest";
import { searchableAddress } from "./contacts";
import { phoneHref } from "./contactDetails";
import { normalizeOrigin } from "./host";
import { PrefsLedger } from "./prefsLedger";
import { bumpRuleName } from "./ruleIdentity";
import { normalizeListKey } from "./bundles";
import { trimTrailingSlashes, trimTrailingSpace } from "./trimEnd";

const OLD_ADDRESS = (a: string): boolean =>
  /^[^\s"()@]+@[^\s"()@]+\.[^\s"()@]+$/.test(a) && !a.startsWith("*") && !a.startsWith("-");

/** Every string of length 0..n over a small alphabet that exercises each rule. */
function* strings(alphabet: string, n: number): Generator<string> {
  yield "";
  let layer = [""];
  for (let len = 1; len <= n; len++) {
    const next: string[] = [];
    for (const p of layer) for (const c of alphabet) next.push(p + c);
    for (const s of next) yield s;
    layer = next;
  }
}

/** Milliseconds `f` takes on `input`. */
function timed(f: (s: string) => unknown, input: string): number {
  const t0 = performance.now();
  f(input);
  return performance.now() - t0;
}

describe("trailing trims are the old regexes, in linear time", () => {
  it("trimTrailingSlashes answers as s.replace(/\\/+$/, '') on every short string", () => {
    for (const s of strings("/a ", 7)) expect(trimTrailingSlashes(s)).toBe(s.replace(/\/+$/, ""));
  });
  it("trimTrailingSpace answers as s.replace(/\\s+$/, '') on every short string", () => {
    for (const s of strings(" \t\n a", 5)) expect(trimTrailingSpace(s)).toBe(s.replace(/\s+$/, ""));
  });
  it("a long run that does not reach the end is fast", () => {
    const slashes = "/".repeat(200_000) + "x";
    const spaces = " ".repeat(200_000) + "x";
    expect(timed(normalizeOrigin, slashes)).toBeLessThan(100);
    expect(timed((s) => bumpRuleName(s, 2), spaces)).toBeLessThan(100);
  });
  it("can fail: the regex it replaced is measurably slow on the same input", () => {
    // Negative control: without this, "fast" could be a machine that is fast at
    // everything. A smaller input keeps the control itself cheap.
    const slashes = "/".repeat(20_000) + "x";
    const old = timed((s) => s.replace(/\/+$/, ""), slashes);
    const now = timed(trimTrailingSlashes, slashes);
    expect(old).toBeGreaterThan(now * 10);
  });
});

describe("a list's key is the old one, in linear time", () => {
  const OLD_KEY = (raw: string): string => {
    let v = raw;
    const i = v.lastIndexOf("<");
    if (i >= 0) {
      const j = v.indexOf(">", i + 1);
      if (j >= 0) v = v.slice(i + 1, j);
    }
    v = v.replace(/^ +| +$/g, "").toLowerCase().replaceAll("@", ".");
    return v.replace(/^[.<>* ]+|[.<>* ]+$/g, "");
  };
  it("answers as the old patterns on every short string", () => {
    for (const s of strings("<>@.* A\t", 5)) expect(normalizeListKey(s)).toBe(OLD_KEY(s));
  });
  it("a List-Id with a long run of spaces is fast, where the old pattern was slow", () => {
    const run = (n: number): string => "a" + " ".repeat(n) + "b";
    expect(timed(normalizeListKey, run(200_000))).toBeLessThan(100);
    expect(timed(OLD_KEY, run(20_000))).toBeGreaterThan(timed(normalizeListKey, run(20_000)) * 10);
  });
});

describe("a phone's link is the old one, in linear time", () => {
  const OLD_HREF = (value: string): string | null => {
    const main = value.split(/\s*(?:x|ext\.?|#)\s*\d+\s*$/i)[0] ?? "";
    if (/[a-z]/i.test(main)) return null;
    const digits = main.replace(/\D/g, "");
    if (digits.length < 3) return null;
    return `tel:${main.trim().startsWith("+") ? "+" : ""}${digits}`;
  };
  it("answers as the old pattern, with every short ending after a number", () => {
    for (const s of strings("1 xet.#", 5)) {
      expect(phoneHref("+155" + s)).toBe(OLD_HREF("+155" + s));
      expect(phoneHref(" " + s)).toBe(OLD_HREF(" " + s));
    }
  });
  it("a long run of spaces is fast, where the old pattern was slow", () => {
    const run = (n: number): string => "555" + " ".repeat(n) + "-";
    expect(timed(phoneHref, run(200_000))).toBeLessThan(100);
    expect(timed(OLD_HREF, run(20_000))).toBeGreaterThan(timed(phoneHref, run(20_000)) * 10);
  });
});

describe("searchableAddress keeps its rule and loses the backtracking", () => {
  it("answers as the old pattern on every short string over the characters that matter", () => {
    const differ: string[] = [];
    let n = 0;
    for (const s of strings('a@.-* "', 6)) {
      n++;
      if (searchableAddress(s) !== OLD_ADDRESS(s)) differ.push(s);
    }
    expect(n).toBeGreaterThan(100_000);
    expect(differ).toEqual([]);
  });
  it("examples", () => {
    expect(searchableAddress("ann@example.com")).toBe(true);
    expect(searchableAddress("ann@example")).toBe(false);
    expect(searchableAddress("ann@.com")).toBe(false);
    expect(searchableAddress("ann@example.")).toBe(false);
    expect(searchableAddress("a@b@c.d")).toBe(false);
    expect(searchableAddress("*@example.com")).toBe(false);
    expect(searchableAddress("ann smith@example.com")).toBe(false);
  });
  it("the input the old pattern was slow on is fast", () => {
    const evil = "!@!." + "!.".repeat(100_000) + "@";
    expect(timed(searchableAddress, evil)).toBeLessThan(100);
    expect(searchableAddress(evil)).toBe(false);
  });
});

describe("the preferences ledger never writes a prototype key", () => {
  it("a __proto__ family or field changes nothing outside the ledger", () => {
    const ledger = new PrefsLedger();
    // With a plain-object map, shadows["__proto__"] IS Object.prototype, so an
    // ordinary field written under that family lands on every object.
    ledger.beginWrite("__proto__", { polluted: true } as never);
    ledger.beginWrite("desk", JSON.parse('{"__proto__": {"polluted": true}}') as never);
    ledger.beginWrite("constructor", { polluted: true } as never);
    try {
      expect(({} as Record<string, unknown>)["polluted"]).toBeUndefined();
      expect(Object.prototype.hasOwnProperty.call(Object.prototype, "polluted")).toBe(false);
    } finally {
      delete (Object.prototype as Record<string, unknown>)["polluted"];
    }
  });
});
