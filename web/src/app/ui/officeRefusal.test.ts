// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { OFFICE_REFUSAL_CODES, officeRefusalText } from "./officeRefusal";

describe("officeRefusalText", () => {
  it("has its own sentence for every code the server can send, each leading with the meaning", () => {
    const seen = new Set<string>();
    for (const code of OFFICE_REFUSAL_CODES) {
      const s = officeRefusalText(code, "ignored");
      expect(s, code).toMatch(/^Can't preview: /);
      expect(s).not.toBe("ignored");
      expect(seen.has(s), `${code} repeats a sentence`).toBe(false);
      seen.add(s);
    }
  });

  it("names macros plainly", () => {
    expect(officeRefusalText("macroEnabled", "")).toBe("Can't preview: this document contains macros.");
  });

  it("uses the server's sentence for an unknown code, then a generic one", () => {
    expect(officeRefusalText("brandNew", "Can't preview: brand new.")).toBe("Can't preview: brand new.");
    expect(officeRefusalText("brandNew", "<b>x</b>")).toMatch(/No preview/);
  });
});
