// SPDX-License-Identifier: AGPL-3.0-only

// The desk's flattened model (#375 increment 3, tabs since #151).
//
// What is worth testing here is not that arrays concatenate. It is the handful
// of facts the screen would otherwise get wrong in silence:
//
//   * NEEDS SORTING IS DRAWN, and drawn last, on All. It is the only section
//     whose mail no area claims and no drawer will ever sweep, so an All that
//     dropped it would hide mail with nowhere else to be shown — the one failure
//     a mail client must never have;
//   * the "show more" item appears ONLY when the window is a bound, or the desk
//     offers to fetch mail that is already on screen;
//   * the DRAWER is below the line, in the same list, so `j`/`k` walk across
//     the line and into it — and an area's own tab labels nothing, because the
//     tab is the label;
//   * an errored section is an error, never an empty one;
//   * `j`/`k` walk ROWS, crossing labels and the line — a cursor that can land
//     on a label is a cursor whose next keystroke does nothing.

import { describe, expect, it } from "vitest";

import { UNSORTED, cursorAfterRemoval, expandedKey, flatten, nextRowId, positionOf, rowIds, rowIndexOf } from "./flatten";
import type { DeskItem, DeskModel, DrawerView, SectionView } from "./flatten";

function section(key: string, areaId: string | null, over: Partial<SectionView> = {}): SectionView {
  return { key, areaId, ids: [], total: 0, count: 0, error: null, ...over };
}

function drawer(areaId: string, over: Partial<DrawerView> = {}): DrawerView {
  return { areaId, key: `d/${areaId}`, count: 0, ids: [], total: 0, error: null, ...over };
}

function model(over: Partial<DeskModel> = {}): DeskModel {
  return { view: "all", sections: [], drawers: [], ...over };
}

function kinds(items: DeskItem[]): string[] {
  return items.map((i) => i.kind);
}

