// SPDX-License-Identifier: AGPL-3.0-only

// A DRAWER'S LABEL on the All tab (#375 increment 3, reshaped by #151).
//
//   Promotions drawer · 824 · clears after 30 days            [Archive all]
//
// All draws every area's drawer under the one line, and this is what tells
// them apart. It is NOT a disclosure any more: the drawer's mail is drawn
// below it already, because the tabs, not a fold, are how the desk is
// narrowed. On an area's own tab there is no label at all — the tab is the
// name and the line carries the summary (ui/desk/TheLine.tsx).
//
// THE SWEEP SENTENCE HAS TO CONSULT TWO FACTS, and the data layer deliberately
// refuses to fold them into one (ui/desk/format.ts sweepText says why).

import type { JSX } from "react";

import { t } from "../../i18n";
import { sweepText } from "./format";

export function DrawerRow({
  name,
  count,
  periodDays,
  sweepEnabled,
  busy,
  onArchiveAll,
}: {
  name: string;
  count: number;
  /** core/desk.ts drawerPeriodDays: the period, or null for "never" — and also
   * null while the preferences have not loaded, which is why the caller passes
   * `unknown` rather than this being allowed to guess. */
  periodDays: number | null;
  /** The login-level master switch. */
  sweepEnabled: boolean;
  busy: boolean;
  onArchiveAll: () => void;
}): JSX.Element {
  return (
    <div className="desk-drawer">
      <span className="desk-drawer-name">{t("desk.drawer.label", { area: name })}</span>
      <span className="desk-drawer-count">{count}</span>
      <span className="desk-drawer-sweep">{sweepText(periodDays, sweepEnabled)}</span>
      <ArchiveAll area={name} busy={busy || count === 0} onArchiveAll={onArchiveAll} />
    </div>
  );
}

/** "Archive all", named for the drawer too: on eleven rows it is eleven buttons
 * a reader cannot tell apart, and this one empties an area. Nothing to archive
 * is not an error worth a dialog; the button simply has nothing to act on. */
export function ArchiveAll({
  area,
  busy,
  onArchiveAll,
}: {
  area: string;
  busy: boolean;
  onArchiveAll: () => void;
}): JSX.Element {
  return (
    <button
      type="button"
      className="button"
      aria-label={t("desk.drawer.archiveAllNamed", { area })}
      onClick={onArchiveAll}
      disabled={busy}
    >
      {t("desk.drawer.archiveAll")}
    </button>
  );
}
