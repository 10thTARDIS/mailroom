// SPDX-License-Identifier: AGPL-3.0-only

// The "?" shortcut sheet. Its rows come from ui/shortcutSheet.ts, which reads the
// keys in force from the registry every surface dispatches through (ui/keymap.ts), so
// it prints the user's own keys (#369) and cannot list one that does nothing. The
// guide's page is built from the same rows, with the default keys.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

import { t } from "../i18n";
import type { MessageKey } from "../i18n";
import { keysInForce } from "./keymap";
import { SHEET, sheetKeys } from "./shortcutSheet";

/** The groups as printed: each row's keys, and what they do. */
export function shortcutGroups(): { id: string; heading: MessageKey; keys: [string, MessageKey][] }[] {
  return SHEET.map((g) => ({
    id: g.id,
    heading: g.heading,
    keys: g.rows.map((row): [string, MessageKey] => [sheetKeys(row), row.text]).filter(([keys]) => keys !== ""),
  })).filter((g) => g.keys.length > 0);
}

export function ShortcutsHelp({ onClose }: { onClose: () => void }): JSX.Element {
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => ref.current?.focus(), []);

  return (
    <div className="sheet" role="dialog" aria-modal="true" aria-label={t("shortcuts.title")}>
      <header className="sheet-header">
        <h2>{t("shortcuts.title")}</h2>
        <button ref={ref} type="button" className="icon-button" aria-label={t("action.close")} onClick={onClose}>
          ✕
        </button>
      </header>
      {keysInForce("shell").length === 0 ? (
        <p className="menu-note">{t("shortcuts.singleOff")}</p>
      ) : null}
      {shortcutGroups().map((g) => (
        <section key={g.id} className="shortcut-group" aria-labelledby={`shortcut-group-${g.id}`}>
          <h3 id={`shortcut-group-${g.id}`} className="shortcut-group-heading">
            {t(g.heading)}
          </h3>
          <dl className="shortcut-list">
            {g.keys.map(([key, label]) => (
              <div className="shortcut" key={key}>
                <dt>
                  <kbd>{key}</kbd>
                </dt>
                <dd>{t(label)}</dd>
              </div>
            ))}
          </dl>
        </section>
      ))}
    </div>
  );
}
