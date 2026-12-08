// SPDX-License-Identifier: AGPL-3.0-only

// THE DESK'S TABS, AS DATA (#151, v1.105 beta 2).
//
//   [ All · 9 ] [ Bills · 4 ] [ Family · 3 ] [ Receipts · 0 ] ...
//
// One tab per area in rail order, behind an All tab that comes first. Pure, so
// "which tab is this link" and "what does the next-tab key do" are tested
// without a DOM and cannot differ between the tab row, the URL and the
// shortcut.
//
// THE COUNT IS THE MAIL THAT NEEDS YOU — what is above the line — and never the
// drawer, because the tab is the answer to "where should I look", and a tab
// that said 400 for an area whose 400 are all below the line would send you
// to look at nothing. An area with nothing above the line AND an empty drawer
// is `dimmed`: still there, still reachable, but visibly a tab with nothing
// behind it. It is never dropped — the row of tabs is how the user can see the
// partition is whole.

import type { Area, AreaSummaryRow, Id } from "@mailroom/client-core/jmap";
import { areaCounts, headerCounts } from "@mailroom/client-core/mail";
import { DESK_ALL } from "../../../core/routes";
import { UNSORTED } from "./flatten";

export const ALL_TAB = DESK_ALL;

export interface TabSpec {
  /** What the URL carries: `all`, an area's id, or `unsorted`. */
  id: string;
  /** The area, or null for All and Needs sorting. */
  areaId: Id | null;
  name: string;
  /** Mail that needs you: above the line. */
  count: number;
  /** What the summary says its drawer holds. */
  drawer: number;
  /** Nothing above the line and nothing in the drawer. */
  dimmed: boolean;
}

/**
 * The tabs in draw order.
 *
 * NEEDS SORTING gets a tab only while it holds something (or is the tab being
 * looked at): it is the pile every other area was made out of, not an area,
 * and it is empty on a desk that is sorted. Its mail still appears on All
 * either way, so nothing is hidden by the tab being absent.
 */
export function buildTabs(
  areas: readonly Area[],
  rows: AreaSummaryRow[],
  names: { all: string; unsorted: string },
  selected: string,
): TabSpec[] {
  const ordered = [...areas].sort((a, b) =>
    a.position !== b.position ? a.position - b.position : a.id.localeCompare(b.id),
  );
  const out: TabSpec[] = [];
  const total = headerCounts(rows);
  out.push({
    id: ALL_TAB,
    areaId: null,
    name: names.all,
    count: total.review,
    drawer: total.drawers,
    dimmed: false,
  });
  for (const area of ordered) {
    const c = areaCounts(rows, area.id);
    out.push({
      id: area.id,
      areaId: area.id,
      name: area.name,
      count: c.review,
      drawer: c.drawer,
      dimmed: c.review === 0 && c.drawer === 0,
    });
  }
  const unsorted = areaCounts(rows, null);
  if (unsorted.review > 0 || selected === UNSORTED) {
    out.push({
      id: UNSORTED,
      areaId: null,
      name: names.unsorted,
      count: unsorted.review,
      drawer: 0,
      dimmed: unsorted.review === 0,
    });
  }
  return out;
}

/**
 * The tab a route asks for, made real.
 *
 * ANYTHING THE DESK DOES NOT KNOW IS ALL. A link to an area that was deleted, a
 * remembered tab from another account's areas, the two halves this desk had
 * before tabs: each lands on All, which always exists, rather than on an error
 * or on an empty tab that looks like an empty area. While the areas have not
 * loaded (`ready` false) an area's id is believed — the desk does not draw
 * anything until they have, and guessing All early would flash the wrong tab.
 */
export function resolveTab(
  requested: string | null,
  areas: readonly Area[],
  ready: boolean,
): string {
  if (requested === null || requested === ALL_TAB) return ALL_TAB;
  if (requested === UNSORTED) return UNSORTED;
  if (!ready) return requested;
  return areas.some((a) => a.id === requested) ? requested : ALL_TAB;
}

/** The tab `delta` places along, clamped at both ends — the same choice the
 * cursor makes at the ends of the list, so a key held down stops rather than
 * wrapping. */
export function stepTab(tabs: readonly TabSpec[], current: string, delta: number): string {
  const from = tabs.findIndex((tab) => tab.id === current);
  const at = from === -1 ? 0 : from;
  const to = Math.min(tabs.length - 1, Math.max(0, at + delta));
  return tabs[to]?.id ?? current;
}
