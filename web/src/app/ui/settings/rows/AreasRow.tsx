// SPDX-License-Identifier: AGPL-3.0-only

// AREAS AND DRAWERS (#374 increment 3) — the row that configures the desk, and the
// only row on the page whose scope is genuinely two words.
//
//   login   the default drawer period every new area starts on
//   area    everything on every card below it
//
// An area is a region of the desk with a LABEL of its own, a set of FEEDS that
// route mail into it, and a DRAWER that keeps what falls below the line. This row
// is where all three are set, and the ordering top-to-bottom is deliberate: the
// login-wide default first (it is the thing the cards inherit), then the cards,
// then the two things that are ABOUT the areas without being one of them (labels
// no area claims, mail no area claims).
//
// ⚠ THE SWEEP HAS A MASTER SWITCH AND IT IS NOT SHOWN HERE. `drawerSweepEnabled`
// (#443) is the OPERATOR's — `mailroom-admin drawer-report --enable` — and it
// defaults to FALSE, so on an instance nobody has enabled it every card can be
// configured to auto-archive and nothing is ever archived. Offering it as a client
// control would be offering a switch the client is not the authority on; hiding the
// FACT would be worse. So while it is off, the row says so once and every card
// repeats `sweep off` beside its period, exactly as the desk's drawer rows do
// (ui/desk/DrawerRow.tsx, i18n `desk.drawer.sweepOff`).
//
// ⚠ EVERY FEED WRITE SENDS BOTH ARRAYS. `tabs` and `labelIds` are REPLACE-ALL
// server-side, so a tab toggle that sent only the tab would quietly unsubscribe the
// area from all of its label feeds. `feedPatch` (settings/areaFeeds.ts) is the only
// thing that builds them and it is unit-tested for exactly that.
//
// REFUSALS LAND ON THE CARD, not in a toast. The two the server actually produces
// name the thing that is in the way — "the promotions tab already feeds Shopping",
// "an area with that name already exists" — and they are answers about the control
// still on screen (core/actions.ts AreaWrite says the same from the other side).

import { useEffect, useRef, useState } from "react";
import type { JSX } from "react";

import { t, tCount } from "../../../i18n";
import type { MessageKey } from "../../../i18n";
import { useApp, useMailState } from "../../../state";
import { LearnedPlacementToggle } from "./LearnedPlacementToggle";
import { BundlesSection } from "./BundlesSection";
import type { Area, CategoryTab, DeskPreferences, Id, Label, Rule } from "@mailroom/client-core/jmap";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import { feedPatch, labelsInNoArea, movedByOne, rulesForArea } from "../areaFeeds";
import type { FeedChange } from "../areaFeeds";
import { useKeepScope } from "../nav";
import { SettingsLink } from "../SettingsLink";
import { useAccounts } from "../../useAccounts";
import {
  DRAWER_DEFAULT_DAYS,
  DRAWER_PERIOD_PRESETS,
  drawerPeriodChoice,
  drawerPeriodPatch,
} from "../drawerPeriod";
import type { DrawerPeriod } from "../drawerPeriod";

/** The five tabs, in the order the strip declares them. Hard-coded because a
 * toggle control has to name the values it offers, which is the same reason
 * core/jmap/types.ts spells out `CategoryTab`. */
const TABS: readonly CategoryTab[] = ["primary", "social", "promotions", "updates", "forums"];

function tabLabel(tab: CategoryTab): string {
  return t(`tabs.${tab}` as MessageKey);
}

// ---------------------------------------------------------------------------
// The login-wide default
// ---------------------------------------------------------------------------

/**
 * `New areas auto-archive after 30 days`.
 *
 * ⚠ IT DOES NOT MOVE EXISTING AREAS — it moves every area that FOLLOWS the
 * default, which is every area whose `autoArchiveDays` is null, and that is a
 * different and larger set than "new areas". The sentence says both halves,
 * because a user who read only the first would be surprised twice: once when an
 * old area moved, once when a pinned one did not.
 */
