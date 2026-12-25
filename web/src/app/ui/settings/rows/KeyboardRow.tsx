// SPDX-License-Identifier: AGPL-3.0-only

// THE USER'S OWN KEYBOARD SHORTCUTS (#369), over ui/shortcuts.ts.
//
// Every command whose key can change is on the page, in the sheet's four groups.
// "Change" records the next key pressed. A key that can't be used says why beside
// the command and keeps listening, so a second try needs no second click.
//
// RECORDING MUST NOT TRAP THE KEYBOARD (WCAG 2.1.2): Escape cancels, and Tab cancels
// and moves on as Tab does. The recorder stops every other key it hears, or Ctrl+K
// would open the palette while someone tries to assign it.
//
// The page shows the keys IN FORCE. A saved key this version can't honor is shown as
// the default that replaced it.

import { useRef, useState } from "react";
import type { JSX, KeyboardEvent } from "react";

import { t } from "../../../i18n";
import type { MessageKey } from "../../../i18n";
import { useApp, useMailState } from "../../../state";
import { keyName } from "../../shortcutSheet";
import { COMMANDS, DEFAULT_KEYS, currentKey, refusal, withKey } from "../../shortcuts";
import type { CommandId, Refusal } from "../../shortcuts";
import type { ShortcutPrefs } from "@mailroom/client-core/jmap";

const GROUP_NAMES: Record<keyof typeof COMMANDS, MessageKey> = {
  moving: "shortcuts.group.moving",
  acting: "shortcuts.group.acting",
  writing: "shortcuts.group.writing",
  desk: "shortcuts.group.desk",
};

const NAMES = new Map<CommandId, MessageKey>(
  Object.values(COMMANDS).flatMap((group) => Object.entries(group) as [CommandId, MessageKey][]),
);

const printed = (key: string): string => keyName({ key, command: "" });

export function refusalText(no: Refusal): string {
  if (no.reason !== "taken") return t(`settings.keyboard.refused.${no.reason}`);
  const by = NAMES.get(no.by);
  return by ? t("settings.keyboard.refused.taken", { command: t(by) }) : t("settings.keyboard.refused.inUse");
}

