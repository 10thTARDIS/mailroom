// SPDX-License-Identifier: AGPL-3.0-only

// WHAT THE SHORTCUTS SHEET AND THE GUIDE SAY, built from ui/keymap.ts (#367).
//
// A row names commands, never keys: the keys printed beside it are whatever the
// registry binds to those commands, so a rebinding cannot leave the sheet behind.
// The sheet is the one place a shortcut is written down, so ui/keymap.test.ts also
// requires every binding to be on a row, or to be excused there by name.

import type { MessageKey } from "../i18n";
import { keysInForce } from "./keymap";
import type { Binding, CommandIn, Scope } from "./keymap";

export type Ref = { [S in Scope]: `${S}.${CommandIn<S>}` }[Scope];

/** Commands from the registry, or a mouse gesture, which is not a key. */
export type RowSpec = { text: MessageKey } & ({ of: Ref[] } | { gesture: string });

export interface GroupSpec {
  id: string;
  heading: MessageKey;
  rows: RowSpec[];
}

/** The groups and rows, in the order they are printed. */
export const SHEET: GroupSpec[] = [
  {
    id: "moving",
    heading: "shortcuts.group.moving",
    rows: [
      { of: ["desk.next", "desk.previous", "digest.next", "digest.previous", "grid.previous", "grid.next"], text: "shortcuts.navigate" },
      { of: ["grid.first", "grid.last"], text: "shortcuts.listEnds" },
      { of: ["grid.pageUp", "grid.pageDown"], text: "shortcuts.listPage" },
      { of: ["desk.open"], text: "shortcuts.open" },
      { of: ["shell.back", "anywhere.escape"], text: "shortcuts.back" },
      {
        of: [
          "goto.inbox",
          "goto.priority",
          "goto.needsSorting",
          "goto.starred",
          "goto.snoozed",
          "goto.sent",
          "goto.drafts",
          "goto.trash",
          "goto.archive",
        ],
        text: "shortcuts.goto",
      },
      { of: ["goto.switcher"], text: "shortcuts.switcher" },
      { of: ["goto.allAccounts", "goto.nthAccount"], text: "shortcuts.scope" },
      { of: ["shell.search"], text: "shortcuts.search" },
      { of: ["anywhere.palette"], text: "shortcuts.palette" },
      { of: ["shell.help"], text: "shortcuts.help" },
    ],
  },
  {
    id: "acting",
    heading: "shortcuts.group.acting",
    rows: [
      { of: ["desk.archive", "digest.archive"], text: "shortcuts.archive" },
      { of: ["desk.trash"], text: "shortcuts.trash" },
      { of: ["desk.markJunk"], text: "shortcuts.markJunk" },
      { of: ["desk.star"], text: "shortcuts.star" },
      { of: ["desk.pin"], text: "shortcuts.pin" },
      { of: ["desk.snooze"], text: "shortcuts.snooze" },
      { of: ["desk.important"], text: "shortcuts.important" },
      { of: ["desk.notImportant"], text: "shortcuts.notImportant" },
      { of: ["desk.mute"], text: "shortcuts.mute" },
      { of: ["desk.markRead", "desk.markUnread", "digest.markRead", "digest.markUnread"], text: "shortcuts.read" },
      { of: ["digest.archiveRead"], text: "shortcuts.digestArchiveRead" },
      { of: ["desk.label"], text: "action.label" },
      { of: ["labels.nthLabel"], text: "shortcuts.labelFast" },
      { of: ["queue.dismiss"], text: "shortcuts.dismiss" },
      { of: ["desk.select", "grid.select"], text: "shortcuts.select" },
      { of: ["desk.selectRange", "grid.selectRange"], text: "shortcuts.selectRangeKeys" },
      { gesture: "Shift+click", text: "shortcuts.selectRange" },
      { gesture: "Ctrl/⌘+click", text: "shortcuts.selectOne" },
      { of: ["anywhere.undo"], text: "shortcuts.undo" },
      // The same offer, reached rather than run (#447): for a reader who wants to
      // hear the sentence before deciding.
      { of: ["goto.undoToast"], text: "shortcuts.undoToast" },
    ],
  },
  {
    id: "writing",
    heading: "shortcuts.group.writing",
    rows: [
      { of: ["shell.compose"], text: "shortcuts.compose" },
      { of: ["desk.reply"], text: "shortcuts.reply" },
      { of: ["desk.replyAll"], text: "shortcuts.replyAll" },
      { of: ["desk.forward"], text: "shortcuts.forward" },
      { of: ["desk.forwardAsAttachment"], text: "shortcuts.forwardAsAttachment" },
      { of: ["composer.send"], text: "shortcuts.sendCompose" },
      { of: ["composer.sendAndArchive"], text: "shortcuts.sendArchiveCompose" },
    ],
  },
  {
    id: "desk",
    heading: "shortcuts.group.desk",
    rows: [
      { of: ["desk.refile"], text: "shortcuts.refile" },
      { of: ["desk.aboveLine"], text: "shortcuts.toSurface" },
      { of: ["desk.belowLine"], text: "shortcuts.toDrawer" },
      { of: ["desk.previousTab", "desk.nextTab"], text: "shortcuts.deskTabStep" },
      { of: ["tabs.previousTab", "tabs.nextTab"], text: "shortcuts.deskTabs" },
    ],
  },
];

