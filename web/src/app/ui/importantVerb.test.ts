// SPDX-License-Identifier: AGPL-3.0-only

// Which rows an importance verb changes (#921, #392). The MIXED selection is
// the case: a bulk gesture must leave rows already on its side alone, both
// when it is sent and when it is undone.

import { describe, expect, it } from "vitest";

import { allOnSide, effectiveImportant, importantChange } from "./importantVerb";

describe("importantChange (#392)", () => {
  it("Mark as important sends only the rows that are not important", () => {
    const r = importantChange(["a", "b", "c"], [true, false, false], true);
    expect(r.important).toBe(true);
    expect(r.changed).toEqual(["b", "c"]);
  });
  it("Not important sends only the rows that are important, so Undo flips only those", () => {
    const r = importantChange(["a", "b", "c"], [true, false, true], false);
    expect(r.important).toBe(false);
    expect(r.changed).toEqual(["a", "c"]);
  });
  it("a selection already on the verb's side changes nothing", () => {
    expect(importantChange(["a", "b"], [false, false], false).changed).toEqual([]);
    expect(importantChange(["a", "b"], [true, true], true).changed).toEqual([]);
  });
  it("a missing flag (never-scored, unknown row) counts as not important", () => {
    expect(importantChange(["a", "b"], [true], false).changed).toEqual(["a"]);
    expect(importantChange(["a", "b"], [true], true).changed).toEqual(["b"]);
  });
});

describe("allOnSide (#392)", () => {
  it("is true only when every row is on that side", () => {
    expect(allOnSide([true, true], true)).toBe(true);
    expect(allOnSide([true, false], true)).toBe(false);
    expect(allOnSide([false, false], false)).toBe(true);
    expect(allOnSide([true, false], false)).toBe(false);
  });
  it("is false for an empty selection on either side", () => {
    expect(allOnSide([], true)).toBe(false);
    expect(allOnSide([], false)).toBe(false);
  });
});

describe("effectiveImportant (#392)", () => {
  it("the user's own placement wins over the score", () => {
    expect(effectiveImportant({ isImportant: false, lineSide: "surface" })).toBe(true);
    expect(effectiveImportant({ isImportant: true, lineSide: "drawer" })).toBe(false);
  });
  it("with no placement, the score decides", () => {
    expect(effectiveImportant({ isImportant: true, lineSide: null })).toBe(true);
    expect(effectiveImportant({ isImportant: false })).toBe(false);
    expect(effectiveImportant(null)).toBe(false);
  });
});
