// SPDX-License-Identifier: AGPL-3.0-only

// The "?" shortcut sheet. Every shortcut listed here is implemented — the chain
// in ui/Shell.tsx, the per-surface verbs in DeskRoute/TrayRoute/ListRoute, and
// the `g` table in ui/goto.ts — because a help screen that lies is worse than
// none.
//
// THE DESK KEYS ARE HERE TOO (#375). `1`–`9` and Tab landed with the desk and
// `g g` / `g 0`–`g 9` with the account switcher; none of them is printed on the
// surface that has it (ui/desk/SelectionToolbar.tsx says why), so this sheet is
// the ONLY place they are written down. A shortcut nobody can discover is a
// shortcut that does not exist.
//
// `f` IS NOT ONE OF THOSE ANY MORE. It landed with the desk as the tray's own
// key; #582 gave it to Forward everywhere instead, and #624 §1 fixed the desk
// and the in-tray, where a leftover `case "f":` on the tray toggle shadowed
// Forward's own case and made it unreachable there. `s` is the tray/star
// toggle's key now, on every surface.

import { useEffect, useRef } from "react";
import type { JSX } from "react";

import { t } from "../i18n";
import type { MessageKey } from "../i18n";

type Row = [string, MessageKey];

/** The four groups the sheet is printed in. The same four, in the same order, as
 * docs/guide/keyboard-shortcuts.md — a vitest (ShortcutsHelp.test.tsx) holds the
 * grouping so a key cannot be added without choosing where it lives. */
export const SHORTCUT_GROUPS: { id: string; heading: MessageKey; keys: Row[] }[] = [
  {
    id: "moving",
    heading: "shortcuts.group.moving",
    keys: [
      // The list is a `role="grid"` now (#447): while focus is in it the arrows, the
      // ends and the page keys are its own, and `j`/`k` keep working from anywhere on
      // the surface.
      ["j / k / ↑ / ↓", "shortcuts.navigate"],
      ["Home / End", "shortcuts.listEnds"],
      ["PageUp / PageDown", "shortcuts.listPage"],
      ["Enter / o", "shortcuts.open"],
      ["u / Esc", "shortcuts.back"],
      ["g then i/p/n/s/b/e/d/t/a", "shortcuts.goto"],
      ["g then g", "shortcuts.switcher"],
      ["g then 0–9", "shortcuts.scope"],
      ["/", "shortcuts.search"],
      ["Ctrl/⌘+K", "shortcuts.palette"],
      ["?", "shortcuts.help"],
    ],
  },
  {
    id: "acting",
    heading: "shortcuts.group.acting",
    keys: [
      ["e", "shortcuts.archive"],
      ["#", "shortcuts.trash"],
      ["Shift+J", "shortcuts.markJunk"],
      ["s", "shortcuts.star"],
      ["p", "shortcuts.pin"],
      ["b", "shortcuts.snooze"],
      ["!", "shortcuts.important"],
      ["n", "shortcuts.notImportant"],
      ["m", "shortcuts.mute"],
      ["Shift+I / Shift+U", "shortcuts.read"],
      // The digest's own key (ui/desk/DigestView.tsx); its other keys are the
      // ones above, doing the same job on the message you are on.
      ["Shift+E", "shortcuts.digestArchiveRead"],
      ["l", "action.label"],
      ["l then 1–9", "shortcuts.labelFast"],
      // The Needs sorting queue's own key (core/needsCategory, ListRoute).
      ["-", "shortcuts.dismiss"],
      ["x / Space", "shortcuts.select"],
      ["Shift+click", "shortcuts.selectRange"],
      ["Ctrl/⌘+click", "shortcuts.selectOne"],
      // #375 increment 6. Deliberately NOT printed on the toast's own button: the
      // sheet is the one place a shortcut is written down.
      ["Ctrl/⌘+Z", "shortcuts.undo"],
      // #447: the same offer, reached rather than run — for a reader who wants to hear
      // the sentence before deciding. Focusing it also stops the countdown.
      ["g then u", "shortcuts.undoToast"],
    ],
  },
  {
    id: "writing",
    heading: "shortcuts.group.writing",
    keys: [
      ["c", "shortcuts.compose"],
      ["r", "shortcuts.reply"],
      // Reply all (#646): `a` is free on every surface — it does not collide with
      // `g a` (Archive), a two-key sequence Shell consumes before a bare `a`.
      ["a", "shortcuts.replyAll"],
      ["f", "shortcuts.forward"],
      ["Shift+F", "shortcuts.forwardAsAttachment"],
      ["Ctrl/⌘+Enter", "shortcuts.sendCompose"],
      // #648. Only does anything on a reply/reply-all/forward.
      ["Ctrl/⌘+Shift+Enter", "shortcuts.sendArchiveCompose"],
    ],
  },
  {
    id: "desk",
    heading: "shortcuts.group.desk",
    keys: [
      ["1–9", "shortcuts.refile"],
      // #375 increment 7 / #464. The desk only: there is no line in the message list
      // to cross.
      ["Shift+↑", "shortcuts.toSurface"],
      ["Shift+↓", "shortcuts.toDrawer"],
      // `[` and `]` (#151) work from anywhere on the desk and stop at the ends.
      ["[ / ]", "shortcuts.deskTabStep"],
      // Not Tab (#447): the tabs are a real tablist, so the arrows move between them.
      ["← / →", "shortcuts.deskTabs"],
    ],
  },
];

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
      {SHORTCUT_GROUPS.map((g) => (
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
