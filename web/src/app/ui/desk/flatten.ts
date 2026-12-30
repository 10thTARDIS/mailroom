// SPDX-License-Identifier: AGPL-3.0-only

// THE DESK AS ONE FLAT LIST (#375 increment 3, reshaped by #151 into tabs).
//
// The desk draws several lists at once — an area's mail above the line, then
// the line, then the drawers below it — and it has to virtualise them, because
// a drawer legitimately holds months of mail (the sweep is what keeps it from
// growing without bound, and the sweep defaults to off). Virtualising N nested
// lists is N scroll containers, N sets of arithmetic and N places for the
// keyboard cursor to fall between; virtualising ONE list of equal-height items
// is the arithmetic already written and tested in core/desk.ts (virtualWindow).
//
// So the whole tab becomes a single `DeskItem[]` in display order, every item
// one row tall (`--desk-row-h`), and everything downstream — the window, the
// cursor, `j`/`k` walking ACROSS the line and into the drawer — is an index
// into that one array. This module is that translation, and it is pure: it
// takes what the store already decided (which ids are visible, what the server
// counted) and returns the order they are drawn in. No React, no measurement,
// nothing that knows a pixel.

import type { Id } from "@mailroom/client-core/jmap";
import type { BundleGroup } from "@mailroom/client-core/mail";

/**
 * One drawn row of the desk, whatever kind of thing it is.
 *
 * EVERY KIND IS ONE ROW TALL. That is not a rendering coincidence, it is the
 * contract that makes `virtualWindow`'s arithmetic correct: the window is
 * computed from `index * rowHeight`, so an item that rendered taller would put
 * every item after it at the wrong offset — with no error, just rows drawn on
 * top of each other. A kind that genuinely needs more room has to become two
 * items, not a taller one.
 */
export type DeskItem =
  /** A NON-INTERACTIVE label on the All tab: which area the rows under it are
   * in. `count` is what the SUMMARY says the area holds (the number the label
   * prints); `total` is what the SECTION's own query said, which is what "Show
   * 50 more of 218" is a bound on. They are two different measurements and are
   * deliberately not collapsed. There is no fold: the tabs are how the desk is
   * narrowed now (#151). */
  | { kind: "heading"; section: string; areaId: Id | null; count: number; total: number }
  /** `below` is true for a drawer's mail — the rows under the line, drawn
   * quieter in the same grid. */
  | { kind: "row"; id: Id; section: string; below: boolean }
  | { kind: "more"; section: string; remaining: number }
  /** A section whose query failed, IN PLACE OF ITS ROWS. An errored section
   * must never render as an empty one: "this area has no mail" and "we could
   * not ask" are different facts, and only one of them is good news. */
  | { kind: "error"; section: string; message: string }
  /** THE LINE. `areaId` is the area whose drawer it summarizes on an area's
   * own tab, and null where the summary is the whole desk's (All, and Needs
   * sorting, which has no drawer). */
  | { kind: "line"; areaId: Id | null }
  /** A drawer's sub-label on the All tab, where several drawers share the
   * space below the one line. Not a control that opens anything: the rows are
   * there already. */
  | { kind: "drawer"; areaId: Id }
  | { kind: "empty"; view: string }
  /** A BUNDLE'S ROW (ADR-065): one member, in place of that member's messages.
   * `group` is the member's id (`BundleGroup.id`); the group itself is on the
   * section. `expanded` is whether the member's messages follow it. */
  | { kind: "member"; section: string; group: string; expanded: boolean }
  /** The member's three actions, on a row of their own: a row is one height, and
   * three labeled buttons do not fit beside a name and a subject at 360px. */
  | { kind: "memberActions"; section: string; group: string }
  /** Said once per bundle whose pages are not all loaded: the rows count what is
   * loaded, not what the server holds (bundles.ts bundleCoverage). `atLimit`:
   * the bundle holds more than the Inbox loads, so there is no "Show more". */
  | ({ kind: "bundlePartial"; section: string } & BundlePartial)
  /** A bundle's own row, first in its section: how many of its messages are
   * unread, and "Read as digest" for all of them (ADR-065 section 5). */
  | { kind: "bundleHead"; section: string; unread: number }
  /** How many of a bundle's messages wait for its time, with "Show now" (ADR-083).
   * It is there also when nothing else is, or the mail would seem to be missing. */
  | { kind: "bundleHeld"; section: string; held: number };

