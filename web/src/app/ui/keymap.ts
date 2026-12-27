// SPDX-License-Identifier: AGPL-3.0-only

// EVERY SHORTCUT THE APP HAS, AS DATA (#367).
//
// Keys used to be `case` labels in seven separate switches, with the shortcuts
// sheet and the guide kept in step by hand. A repeated label made Forward
// unreachable on two screens, and the compiler had nothing to say about it. Now a
// surface owns no keys. It names a SCOPE, supplies one handler for each command in
// it, and `dispatch` does the rest:
//
//   * a command with no handler, or a handler for no command, is a type error;
//   * two commands on one key in one scope, or a route key the shell takes first,
//     fails ui/keymap.test.ts;
//   * a key compared anywhere else in the app fails ui/keymap.guard.test.ts until
//     it is either moved here or recorded there as a widget's own key;
//   * the sheet and docs/guide/keyboard-shortcuts.md are built from this table
//     (ui/shortcutSheet.ts).
//
// WHAT IS NOT HERE: the keys a widget owes the keyboard by being that widget —
// Escape on a dialog, arrows in a menu, Enter in a combobox. Those belong to the
// control that has focus, not to a screen.
//
// Pure, with no DOM: the interesting questions about a key are which command it
// is and which it must not be, and both should be testable without a renderer.

/** One key bound to one command. */
export interface Binding<C extends string = string> {
  /** `KeyboardEvent.key`, so a shifted letter is its capital (`J`) and a shifted
   * symbol is the symbol (`#`, `!`, `?`). */
  key: string;
  command: C;
  /** Match either case, for keys where Shift or Caps Lock should not matter. */
  fold?: true;
  /** Required Shift state. Absent means either. */
  shift?: boolean;
  /** Absent: only with no Ctrl, ⌘ or Alt. `true`: only with Ctrl or ⌘. `"any"`:
   * whatever is held. */
  mod?: true | "any";
  /** Which of a run of digits this is, for commands that take a number. */
  n?: number;
}

/** What matching needs of a keyboard event, so a test can pass a literal. */
export interface KeyLike {
  key: string;
  shiftKey?: boolean;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
}

/** `1`–`9`, each carrying its number. */
function digits<const C extends string>(command: C, mod?: "any"): readonly Binding<C>[] {
  return [1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => ({ key: String(n), command, n, ...(mod ? { mod } : {}) }));
}

/** The verbs every list of mail has: the Inbox, Starred and the message lists. */
const MAIL_VERBS = [
  { key: "j", command: "next" },
  { key: "k", command: "previous" },
  { key: "Enter", command: "open" },
  { key: "o", command: "open" },
  { key: "e", command: "archive" },
  { key: "#", command: "trash" },
  // The star is the same flag everywhere. `f` belongs to Forward on every surface:
  // it used to share a `case` with this one, which is how Forward went dead (#624).
  { key: "s", command: "star" },
  { key: "p", command: "pin" },
  { key: "b", command: "snooze" },
  // Importance is two verbs, not a toggle (#392).
  { key: "!", command: "important" },
  { key: "n", command: "notImportant" },
  { key: "m", command: "mute" },
  // Two bindings, because Shift turns "x" into "X" (#475). Folded, so that Caps Lock,
  // which turns it back, still selects a range.
  { key: "x", command: "select", shift: false },
  { key: "X", command: "selectRange", fold: true, shift: true },
  { key: "r", command: "reply" },
  // `a` rather than Shift+R (#646): the capital letters here are corrections, not
  // alternates. `g a` cannot reach it, because a pending `g` takes the next key.
  { key: "a", command: "replyAll" },
  { key: "f", command: "forward" },
  { key: "F", command: "forwardAsAttachment" },
  { key: "l", command: "label" },
  { key: "J", command: "markJunk" },
  { key: "I", command: "markRead" },
  { key: "U", command: "markUnread" },
] as const satisfies readonly Binding[];

/**
 * The scopes, in roughly the order a key meets them: `grid` and `tabs` act only
 * while they have focus, `anywhere` and `shell` are the window's one listener
 * (ui/Shell.tsx), and exactly one route scope sits behind the shell.
 */
