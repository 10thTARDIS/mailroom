// SPDX-License-Identifier: AGPL-3.0-only

import { isPseudo } from "./pseudoLocale";

/** Every visible text node under `el` that did not go through the pseudo transform. */
export function plainTextNodes(el: HTMLElement): string[] {
  const out: string[] = [];
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const text = (n.textContent ?? "").trim();
    // Key caps name physical keys ("Shift", "j"); they are not words the catalog owns.
    if (text && !n.parentElement?.closest("kbd") && !isPseudo(text)) out.push(text);
  }
  return out;
}