const KEY_NAMES: Record<string, string> = {
  ArrowUp: "↑",
  ArrowDown: "↓",
  ArrowLeft: "←",
  ArrowRight: "→",
  Escape: "Esc",
  " ": "Space",
};

/** The key that opens a scope, for the scopes that are a second keystroke. */
const OPENED_BY: Partial<Record<Scope, Ref>> = { goto: "shell.goto", labels: "desk.label" };

/** A binding as a person would read it: `Shift+J`, `Ctrl/⌘+K`, `↑`. */
export function keyName(b: Binding): string {
  const capital = !b.fold && /^[A-Z]$/.test(b.key);
  const letter = b.mod === true && b.key.length === 1 ? b.key.toUpperCase() : b.key;
  return `${b.mod === true ? "Ctrl/⌘+" : ""}${b.shift || capital ? "Shift+" : ""}${KEY_NAMES[b.key] ?? letter}`;
}

/** The scope and bindings a reference stands for. */
export function bindingsOf(ref: Ref): { scope: Scope; bindings: Binding[] } {
  const [scope, command] = ref.split(".") as [Scope, string];
  return { scope, bindings: keysInForce(scope).filter((b) => b.command === command) };
}

/** A row's keys: `["1–9"]` for a run of digits, one entry per key otherwise. None
 * when the user has taken the keys away, or the key that has to come first. */
export function rowKeys(refs: Ref[]): { prefix: string | undefined; keys: string[] } {
  const found = refs.map(bindingsOf);
  const names = [...new Set(found.flatMap((f) => f.bindings.map(keyName)))];
  const run = names.length > 1 && names.every((n) => /^[0-9]$/.test(n));
  const opener = found[0] && OPENED_BY[found[0].scope];
  const prefix = opener && bindingsOf(opener).bindings.map(keyName)[0];
  if (opener && prefix === undefined) return { prefix, keys: [] };
  return {
    prefix,
    keys: run ? [`${names[0]}–${names[names.length - 1]}`] : names,
  };
}

/** The keys as the sheet prints them: `j / k / ↑ / ↓`, `g then 0–9`. Empty when the
 * row has no key left. */
export function sheetKeys(row: RowSpec): string {
  if ("gesture" in row) return row.gesture;
  const { prefix, keys } = rowKeys(row.of);
  if (keys.length === 0) return "";
  return prefix === undefined ? keys.join(" / ") : `${prefix} then ${keys.join("/")}`;
}