export const KEYMAP = {
  /** Before the "are you typing?" check, so each handler decides for itself. */
  anywhere: [
    { key: "k", command: "palette", fold: true, mod: true },
    // Not with Shift: that is redo everywhere else, and there is no redo here.
    { key: "z", command: "undo", fold: true, mod: true, shift: false },
    { key: "Escape", command: "escape", mod: "any" },
  ],
  /** On every screen but the composer, Settings and setup. */
  shell: [
    { key: "g", command: "goto" },
    { key: "c", command: "compose" },
    { key: "u", command: "back" },
    { key: "/", command: "search" },
    { key: "?", command: "help" },
  ],
  /** The key after `g`. Listed in the order the sheet prints them. Case does not
   * matter: a held Shift must not silently do nothing. */
  goto: [
    { key: "i", command: "inbox", fold: true },
    { key: "p", command: "priority", fold: true },
    { key: "n", command: "needsSorting", fold: true },
    { key: "s", command: "starred", fold: true },
    { key: "b", command: "snoozed", fold: true },
    { key: "e", command: "sent", fold: true },
    { key: "d", command: "drafts", fold: true },
    { key: "t", command: "trash", fold: true },
    { key: "a", command: "archive", fold: true },
    { key: "g", command: "switcher", fold: true },
    { key: "u", command: "undoToast", fold: true },
    { key: "0", command: "allAccounts" },
    ...digits("nthAccount"),
  ],
  /** The Inbox. */
  desk: [
    ...MAIL_VERBS,
    ...digits("refile"),
    // Across the line (#464). The unshifted arrows are the grid's.
    { key: "ArrowUp", command: "aboveLine", shift: true },
    { key: "ArrowDown", command: "belowLine", shift: true },
    { key: "[", command: "previousTab" },
    { key: "]", command: "nextTab" },
  ],
  /** Starred. */
  tray: [...MAIL_VERBS, ...digits("refile")],
  /** Every other list of messages. */
  list: MAIL_VERBS,
  /** The Needs sorting list. `-` is bound nowhere else (#176): it removes mail from
   * the only list that would ever ask about it again. */
  queue: [...MAIL_VERBS, { key: "-", command: "dismiss" }],
  /** The Inbox and Starred lists while focus is in them (#447). Modified keys are
   * left alone: Ctrl+Home is the document's, ⌘+↓ is the system's. */
  grid: [
    { key: "ArrowUp", command: "previous", shift: false },
    { key: "ArrowDown", command: "next", shift: false },
    { key: "Home", command: "first", shift: false },
    { key: "End", command: "last", shift: false },
    { key: "PageUp", command: "pageUp", shift: false },
    { key: "PageDown", command: "pageDown", shift: false },
    { key: "Enter", command: "open", shift: false },
    { key: "o", command: "open", shift: false },
    { key: " ", command: "select", shift: false },
    { key: " ", command: "selectRange", shift: true },
  ],
  /** The Inbox's tabs while one has focus. */
  tabs: [
    { key: "ArrowLeft", command: "previousTab", mod: "any" },
    { key: "ArrowRight", command: "nextTab", mod: "any" },
    { key: "Home", command: "firstTab", mod: "any" },
    { key: "End", command: "lastTab", mod: "any" },
  ],
  /** An open digest, which stands the Inbox's own keys down. */
  digest: [
    { key: "j", command: "next" },
    { key: "k", command: "previous" },
    { key: "e", command: "archive" },
    { key: "I", command: "markRead" },
    { key: "U", command: "markUnread" },
    { key: "E", command: "archiveRead" },
  ],
  /** The label menu's filter box, which `l` opens. */
  labels: digits("nthLabel", "any"),
  /** Anywhere in the composer. */
  composer: [
    { key: "Enter", command: "send", mod: true, shift: false },
    { key: "Enter", command: "sendAndArchive", mod: true, shift: true },
  ],
} as const satisfies Record<string, readonly Binding[]>;

export type Scope = keyof typeof KEYMAP;
export type CommandIn<S extends Scope> = (typeof KEYMAP)[S][number]["command"];

/** The route scopes: exactly one is behind the shell at a time. */
export const ROUTE_SCOPES = ["desk", "tray", "list", "queue"] as const satisfies readonly Scope[];

function matches(b: Binding, ev: KeyLike): boolean {
  if (b.fold ? b.key.toLowerCase() !== ev.key.toLowerCase() : b.key !== ev.key) return false;
  if (b.shift !== undefined && b.shift !== (ev.shiftKey === true)) return false;
  if (b.mod === "any") return true;
  if (b.mod) return ev.ctrlKey === true || ev.metaKey === true;
  return !ev.ctrlKey && !ev.metaKey && !ev.altKey;
}

/** The keys in force: the table above, or the user's version of it, which
 * ui/shortcuts.ts builds (#368). One for the whole app, like the window's one key
 * listener: a key means the same thing to every surface that asks. */
let inForce: Record<Scope, readonly Binding[]> = KEYMAP;

export function putInForce(keymap: Record<Scope, readonly Binding[]>): void {
  inForce = keymap;
}

/** What a scope binds for this user. */
export function keysInForce(scope: Scope): readonly Binding[] {
  return inForce[scope];
}

/** What a keystroke means in a scope, or null when the scope does not bind it. */
export function commandFor<S extends Scope>(scope: S, ev: KeyLike): { command: CommandIn<S>; n: number } | null {
  const hit = inForce[scope].find((b) => matches(b, ev));
  return hit ? { command: hit.command as CommandIn<S>, n: hit.n ?? 0 } : null;
}

/** One handler per command. Returning `false` means "nothing to act on": the key
 * is still spoken for, but the browser's own default is left alone. Typed as
 * exactly that, so a helper that happens to return a boolean cannot decide it. */
export type Handlers<S extends Scope, E> = { [C in CommandIn<S>]: (ev: E, n: number) => void | false };

/** Runs the scope's handler for a key. True when the scope binds it, whether or
 * not there was anything to act on. */
export function dispatch<S extends Scope, E extends KeyLike & { preventDefault(): void }>(
  scope: S,
  ev: E,
  handlers: Handlers<S, E>,
): boolean {
  const hit = commandFor(scope, ev);
  if (!hit) return false;
  if (handlers[hit.command](ev, hit.n) !== false) ev.preventDefault();
  return true;
}

/** Could one keystroke match both? */
function overlap(a: Binding, b: Binding): boolean {
  const sameKey = a.fold || b.fold ? a.key.toLowerCase() === b.key.toLowerCase() : a.key === b.key;
  if (!sameKey) return false;
  if (a.shift !== undefined && b.shift !== undefined && a.shift !== b.shift) return false;
  return a.mod === "any" || b.mod === "any" || a.mod === b.mod;
}

/** Every pair of bindings one keystroke could reach. The second of each pair is
 * a shortcut that can never fire. */
export function conflicts(bindings: readonly Binding[]): [Binding, Binding][] {
  return bindings.flatMap((a, i) =>
    bindings.slice(i + 1).flatMap((b): [Binding, Binding][] => (overlap(a, b) ? [[a, b]] : [])),
  );
}