function LoginDefault({ prefs }: { prefs: DeskPreferences | null }): JSX.Element {
  const { actions } = useApp();
  const [busy, setBusy] = useState(false);
  const [custom, setCustom] = useState("");

  if (prefs === null) {
    // Nothing is claimed: `30` here would be this client stating a login default it
    // has not read, and the whole page rests on not doing that.
    return (
      <fieldset className="menu-group">
        <legend>{t("settings.areas.default")}</legend>
        <p className="field-hint">{t("settings.areas.default.unread")}</p>
      </fieldset>
    );
  }

  const days = prefs.drawerDefaultDays;
  const changed = days !== DRAWER_DEFAULT_DAYS;
  const isPreset = DRAWER_PERIOD_PRESETS.includes(days);

  const write = (n: number): void => {
    if (!Number.isFinite(n) || n <= 0) return;
    setBusy(true);
    void (async () => {
      await actions.updateDeskPreferences(
        { drawerDefaultDays: Math.floor(n) },
        t("settings.areas.default.failed"),
      );
      setBusy(false);
    })();
  };

  return (
    <fieldset className="menu-group">
      <legend>
        {t("settings.areas.default")}
        {changed ? (
          <span className="setting-changed">
            <span className="setting-changed-word">{t("settings.changed")}</span>
            <button
              type="button"
              className="link-button"
              disabled={busy}
              onClick={() => write(DRAWER_DEFAULT_DAYS)}
            >
              {t("settings.areas.default.reset", { n: DRAWER_DEFAULT_DAYS })}
            </button>
          </span>
        ) : null}
      </legend>
      <p className="menu-note">{tCount("settings.areas.default.value", days)}</p>
      <div className="field-inline">
        <select
          className="select"
          value={isPreset ? String(days) : "custom"}
          disabled={busy}
          aria-label={t("settings.areas.default")}
          onChange={(e) => {
            if (e.target.value === "custom") {
              setCustom(String(days));
              return;
            }
            write(Number(e.target.value));
          }}
        >
          {DRAWER_PERIOD_PRESETS.map((n) => (
            <option key={n} value={String(n)}>
              {tCount("settings.areas.days", n)}
            </option>
          ))}
          <option value="custom">{t("settings.areas.custom")}</option>
        </select>
        {isPreset && custom === "" ? null : (
          <>
            <input
              type="number"
              className="text-input setting-days-input"
              min={1}
              value={custom === "" ? String(days) : custom}
              disabled={busy}
              aria-label={t("settings.areas.custom")}
              onChange={(e) => setCustom(e.target.value)}
            />
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              onClick={() => write(Number(custom === "" ? days : custom))}
            >
              {t("settings.areas.apply")}
            </button>
          </>
        )}
      </div>
      <p className="field-hint">{t("settings.areas.default.explain")}</p>
    </fieldset>
  );
}

// ---------------------------------------------------------------------------
// One area's row in the table (v1.105 beta 3, #30)
// ---------------------------------------------------------------------------
//
// THE PER-AREA FORM BECAME ONE TABLE ROW. Columns: Area · Fed by · Drawer clears
// after · In sidebar, and the row's actions (rename, earlier, later, delete). Every
// control the old card had is still reachable: the card's own-label line sits under
// the name; the five category tabs and the labels are both in the Fed by picker; the
// drawer period keeps its presets, "default" and "custom"; "Hide from the rail" is
// the In sidebar checkbox turned the right way round; the rules that place mail
// here are a line under the name; delete keeps its confirmation.
//
// THE REFUSAL STAYS ON THE ROW. A write's refusal ("the promotions tab already
// feeds Shopping") names the thing in the way and is an answer about the control
// still on screen, so it renders in the Area cell of the row it belongs to.

/** The option a select shows for one drawer period, as a plain string key. The
 * union is flattened for the `<select value>` and expanded again on change, which
 * is the smallest amount of stringly-typed code that a native select forces. */
function periodKey(period: DrawerPeriod): string {
  if (period.kind === "never") return "never";
  if (period.kind === "default") return "default";
  return DRAWER_PERIOD_PRESETS.includes(period.days) ? String(period.days) : "custom";
}

/**
 * FED BY, READ-ONLY: one short line saying what feeds the area (tabs, then labels),
 * or "only its own label". The choosing happens in ONE place, the grid under the
 * table (FeedGrid): a tab or a label feeds exactly one area, so a grid with one row
 * per tab and per label and one control choosing its area cannot express the
 * "already feeds X" conflict that five rows of checkboxes could, and each area's row
 * stays one line tall instead of twenty.
 */
function FeedSummary({ area, labels }: { area: Area; labels: Label[] }): JSX.Element {
  const feedLabels = labels.filter((l) => l.id !== area.labelId);
  const names = [
    ...TABS.filter((tab) => area.tabs.includes(tab)).map(tabLabel),
    ...feedLabels.filter((l) => area.labelIds.includes(l.id)).map((l) => l.name),
  ];
  const summary = names.length === 0 ? t("settings.areas.fedByNone") : names.join(", ");
  return (
    <p className="areas-feeds-summary" id={`area-feeds-${area.id}`}>
      {summary}
    </p>
  );
}

