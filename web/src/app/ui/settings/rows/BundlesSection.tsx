// SPDX-License-Identifier: AGPL-3.0-only

// BUNDLES, UNDER AREAS AND DRAWERS (ADR-065).
//
// One card per area, everything on it visible: how the area is shown (a list or a
// bundle), for a bundle its Notify me setting, and its members with Remove. There
// is no disclosure and no More menu, and the cards stack, so the same page works
// from a phone to an ultrawide screen.
//
// A BUNDLE THAT STILL HAS MEMBERS CANNOT BECOME A LIST, and the server refuses it.
// The refusal is shown on the card in plain words (ui/bundleText.ts) next to the
// control that caused it, not in a toast that outlives the card.
//
// Every write goes through `updateArea`, which re-reads the areas, so the card
// shows the server's answer rather than the value the control was left on.

import { useId, useState } from "react";
import type { JSX } from "react";

import type { Area, AreaMember, AreaSchedule } from "@mailroom/client-core/jmap";

import { t } from "../../../i18n";
import { useApp } from "../../../state";
import { bundleRefusalText } from "../../bundleText";
import { WEEK, browserTimeZone, minutesToTime, timeToMinutes, timeZoneChoices } from "../notifyPrefs";

/** What a typed value is: an address when it looks like one, else a list ID. */
export function memberFromInput(raw: string): AreaMember | null {
  const v = raw.trim();
  if (v === "") return null;
  const isAddress = /^[^\s<>@]+@[^\s<>@]+$/.test(v);
  return isAddress ? { kind: "address", key: v.toLowerCase() } : { kind: "list", key: v };
}

/** When a bundle's mail comes in (ADR-083): as it arrives, or at a set time on chosen
 * days. "As it arrives" is saved at once, because it can lose nothing. A set time is
 * saved with its button: half a time is not a time. */
function BundleTime({
  area,
  busy,
  save,
}: {
  area: Area;
  busy: boolean;
  save: (s: AreaSchedule | null) => void;
}): JSX.Element {
  const stored = area.schedule ?? null;
  const [draft, setDraft] = useState<AreaSchedule | null>(stored);
  const uid = useId();
  // The server's answer takes the draft's place.
  const storedKey = JSON.stringify(stored);
  const [seen, setSeen] = useState(storedKey);
  if (seen !== storedKey) {
    setSeen(storedKey);
    setDraft(stored);
  }
  const days = (d: AreaSchedule, day: number, on: boolean): number[] =>
    on ? [...new Set([...d.days, day])].sort((a, b) => a - b) : d.days.filter((x) => x !== day);
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (draft && draft.days.length > 0) save(draft);
      }}
    >
      <fieldset className="bundle-time" aria-describedby={`${uid}-explain`}>
        <legend>{t("settings.bundles.when", { name: area.name })}</legend>
        <div className="field-inline">
          <label className="radio">
            <input
              type="radio"
              name={`${uid}-when`}
              checked={draft === null}
              disabled={busy}
              onChange={() => {
                setDraft(null);
                if (stored !== null) save(null);
              }}
            />
            <span>{t("settings.bundles.when.arrives")}</span>
          </label>
          <label className="radio">
            <input
              type="radio"
              name={`${uid}-when`}
              checked={draft !== null}
              disabled={busy}
              onChange={() =>
                setDraft(stored ?? { at: 18 * 60, days: [0, 1, 2, 3, 4, 5, 6], timeZone: browserTimeZone() })
              }
            />
            <span>{t("settings.bundles.when.set")}</span>
          </label>
        </div>
        <p className="field-hint" id={`${uid}-explain`}>
          {t("settings.bundles.when.explain")}
        </p>
        {draft === null ? null : (
          <>
            <label className="field">
              <span className="field-label">{t("settings.bundles.when.time")}</span>
              <input
                type="time"
                className="text-input"
                value={minutesToTime(draft.at)}
                onChange={(e) => {
                  const at = timeToMinutes(e.target.value);
                  if (at !== null) setDraft({ ...draft, at });
                }}
              />
            </label>
            <fieldset className="quiet-hours-days">
              <legend>{t("settings.bundles.when.days")}</legend>
              {WEEK.map(({ day, key }) => (
                <label key={day} className="checkbox">
                  <input
                    type="checkbox"
                    checked={draft.days.includes(day)}
                    onChange={(e) => setDraft({ ...draft, days: days(draft, day, e.target.checked) })}
                  />
                  {t(`settings.quiet.day.${key}`)}
                </label>
              ))}
            </fieldset>
            <label className="field">
              <span className="field-label">{t("settings.quiet.zone")}</span>
              <select
                className="text-input"
                value={draft.timeZone}
                onChange={(e) => setDraft({ ...draft, timeZone: e.target.value })}
              >
                {timeZoneChoices(draft.timeZone, browserTimeZone()).map((z) => (
                  <option key={z} value={z}>
                    {z}
                  </option>
                ))}
              </select>
            </label>
            {draft.days.length === 0 ? (
              <p className="field-hint field-error" role="alert">
                {t("settings.bundles.when.noDays")}
              </p>
            ) : null}
            <button
              type="submit"
              className="button button-quiet"
              disabled={busy || draft.days.length === 0 || JSON.stringify(draft) === storedKey}
            >
              {t("settings.bundles.when.save")}
            </button>
          </>
        )}
      </fieldset>
    </form>
  );
}

