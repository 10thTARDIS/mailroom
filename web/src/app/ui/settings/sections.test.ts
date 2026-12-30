// SPDX-License-Identifier: AGPL-3.0-only

// THE SETTINGS SECTIONS (v1.105 beta 3, #30): every row — every old section id —
// belongs to exactly one section, and a search finds the section holding what it
// names. The first is a guard against a SILENT failure: a row no section lists is a
// URL (`#/settings/<row>`) that opens a page with the wrong thing on it, or nothing,
// and nothing would say so.

import { describe, expect, it } from "vitest";

import { SETTINGS_ROWS, parseRoute } from "../../../core/routes";
import { SETTINGS_GROUPS, SETTINGS_SECTION_DEFS, sectionById, sectionOfRow, sectionsMatching } from "./sections";
import type { SearchableRow } from "./search";
import type { SettingsRowId } from "../../../core/routes";

describe("the section mapping", () => {
  it("resolves every settings row id to exactly one section", () => {
    for (const row of SETTINGS_ROWS) {
      const holders = SETTINGS_SECTION_DEFS.filter((s) => s.rows.includes(row));
      expect(holders.map((s) => s.id), `row ${row}`).toHaveLength(1);
      expect(sectionOfRow(row), `row ${row}`).not.toBeNull();
    }
  });

  it("lists no row that is not a settings row, and no row twice", () => {
    const all = SETTINGS_SECTION_DEFS.flatMap((s) => [...s.rows]);
    expect(new Set(all).size).toBe(all.length);
    for (const r of all) expect(SETTINGS_ROWS).toContain(r);
    expect(all.length).toBe(SETTINGS_ROWS.length);
  });

  it("names each section by its first row, so a section id is a route segment", () => {
    for (const s of SETTINGS_SECTION_DEFS) expect(s.rows[0]).toBe(s.id);
  });

  it("groups them as the maintainer chose, in order", () => {
    expect(SETTINGS_GROUPS.map((g) => g.id)).toEqual(["sorting", "accounts", "privacy", "data", "device"]);
    const ids = (g: string): string[] => (SETTINGS_GROUPS.find((x) => x.id === g)?.sections ?? []).map((s) => s.id);
    expect(ids("sorting")).toEqual(["areas", "labels", "line", "learned", "rules", "saved-searches", "tray"]);
    expect(ids("accounts")).toEqual(["accounts", "address-books", "calendars", "identities", "disposable-addresses", "out-of-office", "notifications"]);
    expect(ids("privacy")).toEqual(["senders", "reading", "search", "keys", "api-keys", "ai-help", "activity", "devices"]);
    expect(ids("data")).toEqual(["cleanup", "data"]);
    expect(ids("device")).toEqual(["appearance", "keyboard", "offline"]);
  });

  it("gives Reading and safety its own section, under its own name (#462)", () => {
    expect(sectionOfRow("reading")?.id).toBe("reading");
    expect(sectionById("reading")?.name).toBe("settings.reading");
    expect(sectionById("senders")?.rows).toEqual(["senders"]);
    expect(sectionById(null)).toBeNull();
  });

  it("every link written before this page still lands in a section", () => {
    // The three ids #373 shipped (rewritten by parseRoute) and every row id.
    for (const old of ["remote-content", "snippets", "category-tabs", ...SETTINGS_ROWS]) {
      const route = parseRoute(`#/settings/${old}`);
      expect(route.page).toBe("settings");
      if (route.page !== "settings") continue;
      expect(route.section, `#/settings/${old}`).not.toBeNull();
      expect(sectionOfRow(route.section as SettingsRowId), `#/settings/${old}`).not.toBeNull();
    }
    // Details survive: an account, an area, an API key.
    const acct = parseRoute("#/settings/accounts/ACC1");
    expect(acct.page === "settings" && acct.accountId).toBe("ACC1");
    const area = parseRoute("#/settings/areas/AR1");
    expect(area.page === "settings" && area.areaId).toBe("AR1");
  });
});

describe("searching across sections", () => {
  const row = (id: SettingsRowId, name: string, values: string[] = [], stateText = ""): SearchableRow & { id: SettingsRowId } => ({
    id,
    name,
    stateText,
    values,
  });
  const rows = [
    row("areas", "Areas and drawers", ["Receipts", "Travel"]),
    row("rules", "Rules", ["File newsletters"]),
    row("keys", "Keys", ["PGP"], "2 keys"),
    row("reading", "Reading and safety", ["anyone at images.example"]),
    row("appearance", "Appearance", ["text size"], "theme dark"),
  ];

  it("an empty query leaves every section standing", () => {
    const every = SETTINGS_ROWS.map((id) => row(id, id));
    expect(sectionsMatching(every, "").length).toBe(SETTINGS_SECTION_DEFS.length);
    expect(sectionsMatching(every, "   ").length).toBe(SETTINGS_SECTION_DEFS.length);
  });

  it("finds the section that holds a value, wherever the row sits", () => {
    expect(sectionsMatching(rows, "newsletters").map((s) => s.id)).toEqual(["rules"]);
    expect(sectionsMatching(rows, "pgp").map((s) => s.id)).toEqual(["keys"]);
    expect(sectionsMatching(rows, "dark theme").map((s) => s.id)).toEqual(["appearance"]);
  });

  it("finds Reading and safety by a sender whose images load", () => {
    expect(sectionsMatching(rows, "images.example").map((s) => s.id)).toEqual(["reading"]);
  });

  it("returns sections in page order and none for a miss", () => {
    expect(sectionsMatching(rows, "e").map((s) => s.id)).toEqual(["areas", "rules", "reading", "keys", "appearance"]);
    expect(sectionsMatching(rows, "zzzz")).toEqual([]);
  });
});
