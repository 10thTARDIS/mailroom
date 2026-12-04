// SPDX-License-Identifier: AGPL-3.0-only

// THE IN-TRAY AND FOLLOW-UP STRIP (#151, v1.105 beta 2).
//
//   In-tray · 2 · oldest waiting under an hour · Open tray     Follow up · 1
//
// ONE SLIM LINE ABOVE THE TABS, and nothing in it expands. It used to be a
// disclosure that opened onto five rows and a follow-up list with its own
// buttons, which made the top of the desk a second screen competing with the
// mail; now it states the shape of the backlog and says where the rest is. The
// in-tray page holds the rows and the follow-up list (ui/routes/TrayRoute.tsx),
// so each half of the strip is a real link there — middle-clickable, with an
// address — and neither toggles anything in place.
//
// THE PHONE KEEPS THE SAME STRIP. It used to be a different component with its
// own link pattern (a whole-row button); one set of links means one behaviour
// to learn, and the strip is slim enough to share a phone screen.
//
// WHEN THE WINDOW IS A BOUND, IT SAYS SO. The tray loads a generous page
// (sync.ts TRAY_PAGE = 200) and the counts here are computed over what actually
// loaded, so with more than that the sentence becomes "oldest waiting 9 d among
// the 200 loaded" — a statement about the sample rather than one about the
// tray, which is the difference between a bound and a lie (CLAUDE.md).

import type { JSX } from "react";

import { t } from "../../i18n";
import { asOfText, overWeekText, waitText } from "./format";

export function DeskStrip({
  trayHref,
  onOpenTray,
  count,
  total,
  oldestWaitMs,
  overWeek,
  asOfSeconds,
  followUpCount,
}: {
  /** Where the in-tray page is, so the links are real addresses. */
  trayHref: string;
  /** Navigates there through the app's own history bookkeeping (the plain
   * hash change would work, but would not count towards the back button's
   * "stay inside the app" rule). */
  onOpenTray: () => void;
  /** How many tray rows are actually loaded. */
  count: number;
  /** What the server says the tray holds. */
  total: number;
  /** core/desk.ts trayStats — null for an empty tray, which is not zero. */
  oldestWaitMs: number | null;
  overWeek: number;
  /**
   * How old these counts are, in seconds — supplied ONLY while offline, and
   * `undefined` otherwise. The strip states a backlog, and offline that
   * backlog is a snapshot: the numbers are true as of the last sync and are not
   * being refreshed. The desk's own header carries the full sentence; this line
   * has room for the short form, and it belongs on THIS line because these are
   * the numbers it qualifies.
   */
  asOfSeconds?: number | null | undefined;
  /** Nudges due now (FollowUp/get). Nothing is drawn for none: an empty
   * "Follow up · 0" on every visit would be furniture. */
  followUpCount: number;
}): JSX.Element {
  const empty = total === 0 && count === 0;
  const bounded = count < total;
  const parts: string[] = [t("desk.tray.title"), String(total)];
  if (!empty && oldestWaitMs !== null) {
    const wait = waitText(oldestWaitMs);
    parts.push(
      bounded ? t("desk.tray.oldestBounded", { wait, loaded: count }) : t("desk.tray.oldest", { wait }),
    );
  }
  if (!empty && overWeek > 0) parts.push(overWeekText(overWeek));
  if (asOfSeconds !== undefined) parts.push(asOfText(asOfSeconds));

  const go = (ev: React.MouseEvent<HTMLAnchorElement>): void => {
    // A modified click is the browser's own (new tab, new window).
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    ev.preventDefault();
    onOpenTray();
  };

  return (
    <nav className="desk-strip" aria-label={t("desk.strip.label")}>
      <a className="desk-strip-link desk-strip-tray" href={trayHref} onClick={go}>
        <span className="desk-strip-text">{parts.join(" · ")}</span>
        <span className="desk-strip-open">{t("desk.tray.open")}</span>
      </a>
      {followUpCount > 0 ? (
        <a className="desk-strip-link desk-strip-followup" href={trayHref} onClick={go}>
          {t("followUp.title")} · {followUpCount}
        </a>
      ) : null}
    </nav>
  );
}
