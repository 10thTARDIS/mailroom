// SPDX-License-Identifier: AGPL-3.0-only

// Which rows an importance verb changes (#921, #392). The MIXED selection is
// the case: a bulk gesture must leave rows already on its side alone, both
// when it is sent and when it is undone.

import { describe, expect, it } from "vitest";

import { allOnSide, importanceSide, importantChange } from "./importantVerb";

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
  it("a row with no side (unscored) changes either way: the server records the placement", () => {
    expect(importantChange(["a", "b"], [true, null], false).changed).toEqual(["a", "b"]);
    expect(importantChange(["a", "b"], [true, null], true).changed).toEqual(["b"]);
    expect(importantChange(["a"], [null], false).changed).toEqual(["a"]);
  });
});

describe("allOnSide (#392)", () => {
  it("is true only when every row is on that side", () => {
    expect(allOnSide([true, true], true)).toBe(true);
    expect(allOnSide([true, false], true)).toBe(false);
    expect(allOnSide([false, false], false)).toBe(true);
    expect(allOnSide([true, false], false)).toBe(false);
  });
  it("is false when any row has no side, so neither verb shows pressed for it", () => {
    expect(allOnSide([null], false)).toBe(false);
    expect(allOnSide([false, null], false)).toBe(false);
  });
  it("is false for an empty selection on either side", () => {
    expect(allOnSide([], true)).toBe(false);
    expect(allOnSide([], false)).toBe(false);
  });
});

describe("importanceSide: the side the Inbox draws (2.1.0-rc.1 retest)", () => {
  it("the user's own placement wins over the score", () => {
    expect(importanceSide({ priorityScore: 0.1, lineSide: "surface" }, 0.5)).toBe(true);
    expect(importanceSide({ priorityScore: 0.9, lineSide: "drawer" }, 0.5)).toBe(false);
  });
  it("with no placement, the score is compared with the USER'S line, not isImportant's fixed 0.6", () => {
    // The retest's case: above the user's line (0.4) but below 0.6, so
    // isImportant is false. It is Important, and Not important must act on it.
    const e = { priorityScore: 0.5, isImportant: false, lineSide: null };
    expect(importanceSide(e, 0.4)).toBe(true);
    expect(importantChange(["m"], [importanceSide(e, 0.4)], false).changed).toEqual(["m"]);
    expect(importanceSide({ priorityScore: 0.3, isImportant: false }, 0.4)).toBe(false);
    expect(importanceSide({ priorityScore: 0.4 }, 0.4)).toBe(true);
  });
  it("an unscored message has no side", () => {
    expect(importanceSide({ priorityScore: null, isImportant: false }, 0.4)).toBeNull();
    expect(importanceSide({}, 0.4)).toBeNull();
    expect(importanceSide(null, 0.4)).toBeNull();
  });
  it("without a known threshold, it falls back to isImportant", () => {
    expect(importanceSide({ priorityScore: 0.7, isImportant: true }, null)).toBe(true);
    expect(importanceSide({ priorityScore: 0.5, isImportant: false }, undefined)).toBe(false);
  });
});