/**
 * WHAT FEEDS EACH AREA: one grid, one row per category tab and per label, each with a
 * single control choosing the area it feeds (or none).
 *
 * EXCLUSIVITY BY CONSTRUCTION. The server refuses a feed another area holds
 * (store.ErrFeedTaken). A select that names ONE area cannot select two, so choosing
 * a new area for a feed first takes it from the area that held it (an Area/set
 * removing it, with the complete arrays, see areaFeeds.ts) and then gives it to the
 * new one. If the second write is refused the first is put back, so a refusal never
 * leaves a feed fed by nobody. Every write is the same `updateArea` the checkboxes
 * made, with the same `feedPatch` arrays; only the way of asking changed.
 *
 * AN AREA'S OWN LABEL IS NOT A ROW: it is immutable and always feeds its own area
 * (the server refuses it anywhere else), so a row would offer a write that cannot
 * succeed. They are named once, in the sentence above the grid.
 */
function FeedGrid({ areas, labels }: { areas: Area[]; labels: Label[] }): JSX.Element | null {
  const { actions } = useApp();
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  if (areas.length === 0) return null;

  const ownLabelIds = new Set(areas.map((a) => a.labelId));
  const feedLabels = labels.filter((l) => !ownLabelIds.has(l.id));
  const holderOfTab = (tab: CategoryTab): Area | null => areas.find((a) => a.tabs.includes(tab)) ?? null;
  const holderOfLabel = (id: Id): Area | null => areas.find((a) => a.labelIds.includes(id)) ?? null;

  /** Takes the feed from `from`, gives it to `to`; either may be null. */
  const move = (
    from: Area | null,
    to: Area | null,
    take: FeedChange,
    give: FeedChange,
  ): void => {
    if ((from?.id ?? null) === (to?.id ?? null)) return;
    setBusy(true);
    setRefusal(null);
    void (async () => {
      let failure: string | null = null;
      if (from !== null) {
        const r = await actions.updateArea(from.id, { ...feedPatch(from, take) });
        if (!r.ok) failure = r.refusal;
      }
      if (failure === null && to !== null) {
        const r = await actions.updateArea(to.id, { ...feedPatch(to, give) });
        if (!r.ok) {
          failure = r.refusal;
          // Put it back where it was: a refused move must not leave the feed with nobody.
          // The ORIGINAL arrays, not a toggle: `from` is the area as it was before the
          // removal, so toggling it again would take the feed away a second time.
          if (from !== null) {
            await actions.updateArea(from.id, {
              tabs: [...from.tabs],
              labelIds: from.labelIds.filter((id) => id !== from.labelId),
            });
          }
        }
      }
      setBusy(false);
      setRefusal(failure);
    })();
  };

  const select = (name: string, value: string, holder: Area | null, onPick: (to: Area | null) => void): JSX.Element => (
    <label className="feed-row">
      <span className="feed-row-name">{name}</span>
      <select
        className="select"
        value={holder?.id ?? ""}
        disabled={busy}
        aria-label={t("settings.areas.feedGrid.select", { name })}
        onChange={(e) => onPick(areas.find((a) => a.id === e.target.value) ?? null)}
      >
        <option value="">{t("settings.areas.feedGrid.none")}</option>
        {areas.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name}
          </option>
        ))}
      </select>
    </label>
  );

  return (
    <div className="feed-grid" role="group" aria-labelledby="feed-grid-heading">
      <h4 id="feed-grid-heading" className="sheet-section">
        {t("settings.areas.feedGrid.title")}
      </h4>
      <p className="field-hint">{t("settings.areas.feedGrid.hint")}</p>
      {refusal === null ? null : (
        <p className="banner banner-warn" role="alert">
          {refusal}
        </p>
      )}
      <div className="feed-grid-cols">
        <fieldset className="menu-group">
          <legend>{t("settings.areas.feedTabs")}</legend>
          {TABS.map((tab) => {
            const holder = holderOfTab(tab);
            return (
              <div key={tab}>
                {select(tabLabel(tab), "", holder, (to) =>
                  move(holder, to, { kind: "toggleTab", tab }, { kind: "toggleTab", tab }),
                )}
              </div>
            );
          })}
        </fieldset>
        <fieldset className="menu-group">
          <legend>{t("settings.areas.feedLabels")}</legend>
          {feedLabels.length === 0 ? (
            <p className="field-hint">{t("settings.areas.noOtherLabels")}</p>
          ) : (
            feedLabels.map((label) => {
              const holder = holderOfLabel(label.id);
              return (
                <div key={label.id}>
                  {select(label.name, "", holder, (to) =>
                    move(
                      holder,
                      to,
                      { kind: "removeLabel", labelId: label.id },
                      { kind: "addLabel", labelId: label.id },
                    ),
                  )}
                </div>
              );
            })
          )}
        </fieldset>
      </div>
    </div>
  );
}

