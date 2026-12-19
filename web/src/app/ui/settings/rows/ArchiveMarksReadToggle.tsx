// SPDX-License-Identifier: AGPL-3.0-only

// "MARK AS READ WHEN ARCHIVING" (#393): one checkbox, default ON.
//
// The switch is a DeskPreferences field, so it follows the user to every browser
// and app rather than living in this one. It governs the clients' Archive verb
// only (client-core actions.archiveTracked / archiveDrawer): the server's own
// Email/set does not read it, so an API client that moves a message into Archive
// gets exactly the move it asked for.
//
// THE ACCESSIBLE NAME IS THE VISIBLE TEXT (WCAG 2.5.3, label in name): the
// <label> wraps the input; no aria-label, which is how the two would drift apart.
// The sentence under it is printed, not folded away (Settings' rule).
//
// NOT SHOWN against a server that does not send the field: a box drawn checked
// there would claim a setting that does not exist.

import { useState } from "react";
import type { JSX } from "react";

import { t } from "../../../i18n";
import { useApp, useMailState } from "../../../state";

export function ArchiveMarksReadToggle(): JSX.Element | null {
  const { actions } = useApp();
  const prefs = useMailState().deskPreferences;
  const [busy, setBusy] = useState(false);
  if (prefs === null || typeof prefs.archiveMarksRead !== "boolean") return null;
  const on = prefs.archiveMarksRead;

  return (
    <fieldset className="menu-group">
      <legend>{t("settings.archive.title")}</legend>
      <label className="checkbox">
        <input
          type="checkbox"
          checked={on}
          disabled={busy}
          onChange={() => {
            setBusy(true);
            // Written from the server's answer, not optimistically.
            void actions
              .updateDeskPreferences({ archiveMarksRead: !on }, t("settings.archive.failed"))
              .finally(() => setBusy(false));
          }}
        />
        {t("settings.archive.markRead")}
      </label>
      <p className="field-hint">{t("settings.archive.explain")}</p>
    </fieldset>
  );
}
