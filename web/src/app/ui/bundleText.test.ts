// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { bundleRefusalText } from "./bundleText";

describe("bundleRefusalText", () => {
  it("turns the list-with-members refusal into plain words", () => {
    const text = bundleRefusalText(
      "Refused: store: a bundle that holds members cannot become a list; remove its members first",
    );
    expect(text).toContain("Remove this bundle's senders and lists first");
    expect(text).not.toContain("store:");
  });

  it("explains a member already in another bundle", () => {
    expect(bundleRefusalText("Refused: store: member already belongs to another bundle")).toBe(
      "That sender or list is already in another bundle.",
    );
  });

  it("explains an invalid member", () => {
    expect(bundleRefusalText("Refused: store: invalid bundle member: x is not an address")).toBe(
      "Mailroom can't bundle that sender or list.",
    );
  });

  it("shows an answer it does not know rather than swallowing it", () => {
    expect(bundleRefusalText("Refused: something new")).toContain("something new");
  });
});
