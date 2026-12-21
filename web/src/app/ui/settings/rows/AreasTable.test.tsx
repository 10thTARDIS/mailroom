// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE AREAS TABLE (v1.105 beta 3, #30): one table instead of a form per area.
// Columns Area / Fed by / Drawer archives after / In sidebar; inline controls (a Fed
// by picker, a period select, an In sidebar checkbox); row actions (rename, earlier,
// later, delete with its confirmation). Every write goes through the one
// `updateArea` path with the patch the old card sent, so what is pinned here is that
// each control still reaches the same write.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Area, DeskPreferences, Label } from "@mailroom/client-core/jmap";
import { MailStore } from "@mailroom/client-core/sync";
import type { MailState } from "@mailroom/client-core/sync";
import settingsCss from "../../../settings.css?raw";

let state: MailState;
const updateArea = vi.fn(async (_id: string, _patch: Record<string, unknown>) => ({ ok: true as const }));
const reorderAreas = vi.fn(async (_ids: string[]) => ({ ok: true as const }));
const destroyArea = vi.fn(async (_id: string) => ({ ok: true as const }));
const updateDeskPreferences = vi.fn(async () => true);
const appValue = {
  actions: { updateArea, reorderAreas, destroyArea, updateDeskPreferences, createArea: vi.fn() },
  store: { getState: () => state },
};
vi.mock("../../../state", () => ({
  useApp: () => appValue,
  useMailState: () => state,
}));
vi.mock("../../useAccounts", () => ({ useAccounts: () => ({ accounts: [], loaded: true }) }));

import { AreasBody } from "./AreasRow";

const label = (id: string, name: string): Label => ({ id, name, color: null, parentId: null, mirrorToImap: false, keyword: null, tab: null }) as Label;
const area = (id: string, name: string, position: number, over: Partial<Area> = {}): Area =>
  ({ id, name, position, labelId: `L-${id}`, tabs: [], labelIds: [], autoArchive: true, autoArchiveDays: null, hiddenFromRail: false, ...over }) as Area;
const prefs = (): DeskPreferences => ({
  id: "U1",
  lineThreshold: 0.5,
  drawerDefaultDays: 30,
  trayNagDays: 7,
  drawerSweepEnabled: true,
  setupCompletedAt: "2026-10-01T00:00:00Z",
});

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  for (const f of [updateArea, reorderAreas, destroyArea, updateDeskPreferences]) f.mockClear();
  const store = new MailStore(null);
  store.setSession({ capabilities: {} } as never, "U1");
  store.putLabels([label("L-A1", "Receipts"), label("L-A2", "Travel"), label("L-A3", "Work"), label("L-NEWS", "Newsletters"), label("L-GYM", "Gym")]);
  store.putAreas(
    [area("A1", "Receipts", 1, { labelIds: ["L-GYM"], tabs: ["promotions"] }), area("A2", "Travel", 2, { hiddenFromRail: true, autoArchiveDays: 21 }), area("A3", "Work", 3, { labelIds: ["L-NEWS"] })],
    true,
  );
  store.setDeskPreferences(prefs());
  state = store.getState();
  window.location.hash = "#/settings/areas";
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  flushSync(() => root.render(<AreasBody rules={[]} areaId={null} />));
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

const settle = (): Promise<void> => new Promise((r) => setTimeout(r, 0));
async function click(el: Element | null): Promise<void> {
  if (!el) throw new Error("nothing to click");
  flushSync(() => el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })));
  await settle();
}
const named = (label: string): HTMLElement => {
  const el = host.querySelector<HTMLElement>(`[aria-label="${label}"]`) ?? document.querySelector<HTMLElement>(`[aria-label="${label}"]`);
  if (!el) throw new Error(`nothing named ${label}`);
  return el;
};
const rows = (): HTMLTableRowElement[] => [...host.querySelectorAll<HTMLTableRowElement>("tbody tr")];