function AreaTableRow({
  area,
  prefs,
  labels,
  rules,
  archived,
  first,
  last,
  current,
  onMove,
}: {
  area: Area;
  prefs: DeskPreferences | null;
  labels: Label[];
  rules: Rule[] | null;
  /** `archivedByDrawer` from the desk summary, or null when no summary is loaded —
   * in which case the count is OMITTED rather than printed as 0. */
  archived: number | null;
  first: boolean;
  last: boolean;
  /** This is the row `#/settings/areas/<id>` named — scrolled to, and marked. */
  current: boolean;
  /** Move this row by one place. The TABLE owns it, because a swap is a fact about
   * the whole list and a row cannot see its neighbour. */
  onMove: (delta: -1 | 1) => void;
}): JSX.Element {
  const { actions } = useApp();
  const rowRef = useRef<HTMLTableRowElement | null>(null);
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<string | null>(null);
  const [custom, setCustom] = useState("");
  const [confirming, setConfirming] = useState(false);

  // Only when it BECOMES current, so a row the user has scrolled away from is not
  // dragged back under them on every re-render of the table.
  useEffect(() => {
    if (current) rowRef.current?.scrollIntoView({ block: "nearest" });
  }, [current]);

  const period = drawerPeriodChoice(area);
  const sweepOn = prefs?.drawerSweepEnabled ?? false;
  const ownLabel = labels.find((l) => l.id === area.labelId);

  /** One write, with the refusal kept on the row. Every control on the row goes
   * through this, so there is exactly one place that decides what a refusal does. */
  const write = (patch: Record<string, unknown>): void => {
    setBusy(true);
    setRefusal(null);
    void (async () => {
      const res = await actions.updateArea(area.id, patch);
      setBusy(false);
      setRefusal(res.ok ? null : res.refusal);
    })();
  };

  const setPeriod = (next: DrawerPeriod): void => write({ ...drawerPeriodPatch(next) });
  const here = rules === null ? null : rulesForArea(rules, area, ownLabel);

  return (
    <tr
      ref={rowRef}
      className={current ? "areas-row is-current" : "areas-row"}
      aria-current={current ? "true" : undefined}
      id={`area-row-${area.id}`}
    >
      {/* ---- area ---- */}
      <th scope="row" className="areas-cell areas-cell-name" data-label={t("settings.areas.col.area")}>
        {/* The refusal, in the row it belongs to. `role="alert"` because it appears
            in response to something the user just did and they may not be looking
            at this corner of the table. */}
        {refusal === null ? null : (
          <p className="banner banner-warn" role="alert">
            {refusal}
          </p>
        )}
        {renaming === null ? (
          <span className="setting-area-name">{area.name}</span>
        ) : (
          <form
            className="field-inline"
            onSubmit={(e) => {
              e.preventDefault();
              const next = renaming.trim();
              // An unchanged name is not a write: it would spend a round trip to be
              // told nothing changed, and on a name-taken refusal it would report a
              // collision with itself.
              if (next === "" || next === area.name) {
                setRenaming(null);
                return;
              }
              setRenaming(null);
              write({ name: next });
            }}
          >
            <input
              className="text-input"
              type="text"
              value={renaming}
              disabled={busy}
              aria-label={t("settings.areas.renameNamed", { name: area.name })}
              onChange={(e) => setRenaming(e.target.value)}
              autoFocus
            />
            <button type="submit" className="button button-quiet" disabled={busy}>
              {t("action.save")}
            </button>
            <button
              type="button"
              className="link-button"
              disabled={busy}
              onClick={() => setRenaming(null)}
            >
              {t("action.cancel")}
            </button>
          </form>
        )}
        {/* The OWN label, not as a control: it is immutable and placing a message in
            this area IS applying it, so a removable-looking checkbox beside it would
            offer a write the server refuses. */}
        <span className="areas-note">
          {ownLabel
            ? t("settings.areas.ownLabel", { name: ownLabel.name })
            : t("settings.areas.ownLabelUnread")}
        </span>
        {/* DERIVED, not stored: nothing on a Rule says "feeds this area". The area's
            own label IS the placement, so a rule whose addLabel names that label
            puts mail here (settings/areaFeeds.ts rulesForArea matches all three
            forms the target can take). The names are in the line so they are read. */}
        {here !== null && here.length > 0 ? (
          <span className="areas-note">
            {t("settings.areas.rulesHereLine", { rules: here.map((r) => r.name).join(", ") })}{" "}
            <SettingsLink to={{ page: "settings", section: "rules" }}>
              {t("settings.account.rules.open")}
            </SettingsLink>
          </span>
        ) : null}
      </th>

      {/* ---- fed by ---- */}
      <td className="areas-cell" data-label={t("settings.areas.col.fedBy")}>
        <FeedSummary area={area} labels={labels} />
      </td>

      {/* ---- drawer clears after ---- */}
      <td className="areas-cell" data-label={t("settings.areas.col.drawer")}>
        <div className="field-inline">
          <select
            className="select"
            value={periodKey(period)}
            disabled={busy}
            aria-label={t("settings.areas.drawerFor", { name: area.name })}
            onChange={(e) => {
              const v = e.target.value;
              if (v === "never") return setPeriod({ kind: "never" });
              if (v === "default") return setPeriod({ kind: "default" });
              if (v === "custom") {
                setCustom(String(period.kind === "days" ? period.days : DRAWER_DEFAULT_DAYS));
                return;
              }
              return setPeriod({ kind: "days", days: Number(v) });
            }}
          >
            <option value="never">{t("settings.areas.never")}</option>
            {DRAWER_PERIOD_PRESETS.map((n) => (
              <option key={n} value={String(n)}>
                {tCount("settings.areas.days", n)}
              </option>
            ))}
            {/* The DEFAULT option is not the same as picking its number: this one
                follows the login default and moves when it moves, and choosing "30"
                pins 30 forever. */}
            <option value="default">
              {prefs === null
                ? t("settings.areas.defaultOptionUnread")
                : t("settings.areas.defaultOption", { n: prefs.drawerDefaultDays })}
            </option>
            <option value="custom">{t("settings.areas.custom")}</option>
          </select>
          {/* ⚠ THE NUMBER IS SHOWN WHENEVER THE PERIOD IS NOT A PRESET, not only
              while the user is editing it: an area pinned at 21 days selects
              "Custom…" above, and without this it would be the one state on the page
              where the current value cannot be READ. */}
          {periodKey(period) === "custom" || custom !== "" ? (
            <>
              <input
                type="number"
                className="text-input setting-days-input"
                min={1}
                value={custom === "" ? String(period.kind === "days" ? period.days : "") : custom}
                disabled={busy}
                aria-label={t("settings.areas.customFor", { name: area.name })}
                onChange={(e) => setCustom(e.target.value)}
              />
              <button
                type="button"
                className="button button-quiet"
                // Nothing to apply until the number differs from the stored one, so
                // the button cannot be a click that spends a round trip to be told
                // nothing changed.
                disabled={
                  busy ||
                  !Number.isInteger(Number(custom)) ||
                  Number(custom) <= 0 ||
                  (period.kind === "days" && Number(custom) === period.days)
                }
                onClick={() => {
                  const n = Number(custom);
                  if (!Number.isFinite(n) || n <= 0) return;
                  setCustom("");
                  setPeriod({ kind: "days", days: Math.floor(n) });
                }}
              >
                {t("settings.areas.apply")}
              </button>
            </>
          ) : null}
        </div>
        {period.kind === "default" ? null : (
          <button
            type="button"
            className="link-button"
            disabled={busy}
            onClick={() => setPeriod({ kind: "default" })}
          >
            {t("settings.areas.resetToDefault")}
          </button>
        )}
        {/* ⚠ THE SWEEP-OFF CLAUSE COMES FIRST when it applies, because it makes the
            period conditional: an area set to auto-archive after 30 days under a
            switch that is off archives nothing, ever. */}
        {sweepOn ? null : <span className="areas-sweep-off setting-sweep-off">{t("desk.drawer.sweepOff")}</span>}
        {/* Omitted, not zeroed: no desk summary means nobody has counted, and
            "archived 0 so far" is the #176 shape. */}
        {archived === null ? null : (
          <span className="areas-note">
            {t("settings.areas.drawerPromiseCounted", {
              counted: tCount("settings.areas.archivedSoFar", archived),
            })}
          </span>
        )}
      </td>

      {/* ---- in sidebar ---- */}
      <td className="areas-cell areas-cell-check" data-label={t("settings.areas.col.sidebar")}>
        <input
          type="checkbox"
          checked={!area.hiddenFromRail}
          disabled={busy}
          aria-label={t("settings.areas.inSidebarFor", { name: area.name })}
          onChange={() => write({ hiddenFromRail: !area.hiddenFromRail })}
        />
      </td>

      {/* ---- actions ---- */}
      <td className="areas-cell areas-cell-actions" data-label={t("settings.areas.col.actions")}>
        <button
          type="button"
          className="link-button"
          disabled={busy || renaming !== null}
          aria-label={t("settings.areas.renameNamed", { name: area.name })}
          onClick={() => setRenaming(area.name)}
        >
          {t("settings.areas.rename")}
        </button>
        {/* ↑ ↓ rather than a drag handle: this is a list of at most a handful of
            rows, the keyboard gets the same control as the mouse for free, and
            `position` is an integer the server orders on. The ends are disabled
            rather than absent, so the two buttons do not move between rows.
            ⚠ THEY SWAP, THEY DO NOT DECREMENT. `position` has no uniqueness
            constraint and the store orders by `position, id`, so writing one area's
            position down to match its neighbour's leaves them TIED and the tie
            breaks on creation order — the arrow would move the row sometimes and
            not others. core/actions.ts reorderAreas renumbers the list instead. */}
        <button
          type="button"
          className="icon-button"
          disabled={busy || first}
          aria-label={t("settings.areas.moveUp", { name: area.name })}
          onClick={() => onMove(-1)}
        >
          ↑
        </button>
        <button
          type="button"
          className="icon-button"
          disabled={busy || last}
          aria-label={t("settings.areas.moveDown", { name: area.name })}
          onClick={() => onMove(1)}
        >
          ↓
        </button>
        <button
          type="button"
          className="button button-quiet button-danger areas-delete"
          aria-label={t("settings.areas.deleteNamed", { name: area.name })}
          onClick={() => setConfirming(true)}
        >
          {t("settings.areas.deleteShort")}
        </button>
        {confirming ? (
          <ConfirmDialog
            title={t("settings.areas.delete.title", { name: area.name })}
            // The SERVER's semantics: the area's own label is immutable and survives
            // the destroy on every message that carries it (core/jmap/types.ts Area.
            // labelId). So this deletes a region of the desk and no mail and no label.
            body={t("settings.areas.delete.body")}
            confirmLabel={t("settings.areas.delete.confirm")}
            busy={busy}
            onConfirm={() => {
              setBusy(true);
              void (async () => {
                const res = await actions.destroyArea(area.id);
                setBusy(false);
                if (res.ok) setConfirming(false);
                else {
                  setConfirming(false);
                  setRefusal(res.refusal);
                }
              })();
            }}
            onCancel={() => setConfirming(false)}
          />
        ) : null}
      </td>
    </tr>
  );
}

