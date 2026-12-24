// SPDX-License-Identifier: AGPL-3.0-only

// WHAT EVERY KEY DOES, WRITTEN OUT BY HAND (#367).
//
// The table below is the inventory taken from the seven switches the registry
// replaced. It repeats ui/keymap.ts on purpose: read off the registry, it could
// only ever agree with it. Everything not in it must do nothing, which the sweep
// checks for every printable key and every named one, under every modifier.

import { describe, expect, it, vi } from "vitest";

import { KEYMAP, ROUTE_SCOPES, commandFor, conflicts, dispatch } from "./keymap";
import type { Binding, KeyLike, Scope } from "./keymap";
import { guidePage } from "./shortcutGuide.testdata";
import { SHEET, bindingsOf } from "./shortcutSheet";

/** Which modifiers a row of the inventory answers to. */
type Held = "plain" | "mod" | "any";
/** key, command, shift (null: either), held, and the number a digit carries. */
type Entry = [key: string, command: string, shift?: boolean | null, held?: Held, n?: number];

const nine = (command: string, held?: Held): Entry[] =>
  Array.from("123456789", (d): Entry => [d, command, null, held ?? "plain", Number(d)]);

const verbs: Entry[] = [
  ["j", "next"],
  ["k", "previous"],
  ["Enter", "open"],
  ["o", "open"],
  ["e", "archive"],
  ["#", "trash"],
  ["s", "star"],
  ["p", "pin"],
  ["b", "snooze"],
  ["!", "important"],
  ["n", "notImportant"],
  ["m", "mute"],
  ["x", "select"],
  ["r", "reply"],
  ["a", "replyAll"],
  ["f", "forward"],
  ["F", "forwardAsAttachment"],
  ["l", "label"],
  ["J", "markJunk"],
  ["I", "markRead"],
  ["U", "markUnread"],
];

const eitherCase = (key: string, command: string): Entry[] => [
  [key, command],
  [key.toUpperCase(), command],
];

const INVENTORY: Record<Scope, Entry[]> = {
  anywhere: [
    ["k", "palette", null, "mod"],
    ["K", "palette", null, "mod"],
    ["z", "undo", false, "mod"],
    ["Z", "undo", false, "mod"],
    ["Escape", "escape", null, "any"],
  ],
  shell: [
    ["g", "goto"],
    ["c", "compose"],
    ["u", "back"],
    ["/", "search"],
    ["?", "help"],
  ],
  goto: [
    ...eitherCase("g", "switcher"),
    ...eitherCase("u", "undoToast"),
    ...eitherCase("i", "inbox"),
    ...eitherCase("s", "starred"),
    ...eitherCase("b", "snoozed"),
    ...eitherCase("p", "priority"),
    ...eitherCase("n", "needsSorting"),
    ...eitherCase("t", "trash"),
    ...eitherCase("d", "drafts"),
    ...eitherCase("a", "archive"),
    ...eitherCase("e", "sent"),
    ["0", "allAccounts"],
    ...nine("nthAccount"),
  ],
  desk: [
    ...verbs,
    ...nine("refile"),
    ["ArrowUp", "aboveLine", true],
    ["ArrowDown", "belowLine", true],
    ["[", "previousTab"],
    ["]", "nextTab"],
  ],
  tray: [...verbs, ...nine("refile")],
  list: verbs,
  queue: [...verbs, ["-", "dismiss"]],
  grid: [
    ["ArrowDown", "next", false],
    ["ArrowUp", "previous", false],
    ["PageDown", "pageDown", false],
    ["PageUp", "pageUp", false],
    ["Home", "first", false],
    ["End", "last", false],
    ["Enter", "open", false],
    ["o", "open", false],
    [" ", "select"],
  ],
  tabs: [
    ["ArrowRight", "nextTab", null, "any"],
    ["ArrowLeft", "previousTab", null, "any"],
    ["Home", "firstTab", null, "any"],
    ["End", "lastTab", null, "any"],
  ],
  digest: [
    ["j", "next"],
    ["k", "previous"],
    ["e", "archive"],
    ["I", "markRead"],
    ["U", "markUnread"],
    ["E", "archiveRead"],
  ],
  labels: nine("nthLabel", "any"),
  composer: [
    ["Enter", "send", false, "mod"],
    ["Enter", "sendAndArchive", true, "mod"],
  ],
};

