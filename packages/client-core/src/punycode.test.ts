// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { asciiHost, unicodeHost } from "./punycode";

describe("host names in both forms", () => {
  // Node's own conversion is the reference: a second implementation, not our belief.
  it.each([
    "münchen.example", "bücher.example", "mañana.example", "пример.example", "почта.пример", "例え.テスト",
    "مثال.example", "ünïcödé-with-hyphen.example", "a中b国c.example", "ελλάδα.example", "한국.example", "ß.example",
    "𐐨𐐩.example", "मेल.example",
  ])("%s", (host) => {
    const ascii = new URL(`https://${host}`).hostname;
    expect(asciiHost(host)).toBe(ascii);
    expect(unicodeHost(ascii)).toBe(host);
  });

  it("leaves an ordinary name alone, in lower case", () => {
    expect(asciiHost("Mail.Example.COM")).toBe("mail.example.com");
    expect(unicodeHost("mail.example.com")).toBeNull();
  });

  it.each(["", ".", "a..b", "-a.example", "a-.example", "a b.example", "a_b.example", "a/b", "a:b", "a@b", "a%2eb",
    "a\u202eb.example", "a\u200bb.example", "a\u2215b.example", "x".repeat(64) + ".example", ("x".repeat(60) + ".").repeat(5) + "example",
  ])("refuses %j", (host) => {
    expect(asciiHost(host)).toBeNull();
  });

  it("shows no other form when there is none that leads back", () => {
    // Not valid, too large, plain letters dressed up, and one that hides a space.
    for (const h of ["xn--.example", "xn--99999999.example", "xn--mail-.example", "xn--a-ecp.example", "xn--zzzzzzzzzzzzzz.example"]) {
      expect(unicodeHost(h)).toBeNull();
    }
  });
});
