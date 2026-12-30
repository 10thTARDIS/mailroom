// SPDX-License-Identifier: AGPL-3.0-only

// NO KEY IS HANDLED BEHIND THE REGISTRY'S BACK (#367).
//
// ui/keymap.ts can only promise that shortcuts do not collide, and that the sheet
// lists them all, if every one of them is in it. So this reads the app's source and
// collects each key any file compares an event against. A shortcut belongs in the
// registry; a key a control owes the keyboard by being that control (Escape on a
// dialog, arrows in a menu) is recorded in WIDGET_KEYS below, exactly.
//
// Text rather than a lint rule: this repo has no ESLint, and `?raw` through Vite is
// how the other source guards read a file.

import { describe, expect, it } from "vitest";

const SOURCES = import.meta.glob(["../../**/*.{ts,tsx}", "!../../**/*.test.{ts,tsx}", "!./keymap.ts"], {
  query: "?raw",
  import: "default",
  eager: true,
}) as Record<string, string>;

const EVENT = "(?:ev|e|evt|event)";

/** Comments out, so prose that quotes a `case` is not one. A `//` inside a string
 * (a URL) is kept by requiring a space or a line start before it. */
function code(source: string): string {
  return source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|\s)\/\/.*$/gm, "$1");
}

/** The text between a `{` and its match. */
function block(source: string, open: number): string {
  let depth = 0;
  for (let i = open; i < source.length; i += 1) {
    if (source[i] === "{") depth += 1;
    else if (source[i] === "}" && (depth -= 1) === 0) return source.slice(open, i);
  }
  throw new Error("unbalanced braces");
}

/**
 * Every key a file's handlers look at. `*` stands for a read this cannot resolve to
 * a literal (`KEYS.has(ev.key)`, `const { key } = ev`): it may be harmless, but
 * somebody has to say so.
 */