/** What a bundle says when the Inbox has not loaded all of it. */
export interface BundlePartial {
  loaded: number;
  total: number;
  atLimit: boolean;
}

/** One surface section — an area's, or Needs sorting's (`areaId: null`) — as
 * the store currently has it. */
export interface SectionView {
  /** desk.sectionKey(), so an item can name the section it belongs to without
   * carrying the section itself. */
  key: string;
  areaId: Id | null;
  /** The rows to draw: the server's ids after the overlay (store.sectionIds). */
  ids: Id[];
  /** What the server's own `calculateTotal` said this section holds. */
  total: number;
  /** What the label prints (Area/getSummary through desk.areaCounts). */
  count: number;
  error: string | null;
  /** Set for a bundle (ADR-065): the section is drawn as one row per member. Its
   * `ids` are then the bundle's WHOLE mail, the part above the line and the part
   * in the drawer together, since a bundle has no Important / Not important
   * line; `total` is the two totals added. */
  bundle?: {
    groups: BundleGroup[];
    /** The section "Show more" should grow: the first of the two that is not
     * fully loaded and is under BUNDLE_LIMIT, or null when neither is. */
    moreKey: string | null;
    /** How many messages wait for the bundle's time. */
    held: number;
  };
}

/** Whether a section has something to draw. */
function hasRows(s: SectionView): boolean {
  return s.ids.length > 0 || s.error !== null || (s.bundle?.held ?? 0) > 0;
}

/** One area's drawer. Its rows are fetched when the tab that shows it is
 * opened, so before that `ids` is empty while `count` (from the summary) is
 * not. */
export interface DrawerView {
  areaId: Id;
  key: string;
  /** What the summary says the drawer holds. */
  count: number;
  ids: Id[];
  total: number;
  error: string | null;
}

/** What Needs sorting is called as a tab id and in a link. Its `areaId` is null
 * — that is what "no area claims this mail" means — and null is not something
 * a URL can carry. A literal string is, and it cannot collide with a ULID
 * (ADR-007: Crockford base32, uppercase, 26 characters). */
export const UNSORTED = "unsorted";

export interface DeskModel {
  /** The tab on screen: `all`, an area's id, or `unsorted`. */
  view: string;
  /** The surface sections the tab shows, in draw order — every area and Needs
   * sorting on All, the one section on any other tab. */
  sections: SectionView[];
  /** The drawers the tab shows, in area order. Empty on Needs sorting. */
  drawers: DrawerView[];
  /** The members whose messages are shown under their row, as
   * `${section}|${group}` (`expandedKey`). */
  expanded?: ReadonlySet<string>;
}

/** The key `DeskModel.expanded` holds for one member of one section. */
export function expandedKey(section: string, group: string): string {
  return `${section}|${group}`;
}

/**
 * Whether the part ABOVE the line has genuinely nothing to show.
 *
 * A section with an ERROR is not empty, it is UNKNOWN. Counting it as empty
 * would put "Nothing to review" over a query that failed — the same wrong
 * answer as rendering an errored section as an empty list, which is the one
 * thing a mail client must never do (core/sync.ts says so where the desk's
 * per-section errors are set).
 */
function surfaceIsEmpty(model: DeskModel): boolean {
  return !model.sections.some(hasRows);
}

/**
 * The tab, flattened, in display order:
 *
 *   the mail above the line   (per area, under a label, on All only)
 *   THE LINE
 *   the mail below it         (per drawer, under a label, on All only)
 *
 * On All the labels are what tells the areas apart; on an area's own tab the
 * tab IS the label and the rows have nothing above them. An area with nothing
 * to show is left out of All rather than printed as a label over nothing — the
 * tab row is where every area stays visible, so the partition is still whole.
 *
 * THE EMPTY STATE REPLACES THE ROWS ABOVE THE LINE, it does not sit above
 * them: with nothing to review one sentence says so, and the line and the
 * drawer under it stay, because they are how you get to the mail that IS there.
 */