function BundleCard({ area }: { area: Area }): JSX.Element {
  const { actions } = useApp();
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const [typed, setTyped] = useState("");
  const uid = useId();
  const isBundle = area.presentation === "bundle";
  const members = area.members ?? [];

  const write = (patch: Record<string, unknown>, then?: () => void): void => {
    setBusy(true);
    setRefusal(null);
    void (async () => {
      const res = await actions.updateArea(area.id, patch);
      setBusy(false);
      if (res.ok) then?.();
      else setRefusal(bundleRefusalText(res.refusal));
    })();
  };

  const remove = (m: AreaMember): void => {
    setBusy(true);
    setRefusal(null);
    void (async () => {
      const res = await actions.setBundleMember(area.id, m, false);
      setBusy(false);
      if (!res.ok) setRefusal(bundleRefusalText(res.refusal));
    })();
  };

  const add = (): void => {
    const m = memberFromInput(typed);
    if (!m) return;
    setBusy(true);
    setRefusal(null);
    void (async () => {
      const res = await actions.setBundleMember(area.id, m, true);
      setBusy(false);
      if (res.ok) setTyped("");
      else setRefusal(bundleRefusalText(res.refusal));
    })();
  };

  return (
    <fieldset className="menu-group bundle-card">
      <legend>{t("settings.bundles.showAs", { name: area.name })}</legend>
      {refusal === null ? null : (
        <p className="banner banner-warn" role="alert">
          {refusal}
        </p>
      )}
      <div className="field-inline" role="radiogroup" aria-labelledby={`${uid}-legend`}>
        <span id={`${uid}-legend`} className="visually-hidden">
          {t("settings.bundles.showAs", { name: area.name })}
        </span>
        <label className="radio">
          <input
            type="radio"
            name={`${uid}-presentation`}
            checked={!isBundle}
            disabled={busy}
            onChange={() => write({ presentation: "list" })}
          />
          <span>{t("settings.bundles.asList")}</span>
        </label>
        <label className="radio">
          <input
            type="radio"
            name={`${uid}-presentation`}
            checked={isBundle}
            disabled={busy}
            onChange={() => write({ presentation: "bundle" })}
          />
          <span>{t("settings.bundles.asBundle")}</span>
        </label>
      </div>

      {isBundle ? (
        <>
          <label className="checkbox">
            <input
              type="checkbox"
              checked={area.notify === true}
              disabled={busy}
              aria-describedby={`${uid}-notify`}
              onChange={() => write({ notify: area.notify !== true })}
            />
            <span>{t("settings.bundles.notify")}</span>
          </label>
          <p className="field-hint" id={`${uid}-notify`}>
            {t("settings.bundles.notify.explain")}
          </p>

          {/* Not drawn against a server without it: the choice would save nothing. */}
          {area.schedule === undefined ? null : (
            <BundleTime area={area} busy={busy} save={(schedule) => write({ schedule })} />
          )}

          <h5 className="areas-tool-heading">{t("settings.bundles.members", { name: area.name })}</h5>
          {members.length === 0 ? (
            <p className="field-hint">{t("settings.bundles.none")}</p>
          ) : (
            <ul className="remote-allow-list">
              {members.map((m) => {
                const id = `${uid}-m-${m.kind}-${m.key.replace(/[^A-Za-z0-9_-]+/g, "-")}`;
                return (
                  <li key={`${m.kind}:${m.key}`} className="remote-allow">
                    <span id={id}>
                      {m.key} ({t(`settings.bundles.kind.${m.kind}`)})
                    </span>
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={busy}
                      aria-describedby={id}
                      onClick={() => remove(m)}
                    >
                      {t("settings.bundles.remove")}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
          <form
            className="field-inline"
            onSubmit={(e) => {
              e.preventDefault();
              add();
            }}
          >
            <input
              className="text-input"
              type="text"
              value={typed}
              disabled={busy}
              aria-label={t("settings.bundles.add")}
              aria-describedby={`${uid}-add`}
              onChange={(e) => setTyped(e.target.value)}
            />
            <button type="submit" className="button button-quiet" disabled={busy || typed.trim() === ""}>
              {t("settings.bundles.add.button")}
            </button>
          </form>
          <p className="field-hint" id={`${uid}-add`}>
            {t("settings.bundles.add.hint")}
          </p>
        </>
      ) : null}
    </fieldset>
  );
}

export function BundlesSection({ areas }: { areas: Area[] }): JSX.Element {
  return (
    <section className="areas-bundles" aria-labelledby="areas-bundles-heading">
      <h4 id="areas-bundles-heading" className="areas-tool-heading">
        {t("settings.bundles")}
      </h4>
      <p className="field-hint">{t("settings.bundles.explain")}</p>
      {areas.length === 0 ? (
        <p className="field-hint">{t("settings.bundles.noAreas")}</p>
      ) : (
        areas.map((area) => <BundleCard key={area.id} area={area} />)
      )}
    </section>
  );
}
