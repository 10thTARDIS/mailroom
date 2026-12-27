// SPDX-License-Identifier: AGPL-3.0-only

// THE USER'S OWN KEYS (#368): DeskPreferences.shortcuts laid over ui/keymap.ts.
//
// A COMMAND HAS ONE KEY EVERYWHERE. Archive is a command in five scopes, and nobody
// wants to rebind it five times, so a changeable command is named by its family:
// `mail.archive` in every list and the digest, `app.compose` in the shell.
//
// WHAT CAN BE CHANGED is a single printed character. Enter, the arrows, the digits
// (which choose an area by its number), the second key after `g` and every Ctrl/⌘
// chord stay as they are.
//
// TWO CHECKS, ONE RULE. `refusal` stops a person from choosing a key that clashes,
// and `effectiveKeymap` ignores a saved one that does, because it may have been
// written by another version whose commands sit differently. Either way no command
// can end up behind another one.

import type { ShortcutPrefs } from "@mailroom/client-core/jmap";

import { KEYMAP, ROUTE_SCOPES, conflicts, putInForce } from "./keymap";
import type { Binding, KeyLike, Scope } from "./keymap";
import type { MessageKey } from "../i18n";

type Family = "app" | "mail";
/** `mail.archive`, `app.compose`. */
export type CommandId = `${Family}.${string}`;
type Keymap = Record<Scope, readonly Binding[]>;

const FAMILY: Partial<Record<Scope, Family>> = {
  shell: "app",
  desk: "mail",
  tray: "mail",
  list: "mail",
  queue: "mail",
  digest: "mail",
  grid: "mail",
};
const SCOPES = Object.keys(KEYMAP) as Scope[];

export const DEFAULT_SHORTCUTS: ShortcutPrefs = { singleKey: true, keys: {} };

/** A character key pressed alone, which is what WCAG 2.1.4 is about. Space is not
 * one: the grid acts on it only while it has focus. */
function singleCharacter(b: Binding): boolean {
  return !b.mod && [...b.key].length === 1 && b.key !== " ";
}

function changeable(scope: Scope, b: Binding): CommandId | null {
  const family = FAMILY[scope];
  return family && singleCharacter(b) && !/\d/.test(b.key) ? `${family}.${b.command}` : null;
}

/** Every command whose key can be changed, with its default. */
export const DEFAULT_KEYS: ReadonlyMap<CommandId, string> = new Map(
  SCOPES.flatMap((scope) =>
    KEYMAP[scope].flatMap((b: Binding): [CommandId, string][] => {
      const id = changeable(scope, b);
      return id ? [[id, b.key]] : [];
    }),
  ),
);

/** The same commands as the Settings page names and groups them (#369).
 * ui/shortcuts.test.ts requires every one of them to be here. */
export const COMMANDS = {
  moving: {
    "mail.next": "shortcuts.command.next",
    "mail.previous": "shortcuts.command.previous",
    "mail.open": "shortcuts.open",
    "app.back": "shortcuts.command.back",
    "app.goto": "shortcuts.command.goto",
    "app.search": "shortcuts.search",
    "app.help": "shortcuts.command.help",
  },
  acting: {
    "mail.archive": "shortcuts.command.archive",
    "mail.archiveRead": "shortcuts.digestArchiveRead",
    "mail.trash": "shortcuts.trash",
    "mail.markJunk": "shortcuts.command.markJunk",
    "mail.star": "shortcuts.star",
    "mail.pin": "shortcuts.pin",
    "mail.snooze": "shortcuts.command.snooze",
    "mail.important": "shortcuts.important",
    "mail.notImportant": "shortcuts.notImportant",
    "mail.mute": "shortcuts.mute",
    "mail.markRead": "shortcuts.command.markRead",
    "mail.markUnread": "shortcuts.command.markUnread",
    "mail.label": "action.label",
    "mail.dismiss": "shortcuts.dismiss",
    "mail.select": "shortcuts.command.select",
    "mail.selectRange": "shortcuts.command.selectRange",
  },
  writing: {
    "app.compose": "shortcuts.compose",
    "mail.reply": "shortcuts.reply",
    "mail.replyAll": "shortcuts.replyAll",
    "mail.forward": "shortcuts.forward",
    "mail.forwardAsAttachment": "shortcuts.forwardAsAttachment",
  },
  desk: {
    "mail.previousTab": "shortcuts.command.previousTab",
    "mail.nextTab": "shortcuts.command.nextTab",
  },
} as const satisfies Record<string, Partial<Record<CommandId, MessageKey>>>;

