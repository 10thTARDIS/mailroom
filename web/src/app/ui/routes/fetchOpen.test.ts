// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { shouldFetchOpen } from "./fetchOpen";

describe("shouldFetchOpen (#418)", () => {
  it("fetches an open message the state does not have", () => {
    expect(shouldFetchOpen("m1", false, null)).toBe(true);
  });
  it("does not fetch a message the state already has", () => {
    expect(shouldFetchOpen("m1", true, null)).toBe(false);
  });
  it("asks once per id, so a missing or deleted message is not fetched on every render", () => {
    expect(shouldFetchOpen("m1", false, "m1")).toBe(false);
    expect(shouldFetchOpen("m2", false, "m1")).toBe(true);
  });
  it("does nothing with no message open", () => {
    expect(shouldFetchOpen(null, false, null)).toBe(false);
  });
});
