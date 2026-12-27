// SPDX-License-Identifier: AGPL-3.0-only

// NO REPLACEMENT CHARACTERS IN THE INTERFACE'S WORDS. A dash once arrived as
// U+FFFD ("Nothing remembered \uFFFD every message…") and shipped in Settings
// for months: the string compiled, rendered, and read as garbage. The source is
// checked, not the rendered strings, so a broken byte anywhere in the catalog
// fails here.

import { describe, expect, it } from "vitest";

import src from "./locales/en.ts?raw";

describe("i18n catalogue encoding", () => {
  it("holds no U+FFFD replacement character", () => {
    const lines = src.split("\n").flatMap((l: string, i: number) => (l.includes("\uFFFD") ? [`${i + 1}: ${l.trim()}`] : []));
    expect(lines).toEqual([]);
  });
});