// ---------------------------------------------------------------------------
// New area, homeless labels, needs sorting
// ---------------------------------------------------------------------------

function NewArea(): JSX.Element {
  const { actions } = useApp();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);

  return (
    <form
      className="setting-new-area menu-group"
      onSubmit={(e) => {
        e.preventDefault();
        if (name.trim() === "") return;
        setBusy(true);
        setRefusal(null);
        void (async () => {
          const res = await actions.createArea(name);
          setBusy(false);
          if (res.ok) setName("");
          setRefusal(res.ok ? null : res.refusal);
        })();
      }}
    >
      <h4 className="areas-tool-heading">{t("settings.areas.new")}</h4>
      {refusal === null ? null : (
        <p className="banner banner-warn" role="alert">
          {refusal}
        </p>
      )}
      <div className="field-inline">
        <input
          className="text-input"
          type="text"
          value={name}
          disabled={busy}
          placeholder={t("settings.areas.newPlaceholder")}
          aria-label={t("settings.areas.new")}
          onChange={(e) => setName(e.target.value)}
        />
        <button
          type="submit"
          className="button button-quiet"
          disabled={busy || name.trim() === ""}
        >
          {t("settings.areas.new")}
        </button>
      </div>
      <p className="field-hint">{t("settings.areas.new.explain")}</p>
    </form>
  );
}

