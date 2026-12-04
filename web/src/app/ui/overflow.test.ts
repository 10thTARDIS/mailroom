// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { fitCount, nextCompact } from "./overflow";

describe("fitCount", () => {
  const widths = [40, 40, 40, 40]; // 4 controls, gap 8 => 184 px all together

  it("keeps everything when it fits and More is not always drawn", () => {
    expect(fitCount(widths, 184, 50, 8)).toBe(4);
  });

  it("moves the RIGHTMOST controls into More when the row is short", () => {
    // More (50) + 40 + 8 + 40 = 138 <= 150; a third would be 186 > 150
    expect(fitCount(widths, 150, 50, 8)).toBe(2);
  });

  it("reserves the More button even when everything would fit, if it is always drawn", () => {
    // 184 fits the four bare, but with More (50) reserved only two do
    expect(fitCount(widths, 184, 50, 8, true)).toBe(2);
    expect(fitCount(widths, 400, 50, 8, true)).toBe(4);
  });

  it("can fit nothing, never negative", () => {
    expect(fitCount(widths, 30, 50, 8)).toBe(0);
    expect(fitCount([], 100, 50, 8)).toBe(0);
  });
});

describe("nextCompact", () => {
  it("goes compact when the content is wider than the row, remembering what it needed", () => {
    expect(nextCompact({ compact: false, fullNeeds: 0 }, 400, 520)).toEqual({ compact: true, fullNeeds: 520 });
  });
  it("stays labelled when it fits (a pixel of rounding is not overflow)", () => {
    expect(nextCompact({ compact: false, fullNeeds: 0 }, 400, 401)).toEqual({ compact: false, fullNeeds: 0 });
  });
  it("does not flap: stays compact until the row is as wide as the labelled form needed", () => {
    const c = { compact: true, fullNeeds: 520 };
    expect(nextCompact(c, 519, 300)).toBe(c);
    expect(nextCompact(c, 520, 300)).toEqual({ compact: false, fullNeeds: 520 });
  });
});
