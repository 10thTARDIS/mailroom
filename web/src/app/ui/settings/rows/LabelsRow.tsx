// SPDX-License-Identifier: AGPL-3.0-only

// SETTINGS -> LABELS: rename and delete the user's own labels.
//
// One table row per label, Rename and Delete both on screen (nothing in Settings is
// folded away), stacked as cards when the section is narrow (the `areas-table`
// styles do the stacking). It is built like the Areas table beside it: an inline
// rename, a ConfirmDialog for Delete, a refusal shown in the row it belongs to.
//
// WHAT IS CHECKED BEFORE ANYTHING IS SENT
//   * a rename to nothing, to the same name, or to another label's name in any
//     capitalisation is refused here, with the reason on the row. Gmail treats
//     "Work" and "work" as one label, so the server's writeback would dead-letter
//     the second (core/labelNames.ts).
//   * a label an AREA OWNS has no Delete button: the area cannot exist without it,
//     so the row says which area owns it and links to Areas. The rename stays: it
//     is the one change that is always safe to offer.
//
// The server's own refusal text, when there is one, is shown as it came.

import { useState } from "react";
import type { JSX } from "react";

import { t } from "../../../i18n";
import { useApp, useMailState } from "../../../state";
import type { Label } from "../../../../core/jmap/types";
import { labelNameProblem, owningArea } from "../../../../core/labelNames";
import type { LabelNameProblem } from "../../../../core/labelNames";
import { ConfirmDialog } from "../../desk/ConfirmDialog";
import { SettingsLink } from "../SettingsLink";

function problemText(p: LabelNameProblem): string {
  switch (p.kind) {
    case "empty":
      return t("settings.labels.nameEmpty");
    case "unchanged":
      return t("settings.labels.nameUnchanged");
    case "taken":
      return t("settings.labels.nameTaken", { other: p.other });
  }
}

function LabelTableRow({
  label,
  labels,
  owner,
}: {
  label: Label;
  labels: Label[];
  owner: { id: string; name: string } | null;
}): JSX.Element {
  const { actions } = useApp();
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<string | null>(null);
  const [renaming, setRenaming] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);

  const submitRename = (): void => {
    if (renaming === null) return;
    const problem = labelNameProblem(renaming, label, labels);
    if (problem) {
      // Kept open, with the reason: closing the field on a refusal would throw away
      // what was typed.
      setRefusal(problemText(problem));
      return;
    }
    const next = renaming.trim();
    setBusy(true);
    setRefusal(null);
    void (async () => {
      const res = await actions.renameLabel(label.id, next);
      setBusy(false);
      if (res.ok) setRenaming(null);
      else setRefusal(res.refusal === null ? t("settings.labels.renameFailed") : res.refusal);
    })();
  };

  return (
    <tr className="areas-row" id={`label-row-${label.id}`}>
      <th scope="row" className="areas-cell areas-cell-name" data-label={t("settings.labels.col.label")}>
        {refusal === null ? null : (
          <p className="banner banner-warn" role="alert">
            {refusal}
          </p>
        )}
        {renaming === null ? (
          <span className="setting-area-name">{label.name}</span>
        ) : (
          <form
            className="field-inline"
            onSubmit={(e) => {
              e.preventDefault();
              submitRename();
            }}
          >
            <input
              className="text-input"
              type="text"
              value={renaming}
              disabled={busy}
              aria-label={t("settings.labels.renameNamed", { name: label.name })}
              onChange={(e) => setRenaming(e.target.value)}
              autoFocus
            />
            <button type="submit" className="button button-quiet" disabled={busy}>
              {t("action.save")}
            </button>
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              onClick={() => {
                setRenaming(null);
                setRefusal(null);
              }}
            >
              {t("action.cancel")}
            </button>
          </form>
        )}
        {owner === null ? null : (
          <span className="areas-note">
            {t("settings.labels.ownedByArea", { area: owner.name })}{" "}
            <SettingsLink to={{ page: "settings", section: "areas", areaId: owner.id }}>
              {t("settings.labels.openAreas")}
            </SettingsLink>
          </span>
        )}
      </th>
      <td className="areas-cell areas-cell-actions" data-label={t("settings.labels.col.actions")}>
        <button
          type="button"
          className="button button-quiet"
          disabled={busy || renaming !== null}
          aria-label={t("settings.labels.renameNamed", { name: label.name })}
          onClick={() => {
            setRefusal(null);
            setRenaming(label.name);
          }}
        >
          {t("settings.labels.rename")}
        </button>
        {owner === null ? (
          <button
            type="button"
            className="button button-quiet button-danger"
            disabled={busy}
            aria-label={t("settings.labels.deleteNamed", { name: label.name })}
            onClick={() => setConfirming(true)}
          >
            {t("settings.labels.deleteShort")}
          </button>
        ) : null}
        {confirming ? (
          <ConfirmDialog
            title={t("settings.labels.delete.title", { name: label.name })}
            body={t("settings.labels.delete.body")}
            confirmLabel={t("settings.labels.delete.confirm")}
            busy={busy}
            onConfirm={() => {
              setBusy(true);
              setRefusal(null);
              void (async () => {
                const res = await actions.destroyLabel(label.id);
                setBusy(false);
                setConfirming(false);
                if (!res.ok) setRefusal(res.refusal === null ? t("settings.labels.deleteFailed") : res.refusal);
              })();
            }}
            onCancel={() => setConfirming(false)}
          />
        ) : null}
      </td>
    </tr>
  );
}

export function LabelsBody(): JSX.Element {
  const state = useMailState();
  const labels = Object.values(state.labels).sort((a, b) => a.name.localeCompare(b.name));
  const areas = Object.values(state.areas);

  if (labels.length === 0) return <p className="field-hint">{t("settings.labels.noneYet")}</p>;

  return (
    <table className="areas-table labels-table">
      <caption className="visually-hidden">{t("settings.labels.tableCaption")}</caption>
      <thead>
        <tr>
          <th scope="col">{t("settings.labels.col.label")}</th>
          <th scope="col">
            <span className="visually-hidden">{t("settings.labels.col.actions")}</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {labels.map((l) => (
          <LabelTableRow key={l.id} label={l} labels={labels} owner={owningArea(l.id, areas)} />
        ))}
      </tbody>
    </table>
  );
}