export function keysIn(source: string): string[] {
  const src = code(source);
  const found = new Set<string>();
  const switches = new RegExp(`switch \\(${EVENT}\\.key\\) `, "g");
  for (const m of src.matchAll(switches)) {
    for (const c of block(src, m.index + m[0].length).matchAll(/\bcase (?:(["'])(.*?)\1|[^:]+):/g)) found.add(c[2] ?? "*");
  }
  let rest = src.replace(switches, "");
  rest = rest.replace(new RegExp(`\\b${EVENT}\\.key [!=]==? (["'])(.*?)\\1`, "g"), (_all, _q, key: string) => {
    found.add(key);
    return "";
  });
  if (new RegExp(`\\b${EVENT}\\.(?:key|code|keyCode|which)\\b`).test(rest)) found.add("*");
  if (/\{[^{}]*\b(?:key|code|keyCode)\b[^{}]*\}(?: = (?:ev|e|evt|event)\b|: (?:React\.)?KeyboardEvent)/.test(rest)) found.add("*");
  return [...found].sort();
}

/** Keys that belong to a control, by file. Adding a line here says "this is not a
 * shortcut": if a person would want to look it up, it goes in ui/keymap.ts. */
const WIDGET_KEYS: Record<string, string[]> = {
  "AccountSwitcher.tsx": [" ", "ArrowDown", "ArrowUp", "End", "Enter", "Home"],
  "AddAccountWizard.tsx": ["Escape"],
  "AreaMenu.tsx": ["ArrowDown", "ArrowUp", "Escape"],
  "CommandPalette.tsx": ["ArrowDown", "ArrowUp", "Enter"],
  "Compose.tsx": ["Escape"],
  "ImportKeyDialog.tsx": ["Escape"],
  "LabelMenu.tsx": ["Enter"],
  "LinkWarning.tsx": ["Escape"],
  "MessageList.tsx": [" ", "Enter"],
  "PaneSplitter.tsx": ["End", "Enter", "Home"],
  "RefilePicker.tsx": ["ArrowDown", "ArrowUp", "Escape"],
  "RuleEditor.tsx": ["Enter", "Escape"],
  "SearchBox.tsx": ["ArrowDown", "ArrowUp", "Enter", "Escape", "Tab"],
  "SearchOptions.tsx": ["Escape"],
  "Shell.tsx": ["Enter"],
  "ThreadPane.tsx": ["Escape"],
  "Toasts.tsx": ["Escape"],
  "ToolbarMenu.tsx": ["ArrowDown", "ArrowUp", "End", "Escape", "Home", "Tab"],
  "ViewSourceDialog.tsx": ["Escape"],
  "blobGuard.tsx": ["Escape"],
  "calendar/EventDetails.tsx": ["Escape"],
  "calendar/EventForm.tsx": ["Escape"],
  "compose/ChipContact.tsx": ["Escape"],
  "compose/FromLine.tsx": ["Enter", "Escape"],
  "compose/RecipientChips.tsx": [",", ";", "ArrowDown", "ArrowUp", "Backspace", "Enter", "Escape"],
  "contacts/ContactGroups.tsx": ["Escape"],
  "contacts/ContactPage.tsx": ["Escape"],
  "contacts/MergeDialog.tsx": ["ArrowDown", "ArrowUp", "Enter"],
  "desk/BundleUnsubscribe.tsx": ["Escape"],
  "desk/ConfirmDialog.tsx": ["Escape"],
  "desk/DigestView.tsx": ["Escape"],
  "desk/TheLine.tsx": ["ArrowDown", "ArrowLeft", "ArrowRight", "ArrowUp", "Enter", "Escape"],
  "editor/RichTextEditor.tsx": ["ArrowDown", "ArrowLeft", "ArrowRight", "ArrowUp", "End", "Escape", "Home"],
  "editor/extensions.ts": ["Tab"],
  "focusTrap.ts": ["Tab"],
  "pane/LearnedSenderSection.tsx": ["Escape"],
  "pane/PaneToolbar.tsx": ["ArrowDown", "ArrowUp", "End", "Escape", "Home"],
  "pane/SenderPopover.tsx": ["Escape"],
  "settings/SettingsLayout.tsx": ["Escape"],
  "settings/keys/KeyDialog.tsx": ["Escape", "Tab"],
  "settings/keys/RevokeKeyDialog.tsx": ["Enter"],
  "settings/rows/KeyboardRow.tsx": ["Escape", "Tab"],
  "viewer/Viewer.tsx": ["ArrowLeft", "ArrowRight", "Escape", "Tab"],
};

/** `*` that is not a key, or that ends in the registry. */
const UNRESOLVED: Record<string, string> = {
  "PaneSplitter.tsx": "the two arrows that grow and shrink the pane, whichever way it is split",
  "Shell.tsx": "hands the key after `g` to gotoTarget, which asks the registry",
  "SidebarViews.tsx": "`e` is a sidebar entry there, and `key` is its React key",
  "settings/rows/KeyboardRow.tsx": "records the key pressed, whichever it is, for a command (#369)",
  "shortcuts.ts": "acts on no key: it decides which one a user may give a command",
};

/** The editor's own keymaps, which only run while the message body has focus. */
const EDITOR_KEYMAPS = ["editor/extensions.ts", "editor/indent.ts", "editor/tables.ts"];

const short = (path: string): string => path.replace(/^\.\//, "").replace(/^\.\.\/ui\//, "");

describe("keys handled outside the registry", () => {
  it("are only the ones a control owes the keyboard", () => {
    const actual: Record<string, string[]> = {};
    for (const [path, source] of Object.entries(SOURCES)) {
      const keys = keysIn(source).filter((k) => !(k === "*" && short(path) in UNRESOLVED));
      if (keys.length > 0) actual[short(path)] = keys;
    }
    expect(actual).toEqual(WIDGET_KEYS);
  });

  it("the excuses are all still needed", () => {
    const starred = Object.keys(SOURCES).filter((p) => keysIn(SOURCES[p]!).includes("*"));
    expect(starred.map(short).sort()).toEqual(Object.keys(UNRESOLVED).sort());
  });

  it("no new editor keymap appears unnoticed", () => {
    const files = Object.keys(SOURCES).filter((p) => /addKeyboardShortcuts|keymap\(\{/.test(code(SOURCES[p]!)));
    expect(files.map(short).sort()).toEqual(EDITOR_KEYMAPS);
  });

  it("every keyboard handler names its event so that this can see it", () => {
    const odd = Object.entries(SOURCES).flatMap(([path, source]) =>
      [...code(source).matchAll(/\b(\w+): (?:React\.)?KeyboardEvent\b|onKey(?:Down|Up)=\{\(?(\w+)\)? =>/g)]
        .map((m) => m[1] ?? m[2]!)
        .filter((name) => !new RegExp(`^_?${EVENT}$`).test(name))
        .map((name) => `${short(path)}: ${name}`),
    );
    expect(odd).toEqual([]);
  });
});

describe("the scan itself", () => {
  it("read the app, including the files that dispatch through the registry", () => {
    const files = Object.keys(SOURCES).map(short);
    expect(files.length).toBeGreaterThan(200);
    for (const f of ["Shell.tsx", "routes/DeskRoute.tsx", "routes/TrayRoute.tsx", "routes/ListRoute.tsx"]) {
      expect(files).toContain(f);
      expect(code(SOURCES[`./${f}`]!)).toMatch(/\bdispatch\(/);
    }
  });

  it("sees a stray case put back into a route", () => {
    const route = SOURCES["./routes/DeskRoute.tsx"]!;
    const at = "return dispatch(";
    expect(route).toContain(at);
    expect(keysIn(route)).toEqual([]);
    expect(keysIn(route.replace(at, `switch (ev.key) { case "q": return true; }\n${at}`))).toEqual(["q"]);
    expect(keysIn(route.replace(at, `if (ev.key === "q") return true;\n${at}`))).toEqual(["q"]);
    expect(keysIn(route.replace(at, `if (/^q$/.test(ev.key)) return true;\n${at}`))).toEqual(["*"]);
    expect(keysIn(route.replace(at, `switch (ev.key) { case QUIT: return true; }\n${at}`))).toEqual(["*"]);
    expect(keysIn(route.replace(at, `const { key } = ev;\n${at}`))).toEqual(["*"]);
    expect(keysIn(route.replace(at, `if (ev.code === "KeyQ") return true;\n${at}`))).toEqual(["*"]);
    expect(keysIn(route.replace(at, `// case "q": and ev.key === "q"\n${at}`))).toEqual([]);
  });
});
