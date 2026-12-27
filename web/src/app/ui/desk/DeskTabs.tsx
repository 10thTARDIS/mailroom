// THE DESK'S TABS (#375 increment 3, rebuilt for #151).
//
//   [ All · 9 ] [ Bills · 4 ] [ Family · 3 ] [ Receipts · 0 ] ...
//
// One tab per area, in rail order, behind an All tab (ui/desk/tabModel.ts).
// NOT the category-tab strip (ui/TabStrip.tsx) and deliberately not built from
// it: those five tabs are a filter over the inbox that the user can switch on
// and off, while these are the desk's own partition — every message is on
// exactly one of them (and on All), and none can be disabled. Sharing a
// component would tie two controls with different meanings to one set of
// styles.
//
// THE URL IS THE TRUTH. A click navigates; the selected tab is read back from
// the route, never from local state. So the back button moves between tabs, a
// link to one is a link someone can send, and a reload lands where it left.
// `saveScope` (app/routing.ts) remembers the last one per device, which is what
// makes a bare `#/inbox` open where you were.
//
// IT IS A REAL TABLIST (#447), and it does not wrap (#151): the row scrolls
// sideways and keeps the selected tab in view, because a second line of tabs
// pushes the mail down by a tab's height and moves the one thing a user is
// aiming at.
//
//   * ONE TAB STOP: only the selected tab is tabbable, so Tab enters the row
//     once and leaves it once (roving tabindex).
//   * ←/→ move between the tabs, Home/End to the ends.
//   * AUTOMATIC ACTIVATION — the arrow SELECTS as it moves. That is the
//     WAI-ARIA choice for a panel that is cheap to show, and here it is
//     doubly right: switching is a navigation this app does instantly from
//     state it already has, and each tab prints its own count.
//   * FOCUS FOLLOWS THE SELECTION, explicitly. The selected tab is read back
//     from the ROUTE, so after an arrow key the tabbable tab is a different
//     element from the one holding focus — the keystroke has to move focus
//     itself or the next arrow would come from the tab the user just left.
//   * A TAB PANEL, NAMED BY ITS TAB. The list is wrapped in a `tabpanel`
//     whose `aria-labelledby` is the selected tab (DeskRoute), and each tab's
//     `aria-controls` points at it.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

import { t } from "../../i18n";
import { commandFor } from "../keymap";
import type { TabSpec } from "./tabModel";

/** The DOM id of the desk's list (a `role="grid"`). */
export const DESK_GRID_ID = "desk-grid";

/** The DOM id of the tab panel the list sits in — what every tab's
 * `aria-controls` names. Here, with the tabs, because it is shared BETWEEN the
 * tabs and the route: two string literals for one relationship is one of them
 * being renamed on its own, which fails silently — an `aria-controls` naming
 * nothing is not an error anywhere. */
export const DESK_PANEL_ID = "desk-panel";

/** A tab's own DOM id, which is what the panel (and the list) point at to
 * borrow its name. */
export function deskTabId(tab: string): string {
  return `desk-tab-${tab}`;
}

export function DeskTabs({
  tabs,
  selected,
  onSelect,
}: {
  tabs: readonly TabSpec[];
  selected: string;
  onSelect: (tab: string) => void;
}): JSX.Element {
  const nodes = useRef<Record<string, HTMLButtonElement | null>>({});
  const row = useRef<HTMLDivElement | null>(null);

  // KEEP THE SELECTED TAB IN VIEW. Done by hand on the row's own scroll
  // position rather than with scrollIntoView, which would also scroll every
  // ancestor — the desk's pane is one, and a tab change must never move the
  // list underneath it.
  useEffect(() => {
    const scroller = row.current;
    const node = nodes.current[selected];
    if (!scroller || !node) return;
    const pad = 8;
    if (node.offsetLeft - pad < scroller.scrollLeft) {
      scroller.scrollLeft = Math.max(0, node.offsetLeft - pad);
    } else if (node.offsetLeft + node.offsetWidth + pad > scroller.scrollLeft + scroller.clientWidth) {
      scroller.scrollLeft = node.offsetLeft + node.offsetWidth + pad - scroller.clientWidth;
    }
  }, [selected, tabs.length]);

  /** Select a tab AND put focus on it — see the header on why the second half
   * cannot be left to the re-render. */
  const go = (next: string): void => {
    onSelect(next);
    nodes.current[next]?.focus();
  };

  const onKeyDown = (ev: React.KeyboardEvent<HTMLDivElement>): void => {
    const from = Math.max(
      0,
      tabs.findIndex((tab) => tab.id === selected),
    );
    let to: number;
    switch (commandFor("tabs", ev)?.command) {
      case "nextTab":
        to = Math.min(tabs.length - 1, from + 1);
        break;
      case "previousTab":
        to = Math.max(0, from - 1);
        break;
      case "firstTab":
        to = 0;
        break;
      case "lastTab":
        to = tabs.length - 1;
        break;
      default:
        return;
    }
    ev.preventDefault();
    // Stopped so the shell's one window-level chain does not also act on it
    // (ui/Shell.tsx) — `Home`/`End` reaching the list would move the cursor as
    // well as the tab.
    ev.stopPropagation();
    const target = tabs[to];
    // Already there: the arrow clamps rather than wrapping (the same choice the
    // cursor makes at the ends of the list), so there is nothing to do.
    if (target === undefined || target.id === selected) return;
    go(target.id);
  };

  return (
    <div
      className="desk-tabs"
      role="tablist"
      aria-label={t("desk.tabs.label")}
      // Scrolls sideways on purpose when the areas do not fit, and says so to the
      // lane's phone-width check (scripts/a11y-check.cjs intentionalScroller):
      // the tabs are its keyboard route and it is named.
      data-scroll-x="intentional"
      ref={row}
      onKeyDown={onKeyDown}
    >
      {tabs.map((tab) => {
        const isSelected = tab.id === selected;
        return (
          <button
            type="button"
            role="tab"
            key={tab.id}
            id={deskTabId(tab.id)}
            ref={(node) => {
              nodes.current[tab.id] = node;
            }}
            aria-selected={isSelected}
            // NAMED EXPLICITLY, rather than left to be computed from the name
            // plus a count pill. What a name computed from a flex row's children
            // looks like ("Bills4"? "Bills 4"?) is implementation-dependent on
            // exactly the boundary between the label and the number, and this
            // name is BORROWED by the panel (`aria-labelledby`), so it is
            // worth being one string this app chose. The visible words are
            // still inside it (WCAG 2.5.3).
            aria-label={t("desk.tab.name", { tab: tab.name, n: tab.count })}
            aria-controls={DESK_PANEL_ID}
            tabIndex={isSelected ? 0 : -1}
            className={[
              "desk-tab",
              isSelected ? "is-selected" : "",
              tab.dimmed ? "is-dimmed" : "",
            ]
              .filter(Boolean)
              .join(" ")}
            onClick={() => onSelect(tab.id)}
          >
            {/* The name is a bare text node, not a span of its own: the contrast
                allowlist (scripts/a11y-contrast.allow) names the tab by `.desk-tab`,
                and a wrapper would be a new element that had to be measured and
                written down again for the same words in the same colour. */}
            {tab.name}
            {/* A real space, which renders nothing inside the flex row but keeps
                the DOM text "Bills 4" rather than "Bills4" — the form the name
                above has to contain (WCAG 2.5.3, axe label-content-name-mismatch
                from axe-core 4.14). */}
            {" "}
            <span className="desk-tab-count">{tab.count}</span>
          </button>
        );
      })}
    </div>
  );
}