function HomelessLabels({ labels, areas }: { labels: Label[]; areas: Area[] }): JSX.Element | null {
  const { actions } = useApp();
  const [busy, setBusy] = useState<Id | null>(null);
  const [refusal, setRefusal] = useState<string | null>(null);

  // ⚠ NOT RENDERED WITHOUT AREAS. With none loaded, EVERY label is "in no area" —
  // arithmetically true and completely misleading, and it would offer to assign
  // them to a list of areas that is empty. SettingsRoute.tsx draws the same line
  // for the state-line clause and says so there too.
  if (areas.length === 0) return null;
  const homeless = labelsInNoArea(labels, areas);
  if (homeless.length === 0) return null;

  const assign = (labelId: Id, area: Area): void => {
    setBusy(labelId);
    setRefusal(null);
    void (async () => {
      // Full arrays, always — the label is APPENDED to whatever the area already
      // had, which is what makes this an assignment rather than a replacement of
      // the target area's whole feed set.
      const res = await actions.updateArea(area.id, {
        ...feedPatch(area, { kind: "addLabel", labelId }),
      });
      setBusy(null);
      setRefusal(res.ok ? null : res.refusal);
    })();
  };

  return (
    <fieldset className="menu-group">
      <legend>{t("settings.areas.homeless")}</legend>
      {refusal === null ? null : (
        <p className="banner banner-warn" role="alert">
          {refusal}
        </p>
      )}
      <p className="field-hint">{t("settings.areas.homeless.explain")}</p>
      <ul className="remote-allow-list">
        {homeless.map((label) => (
          <li key={label.id} className="remote-allow">
            <span>{label.name}</span>
            <select
              className="select"
              value=""
              disabled={busy === label.id}
              aria-label={t("settings.areas.assignTo", { name: label.name })}
              onChange={(e) => {
                const area = areas.find((a) => a.id === e.target.value);
                if (area) assign(label.id, area);
              }}
            >
              <option value="">{t("settings.areas.assignTo.prompt")}</option>
              {areas.map((area) => (
                <option key={area.id} value={area.id}>
                  {area.name}
                </option>
              ))}
            </select>
          </li>
        ))}
      </ul>
    </fieldset>
  );
}

