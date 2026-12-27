// SPDX-License-Identifier: AGPL-3.0-only

// docs/guide/keyboard-shortcuts.md, written from the same rows as the sheet (#367).
// Imported only by ui/keymap.test.ts, so none of it reaches the bundle. The page
// differs from the sheet in one way: its keys are in code type.
//
// To rewrite the page after a change: `npm run gen:shortcuts` in web/.

import { t } from "../i18n";
import { SHEET, rowKeys } from "./shortcutSheet";
import type { RowSpec } from "./shortcutSheet";

const INTRO = `<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<!-- Generated from web/src/app/ui/keymap.ts by \`npm run gen:shortcuts\` in web/. Do not edit by hand. -->
# Keyboard shortcuts

Every shortcut in Mailroom. Press \`?\` in the app for the same list, in the same four groups.

Shortcuts work when you are not typing in a box. \`Ctrl/⌘\` means Ctrl on Windows and Linux, and ⌘ on a Mac. A few keys also work in an open [digest](desk-and-areas.md#bundles), and their rows say so.
`;

const RELATED = `
## Change a shortcut

This page lists the keys Mailroom comes with. To use your own, go to Settings → **This device** → **Keyboard shortcuts**.

1. Find the command and choose **Change**.
2. Press the key you want: a letter or a symbol, with or without Shift. If you can't use it, Mailroom says why. \`Esc\` cancels.

**Remove** leaves a command without a key, and **Reset** brings its original key back. Your keys work in every list of mail and on every device you sign in from, and pressing \`?\` shows them.

Numbers, Enter, the arrow keys, the second key after \`g\`, and shortcuts with Ctrl or ⌘ can't be changed.

**Use single-key shortcuts** turns every single-letter, number and symbol shortcut off. That helps with speech input, which can set them off by accident.

## Related

- [The Inbox and areas](desk-and-areas.md)
- [Search](search.md)
- [Settings map](settings.md)
`;

/** A row's keys in code type: `` `g` then `0`–`9` ``. */
function guideKeys(row: RowSpec): string {
  if ("gesture" in row) return row.gesture.replace(/^(.*)\+click$/, "`$1`+click");
  const { prefix, keys } = rowKeys(row.of);
  const code = keys.map((k) => `\`${k.replace(/^(\d)–(\d)$/, "$1`–`$2")}\``).join(" / ");
  return prefix === undefined ? code : `\`${prefix}\` then ${code}`;
}

export function guidePage(): string {
  const groups = SHEET.map((g) =>
    [`\n## ${t(g.heading)}\n`, "| Keys | Does |", "|---|---|", ...g.rows.map((r) => `| ${guideKeys(r)} | ${t(r.text)} |`), ""].join("\n"),
  );
  return INTRO + groups.join("") + RELATED;
}