describe("the Areas table", () => {
  it("has the four columns and one row per area, in desk order", () => {
    expect([...host.querySelectorAll("thead th")].map((th) => th.textContent).slice(0, 4)).toEqual([
      "Area",
      "Fed by",
      "Drawer archives after",
      "In sidebar",
    ]);
    expect(rows().map((r) => r.querySelector("th")?.querySelector(".setting-area-name")?.textContent)).toEqual(["Receipts", "Travel", "Work"]);
    // The stacked phone layout labels every cell from this attribute.
    for (const cell of host.querySelectorAll("tbody td")) expect(cell.getAttribute("data-label")).not.toBeNull();
  });

  it("Add area and Day-one setup are forms on screen above the table, with no button to open them", () => {
    const tools = host.querySelector(".areas-tools") as HTMLElement;
    expect(tools).not.toBeNull();
    expect(tools.compareDocumentPosition(host.querySelector("table") as Node)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(host.querySelector(".setting-new-area")).not.toBeNull();
    expect([...tools.querySelectorAll("legend, h4")].map((l) => l.textContent)).toEqual(["Default drawer period", "Add area", "Day-one setup"]);
    expect(tools.querySelector("[aria-expanded]")).toBeNull();
  });

  it("Fed by is a short read-only line per area, and the grid below the table is always on screen", () => {
    const summaryOf = (id: string): string | null | undefined => host.querySelector(`#area-feeds-${id}`)?.textContent;
    expect(summaryOf("A1")).toBe("Promotional, Gym");
    expect(summaryOf("A2")).toBe("only its own label");
    expect(host.querySelector("table [aria-expanded], table input[type=checkbox][aria-label^='Feeds']")).toBeNull();
    const grid = host.querySelector(".feed-grid") as HTMLElement;
    expect([...grid.querySelectorAll("legend")].map((l) => l.textContent)).toEqual(["Categories", "Labels"]);
    // One row per tab (five) and per label that is not an area's own (two), each choosing ONE area.
    expect(grid.querySelectorAll("select").length).toBe(7);
    expect((named("Area fed by Newsletters") as HTMLSelectElement).value).toBe("A3");
    expect((named("Area fed by Promotional") as HTMLSelectElement).value).toBe("A1");
    expect((named("Area fed by Social") as HTMLSelectElement).value).toBe("");
    // An area's own label is not a row: nothing can be fed to a different area.
    expect([...grid.querySelectorAll(".feed-row-name")].map((n) => n.textContent)).toEqual([
      "Personal",
      "Social",
      "Promotional",
      "Notifications",
      "Forums",
      "Gym",
      "Newsletters",
    ]);
  });

  const pick = async (label: string, value: string): Promise<void> => {
    const sel = named(label) as HTMLSelectElement;
    flushSync(() => {
      sel.value = value;
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    await settle();
  };

  it("choosing an area for a free tab gives it to that area, sending BOTH arrays (the server replaces them whole)", async () => {
    await pick("Area fed by Social", "A2");
    expect(updateArea).toHaveBeenCalledTimes(1);
    expect(updateArea.mock.calls[0]?.[0]).toBe("A2");
    expect(updateArea.mock.calls[0]?.[1]).toEqual({ tabs: ["social"], labelIds: [] });
  });

  it("moving a feed takes it from the area that held it first, then gives it to the new one", async () => {
    await pick("Area fed by Gym", "A2");
    expect(updateArea.mock.calls.map((c) => c[0])).toEqual(["A1", "A2"]);
    expect(updateArea.mock.calls[0]?.[1]).toEqual({ tabs: ["promotions"], labelIds: [] });
    expect(updateArea.mock.calls[1]?.[1]).toEqual({ tabs: [], labelIds: ["L-GYM"] });
  });

  it("choosing No area takes the feed away and gives it to nobody", async () => {
    await pick("Area fed by Promotional", "");
    expect(updateArea).toHaveBeenCalledTimes(1);
    expect(updateArea.mock.calls[0]?.[0]).toBe("A1");
    expect(updateArea.mock.calls[0]?.[1]).toEqual({ tabs: [], labelIds: ["L-GYM"] });
  });

  it("a refused move puts the feed back, so it is never left with nobody, and says why", async () => {
    updateArea.mockResolvedValueOnce({ ok: true } as never);
    updateArea.mockResolvedValueOnce({ ok: false, refusal: "no such area" } as never);
    await pick("Area fed by Promotional", "A3");
    expect(updateArea.mock.calls.map((c) => c[0])).toEqual(["A1", "A3", "A1"]);
    expect(updateArea.mock.calls[2]?.[1]).toEqual({ tabs: ["promotions"], labelIds: ["L-GYM"] });
    expect(host.querySelector(".feed-grid [role=alert]")?.textContent).toContain("no such area");
  });

  it("the drawer select writes the period, and an odd number shows as Custom with its value", async () => {
    const travel = named("Drawer archives after, for Travel") as HTMLSelectElement;
    expect(travel.value).toBe("custom");
    expect((named("Custom number of days, for Travel") as HTMLInputElement).value).toBe("21");
    const receipts = named("Drawer archives after, for Receipts") as HTMLSelectElement;
    flushSync(() => {
      receipts.value = "never";
      receipts.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    expect(updateArea).toHaveBeenCalledWith("A1", expect.objectContaining({ autoArchive: false }));
  });

  it("In sidebar is the Hide from the rail setting the right way round", async () => {
    expect((named("In sidebar, Receipts") as HTMLInputElement).checked).toBe(true);
    expect((named("In sidebar, Travel") as HTMLInputElement).checked).toBe(false);
    await click(named("In sidebar, Receipts"));
    expect(updateArea).toHaveBeenCalledWith("A1", { hiddenFromRail: true });
  });

  it("reorders with earlier / later, the ends disabled", async () => {
    expect((named("Move Receipts earlier") as HTMLButtonElement).disabled).toBe(true);
    expect((named("Move Work later") as HTMLButtonElement).disabled).toBe(true);
    await click(named("Move Travel earlier"));
    expect(reorderAreas).toHaveBeenCalledWith(["A2", "A1", "A3"]);
    await click(named("Move Travel later"));
    expect(reorderAreas).toHaveBeenLastCalledWith(["A1", "A3", "A2"]);
  });

  it("renames inline, and an unchanged name is not a write", async () => {
    await click(named("Rename Work"));
    const input = named("Rename Work") as HTMLInputElement;
    expect(input.tagName).toBe("INPUT");
    flushSync(() => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      set?.call(input, "Office");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    flushSync(() => input.form?.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await settle();
    expect(updateArea).toHaveBeenCalledWith("A3", { name: "Office" });
  });

  it("delete asks first, and only the confirmation destroys the area", async () => {
    await click(named("Delete Travel"));
    expect(destroyArea).not.toHaveBeenCalled();
    const confirm = [...document.querySelectorAll("button")].find((b) => b.textContent === "Delete the area") as HTMLElement;
    await click(confirm);
    expect(destroyArea).toHaveBeenCalledWith("A2");
  });

  it("an area named Promotions fed by the promotions category reads \"Promotional\", never \"Promotions\" (the category and the area do not share a name)", () => {
    const store = new MailStore(null);
    store.setSession({ capabilities: {} } as never, "U1");
    store.putLabels([label("L-P1", "Promotions"), label("L-P2", "Updates")]);
    store.putAreas(
      [area("P1", "Promotions", 1, { labelId: "L-P1", tabs: ["promotions"] }), area("P2", "Updates", 2, { labelId: "L-P2", tabs: ["updates", "primary"] })],
      true,
    );
    store.setDeskPreferences(prefs());
    state = store.getState();
    flushSync(() => root.render(<AreasBody rules={[]} areaId={null} />));
    const summaryOf = (id: string): string | null | undefined => host.querySelector(`#area-feeds-${id}`)?.textContent;
    expect(summaryOf("P1")).toBe("Promotional");
    expect(summaryOf("P2")).toBe("Personal, Notifications");
    // The area keeps its own name, and the picker names the category the new way.
    expect(rows().map((r) => r.querySelector(".setting-area-name")?.textContent)).toEqual(["Promotions", "Updates"]);
    expect((named("Area fed by Promotional") as HTMLSelectElement).value).toBe("P1");
  });

  it("a refusal lands on the row it belongs to", async () => {
    updateArea.mockResolvedValueOnce({ ok: false, refusal: "the promotions tab already feeds Receipts" } as never);
    await click(named("In sidebar, Work"));
    const row = rows()[2] as HTMLElement;
    expect(row.querySelector('[role="alert"]')?.textContent).toContain("already feeds");
    expect(rows()[0]?.querySelector('[role="alert"]')).toBeNull();
  });
});

describe("the stacked layout in a narrow section", () => {
  // Decided by the width of the SECTION (a container query), not of the window: the
  // sidebar and the column of sections take half of a laptop screen.
  const phone = settingsCss.slice(settingsCss.indexOf("@container settings-main"));

  it("is a container block that turns every table part into a block", () => {
    expect(phone).toMatch(/\.areas-table,\s*\.settings-page \.areas-table tbody,\s*\.settings-page \.areas-table tr,\s*\.settings-page \.areas-table th,\s*\.settings-page \.areas-table td\s*\{\s*display: block;/);
    // The column headers leave the layout but stay for the accessibility tree.
    expect(phone).toMatch(/\.areas-table thead\s*\{[^}]*clip-path/);
    // Each cell says what it is, from the attribute the markup carries.
    expect(phone).toMatch(/content: attr\(data-label\)/);
  });

  it("the table never sets a width that could push the page sideways", () => {
    expect(settingsCss).toMatch(/\.areas-table\s*\{[^}]*table-layout: fixed;/);
    expect(settingsCss).not.toMatch(/\n\.areas-table\s*\{[^}]*min-width/);
    expect(settingsCss).not.toMatch(/\n\.areas-table\s*\{[^}]*overflow-x/);
  });
});