describe("flatten: the All tab", () => {
  it("draws every area's mail, then ONE line, then every drawer — Needs sorting last above it", () => {
    const items = flatten(
      model({
        sections: [
          section("s/A", "A", { ids: ["1", "2"], total: 2, count: 2 }),
          section("s/B", "B", { ids: ["3"], total: 1, count: 1 }),
          section("s/none", null, { ids: ["4"], total: 1, count: 1 }),
        ],
        drawers: [
          drawer("A", { ids: ["d1"], total: 1, count: 1 }),
          drawer("B", { ids: ["d2", "d3"], total: 2, count: 2 }),
        ],
      }),
    );
    expect(kinds(items)).toEqual([
      "heading", "row", "row",
      "heading", "row",
      "heading", "row",
      "line",
      "drawer", "row",
      "drawer", "row", "row",
    ]);
    expect(items.filter((i) => i.kind === "line")).toHaveLength(1);
    const headings = items.filter((i) => i.kind === "heading");
    expect(headings.map((h) => (h.kind === "heading" ? h.areaId : "?"))).toEqual(["A", "B", null]);
    expect(rowIds(items)).toEqual(["1", "2", "3", "4", "d1", "d2", "d3"]);
  });

  it("groups by area under non-interactive labels, not by time", () => {
    // The choice #151's brief left open, pinned: the rows under a label are that
    // area's, in the order the server gave them — never merged and re-sorted.
    const items = flatten(
      model({
        sections: [
          section("s/A", "A", { ids: ["a-new", "a-old"], total: 2, count: 2 }),
          section("s/B", "B", { ids: ["b-newest"], total: 1, count: 1 }),
        ],
      }),
    );
    expect(rowIds(items)).toEqual(["a-new", "a-old", "b-newest"]);
  });

  it("leaves an area with nothing out of All — the tab row is where it stays visible", () => {
    const items = flatten(
      model({
        sections: [section("s/A", "A"), section("s/B", "B", { ids: ["3"], total: 1, count: 1 })],
        drawers: [drawer("A"), drawer("B")],
      }),
    );
    expect(items.filter((i) => i.kind === "heading")).toHaveLength(1);
    expect(items.filter((i) => i.kind === "drawer")).toHaveLength(0);
  });

  it("labels a drawer that counts mail even before its rows have been fetched", () => {
    const items = flatten(
      model({
        sections: [section("s/A", "A", { ids: ["1"], total: 1, count: 1 })],
        drawers: [drawer("A", { count: 40 })],
      }),
    );
    expect(kinds(items)).toEqual(["heading", "row", "line", "drawer"]);
  });

  it("carries the summary count and the section's own total separately", () => {
    // They answer different questions: the label prints what the AREA holds,
    // while the total is what the section's query said — and "Show N more" is a
    // bound on the second, not the first.
    const [heading] = flatten(
      model({ sections: [section("s/A", "A", { ids: ["1"], total: 218, count: 220 })] }),
    );
    expect(heading).toMatchObject({ kind: "heading", count: 220, total: 218 });
  });

  it("has no fold: the labels are not a way to hide an area", () => {
    // The model has no `collapsed`, and a label is data, not a control.
    const [heading] = flatten(
      model({ sections: [section("s/A", "A", { ids: ["1"], total: 1, count: 1 })] }),
    );
    expect(heading).not.toHaveProperty("collapsed");
  });

  it("adds a `more` item only when the window is a bound", () => {
    const bounded = flatten(
      model({ sections: [section("s/A", "A", { ids: ["1", "2"], total: 218, count: 218 })] }),
    );
    expect(bounded.filter((i) => i.kind === "more")).toEqual([
      { kind: "more", section: "s/A", remaining: 216 },
    ]);

    const whole = flatten(
      model({ sections: [section("s/A", "A", { ids: ["1", "2"], total: 2, count: 2 })] }),
    );
    expect(whole.some((i) => i.kind === "more")).toBe(false);
  });

  it("puts an errored section's error in place of its rows, and offers no `more`", () => {
    const items = flatten(
      model({
        sections: [section("s/A", "A", { ids: ["1"], total: 9, count: 9, error: "no route to host" })],
      }),
    );
    expect(kinds(items)).toEqual(["heading", "error", "line"]);
    expect(items[1]).toMatchObject({ kind: "error", message: "no route to host" });
  });

  it("collapses the part above the line to the empty state, keeping the line", () => {
    const items = flatten(model({ sections: [section("s/A", "A"), section("s/none", null)] }));
    expect(kinds(items)).toEqual(["empty", "line"]);
  });

  it("keeps the drawer under an empty state: nothing to review is not nothing", () => {
    const items = flatten(
      model({
        sections: [section("s/A", "A")],
        drawers: [drawer("A", { ids: ["d1"], total: 1, count: 1 })],
      }),
    );
    expect(kinds(items)).toEqual(["empty", "line", "drawer", "row"]);
  });

  it("is not empty when a section merely FAILED — unknown is not nothing", () => {
    const items = flatten(model({ sections: [section("s/A", "A", { error: "boom" })] }));
    expect(kinds(items)).toEqual(["heading", "error", "line"]);
  });

  it("marks the rows below the line, and only those", () => {
    const items = flatten(
      model({
        sections: [section("s/A", "A", { ids: ["1"], total: 1, count: 1 })],
        drawers: [drawer("A", { ids: ["d1"], total: 1, count: 1 })],
      }),
    );
    const rows = items.filter((i) => i.kind === "row");
    expect(rows.map((r) => (r.kind === "row" ? r.below : null))).toEqual([false, true]);
  });
});

describe("flatten: an area's own tab", () => {
  const tab = (over: Partial<DeskModel> = {}): DeskModel =>
    model({
      view: "A",
      sections: [section("s/A", "A", { ids: ["1", "2"], total: 2, count: 2 })],
      drawers: [drawer("A", { ids: ["d1", "d2"], total: 2, count: 2 })],
      ...over,
    });

  it("is the mail that needs you, then the line, then THAT area's drawer, with no labels", () => {
    const items = flatten(tab());
    expect(kinds(items)).toEqual(["row", "row", "line", "row", "row"]);
  });

  it("names its area on the line, so the line can summarise that drawer", () => {
    const [, , line] = flatten(tab());
    expect(line).toEqual({ kind: "line", areaId: "A" });
  });

  it("puts the drawer below the line in the SAME list, so j/k cross it", () => {
    const items = flatten(tab());
    expect(nextRowId(items, "2", 1)).toBe("d1");
    expect(nextRowId(items, "d1", -1)).toBe("2");
    expect(rowIndexOf(items, "d1")).toBe(3);
  });

  it("shows a drawer's error in place of its rows", () => {
    const items = flatten(tab({ drawers: [drawer("A", { count: 5, error: "gone" })] }));
    expect(kinds(items)).toEqual(["row", "row", "line", "error"]);
  });

  it("offers `more` for a drawer that is a bound", () => {
    const items = flatten(tab({ drawers: [drawer("A", { ids: ["d1"], total: 90, count: 90 })] }));
    expect(items[items.length - 1]).toEqual({ kind: "more", section: "d/A", remaining: 89 });
  });

  it("with nothing to review, says so and still shows the line and the drawer", () => {
    const items = flatten(tab({ sections: [section("s/A", "A")] }));
    expect(kinds(items)).toEqual(["empty", "line", "row", "row"]);
    expect(items[0]).toEqual({ kind: "empty", view: "A" });
  });

  it("is only the line when the area is empty everywhere", () => {
    const items = flatten(tab({ sections: [section("s/A", "A")], drawers: [drawer("A")] }));
    expect(kinds(items)).toEqual(["empty", "line"]);
  });
});