/**
 * DAY-ONE SETUP, FROM THE OTHER END (#446): import one folder now, or run the
 * whole wizard again.
 *
 * These two are HERE rather than on the Data row because they are about the desk:
 * "Leave alone (import later)" in step 2 is only a real answer if "later" has a
 * door, and this is it. The row's own state line is unchanged — neither button is
 * a setting, and a line that counted folders left to import would be a number this
 * row would then have to keep true.
 *
 * ⚠ THE SELECT LISTS EVERY PLAIN FOLDER, NOT ONLY THE UNIMPORTED ONES. #446
 * offers either; this takes the simpler half deliberately, because the alternative
 * is a guess. "Already imported" is not a fact the client holds — the census
 * derives it server-side by matching a label of the same name — so filtering here
 * would mean re-deriving that rule from the store's labels and being confidently
 * wrong about a folder whose label the user renamed. Importing a folder twice is
 * SAFE and nearly free: the label is reused, and `Setup/preview` counts as
 * `archived` only the messages that are not archived already, so the second run
 * writes what the first one missed and nothing else. Special-use folders are
 * excluded because day-one cannot act on them at all (the census has no row for
 * them, and a plan naming one is refused).
 *
 * The folder's ACCOUNT is named beside it when the login has more than one: folder
 * names collide across accounts, and "Receipts" twice in a select is a choice
 * nobody can make (jmap/types.ts Mailbox.accountId says the same).
 */
function DayOneEntry(): JSX.Element {
  const go = useKeepScope();
  const state = useMailState();
  const { accounts } = useAccounts();
  const [chosen, setChosen] = useState("");

  const folders = Object.values(state.mailboxes)
    .filter((m) => !m.role)
    .sort((a, b) => a.name.localeCompare(b.name));
  const several = accounts.length > 1;

  return (
    <fieldset className="menu-group">
      <legend>{t("settings.areas.dayOne")}</legend>
      <p className="field-hint">{t("settings.areas.dayOne.explain")}</p>
      {folders.length === 0 ? (
        // Not "you have no folders": the mailboxes are reference data loaded with
        // the session, so an empty list before that lands is a load in progress —
        // and a login whose provider does no folder sorting genuinely has none,
        // which is the same sentence either way.
        <p className="field-hint">{t("settings.areas.import.none")}</p>
      ) : (
        <div className="field-inline">
          <select
            className="select"
            value={chosen}
            aria-label={t("settings.areas.import.pick")}
            onChange={(e) => setChosen(e.target.value)}
          >
            <option value="">{t("settings.areas.import.prompt")}</option>
            {folders.map((folder) => (
              <option key={folder.id} value={folder.id}>
                {several
                  ? t("settings.areas.import.inAccount", {
                      folder: folder.name,
                      account:
                        accounts.find((a) => a.id === folder.accountId)?.name ?? folder.accountId,
                    })
                  : folder.name}
              </option>
            ))}
          </select>
          <button
            type="button"
            className="button button-quiet"
            disabled={chosen === ""}
            onClick={() => go({ page: "setup", step: 2, importMailboxId: chosen })}
          >
            {t("settings.areas.import")}
          </button>
        </div>
      )}
      <SettingsLink to={{ page: "setup", step: 1 }}>{t("settings.areas.runSetup")}</SettingsLink>
    </fieldset>
  );
}

// ---------------------------------------------------------------------------
// The row
// ---------------------------------------------------------------------------