const SCOPES = Object.keys(KEYMAP) as Scope[];

const NAMED = [
  "Enter", "Escape", "Tab", "Backspace", "Delete", "Insert", "Home", "End", "PageUp", "PageDown",
  "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "F1", "F5", "ContextMenu", "Shift", "Control",
  "Alt", "Meta", "CapsLock", "Unidentified", "Dead", "Process", "é", "ß", "я",
];
/** Space through `~`: every key a US layout can print. */
const KEYS = [...Array.from({ length: 95 }, (_, i) => String.fromCharCode(32 + i)), ...NAMED];

const BOTH = [false, true];
const EVENTS: Required<KeyLike>[] = KEYS.flatMap((key) =>
  BOTH.flatMap((shiftKey) =>
    BOTH.flatMap((ctrlKey) =>
      BOTH.flatMap((metaKey) => BOTH.map((altKey) => ({ key, shiftKey, ctrlKey, metaKey, altKey }))),
    ),
  ),
);

function expected(scope: Scope, ev: Required<KeyLike>): { command: string; n: number } | null {
  const mod = ev.ctrlKey || ev.metaKey;
  for (const [key, command, shift = null, held = "plain", n = 0] of INVENTORY[scope]) {
    if (key !== ev.key) continue;
    if (shift !== null && shift !== ev.shiftKey) continue;
    if (held === "plain" && (mod || ev.altKey)) continue;
    if (held === "mod" && !mod) continue;
    return { command, n };
  }
  return null;
}

describe("the keymap", () => {
  it.each(SCOPES)("%s binds exactly the keys it always had, and nothing else", (scope) => {
    const wrong = EVENTS.flatMap((ev) => {
      const got = commandFor(scope, ev);
      const want = expected(scope, ev);
      return got?.command === want?.command && got?.n === want?.n ? [] : [{ ev, got, want }];
    });
    expect(wrong).toEqual([]);
    // The sweep reached every row, so agreeing was not agreeing about nothing.
    const reached = new Set(EVENTS.flatMap((ev) => commandFor(scope, ev)?.command ?? []));
    expect([...reached].sort()).toEqual([...new Set(INVENTORY[scope].map(([, c]) => c))].sort());
  });

  // KNOWN AND KEPT: the handlers read Shift for a range, but Shift+x arrives as "X",
  // which nothing binds. The registry move changed no key, so this one is still dead.
  it("still has no Shift+x", () => {
    for (const scope of ROUTE_SCOPES) expect(commandFor(scope, { key: "X", shiftKey: true })).toBeNull();
  });
});

describe("two commands on one key", () => {
  it.each(SCOPES)("never happens inside %s", (scope) => {
    expect(conflicts(KEYMAP[scope])).toEqual([]);
  });

  it.each(ROUTE_SCOPES)("never happens between the shell and %s, where the shell would win", (route) => {
    expect(conflicts([...KEYMAP.anywhere, ...KEYMAP.shell, ...KEYMAP[route]])).toEqual([]);
  });

  it("happens between the grid and its route only where both mean the same", () => {
    for (const route of ["desk", "tray"] as const) {
      const grid: readonly Binding[] = KEYMAP.grid;
      const across = conflicts([...grid, ...KEYMAP[route]]).map(([a, b]) => [a.key, a.command, b.command]);
      expect(across).toEqual([
        ["Enter", "open", "open"],
        ["o", "open", "open"],
      ]);
    }
  });

  it("is caught, in each of the ways it can be written", () => {
    const clash = (a: Omit<Binding, "command">, b: Omit<Binding, "command">): number =>
      conflicts([{ ...a, command: "a" }, { ...b, command: "b" }]).length;
    expect(clash({ key: "f" }, { key: "f" })).toBe(1); // the one that shipped (#624)
    expect(clash({ key: "f" }, { key: "F" })).toBe(0);
    expect(clash({ key: "f", fold: true }, { key: "F" })).toBe(1);
    expect(clash({ key: "f", shift: true }, { key: "f" })).toBe(1);
    expect(clash({ key: "f", shift: true }, { key: "f", shift: false })).toBe(0);
    expect(clash({ key: "f", mod: true }, { key: "f" })).toBe(0);
    expect(clash({ key: "f", mod: "any" }, { key: "f" })).toBe(1);
    expect(clash({ key: "f", mod: "any" }, { key: "f", mod: true })).toBe(1);
  });
});

