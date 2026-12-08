// SPDX-License-Identifier: AGPL-3.0-only

// The desk's tabs as data (#151): which tabs there are, what they count, which
// are dimmed, which tab a link means, and where the next-tab key goes.

import { describe, expect, it } from "vitest";

import type { Area, AreaSummaryRow } from "@mailroom/client-core/jmap";
import { UNSORTED } from "./flatten";
import { ALL_TAB, buildTabs, resolveTab, stepTab } from "./tabModel";

const area = (id: string, name: string, position: number): Area =>
  ({ id, name, position, labelId: `L-${id}`, tabs: [], labelIds: [] }) as unknown as Area;

const row = (areaId: string | null, surface: number, drawer: number, unscored = 0): AreaSummaryRow =>
  ({ areaId, surface, drawer, unscored }) as unknown as AreaSummaryRow;

const NAMES = { all: "All", unsorted: "Needs sorting" };

describe("buildTabs", () => {
  const areas = [area("B", "Bills", 1), area("A", "Family", 0), area("C", "Receipts", 2)];
  const rows = [row("A", 3, 2), row("B", 4, 0), row("C", 0, 0)];

  it("is All first, then one per area in rail (position) order", () => {
    const tabs = buildTabs(areas, rows, NAMES, ALL_TAB);
    expect(tabs.map((t) => t.id)).toEqual(["all", "A", "B", "C"]);
    expect(tabs.map((t) => t.name)).toEqual(["All", "Family", "Bills", "Receipts"]);
  });

  it("counts the mail that needs you — above the line — never the drawer", () => {
    const tabs = buildTabs(areas, rows, NAMES, ALL_TAB);
    expect(tabs.map((t) => t.count)).toEqual([7, 3, 4, 0]);
    // The drawer is its own number, which is what keeps a tab from promising
    // mail that is all below the line.
    expect(tabs.find((t) => t.id === "A")?.drawer).toBe(2);
  });

  it("dims an area with nothing above the line AND an empty drawer — and keeps it", () => {
    const tabs = buildTabs(areas, rows, NAMES, ALL_TAB);
    expect(tabs.find((t) => t.id === "C")).toMatchObject({ dimmed: true });
    expect(tabs.filter((t) => t.dimmed).map((t) => t.id)).toEqual(["C"]);
  });

  it("does NOT dim an area whose only mail is in its drawer", () => {
    const tabs = buildTabs([area("A", "Family", 0)], [row("A", 0, 5)], NAMES, ALL_TAB);
    expect(tabs[1]).toMatchObject({ id: "A", count: 0, drawer: 5, dimmed: false });
  });

  it("never dims All", () => {
    expect(buildTabs([], [], NAMES, ALL_TAB)[0]).toMatchObject({ id: "all", dimmed: false });
  });

  it("adds Needs sorting last only while it holds mail, or is the tab being looked at", () => {
    expect(buildTabs(areas, rows, NAMES, ALL_TAB).some((t) => t.id === UNSORTED)).toBe(false);
    const withUnsorted = buildTabs(areas, [...rows, row(null, 2, 1)], NAMES, ALL_TAB);
    expect(withUnsorted[withUnsorted.length - 1]).toMatchObject({ id: UNSORTED, count: 3 });
    const selected = buildTabs(areas, rows, NAMES, UNSORTED);
    expect(selected[selected.length - 1]).toMatchObject({ id: UNSORTED, count: 0, dimmed: true });
  });
});

describe("resolveTab — a link made real", () => {
  const areas = [area("A", "Family", 0)];

  it("maps no tab and All to All, and an existing area to itself", () => {
    expect(resolveTab(null, areas, true)).toBe("all");
    expect(resolveTab("all", areas, true)).toBe("all");
    expect(resolveTab("A", areas, true)).toBe("A");
    expect(resolveTab(UNSORTED, areas, true)).toBe(UNSORTED);
  });

  it("opens All for an area that does not exist, rather than an empty tab", () => {
    expect(resolveTab("GONE", areas, true)).toBe("all");
  });

  it("believes an area id before the areas have loaded, rather than flashing All", () => {
    expect(resolveTab("A", [], false)).toBe("A");
  });
});

describe("stepTab — the next-tab keys", () => {
  const tabs = buildTabs([area("A", "Family", 0), area("B", "Bills", 1)], [], NAMES, ALL_TAB);

  it("moves one along in either direction", () => {
    expect(stepTab(tabs, "all", 1)).toBe("A");
    expect(stepTab(tabs, "A", 1)).toBe("B");
    expect(stepTab(tabs, "B", -1)).toBe("A");
  });

  it("stops at the ends rather than wrapping", () => {
    expect(stepTab(tabs, "B", 1)).toBe("B");
    expect(stepTab(tabs, "all", -1)).toBe("all");
  });

  it("starts from All when the current tab is not in the row", () => {
    expect(stepTab(tabs, "nope", 1)).toBe("A");
  });
});
