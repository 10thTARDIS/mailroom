// SPDX-License-Identifier: AGPL-3.0-only

// The contacts page's routes (#816). They live with the route module, which is
// the web app's navigation, not part of the client-core package.

import { describe, expect, it } from "vitest";

import { formatRoute, parseRoute, escapeTarget, isListRoute } from "./routes";

describe("the contacts routes", () => {
  it("round-trip the list's filter, sort and text, on the list and on a contact", () => {
    for (const hash of [
      "#/contacts",
      "#/contacts?filter=vip",
      "#/contacts?filter=blocked&sort=last&q=ada",
      "#/contacts/01M5GYA96GBQWF3MN8Q7PR9T1M?filter=key",
    ]) {
      expect(formatRoute(parseRoute(hash))).toBe(hash);
    }
    expect(parseRoute("#/contacts?filter=saved")).toEqual({ page: "contacts" });
    expect(parseRoute("#/contacts?filter=nonsense")).toEqual({ page: "contacts" });
  });

  it("Escape on a contact returns to the list it came from; on the list it does nothing", () => {
    const r = parseRoute("#/contacts/01M5GYA96GBQWF3MN8Q7PR9T1M?filter=blocked&q=the");
    expect(escapeTarget(r)).toEqual({ page: "contacts", filter: "blocked", q: "the" });
    expect(escapeTarget(parseRoute("#/contacts"))).toBeNull();
  });

  it("is not a message list, so the mail list underneath is kept", () => {
    expect(isListRoute(parseRoute("#/contacts"))).toBe(false);
  });
});