describe("flatten: the Needs sorting tab", () => {
  it("is its mail and a line that summarises the whole desk, for it has no drawer", () => {
    const items = flatten(
      model({
        view: UNSORTED,
        sections: [section("s/none", null, { ids: ["u1"], total: 1, count: 1 })],
        drawers: [],
      }),
    );
    expect(kinds(items)).toEqual(["row", "line"]);
    expect(items[1]).toEqual({ kind: "line", areaId: null });
  });
});

describe("nextRowId", () => {
  const items = flatten(
    model({
      sections: [
        section("s/A", "A", { ids: ["a1", "a2"], total: 2, count: 2 }),
        section("s/B", "B", { ids: ["b1"], total: 1, count: 1 }),
      ],
      drawers: [drawer("A", { ids: ["d1"], total: 1, count: 1 })],
    }),
  );

  it("walks rows only — across labels and the line", () => {
    expect(nextRowId(items, "a1", 1)).toBe("a2");
    expect(nextRowId(items, "a2", 1)).toBe("b1"); // over B's label
    expect(nextRowId(items, "b1", 1)).toBe("d1"); // over the line and the drawer's label
    expect(nextRowId(items, "d1", -1)).toBe("b1");
  });

  it("stays put at either end rather than wrapping", () => {
    expect(nextRowId(items, "d1", 1)).toBe("d1");
    expect(nextRowId(items, "a1", -1)).toBe("a1");
  });

  it("starts from the near end when the cursor is not on this tab", () => {
    expect(nextRowId(items, null, 1)).toBe("a1");
    expect(nextRowId(items, null, -1)).toBe("d1");
    expect(nextRowId(items, "elsewhere", 1)).toBe("a1");
  });

  it("finds nothing in a tab with no rows", () => {
    expect(nextRowId(flatten(model()), null, 1)).toBeNull();
  });
});

describe("positionOf (#375 increment 7)", () => {
  const items = flatten(
    model({
      sections: [
        section("s/A", "A", { ids: ["a1", "a2"], total: 2, count: 2 }),
        section("s/B", "B", { ids: ["b1"], total: 1, count: 1 }),
      ],
    }),
  );

  it("counts from one, because it is a sentence a person reads", () => {
    expect(positionOf(items, "a1")).toEqual({ index: 1, count: 3 });
    expect(positionOf(items, "a2")).toEqual({ index: 2, count: 3 });
    expect(positionOf(items, "b1")).toEqual({ index: 3, count: 3 });
  });

  it("counts ROWS, not items — labels and the line are not messages", () => {
    // heading,row,row,heading,row,line = 6 items and 3 messages. A denominator of
    // 6 would promise three messages that are not reachable by swiping.
    expect(items).toHaveLength(6);
    expect(positionOf(items, "a1")?.count).toBe(3);
  });

  it("counts the drawer's rows too: they are in the same list", () => {
    const withDrawer = flatten(
      model({
        view: "A",
        sections: [section("s/A", "A", { ids: ["a1"], total: 1, count: 1 })],
        drawers: [drawer("A", { ids: ["d1"], total: 1, count: 1 })],
      }),
    );
    expect(positionOf(withDrawer, "d1")).toEqual({ index: 2, count: 2 });
  });

  it("is null for a message the list does not contain, or for no message", () => {
    expect(positionOf(items, "nope")).toBeNull();
    expect(positionOf(items, null)).toBeNull();
  });
});

describe("rowIndexOf", () => {
  it("is the ITEM index, which is what the virtual window is measured in", () => {
    const items = flatten(
      model({ sections: [section("s/A", "A", { ids: ["a1", "a2"], total: 2, count: 2 })] }),
    );
    expect(rowIndexOf(items, "a1")).toBe(1); // after the label
    expect(rowIndexOf(items, "a2")).toBe(2);
    expect(rowIndexOf(items, null)).toBe(-1);
    expect(rowIndexOf(items, "nope")).toBe(-1);
  });
});

