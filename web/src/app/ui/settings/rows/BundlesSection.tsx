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

import type { Area, AreaMember } from "@mailroom/client-core/jmap";

import { t } from "../../../i18n";
import { useApp } from "../../../state";
import { bundleRefusalText } from "../../bundleText";

/** What a typed value is: an address when it looks like one, else a list ID. */
export function memberFromInput(raw: string): AreaMember | null {
  const v = raw.trim();
  if (v === "") return null;
  const isAddress = /^[^\s<>@]+@[^\s<>@]+$/.test(v);
  return isAddress ? { kind: "address", key: v.toLowerCase() } : { kind: "list", key: v };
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
