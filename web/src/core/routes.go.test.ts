// SPDX-License-Identifier: AGPL-3.0-only

// #/go/<emailId>/<partId>/<n> (ADR-063, #319): the link warning page's route.
// It names a link by position and never carries an address.

import { describe, expect, it } from "vitest";

import { escapeTarget, formatRoute, isListRoute, parseRoute } from "./routes";

describe("the link warning route", () => {
  it("round-trips", () => {
    const r = parseRoute("#/go/01J0EXAMPLEEMAIL00000001/1.2/3");
    expect(r).toEqual({ page: "go", emailId: "01J0EXAMPLEEMAIL00000001", partId: "1.2", n: 3 });
    expect(formatRoute(r)).toBe("#/go/01J0EXAMPLEEMAIL00000001/1.2/3");
  });

  it("is not a list, so it never becomes the remembered list", () => {
    expect(isListRoute(parseRoute("#/go/E1/1/0"))).toBe(false);
  });

  it.each(["#/go", "#/go/E1", "#/go/E1/1", "#/go/E1/1/x", "#/go/E1/1/-1", "#/go/E 1/1/0", "#/go/E1/1/0.5"])(
    "treats %s as a link that is not there, never as the inbox",
    (hash) => {
      expect(parseRoute(hash)).toEqual({ page: "go", emailId: "", partId: "", n: null });
    },
  );

  it("takes no address from a query: formatting drops everything but the three ids", () => {
    const r = parseRoute("#/go/E1/1/0?u=https%3A%2F%2Fattacker.example%2F");
    expect(formatRoute(r)).toBe("#/go/E1/1/0");
  });

  it("Escape goes back to the message", () => {
    expect(escapeTarget(parseRoute("#/go/E1/1/0"))).toMatchObject({ page: "inbox", m: "E1" });
  });
});
