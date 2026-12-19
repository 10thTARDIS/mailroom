// SPDX-License-Identifier: AGPL-3.0-only
import { describe, expect, it } from "vitest";
import { emphasisedDomain } from "./LinkWarning";

describe("emphasisedDomain uses the server's registrable domain, never a guess", () => {
  it("a host under a private public suffix is its own domain (the guess would say github.io)", () => {
    expect(emphasisedDomain("evil.github.io", "evil.github.io")).toEqual({ prefix: "", domain: "evil.github.io" });
    expect(emphasisedDomain("login.evil.github.io", "evil.github.io")).toEqual({ prefix: "login.", domain: "evil.github.io" });
  });
  it("a three-label registrable domain", () => {
    expect(emphasisedDomain("www.bank.example.co.uk", "example.co.uk")).toEqual({ prefix: "www.bank.", domain: "example.co.uk" });
  });
  it("a decoded host is matched by label count against the ASCII domain", () => {
    expect(emphasisedDomain("www.bücher.example", "xn--bcher-kva.example")).toEqual({ prefix: "www.", domain: "bücher.example" });
  });
  it("no domain (IP literal, older server) or one that does not fit: the whole host is emphasised", () => {
    expect(emphasisedDomain("192.0.2.1", "")).toEqual({ prefix: "", domain: "192.0.2.1" });
    expect(emphasisedDomain("a.example", undefined)).toEqual({ prefix: "", domain: "a.example" });
    expect(emphasisedDomain("example", "too.many.labels.example")).toEqual({ prefix: "", domain: "example" });
  });
});
