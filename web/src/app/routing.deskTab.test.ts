// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The desk's selected tab is REMEMBERED PER DEVICE and REFLECTED IN THE URL
// (#151): choosing a tab writes it to this device, and a bare `#/inbox` opens
// where the user was; a link that names a tab always wins over the memory.

import { beforeEach, describe, expect, it } from "vitest";

import { formatRoute, parseRoute } from "../core/routes";
import type { Route } from "../core/routes";
import { applyRemembered, loadScope, rememberedFrom, saveScope } from "./routing";

const AREA = "01JBQZ3K7WX2N4Y6P8R0S1T2AR";
const OTHER = "01JBQZ3K7WX2N4Y6P8R0S1T2AS";

beforeEach(() => localStorage.clear());

describe("the selected desk tab, per device", () => {
  it("is written when a tab is chosen and read back on the next visit", () => {
    saveScope({ page: "inbox", tab: AREA });
    expect(loadScope()).toEqual({ tab: AREA });
    // A bare #/inbox then opens on it — through the redirect the app performs.
    expect(applyRemembered({ page: "inbox", tab: null }, loadScope())).toEqual({
      page: "inbox",
      tab: AREA,
    });
  });

  it("remembers All as a choice of its own, not as the absence of one", () => {
    saveScope({ page: "inbox", tab: AREA });
    saveScope({ page: "inbox", tab: "all" });
    expect(loadScope().tab).toBe("all");
    expect(applyRemembered({ page: "inbox", tab: null }, loadScope())).toEqual({ page: "inbox", tab: "all" });
  });

  it("never overrides a link that names a tab", () => {
    expect(applyRemembered({ page: "inbox", tab: OTHER }, { tab: AREA })).toBeNull();
  });

  it("round-trips through the URL: what is chosen is what a link says", () => {
    const route: Route = { page: "inbox", tab: AREA, acct: "ACC1" };
    expect(parseRoute(formatRoute(route))).toEqual(route);
    expect(formatRoute({ page: "inbox", tab: AREA })).toBe(`#/inbox/${AREA}`);
    expect(rememberedFrom(parseRoute(`#/inbox/${AREA}`), {})).toEqual({ tab: AREA });
  });

  it("drops the two halves this desk had before tabs, rather than keeping a tab that is gone", () => {
    localStorage.setItem("mailroom.route.scope", JSON.stringify({ tab: "rest", acct: "ACC1" }));
    expect(loadScope()).toEqual({ acct: "ACC1" });
    localStorage.setItem("mailroom.route.scope", JSON.stringify({ tab: "review" }));
    expect(loadScope()).toEqual({});
  });

  it("is not thrown by a hand-edited value", () => {
    localStorage.setItem("mailroom.route.scope", JSON.stringify({ tab: 7 }));
    expect(loadScope()).toEqual({});
  });
});
