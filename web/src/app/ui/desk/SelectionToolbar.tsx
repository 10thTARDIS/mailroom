// SPDX-License-Identifier: AGPL-3.0-only

// WHAT TO DO WITH THE ROWS YOU PICKED (#375 increment 3).
//
//   2 selected · Archive · In-tray · Re-file ▾ · More ▾ · Clear
//
// ONE ROW AT ANY WIDTH (#162/#151). It wrapped to two lines at 1020 px and to four
// at 320. The buttons are: the ones used all the time (Archive, In-tray,
// Re-file, and the two importance verbs, #392) on the bar, and the less common bulk
// actions (Mark read, Mark unread, Label) in More. When even the bar's own buttons do not fit the
// rightmost move into More, in order (ui/overflow.ts fitCount) — so the row is
// measured, never wrapped, and Clear and the count are always there. A Re-file that
// has moved into More lists the areas inside it.
//
// It appears only with a selection and sticks to the top of the list, so the
// verbs stay reachable after scrolling down forty rows to build the selection.
//
// NO KEYS ARE PRINTED HERE, OR ANYWHERE ELSE ON THE DESK. Every button carries
// words. The shortcuts exist and are worth learning, but a surface that
// annotates each control with its keystroke teaches the shortcuts to people
// already using the mouse and clutters the row for everyone else; the Keys
// sheet is the one place they are listed.
//
// RE-FILE IS THE DESK'S OWN VERB, and it is not "apply a label" wearing a
// different hat by accident — an area OWNS a label (jmap/types.ts Area), so
// placing mail in an area IS applying that label, which is what makes the
// arrangement survive in any other mail client. A LOCAL-ONLY label has no
// keyword atom to put on the message, so that area is offered DISABLED with the
// reason, rather than silently doing nothing (the same choice LabelMenu makes).