// #685: the cursor's row left (archived, trashed, snoozed) — the cursor takes
// the row that took its place, which is where the reading pane's advance goes
// too. Moving it to the TOP was what scrolled the desk twice on every archive.
describe("cursorAfterRemoval", () => {
  const before = ["a", "b", "c", "d", "e"];

  it("leaves a cursor whose row is still there alone", () => {
    expect(cursorAfterRemoval(before, before, "c")).toBe("c");
  });

  it("takes the row after the one that left, not the first row", () => {
    expect(cursorAfterRemoval(before, ["a", "b", "d", "e"], "c")).toBe("d");
  });

  it("skips rows that left with it", () => {
    expect(cursorAfterRemoval(before, ["a", "b", "e"], "c")).toBe("e");
  });

  it("falls back to the nearest row above when nothing below survived", () => {
    expect(cursorAfterRemoval(before, ["a", "b"], "e")).toBe("b");
    expect(cursorAfterRemoval(before, ["a"], "c")).toBe("a");
  });

  it("starts at the top when the cursor was never on this list, or nothing is", () => {
    expect(cursorAfterRemoval(before, ["x", "y"], "zz")).toBe("x");
    expect(cursorAfterRemoval(before, ["x", "y"], null)).toBe("x");
    expect(cursorAfterRemoval(before, [], "c")).toBeNull();
  });

  it("finds a neighbour that a reload has moved", () => {
    // The surviving neighbour is the first FORMER successor still present,
    // wherever the new list put it.
    expect(cursorAfterRemoval(before, ["d", "a", "b"], "c")).toBe("d");
  });
});

describe("flatten: a bundle (ADR-065)", () => {
  const group = (id: string, ids: string[]) => ({
    id,
    member: { kind: "address" as const, key: id },
    isMember: true,
    name: id,
    ids,
    unreadIds: ids,
    newestId: ids[0] as string,
    newestSubject: "s",
    newestAt: "2026-12-01T00:00:00Z",
  });
  const bundle = (over: Partial<SectionView> = {}): SectionView =>
    section("s/B", "B", {
      ids: ["1", "2", "3"],
      total: 3,
      count: 3,
      bundle: { groups: [group("a@example.com", ["1", "2"]), group("b@example.com", ["3"])], moreKey: null, held: 0 },
      ...over,
    });

  it("draws one row per member plus its actions, and none of the messages until a member is opened", () => {
    const items = flatten(model({ view: "B", sections: [bundle()] }));
    expect(kinds(items)).toEqual(["bundleHead", "member", "memberActions", "member", "memberActions"]);
  });

  it("has NO line on a bundle's own tab, and opening a member shows exactly its messages", () => {
    const expanded = new Set([expandedKey("s/B", "a@example.com")]);
    const items = flatten(model({ view: "B", sections: [bundle()], expanded }));
    expect(kinds(items)).toEqual(["bundleHead", "member", "memberActions", "row", "row", "member", "memberActions"]);
    expect(items.filter((i) => i.kind === "line")).toHaveLength(0);
    expect(rowIds(items)).toEqual(["1", "2"]);
  });

  it("keeps the line on the All tab, which still holds other areas", () => {
    const items = flatten(
      model({ sections: [bundle(), section("s/C", "C", { ids: ["9"], total: 1, count: 1 })] }),
    );
    expect(items.filter((i) => i.kind === "line")).toHaveLength(1);
  });

  it("says when the pages are not all loaded, and offers to load more (a bound is reported)", () => {
    const items = flatten(
      model({ view: "B", sections: [bundle({ total: 10, bundle: { groups: [group("a@example.com", ["1"])], moreKey: "s/B", held: 0 } })] }),
    );
    expect(items.some((i) => i.kind === "bundlePartial" && i.loaded === 3 && i.total === 10)).toBe(true);
    expect(items.some((i) => i.kind === "more" && i.remaining === 7)).toBe(true);
  });

  it("says how many messages wait, also when nothing else is there (ADR-083)", () => {
    const waiting = (ids: string[]): SectionView =>
      bundle({ ids, total: ids.length, count: ids.length, bundle: { groups: ids.length > 0 ? [group("a@example.com", ids)] : [], moreKey: null, held: 4 } });
    expect(kinds(flatten(model({ view: "B", sections: [waiting(["1"])] })))).toEqual(["bundleHead", "bundleHeld", "member", "memberActions"]);
    expect(kinds(flatten(model({ view: "B", sections: [waiting([])] })))).toEqual(["bundleHeld"]);
    expect(kinds(flatten(model({ sections: [waiting([])] })))).toEqual(["heading", "bundleHeld", "line"]);
  });

  it("says nothing about coverage when every message is loaded (negative control)", () => {
    const items = flatten(model({ view: "B", sections: [bundle()] }));
    expect(items.some((i) => i.kind === "bundlePartial" || i.kind === "more")).toBe(false);
  });
});