export function KeyboardBody(): JSX.Element {
  const { actions } = useApp();
  const prefs = useMailState().deskPreferences?.shortcuts;
  const [busy, setBusy] = useState(false);
  const [recording, setRecording] = useState<CommandId | null>(null);
  const [refused, setRefused] = useState<{ id: CommandId; text: string } | null>(null);
  const [done, setDone] = useState("");
  const buttons = useRef(new Map<CommandId, HTMLButtonElement>());

  // Not loaded yet, or a server without the setting: nothing here could be saved.
  if (!prefs) return <p className="field-hint">{t("settings.keyboard.unavailable")}</p>;

  const write = (next: ShortcutPrefs, said: string): void => {
    setBusy(true);
    setDone("");
    // Written from the server's answer, not optimistically.
    void actions
      .updateDeskPreferences({ shortcuts: next }, t("settings.keyboard.failed"))
      .then((ok) => {
        if (ok) setDone(said);
      })
      .finally(() => setBusy(false));
  };

  const stop = (id: CommandId, refocus: boolean): void => {
    setRecording(null);
    setRefused(null);
    if (refocus) buttons.current.get(id)?.focus();
  };

  const onKey = (id: CommandId, name: string, ev: KeyboardEvent): void => {
    if (ev.key === "Tab") return stop(id, false);
    ev.preventDefault();
    ev.stopPropagation();
    if (ev.key === "Escape") return stop(id, true);
    if (["Shift", "Control", "Alt", "AltGraph", "Meta", "CapsLock"].includes(ev.key) || ev.repeat) return;
    const no = refusal(prefs, id, ev);
    if (no) return setRefused({ id, text: refusalText(no) });
    stop(id, true);
    write(withKey(prefs, id, ev.key), t("settings.keyboard.saved", { command: name, key: printed(ev.key) }));
  };

  const row = (id: CommandId, text: MessageKey): JSX.Element => {
    const name = t(text);
    const key = currentKey(prefs, id);
    const isDefault = key === DEFAULT_KEYS.get(id);
    const back = refusal(withKey(prefs, id, null), id, { key: DEFAULT_KEYS.get(id) ?? "" });
    const listening = recording === id;
    const nameId = `shortcut-name-${id.replace(".", "-")}`;
    return (
      <li key={id} className="shortcut-row" data-command={id}>
        <span className="shortcut-row-name" id={nameId}>
          {name}
        </span>
        <span className="shortcut-row-key">
          {key === null ? <span className="field-hint">{t("settings.keyboard.none")}</span> : <kbd>{printed(key)}</kbd>}
        </span>
        <span className="shortcut-row-actions">
          <button
            type="button"
            className="button button-quiet"
            ref={(el) => {
              if (el) buttons.current.set(id, el);
              else buttons.current.delete(id);
            }}
            aria-disabled={busy}
            aria-describedby={nameId}
            onClick={() => {
              if (busy) return;
              setDone("");
              setRefused(null);
              setRecording(listening ? null : id);
            }}
            onKeyDown={listening ? (ev) => onKey(id, name, ev) : undefined}
            onBlur={listening ? () => stop(id, false) : undefined}
          >
            {listening ? t("settings.keyboard.press") : t("settings.keyboard.change")}
          </button>
          {key === null ? null : (
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              aria-describedby={nameId}
              onClick={() => write(withKey(prefs, id, null), t("settings.keyboard.removed", { command: name }))}
            >
              {t("settings.keyboard.remove")}
            </button>
          )}
          {isDefault ? null : (
            <button
              type="button"
              className="button button-quiet"
              disabled={busy}
              aria-describedby={nameId}
              onClick={() =>
                back
                  ? setRefused({ id, text: refusalText(back) })
                  : write(withKey(prefs, id, undefined), t("settings.keyboard.wasReset", { command: name }))
              }
            >
              {t("settings.keyboard.reset")}
            </button>
          )}
        </span>
        {refused?.id === id ? (
          <span className="shortcut-row-refused" role="alert">
            {refused.text}
          </span>
        ) : null}
      </li>
    );
  };

  const changed = Object.keys(prefs.keys).length > 0;
  return (
    <>
      {/* The button renames itself while it has focus, which a screen reader need not say. */}
      <p className="visually-hidden" role="status">
        {recording === null ? "" : t("settings.keyboard.press")}
      </p>
      <fieldset className="menu-group">
        <legend>{t("settings.keyboard.single.title")}</legend>
        <label className="checkbox">
          <input
            type="checkbox"
            checked={prefs.singleKey}
            disabled={busy}
            onChange={() => write({ ...prefs, singleKey: !prefs.singleKey }, "")}
          />
          {t("settings.keyboard.single")}
        </label>
        <p className="field-hint">{t("settings.keyboard.single.explain")}</p>
      </fieldset>
      <div className="shortcut-groups">
        {(Object.keys(COMMANDS) as (keyof typeof COMMANDS)[]).map((g) => (
          <fieldset key={g} className="menu-group shortcut-rows">
            <legend>{t(GROUP_NAMES[g])}</legend>
            <ul>{(Object.entries(COMMANDS[g]) as [CommandId, MessageKey][]).map(([id, text]) => row(id, text))}</ul>
          </fieldset>
        ))}
      </div>
      <p className="field-hint">{t("settings.keyboard.fixed")}</p>
      <p>
        <button
          type="button"
          className="button"
          disabled={busy || !changed}
          onClick={() => write({ ...prefs, keys: {} }, t("settings.keyboard.allReset"))}
        >
          {t("settings.keyboard.resetAll")}
        </button>
      </p>
      <p className="setting-done" role="status">
        {done}
      </p>
    </>
  );
}