export function flatten(model: DeskModel): DeskItem[] {
  const items: DeskItem[] = [];
  const labelled = model.view === "all";

  if (surfaceIsEmpty(model)) {
    items.push({ kind: "empty", view: model.view });
  } else {
    for (const section of model.sections) {
      if (labelled && !hasRows(section)) continue;
      if (labelled) {
        items.push({
          kind: "heading",
          section: section.key,
          areaId: section.areaId,
          count: section.count,
          total: section.total,
        });
      }
      if (section.error !== null) {
        items.push({ kind: "error", section: section.key, message: section.error });
        continue;
      }
      if (section.bundle) {
        const unread = section.bundle.groups.reduce((n, g) => n + g.unreadIds.length, 0);
        if (section.ids.length > 0) items.push({ kind: "bundleHead", section: section.key, unread });
        if (section.bundle.held > 0) items.push({ kind: "bundleHeld", section: section.key, held: section.bundle.held });
        for (const group of section.bundle.groups) {
          const expanded = model.expanded?.has(expandedKey(section.key, group.id)) ?? false;
          items.push({ kind: "member", section: section.key, group: group.id, expanded });
          items.push({ kind: "memberActions", section: section.key, group: group.id });
          if (expanded) {
            for (const id of group.ids) {
              items.push({ kind: "row", id, section: section.key, below: false });
            }
          }
        }
        if (section.ids.length < section.total) {
          items.push({
            kind: "bundlePartial",
            section: section.key,
            loaded: section.ids.length,
            total: section.total,
            atLimit: section.bundle.moreKey === null,
          });
          if (section.bundle.moreKey !== null) {
            items.push({
              kind: "more",
              section: section.bundle.moreKey,
              remaining: section.total - section.ids.length,
            });
          }
        }
        continue;
      }
      for (const id of section.ids) {
        items.push({ kind: "row", id, section: section.key, below: false });
      }
      // A BOUND, REPORTED. `ids.length < total` means the window is a slice of
      // the section and not the section, so the button says how much is
      // missing rather than the list quietly ending (CLAUDE.md: a bounded
      // result must report its bound).
      if (section.ids.length < section.total) {
        items.push({
          kind: "more",
          section: section.key,
          remaining: section.total - section.ids.length,
        });
      }
    }
  }

  const single = !labelled && model.drawers.length === 1 ? (model.drawers[0] as DrawerView) : null;
  // A bundle on its own tab has no line: Important / Not important does not
  // apply inside a bundle (ADR-065 section 1).
  const bundleOnly = !labelled && model.sections.length === 1 && model.sections[0]?.bundle !== undefined;
  if (!bundleOnly) items.push({ kind: "line", areaId: single ? single.areaId : null });

  for (const drawer of model.drawers) {
    const has = drawer.ids.length > 0 || drawer.error !== null || drawer.count > 0;
    if (!has) continue;
    if (labelled) items.push({ kind: "drawer", areaId: drawer.areaId });
    if (drawer.error !== null) {
      items.push({ kind: "error", section: drawer.key, message: drawer.error });
      continue;
    }
    for (const id of drawer.ids) {
      items.push({ kind: "row", id, section: drawer.key, below: true });
    }
    if (drawer.ids.length < drawer.total) {
      items.push({
        kind: "more",
        section: drawer.key,
        remaining: drawer.total - drawer.ids.length,
      });
    }
  }
  return items;
}

/**
 * What the row-walking helpers below need of an item list.
 *
 * DELIBERATELY WIDER THAN `DeskItem`. The TRAY page (#375 increment 4) is a
 * second virtualised list — group headings by how long each thing has waited,
 * rows underneath — and `j`/`k` must skip its headings exactly as they skip the
 * desk's. Two copies of "walk forwards to the next item whose kind is row"
 * would be two chances to get the end-of-list clamp subtly different, which the
 * user would feel as the cursor wrapping on one screen and not the other. So
 * the helpers take the shape they actually depend on: a discriminated list in
 * which the rows, and only the rows, carry an `id`.
 */
export interface RowWalkable {
  kind: string;
  id?: Id;
}

/** Every row id in the flattened order — what a select-all on this tab means. */
export function rowIds(items: readonly RowWalkable[]): Id[] {
  const out: Id[] = [];
  for (const item of items) if (item.kind === "row" && item.id) out.push(item.id);
  return out;
}

/** Where a row sits in the ITEM list (not the row list) — the index the
 * virtual window is expressed in, so scrolling the cursor into view is one
 * multiplication. -1 when the cursor is not on this tab. */
export function rowIndexOf(items: readonly RowWalkable[], id: Id | null): number {
  if (id === null) return -1;
  return items.findIndex((item) => item.kind === "row" && item.id === id);
}