export function AreasBody({
  rules,
  areaId,
}: {
  rules: Rule[] | null;
  /**
   * The area `#/settings/areas/<id>` names, or null.
   *
   * ⚠ IT MARKS A CARD, IT DOES NOT FILTER TO ONE. Increment 2 taught the router to
   * parse and format this segment and nothing consumed it, so the URL existed and
   * meant nothing. Filtering would have been the other reading, and it is the wrong
   * one here: the cards are where feeds are moved BETWEEN areas, and a screen
   * showing one area cannot show the area a refusal names. So a deep link scrolls
   * its card into view and marks it as current; everything else stays on screen.
   */
  areaId: Id | null;
}): JSX.Element {
  const { actions } = useApp();
  const state = useMailState();
  const prefs = state.deskPreferences;
  // The same total order the desk and the rail use (core/desk.ts deskSections,
  // Sidebar.tsx) and the same one the store applies (`ORDER BY a.position, a.id`).
  // `position` has no uniqueness constraint, so the id tiebreak is what keeps this
  // row from listing two areas in a different order than the desk draws them.
  const areas = Object.values(state.areas).sort((a, b) =>
    a.position !== b.position ? a.position - b.position : a.id.localeCompare(b.id),
  );
  const labels = Object.values(state.labels).sort((a, b) => a.name.localeCompare(b.name));
  const summary = state.deskSummary;
  const unsorted = summary?.rows.find((r) => r.areaId === null) ?? null;

  return (
    <>
      {/* THE THREE GROUPS ABOVE THE TABLE side by side: the login-wide default period,
          Add area, and Day-one setup. Beta 3 made the last two buttons that each
          opened their form; the forms are small and are the answer to "how do I get
          another area", so they are simply here. */}
      <div className="areas-tools">
        <LoginDefault prefs={prefs} />
        <NewArea />
        <DayOneEntry />
      </div>

      {/* The row's own sweep-off line, said ONCE at the top as well as on each
          row: a reader who never looks at a period still has to know that none of
          them do anything yet. */}
      {prefs !== null && !prefs.drawerSweepEnabled ? (
        <p className="banner banner-warn setting-sweep-off">{t("settings.areas.sweepOffRow")}</p>
      ) : null}

      {areas.length === 0 ? (
        // NOT "you have no areas": the areas are reference data loaded with the
        // session (core/sync.ts), so an empty map before that lands is a load in
        // progress. A fresh login genuinely has none, and Add area is the answer to
        // both.
        <p className="field-hint">{t("settings.areas.noneYet")}</p>
      ) : (
        <table className="areas-table">
          <caption className="visually-hidden">{t("settings.areas.tableCaption")}</caption>
          <thead>
            <tr>
              <th scope="col">{t("settings.areas.col.area")}</th>
              <th scope="col">{t("settings.areas.col.fedBy")}</th>
              <th scope="col">{t("settings.areas.col.drawer")}</th>
              <th scope="col">{t("settings.areas.col.sidebar")}</th>
              <th scope="col">
                <span className="visually-hidden">{t("settings.areas.col.actions")}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {areas.map((area, i) => (
              <AreaTableRow
                key={area.id}
                area={area}
                prefs={prefs}
                labels={labels}
                rules={rules}
                archived={summary?.rows.find((r) => r.areaId === area.id)?.archivedByDrawer ?? null}
                first={i === 0}
                last={i === areas.length - 1}
                current={area.id === areaId}
                onMove={(delta) =>
                  void actions.reorderAreas(movedByOne(areas, i, delta).map((a) => a.id))
                }
              />
            ))}
          </tbody>
        </table>
      )}

      <FeedGrid areas={areas} labels={labels} />

      <BundlesSection areas={areas} />

      <div className="areas-tools">
      <HomelessLabels labels={labels} areas={areas} />

      {/* NEEDS SORTING — the summary's null row, which is mail no area claims. The
          three counts are disjoint (types.ts AreaSummaryRow) so they add up; absent
          summary, absent clause. */}
      {unsorted === null ? null : (
        <fieldset className="menu-group">
          <legend>{t("settings.areas.needsSorting")}</legend>
          <p className="menu-note">
            {tCount(
              "settings.state.needSorting",
              unsorted.surface + unsorted.drawer + unsorted.unscored,
            )}
          </p>
          <SettingsLink to={{ page: "inbox", tab: null, sort: true }}>
            {t("settings.areas.sortNow")}
          </SettingsLink>
        </fieldset>
      )}
      </div>
    </>
  );
}

/**
 * LEARNED SORTING, ITS OWN SECTION (v1.105 beta 3). It used to sit inside Areas and
 * drawers, one of the things that decides which area a message lands in; it is a
 * setting about how mail is sorted, not about an area, so it has a section of its
 * own under Sorting. The switch, the last-30-days status and the senders it is not
 * learning are unchanged (rows/LearnedPlacementToggle.tsx).
 *
 * Against a server that does not send the field the toggle draws nothing — and the
 * section would then be blank, which reads as a failure; so it says why instead.
 */
export function LearnedBody(): JSX.Element {
  const prefs = useMailState().deskPreferences;
  if (prefs !== null && typeof prefs.learnedPlacementEnabled !== "boolean") {
    return <p className="field-hint">{t("settings.learned.unavailable")}</p>;
  }
  return <LearnedPlacementToggle />;
}
