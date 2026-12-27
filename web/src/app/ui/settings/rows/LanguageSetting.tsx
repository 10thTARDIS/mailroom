// SPDX-License-Identifier: AGPL-3.0-only

// THE LANGUAGE PICKER (#298), in Look and feel. The choice is DeskPreferences.language,
// so it follows the person to every device and app, and the server uses it for the
// pages and emails it writes itself.
//
// IT IS NOT THERE UNTIL THERE IS A CHOICE. With one language to offer (no
// translation file ships yet) a control with one option is clutter, and the
// operator's rule is that nothing is hidden: not that everything is shown. It
// renders nothing, and a test pins that, so adding the first translation file is
// what makes it appear. Each language is named in itself ("Deutsch"), so a person
// who cannot read the current language can still find theirs.

import { useState } from "react";
import type { JSX } from "react";

import { availableLocales, languageName, pickableLocales, t } from "../../../i18n";
import { useApp, useMailState } from "../../../state";

export function LanguageSetting({ available = availableLocales() }: { available?: readonly string[] }): JSX.Element | null {
  const { actions } = useApp();
  const prefs = useMailState().deskPreferences;
  const [busy, setBusy] = useState(false);
  const options = pickableLocales(available);
  // Nothing to choose between, or the preferences have not loaded: nothing to write to.
  if (options.length < 2 || !prefs) return null;
  const current = prefs.language && options.includes(prefs.language) ? prefs.language : "auto";
  // Written from the server's answer, not optimistically: the radio shows what the
  // server holds, so it can never claim a choice that did not save.
  const pick = (value: string): void => {
    setBusy(true);
    void actions
      .updateDeskPreferences({ language: value === "auto" ? null : value }, t("settings.language.failed"))
      .finally(() => setBusy(false));
  };
  return (
    <fieldset className="menu-group">
      <legend>{t("settings.language.legend")}</legend>
      <div className="choice-row">
        {["auto", ...options].map((v) => (
          <label className="radio" key={v}>
            <input type="radio" name="language" value={v} checked={current === v} disabled={busy} onChange={() => pick(v)} />
            {v === "auto" ? t("settings.language.auto") : languageName(v)}
          </label>
        ))}
      </div>
      <p className="field-hint">{t("settings.language.explain")}</p>
    </fieldset>
  );
}