/**
 * WHERE THE READER IS IN THE LIST — the "3 of 6" on the phone's reading pane
 * (#375 increment 7).
 *
 * ONE-BASED, because it is a sentence a person reads and people count from one.
 * That is not a style choice: "0 of 6" is either an off-by-one bug or a claim
 * that the message is not in the list, and both readings are wrong when the
 * reader is looking at the first message.
 *
 * COUNTED OVER ROWS, NOT ITEMS. The denominator has to be the number of
 * MESSAGES the list is showing, so it agrees with what a thumb can reach by
 * swiping — counting the headings, the line and the drawer rows in would make
 * "3 of 14" out of six messages.
 *
 * Null for a message the list does not contain (opened from a link, or already
 * moved out of the view by the action that opened the next one), so the caller
 * drops the clause rather than printing a position nobody can navigate to.
 */
export function positionOf(
  items: readonly RowWalkable[],
  id: Id | null,
): { index: number; count: number } | null {
  if (id === null) return null;
  let count = 0;
  let index = 0;
  for (const item of items) {
    if (item.kind !== "row" || !item.id) continue;
    count += 1;
    if (item.id === id) index = count;
  }
  return index === 0 ? null : { index, count };
}

/** The first row of the list, walking from whichever end `dir` starts at. */
function edgeRowId(items: readonly RowWalkable[], dir: number): Id | null {
  const from = dir > 0 ? 0 : items.length - 1;
  for (let i = from; i >= 0 && i < items.length; i += dir) {
    const item = items[i];
    if (item && item.kind === "row" && item.id) return item.id;
  }
  return null;
}

/**
 * The row `step` places from the cursor — `j` and `k`.
 *
 * IT SKIPS EVERYTHING THAT IS NOT A ROW, and that is the whole function.
 * Headings, the line, drawer rows and "show more" buttons are all items in the
 * same array, so walking the array itself would land the cursor on a heading —
 * where `e` would archive nothing, `Enter` would open nothing, and the user
 * would have to press `j` again for reasons the screen does not
 * explain. Crossing a heading is how the cursor moves from one area to the
 * next, and into an open drawer.
 *
 * At either end it STAYS PUT rather than wrapping (the same clamp ListRoute's
 * `j`/`k` make): a list that jumps from the bottom back to the top loses the
 * user's place in exactly the moment they were reading carefully. A cursor
 * that is no longer on this tab starts again from the near end.
 */
export function nextRowId(
  items: readonly RowWalkable[],
  cursor: Id | null,
  step: number,
): Id | null {
  const dir = step >= 0 ? 1 : -1;
  const from = rowIndexOf(items, cursor);
  if (from === -1) return edgeRowId(items, dir);
  for (let i = from + dir; i >= 0 && i < items.length; i += dir) {
    const item = items[i];
    if (item && item.kind === "row" && item.id) return item.id;
  }
  return cursor;
}

/**
 * Where the cursor goes when its row LEAVES THE LIST (#685) — the row that took
 * its place: the first row after it that is still here, else the nearest one
 * before it, else nothing.
 *
 * ⚠ NOT THE FIRST ROW OF THE LIST. That was the rule, and it is what made
 * archive-and-advance scroll the desk: the optimistic overlay drops the archived
 * row in one render, the reading pane's advance arrives only after the archive
 * has awaited its queue, and in between the cursor was put on the top row — the
 * pane scrolled up to it — and then on the row after the archived one, now off
 * the bottom of the screen: scrolled again, to the bottom edge. Picking the
 * neighbour here is the same choice the advance makes (useListVerbs
 * advancePastOpen), so the two agree and nothing has to scroll.
 *
 * `before` is the list as it was when the cursor was last on it; `after` is the
 * list now. A cursor `before` never held (another tab, a first load) has no
 * neighbour and starts at the top, as it always did.
 */
export function cursorAfterRemoval(
  before: readonly Id[],
  after: readonly Id[],
  cursor: Id | null,
): Id | null {
  if (cursor !== null && after.includes(cursor)) return cursor;
  const at = cursor === null ? -1 : before.indexOf(cursor);
  if (at === -1) return after[0] ?? null;
  const still = new Set(after);
  for (let i = at + 1; i < before.length; i += 1) {
    const id = before[i] as Id;
    if (still.has(id)) return id;
  }
  for (let i = at - 1; i >= 0; i -= 1) {
    const id = before[i] as Id;
    if (still.has(id)) return id;
  }
  return after[0] ?? null;
}