function overlay(keys: ShortcutPrefs["keys"]): Keymap {
  const one = (scope: Scope): Binding[] =>
    KEYMAP[scope].flatMap((b: Binding): Binding[] => {
      const id = changeable(scope, b);
      const key = id === null ? undefined : keys[id];
      if (key === undefined) return [b];
      return key === null ? [] : [{ key, command: b.command }];
    });
  return Object.fromEntries(SCOPES.map((s) => [s, one(s)])) as unknown as Keymap;
}

/** Pairs of commands that one key would reach on some screen. */
function clashes(map: Keymap): [CommandId, CommandId][] {
  const named = (scope: Scope): Binding[] =>
    map[scope].map((b) => ({ ...b, command: `${FAMILY[scope] ?? scope}.${b.command}` }));
  return [...ROUTE_SCOPES, "digest" as const].flatMap((route) =>
    conflicts([...named("anywhere"), ...named("shell"), ...named(route)]).map(
      ([a, b]) => [a.command, b.command] as [CommandId, CommandId],
    ),
  );
}

export type Refusal =
  /** Held with Ctrl, ⌘ or Alt: those belong to the browser, the system and screen readers. */
  | { reason: "modifier" }
  /** Enter, Tab, an arrow, Space, a function key: they work the page itself. */
  | { reason: "notCharacter" }
  /** `1`–`9` choose an area or a label. */
  | { reason: "digit" }
  /** The browser's own find-as-you-type. */
  | { reason: "browser" }
  | { reason: "taken"; by: CommandId };

/** Firefox opens its find bar on `'`. It does on `/` too, but that is Mailroom's own search key. */
const BROWSER_KEYS: ReadonlySet<string> = new Set(["'"]);

function reserved(ev: KeyLike): Refusal | null {
  if (ev.ctrlKey || ev.metaKey || ev.altKey) return { reason: "modifier" };
  if ([...ev.key].length !== 1 || /\s/.test(ev.key)) return { reason: "notCharacter" };
  if (/\p{Nd}/u.test(ev.key)) return { reason: "digit" };
  if (BROWSER_KEYS.has(ev.key)) return { reason: "browser" };
  return null;
}

/** Why a key can't be given to a command, or null when it can. */
export function refusal(prefs: ShortcutPrefs, id: CommandId, ev: KeyLike): Refusal | null {
  const no = reserved(ev);
  if (no) return no;
  const keys = usableKeys(prefs.keys);
  for (const [a, b] of clashes(overlay({ ...keys, [id]: ev.key }))) {
    if (a === id) return { reason: "taken", by: b };
    if (b === id) return { reason: "taken", by: a };
  }
  return null;
}

/** The saved keys this version can honor. A reserved key goes back to its default,
 * and so does every changed key that clashes, until nothing does. */
function usableKeys(saved: ShortcutPrefs["keys"]): ShortcutPrefs["keys"] {
  const keys = Object.fromEntries(
    Object.entries(saved).filter(
      ([id, key]) => DEFAULT_KEYS.has(id as CommandId) && (key === null || reserved({ key }) === null),
    ),
  );
  // Each pass drops at least one key, and with none left the defaults do not clash.
  for (;;) {
    const bad = clashes(overlay(keys)).flat().filter((id) => id in keys);
    if (bad.length === 0) return keys;
    for (const id of bad) delete keys[id];
  }
}

/** The key a command has, whether or not single keys are on; null for none. */
export function currentKey(prefs: ShortcutPrefs, id: CommandId): string | null {
  const key = usableKeys(prefs.keys)[id];
  return key === undefined ? (DEFAULT_KEYS.get(id) ?? null) : key;
}

/** The keys as they work for this user. */
export function effectiveKeymap(prefs: ShortcutPrefs): Keymap {
  const map = overlay(usableKeys(prefs.keys));
  if (prefs.singleKey) return map;
  return Object.fromEntries(
    SCOPES.map((s) => [s, FAMILY[s] ? map[s].filter((b) => !singleCharacter(b)) : map[s]]),
  ) as unknown as Keymap;
}

/** Put the synced setting in force. Undefined (not loaded yet, or a server that does
 * not send it) is the defaults. */
export function applyShortcuts(prefs: ShortcutPrefs | undefined): void {
  putInForce(effectiveKeymap(prefs ?? DEFAULT_SHORTCUTS));
}

/** The setting with one command changed: a key, null for none, or undefined for its
 * default. Commands this version does not know are kept, for the client that does. */
export function withKey(prefs: ShortcutPrefs, id: CommandId, key: string | null | undefined): ShortcutPrefs {
  const keys = { ...prefs.keys };
  if (key === undefined || key === DEFAULT_KEYS.get(id)) delete keys[id];
  else keys[id] = key;
  return { ...prefs, keys };
}