describe("dispatch", () => {
  const press = (key: string, more: Partial<KeyLike> = {}) => ({ key, ...more, preventDefault: vi.fn() });

  it("runs the one handler, prevents the default, and says it took the key", () => {
    const send = vi.fn();
    const sendAndArchive = vi.fn();
    const ev = press("Enter", { ctrlKey: true, shiftKey: true });
    expect(dispatch("composer", ev, { send, sendAndArchive })).toBe(true);
    expect(sendAndArchive).toHaveBeenCalledOnce();
    expect(send).not.toHaveBeenCalled();
    expect(ev.preventDefault).toHaveBeenCalledOnce();
  });

  it("takes the key but leaves the browser's default when there was nothing to act on", () => {
    const ev = press("4");
    const nthLabel = vi.fn((): false => false);
    expect(dispatch("labels", ev, { nthLabel })).toBe(true);
    expect(nthLabel).toHaveBeenCalledWith(ev, 4);
    expect(ev.preventDefault).not.toHaveBeenCalled();
  });

  it("leaves a key the scope does not bind entirely alone", () => {
    const ev = press("q");
    const nthLabel = vi.fn();
    expect(dispatch("labels", ev, { nthLabel })).toBe(false);
    expect(nthLabel).not.toHaveBeenCalled();
    expect(ev.preventDefault).not.toHaveBeenCalled();
  });
});

describe("what is written down", () => {
  /** Bindings the sheet leaves out, and why. */
  const UNLISTED: Record<string, string> = {
    "shell.goto": "it is the first half of every `g then` row",
    "tabs.firstTab": "what any row of tabs does",
    "tabs.lastTab": "what any row of tabs does",
  };

  /** A key and what it does, whichever surface it is on: `j` for "next" on Starred
   * is covered by the row that lists it for the Inbox. */
  const id = (b: Binding): string => JSON.stringify([b.key, b.command, b.mod ?? null, b.shift ?? null]);

  it("every shortcut is on the sheet, or excused by name", () => {
    const rows = SHEET.flatMap((g) => g.rows).flatMap((r) => ("of" in r ? r.of : []));
    const listed = new Set(rows.flatMap((ref) => bindingsOf(ref).bindings.map(id)));
    const missing = SCOPES.flatMap((scope) =>
      KEYMAP[scope]
        .filter((b) => !(`${scope}.${b.command}` in UNLISTED) && !listed.has(id(b)))
        .map((b) => `${scope}.${b.command}`)
        // The grid's Enter and o are the Inbox's own, refused with Shift held.
        .filter((ref) => ref !== "grid.open"),
    );
    expect(missing).toEqual([]);
  });

  it("no row names a command that has no key", () => {
    for (const row of SHEET.flatMap((g) => g.rows)) {
      if ("of" in row) for (const ref of row.of) expect(bindingsOf(ref).bindings, ref).not.toHaveLength(0);
    }
  });

  it("the guide's page is the one these rows make (npm run gen:shortcuts)", async () => {
    await expect(guidePage()).toMatchFileSnapshot("../../../../docs/guide/keyboard-shortcuts.md");
  });
});
