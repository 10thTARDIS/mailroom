// SPDX-License-Identifier: AGPL-3.0-only

// ONE QUEUE, ONE NAME (#162). "Needs a category" (the classifier's queue) and
// "Needs sorting" (the desk's pile of mail no area claims) were presented as two
// similarly named places. They are one place: the sidebar entry, `g n`, the command
// palette and `#/inbox/sort` all open the same list, and it is called Needs sorting.
// The category questions (batches, "where do these go?") are inside it.

import { describe, expect, it } from "vitest";

import { viewForRoute } from "../../core/routes";
import { viewKey } from "@mailroom/client-core/sync";
import { gotoTarget } from "./goto";
import { t } from "../i18n";

const catalog = import.meta.glob("../locales/en.ts", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

describe("Needs sorting is the only name of the queue", () => {
  it("the palette, the sidebar and the shortcut all say Needs sorting", () => {
    expect(t("nav.needsCategory")).toBe("Needs sorting");
    expect(t("rail.needsSorting")).toBe("Needs sorting");
    expect(t("desk.section.needsSorting")).toBe("Needs sorting");
    expect(t("shortcuts.goto")).toContain("Needs sorting");
  });

  it("no catalog string still offers 'Needs a category' as a place", () => {
    const src = Object.values(catalog)[0] ?? "";
    const lines = src.split("\n").filter((l: string) => !/^\s*\/\//.test(l));
    expect(lines.filter((l) => /needs a category/i.test(l))).toEqual([]);
  });

  it("the sidebar's entry and `g n` open the same list", () => {
    const sidebar = viewForRoute({ page: "inbox", tab: null, sort: true });
    const target = gotoTarget("n", []);
    if (target?.kind !== "view") throw new Error("g n is not a view");
    expect(viewKey(sidebar)).toBe(viewKey(target.view));
    expect(sidebar.kind).toBe("needsCategory");
  });
});
