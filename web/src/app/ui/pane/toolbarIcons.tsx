// SPDX-License-Identifier: AGPL-3.0-only

// The toolbars' icons, for the width at which the words give way (PaneToolbar
// `is-icons`, the composer's send row). Inline SVG drawn in `currentColor`, so they take the button's own text
// colour in either theme and add no colour of their own. They are decorative: the
// button carries the accessible name and the tooltip.

import type { JSX } from "react";

export type ToolbarIconName =
  | "archive"
  | "tray"
  | "snooze"
  | "reply"
  | "replyAll"
  | "notJunk"
  | "important"
  | "notImportant"
  | "markJunk"
  | "signature"
  | "template"
  | "discard";

const PATHS: Record<ToolbarIconName, string> = {
  // a box with a lid and a slot
  archive: "M3 5h18v4H3z M5 9v10h14V9 M10 13h4",
  // the in-tray's star
  tray: "M12 3.5l2.6 5.4 5.9.8-4.3 4.1 1 5.9L12 17l-5.2 2.7 1-5.9-4.3-4.1 5.9-.8z",
  // a clock
  snooze: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z M12 8v4.5l3 1.8",
  // an arrow turning back
  reply: "M10 6L4 12l6 6 M4 12h10a6 6 0 0 1 6 6",
  replyAll: "M8 6L2 12l6 6 M13 6l-6 6 6 6 M7 12h7a6 6 0 0 1 6 6",
  // a shield with a tick
  notJunk: "M12 3l7 3v5c0 4.5-3 8-7 10-4-2-7-5.5-7-10V6z M9 12l2 2 4-4",
  // an exclamation mark in a circle
  important: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z M12 8v5 M12 16v.5",
  // a downward arrow in a circle
  notImportant: "M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16z M12 8v8 M8.5 12.5L12 16l3.5-3.5",
  // a shield with a cross
  markJunk: "M12 3l7 3v5c0 4.5-3 8-7 10-4-2-7-5.5-7-10V6z M9.5 9.5l5 5 M14.5 9.5l-5 5",
  // a pen
  signature: "M4 20l4-1 11-11-3-3L5 16z M14 7l3 3",
  // a page with lines
  template: "M6 3h9l4 4v14H6z M9 12h7 M9 16h7",
  // a bin
  discard: "M4 7h16 M9 7V4h6v3 M6 7l1 13h10l1-13 M10 11v6 M14 11v6",
};

export function ToolbarIcon({ name }: { name: ToolbarIconName }): JSX.Element {
  return (
    <svg
      className="toolbar-icon"
      viewBox="0 0 24 24"
      width="18"
      height="18"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
    >
      <path d={PATHS[name]} />
    </svg>
  );
}