import { useCallback, useLayoutEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { t } from "../../i18n";
import type { Id } from "@mailroom/client-core/jmap";
import { fitCount } from "../overflow";
import { ToolbarMenu } from "../ToolbarMenu";
import type { MenuEntry } from "../ToolbarMenu";

export interface RefileTarget {
  id: Id;
  name: string;
  /** Null when the area can be filed into; otherwise why it cannot. */
  blocked: string | null;
}

export function SelectionToolbar({
  count,
  areas,
  refileOpen,
  trayAction = "add",
  onArchive,
  onMarkJunk,
  onTray,
  onMarkRead,
  onMarkUnread,
  onImportant,
  onLabel,
  onToggleRefile,
  onRefile,
  onClear,
  sides,
}: {
  count: number;
  areas: RefileTarget[];
  refileOpen: boolean;
  /**
   * What the tray button means HERE, and where it sits.
   *
   * On the desk it PUTS mail in the tray and follows Archive. On the tray page
   * it takes mail OUT, and it leads — that is the page's whole verb, and a
   * toolbar whose first button archives on the one screen where "I have dealt
   * with this" usually means unflagging would put the more destructive action
   * under the hand first. Same callback either way (`onTray`): the route
   * decides the direction, because on the tray "toggle" would re-flag a row
   * that somehow was not flagged.
   */
  trayAction?: "add" | "remove";
  onArchive: () => void;
  /** "Mark as junk" (#310): an ordinary move into Junk, with Undo and an offer to
   * block the sender. Absent where the surface does not offer it. */
  onMarkJunk?: (() => void) | undefined;
  onTray: () => void;
  onMarkRead: () => void;
  onMarkUnread: () => void;
  /** Put the selection on one side of the line (#392): two explicit verbs,
   * "Mark as important" and "Not important", each always offered. Only the rows
   * not already on that side change (ui/importantVerb.ts). */
  onImportant: (important: boolean) => void;
  /** Which verbs already hold for EVERY selected message (#392): that verb's
   * button shows pressed rather than disappearing. */
  sides: { important: boolean; notImportant: boolean };
  onLabel: () => void;
  onToggleRefile: () => void;
  onRefile: (areaId: Id) => void;
  onClear: () => void;
}): JSX.Element {
  const rowRef = useRef<HTMLDivElement | null>(null);
  const widths = useRef<Record<string, number>>({});
  const [moreOpen, setMoreOpen] = useState(false);
  const moreRef = useRef<HTMLButtonElement | null>(null);

  /** The bar's own buttons, in the order they read. On the in-tray page the tray
   * verb leads (see `trayAction`). */
  const junk: "junk"[] = onMarkJunk ? ["junk"] : [];
  // The two importance verbs (#392) sit last, so on a narrow bar they move into More
  // (as labelled, checked items) before Re-file does.
  const order: ("archive" | "junk" | "tray" | "refile" | "important" | "notImportant")[] =
    trayAction === "remove"
      ? ["tray", "archive", ...junk, "refile", "important", "notImportant"]
      : ["archive", ...junk, "tray", "refile", "important", "notImportant"];
  const [fit, setFit] = useState<number>(order.length);

  const measure = useCallback((): void => {
    const row = rowRef.current;
    if (!row) return;
    for (const el of row.querySelectorAll<HTMLElement>("[data-tool]")) {
      const id = el.dataset["tool"];
      if (id) widths.current[id] = el.getBoundingClientRect().width;
    }
    const cs = getComputedStyle(row);
    const gap = parseFloat(cs.columnGap) || 0;
    const inner = row.clientWidth - (parseFloat(cs.paddingLeft) || 0) - (parseFloat(cs.paddingRight) || 0);
    const fixed = (widths.current["count"] ?? 0) + (widths.current["clear"] ?? 0) + 2 * gap;
    setFit(
      fitCount(
        order.map((id) => widths.current[id] ?? 0),
        inner - fixed,
        widths.current["more"] ?? 0,
        gap,
        true,
      ),
    );
    // `order` is a function of trayAction alone.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [trayAction]);
  useLayoutEffect(() => {
    measure();
    const row = rowRef.current;
    if (!row || typeof ResizeObserver !== "function") return;
    const ro = new ResizeObserver(measure);
    ro.observe(row);
    return () => ro.disconnect();
  }, [measure, count, areas.length]);

  const shown = order.slice(0, fit);
  const spilled = order.slice(fit);

  const buttons: Record<"archive" | "junk" | "tray" | "important" | "notImportant", JSX.Element> = {
    // THE TWO VERBS ARE ALWAYS OFFERED (#392): a selection already on a verb's
    // side shows it pressed, it does not hide it.
    important: (
      <button
        key="important"
        type="button"
        className="button"
        data-tool="important"
        aria-pressed={sides.important}
        onClick={() => onImportant(true)}
      >
        {t("priority.markImportant")}
      </button>
    ),
    notImportant: (
      <button
        key="notImportant"
        type="button"
        className="button"
        data-tool="notImportant"
        aria-pressed={sides.notImportant}
        onClick={() => onImportant(false)}
      >
        {t("priority.markNotImportant")}
      </button>
    ),
    archive: (
      <button key="archive" type="button" className="button" data-tool="archive" onClick={onArchive}>
        {t("action.archive")}
      </button>
    ),
    junk: (
      <button key="junk" type="button" className="button" data-tool="junk" onClick={onMarkJunk}>
        {t("action.markJunk")}
      </button>
    ),
    tray: (
      <button key="tray" type="button" className="button" data-tool="tray" onClick={onTray}>
        {trayAction === "remove" ? t("tray.remove") : t("desk.selection.tray")}
      </button>
    ),
  };

  const moreEntries: MenuEntry[] = [
    ...spilled.flatMap((id): MenuEntry[] =>
      id === "refile"
        ? []
        : id === "important" || id === "notImportant"
          ? [
              {
                kind: "item",
                id,
                label: id === "important" ? t("priority.markImportant") : t("priority.markNotImportant"),
                role: "menuitemcheckbox",
                checked: id === "important" ? sides.important : sides.notImportant,
                run: () => onImportant(id === "important"),
              },
            ]
        : [
            {
              kind: "item",
              id,
              label: id === "archive" ? t("action.archive") : id === "junk" ? t("action.markJunk") : trayAction === "remove" ? t("tray.remove") : t("desk.selection.tray"),
              role: "menuitem",
              run: id === "archive" ? onArchive : id === "junk" ? (onMarkJunk ?? onArchive) : onTray,
            },
          ],
    ),
    { kind: "item", id: "markRead", label: t("desk.selection.markRead"), role: "menuitem", run: onMarkRead },
    { kind: "item", id: "markUnread", label: t("desk.selection.markUnread"), role: "menuitem", run: onMarkUnread },
    { kind: "item", id: "label", label: `${t("action.label")}…`, role: "menuitem", run: onLabel },
    // Re-file, when it has no room on the bar: the areas are listed here.
    ...(spilled.includes("refile")
      ? ([
          { kind: "separator", id: "sep-refile" },
          { kind: "heading", id: "h-refile", label: t("desk.selection.refile") },
          ...(areas.length === 0
            ? ([{ kind: "heading", id: "no-areas", label: t("desk.refile.noAreas") }] as MenuEntry[])
            : areas.map(
                (area): MenuEntry => ({
                  kind: "item",
                  id: `refile:${area.id}`,
                  label: area.name,
                  role: "menuitem",
                  disabled: area.blocked !== null,
                  title: area.blocked ?? undefined,
                  run: () => onRefile(area.id),
                }),
              )),
        ] as MenuEntry[])
      : []),
  ];

  return (
    <div ref={rowRef} className="desk-toolbar" role="toolbar" aria-label={t("desk.selection.label")}>
      {/* THE COUNT IS A STATUS (#447). The selection is built with the keyboard —
          `x`, Space, Shift+Space, Shift+click — and without this the only feedback
          for "did that one go in?" is a number nobody is looking at. `role="status"`
          is polite, so it never interrupts, and it re-announces on every change: "2
          selected", "3 selected".

          ⚠ ITS FIRST APPEARANCE MAY NOT BE HEARD. A live region has to be in the
          document BEFORE its text changes, and this toolbar does not exist until
          something is selected — so the announcement that is certain is the second
          selection onwards. Stated rather than papered over with a permanently
          mounted empty region, which would be a second live region on a surface
          whose one live region is the header sentence (ui/desk/DeskHeader.tsx). */}
      <span className="desk-toolbar-count" role="status" data-tool="count">
        {t("desk.selection.count", { n: count })}
      </span>
      {shown.map((id) =>
        id === "refile" ? (
          <span className="desk-refile" key="refile" data-tool="refile">
            <button
              type="button"
              className="button"
              aria-expanded={refileOpen}
              aria-haspopup="menu"
              onClick={onToggleRefile}
            >
              {t("desk.selection.refile")} ▾
            </button>
            {refileOpen ? (
              <div className="desk-refile-menu" role="menu" aria-label={t("desk.refile.label")}>
                {areas.length === 0 ? (
                  <p className="desk-refile-none">{t("desk.refile.noAreas")}</p>
                ) : null}
                {areas.map((area) => (
                  <button
                    key={area.id}
                    type="button"
                    role="menuitem"
                    className="desk-refile-item"
                    disabled={area.blocked !== null}
                    title={area.blocked ?? undefined}
                    onClick={() => onRefile(area.id)}
                  >
                    {area.name}
                  </button>
                ))}
              </div>
            ) : null}
          </span>
        ) : (
          buttons[id]
        ),
      )}
      <span className="desk-toolbar-more" data-tool="more">
        <button
          ref={moreRef}
          type="button"
          className="button"
          data-menu-owner=""
          aria-haspopup="menu"
          aria-expanded={moreOpen}
          onClick={() => setMoreOpen((v) => !v)}
        >
          {t("pane.more")} ▾
        </button>
        {moreOpen ? (
          <ToolbarMenu
            label={t("pane.more.label")}
            entries={moreEntries}
            onClose={(returnFocus) => {
              setMoreOpen(false);
              if (returnFocus) moreRef.current?.focus();
            }}
          />
        ) : null}
      </span>
      <button type="button" className="button button-quiet" data-tool="clear" onClick={onClear}>
        {t("desk.selection.clear")}
      </button>
    </div>
  );
}
